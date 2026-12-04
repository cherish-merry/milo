package task

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/clientpath"
	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/storage"
)

// TaskOutput 是 Agent 在任务文档中登记的产出；归档状态、版本和问题由 Milo 投影。
type TaskOutput struct {
	ID          string `json:"id"`
	NodeID      string `json:"node_id,omitempty"`
	Deliverable string `json:"deliverable,omitempty"`
	Type        string `json:"type"`
	Title       string `json:"title,omitempty"`
	Text        string `json:"text,omitempty"`
	URL         string `json:"url,omitempty"`
	Path        string `json:"path,omitempty"`
	SHA256      string `json:"sha256,omitempty"`
	Publish     bool   `json:"publish,omitempty"`
	// 以下字段只出现在 API 投影中。
	ArtifactID string              `json:"artifact_id,omitempty"`
	Status     string              `json:"status,omitempty"`
	Reason     string              `json:"reason,omitempty"`
	Size       int64               `json:"size,omitempty"`
	Versions   []TaskOutputVersion `json:"versions,omitempty"`
}

type TaskOutputVersion struct {
	ArtifactID string    `json:"artifact_id"`
	Size       int64     `json:"size"`
	CreatedAt  time.Time `json:"created_at"`
	Linked     bool      `json:"linked,omitempty"`
	Round      int       `json:"round,omitempty"`
}

const (
	OutputFile    = "file"
	OutputLink    = "link"
	OutputPreview = "preview"
	// 旧文档的外部引用：有 URL 时等同链接，没有时只是文字说明。
	OutputReference = "reference"

	maxOutputVersions = 10
	// 版本满了：用户删掉旧版本后提示随之清掉（见 DeleteOutputVersion）。
	outputVersionLimitIssue = "版本数已达上限，删掉旧版本后下一轮再归档"
	maxTaskStoredBytes      = 24 << 20
	maxLinkedOutputSize     = 4 << 30
)

func taskOutputs(t *Task) []TaskOutput {
	fields, err := taskDocumentObject(t.Document)
	if err != nil {
		return nil
	}
	var outputs []TaskOutput
	if json.Unmarshal(fields["outputs"], &outputs) != nil {
		var items []json.RawMessage
		if json.Unmarshal(fields["outputs"], &items) != nil {
			return nil
		}
		// 单项格式错误不影响其他产出。
		for _, item := range items {
			var output TaskOutput
			if json.Unmarshal(item, &output) == nil {
				outputs = append(outputs, output)
			}
		}
	}
	for i := range outputs {
		outputs[i].Type = strings.ToLower(strings.TrimSpace(outputs[i].Type))
		if outputs[i].Type == "" && outputs[i].Path != "" {
			outputs[i].Type = OutputFile
		}
	}
	return outputs
}

func (t *Task) planNode(id string) bool {
	for _, node := range t.Plan {
		if node.ID == id {
			return true
		}
	}
	return false
}

// resolveOutputPath 把登记的路径解析成可读取的位置：返回相对工作目录的路径，或任务文件目录（roots）里的绝对路径。
// 接受相对工作目录的路径、工作目录或任务文件目录内的绝对路径，以及相对任务文件目录书写的 deliverables/...。
func resolveOutputPath(ctx context.Context, ex executor.Executor, workspace string, roots []string, declared string) (string, string) {
	declared = strings.TrimSpace(declared)
	if declared == "" {
		return "", "没有填写文件路径"
	}
	var candidates []string
	if clientpath.IsAbs(declared) {
		candidates = append(candidates, clientpath.Clean(declared))
	} else {
		clean := filepath.Clean(declared)
		if !filepath.IsLocal(clean) {
			return "", "文件不在任务工作目录内"
		}
		candidates = append(candidates, clean)
		for _, root := range roots {
			candidates = append(candidates, clientpath.Join(root, filepath.ToSlash(clean)))
		}
	}
	found := false
	for _, candidate := range candidates {
		base, rel, ok := fileLocation(workspace, roots, candidate)
		if !ok {
			continue
		}
		found = true
		if info, err := ex.Lstat(ctx, clientpath.Join(base, rel)); err == nil && !info.IsDir() {
			if base == workspace {
				return rel, ""
			}
			return clientpath.Join(base, rel), ""
		}
	}
	if !found {
		return "", "文件不在任务工作目录或任务文件目录内"
	}
	return "", "找不到文件 " + declared
}

func outputArtifactID(a TaskArtifact) string {
	if a.OutputID != "" {
		return a.OutputID
	}
	// 旧版发布记录把产出 ID 写在证据标识里：publish:<id>:<sha256>。
	if strings.HasPrefix(a.EvidenceID, "publish:") {
		rest := strings.TrimPrefix(a.EvidenceID, "publish:")
		if index := strings.LastIndex(rest, ":"); index > 0 {
			return rest[:index]
		}
	}
	return ""
}

func (t *Task) outputVersions(id string) []TaskArtifact {
	var versions []TaskArtifact
	for _, artifact := range t.Artifacts {
		if outputArtifactID(artifact) == id {
			versions = append(versions, artifact)
		}
	}
	sort.SliceStable(versions, func(i, j int) bool { return versions[i].CreatedAt.Before(versions[j].CreatedAt) })
	return versions
}

func storedArtifactBytes(t *Task) int {
	total := 0
	for _, artifact := range t.Artifacts {
		// 副本可能已经存成文件（内存里不再有字节），按登记的大小计算。
		if !artifact.Linked {
			total += artifact.Size
		}
	}
	return total
}

// publishTaskOutputs 在每轮结束时归档登记的文件产出。内容变化即新增一个版本；
// 不超过 2 MiB 的文件保存副本，更大的文件只登记路径与摘要，下载时核对。
// 无法归档的原因写入 OutputIssues，界面直接展示，不再静默丢弃。
func (f *Store) publishTaskOutputs(t *Task, workspace string) bool {
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return false
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	outputs := taskOutputs(t)
	counts := map[string]int{}
	for _, output := range outputs {
		counts[output.ID]++
	}
	roots := f.TaskFileRoots(t)
	issues := map[string]string{}
	changed := false
	for _, output := range outputs {
		if output.Type != OutputFile || output.ID == "" {
			continue
		}
		if counts[output.ID] != 1 {
			issues[output.ID] = "产出 ID 重复"
			continue
		}
		path, problem := resolveOutputPath(ctx, ex, workspace, roots, output.Path)
		if problem != "" {
			issues[output.ID] = problem
			continue
		}
		// 先只取大小和摘要：内容没变时不必把文件传回服务端。
		base, name, _ := fileLocation(workspace, roots, path)
		file, err := ex.ReadConfined(ctx, executor.ConfinedRead{Base: base, Name: name, Hash: true})
		if err != nil {
			issues[output.ID] = "无法读取文件：" + runner.SafeToolEvidence(err.Error())
			continue
		}
		if file.Size > maxLinkedOutputSize {
			issues[output.ID] = "文件超过 4 GiB，无法登记"
			continue
		}
		hash := file.SHA256
		if declared := strings.ToLower(strings.TrimSpace(output.SHA256)); declared != "" && declared != hash {
			issues[output.ID] = "文件内容与登记的 SHA-256 不一致"
			continue
		}
		versions := t.outputVersions(output.ID)
		if len(versions) > 0 && versions[len(versions)-1].SHA256 == hash {
			continue
		}
		if len(versions) >= maxOutputVersions {
			issues[output.ID] = outputVersionLimitIssue
			continue
		}
		artifact := TaskArtifact{ID: storage.NewUUID(), OutputID: output.ID, Name: clientpath.Base(path), SHA256: hash, Size: int(file.Size), EvidenceID: "publish:" + output.ID + ":" + hash, CreatedAt: f.Now().UTC(), Round: max(1, t.Rounds)}
		if file.Size <= taskArtifactLimit && storedArtifactBytes(t)+int(file.Size) <= maxTaskStoredBytes {
			content, err := ex.ReadConfined(ctx, executor.ConfinedRead{Base: base, Name: name, Limit: file.Size + 1})
			if err != nil {
				issues[output.ID] = "无法读取文件：" + runner.SafeToolEvidence(err.Error())
				continue
			}
			// 两次读取之间文件被改写时不归档半新半旧的版本，下一轮再归档。
			if digest := sha256.Sum256(content.Content); hex.EncodeToString(digest[:]) != hash {
				issues[output.ID] = "文件正在被改写，稍后再归档"
				continue
			}
			artifact.Content = content.Content
		} else {
			artifact.Linked, artifact.Path = true, path
		}
		t.Artifacts = append(t.Artifacts, artifact)
		changed = true
	}
	if len(issues) == 0 {
		issues = nil
	}
	if !equalIssues(t.OutputIssues, issues) {
		t.OutputIssues = issues
		changed = true
	}
	return changed
}

// unarchivedFileOutputs 报告是否有登记了、但还没有任何归档版本的文件产出：
// 运行中每隔几秒补归档一次，用户不用等本轮结束就能点开阶段性结果。
func unarchivedFileOutputs(t *Task) bool {
	for _, output := range taskOutputs(t) {
		if output.Type == OutputFile && output.ID != "" && len(t.outputVersions(output.ID)) == 0 {
			return true
		}
	}
	return false
}

func equalIssues(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if b[key] != value {
			return false
		}
	}
	return true
}

func validOutputURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}

// projectTaskOutputs 只读投影：不读工作目录文件，状态来自已归档版本和最近一次发布的问题记录。
func projectTaskOutputs(t *Task) []TaskOutput {
	outputs := taskOutputs(t)
	counts := map[string]int{}
	for _, output := range outputs {
		counts[output.ID]++
	}
	for i := range outputs {
		output := &outputs[i]
		if output.NodeID != "" && !t.planNode(output.NodeID) {
			output.NodeID = ""
		}
		output.ArtifactID, output.Status, output.Reason, output.Versions = "", "", "", nil
		switch {
		case output.ID == "":
			output.Status, output.Reason = "invalid", "产出缺少 ID"
		case counts[output.ID] != 1:
			output.Status, output.Reason = "invalid", "产出 ID 重复"
		case output.Type == OutputFile:
			for _, version := range t.outputVersions(output.ID) {
				output.Versions = append(output.Versions, TaskOutputVersion{ArtifactID: version.ID, Size: int64(version.Size), CreatedAt: version.CreatedAt, Linked: version.Linked, Round: version.Round})
			}
			if len(output.Versions) > 0 {
				latest := output.Versions[len(output.Versions)-1]
				output.ArtifactID, output.Size, output.Status = latest.ArtifactID, latest.Size, "archived"
				if latest.Linked {
					output.Status = "linked"
				}
			} else {
				output.Status = "pending"
			}
			if issue := t.OutputIssues[output.ID]; issue != "" {
				output.Reason = issue
				if len(output.Versions) == 0 {
					output.Status = "invalid"
				}
			}
		case output.Type == OutputLink || output.Type == OutputReference:
			if validOutputURL(output.URL) {
				output.Type, output.Status = OutputLink, "link"
			} else if output.Type == OutputLink {
				output.Status, output.Reason = "invalid", "链接不是有效的 http/https 地址"
			} else {
				output.Status = "reference"
			}
		case output.Type == OutputPreview:
			if validOutputURL(output.URL) {
				output.Status = "preview"
			} else {
				output.Status, output.Reason = "invalid", "预览地址不是有效的 http/https 地址"
			}
		default:
			output.Status, output.Reason = "invalid", "未知的产出类型 "+output.Type
		}
		// 文件展示登记的路径（工作目录内的相对路径或任务文件目录里的绝对路径），方便找到大文件；不把无效地址伪装成链接。
		if output.Type != OutputFile {
			output.Path = ""
		}
		output.SHA256, output.Publish = "", false
		if !validOutputURL(output.URL) {
			output.URL = ""
		}
	}
	return outputs
}
