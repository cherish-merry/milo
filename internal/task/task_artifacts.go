package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/milo-dev/milo/internal/executor"
)

const taskArtifactLimit = 2 << 20

type TaskArtifact struct {
	ID       string `json:"id"`
	OutputID string `json:"output_id,omitempty"`
	Archived bool   `json:"archived"`
	// Linked 的文件太大不保存副本，只记录工作目录内的相对路径与摘要，下载时重新核对。
	Linked     bool      `json:"linked,omitempty"`
	Path       string    `json:"path,omitempty"`
	Name       string    `json:"name"`
	SHA256     string    `json:"sha256"`
	Size       int       `json:"size"`
	EvidenceID string    `json:"evidence_id"`
	CreatedAt  time.Time `json:"created_at"`
	// 捕获的字节：旧记录内嵌在任务记录里（captured_content）；新记录存在 artifacts/<sha256>，Stored 为真（见 task_artifact_store.go）。
	// 它们不包含在 API 投影或提示词中，也绝不从工作区重新读取。
	Content []byte `json:"captured_content,omitempty"`
	Stored  bool   `json:"stored,omitempty"`
}

func TaskProjection(t *Task) Task {
	projected := *t
	projected.Outputs = projectTaskOutputs(t)
	projected.Runtime = t.EffectiveRuntime()
	projected.Phase = t.PlanState()
	projected.UncoveredSteps = t.uncoveredSteps()
	projected.OutputIssues = nil
	// 老快照可能丢弃文档中的展示字段；只读投影从原文恢复，不改写任务。
	if fields, err := taskDocumentObject(t.Document); err == nil {
		if _, legacy := fields["decisions"]; legacy {
			delete(fields, "decisions")
			projected.Document, _ = json.Marshal(fields)
		}
		if value, exists := fields["plan"]; exists {
			var plan []MilestoneUpdate
			if json.Unmarshal(value, &plan) == nil {
				projected.Plan = append([]MilestoneUpdate(nil), t.Plan...)
				for i := range projected.Plan {
					for _, declared := range plan {
						if declared.ID == projected.Plan[i].ID {
							projected.Plan[i].Title = declared.Title
							break
						}
					}
				}
			}
		}
	}
	projected.Plan = append([]MilestoneUpdate(nil), projected.Plan...)
	t.projectGates(projected.Plan)
	// 仅通过明确且经过验证的里程碑证据关联操作。
	// 工具名称、时间窗口或活跃阶段都不能作为归属声明。
	// 增量刷新可能没有新记录；保持空数组，界面不必区分 null 与 []。
	projected.Events = append([]AutonomousEvent{}, t.Events...)
	for i := range projected.Events {
		e := &projected.Events[i]
		e.MilestoneIDs, e.ReferenceNodeIDs = nil, nil
		add := func(m MilestoneUpdate) {
			for _, id := range e.MilestoneIDs {
				if id == m.ID {
					return
				}
			}
			e.MilestoneIDs = append(e.MilestoneIDs, m.ID)
			if m.ReferenceNodeID != "" {
				for _, id := range e.ReferenceNodeIDs {
					if id == m.ReferenceNodeID {
						return
					}
				}
				e.ReferenceNodeIDs = append(e.ReferenceNodeIDs, m.ReferenceNodeID)
			}
		}
		if e.Proposal != nil {
			for _, m := range e.Proposal.Milestones {
				add(m)
			}
		}
		if e.Progress != nil && e.Progress.ToolUseID != "" {
			id := e.Progress.ToolUseID
			for _, m := range t.Plan {
				for _, ref := range m.Evidence {
					if ref == id || ref == taskEvidenceHandle(t.ID, id) {
						add(m)
						break
					}
				}
			}
		}
	}
	projected.Artifacts = append([]TaskArtifact(nil), t.Artifacts...)
	for i := range projected.Artifacts {
		projected.Artifacts[i].Archived = !projected.Artifacts[i].Linked
		projected.Artifacts[i].OutputID = outputArtifactID(projected.Artifacts[i])
		projected.Artifacts[i].Path = ""
	}
	// 文档条目只是展示声明，绝不进入可下载的捕获记录。
	// 同 ID 的真实捕获始终优先，避免文档伪造字节、摘要或覆盖下载入口。
	if fields, err := taskDocumentObject(t.Document); err == nil {
		var declared []TaskArtifact
		if json.Unmarshal(fields["artifacts"], &declared) == nil {
			seen := make(map[string]bool)
			for _, artifact := range projected.Artifacts {
				seen[artifact.ID] = true
			}
			for _, artifact := range declared {
				if artifact.ID != "" && !seen[artifact.ID] {
					artifact.Content = nil
					artifact.Archived = false
					projected.Artifacts = append(projected.Artifacts, artifact)
					seen[artifact.ID] = true
				}
			}
		}
	}
	for i := range projected.Artifacts {
		projected.Artifacts[i].Content, projected.Artifacts[i].Stored = nil, false
	}
	return projected
}

// OpenTaskArtifact 打开一个产出版本供下载。保存副本的版本核对副本摘要；
// 只登记路径的大文件重新读取工作目录文件，内容已变化时拒绝，避免把新内容当作旧版本交付。
func (f *Store) OpenTaskArtifact(taskID, artifactID string) (TaskArtifact, io.ReadCloser, int64, error) {
	t, err := f.LoadTask(taskID)
	if err != nil {
		return TaskArtifact{}, nil, 0, err
	}
	for _, artifact := range t.Artifacts {
		if artifact.ID != artifactID {
			continue
		}
		if !artifact.Linked {
			content, err := f.ArtifactContent(taskID, artifact)
			if err != nil {
				return TaskArtifact{}, nil, 0, errors.New("captured artifact integrity check failed")
			}
			digest := sha256.Sum256(content)
			if len(content) != artifact.Size || hex.EncodeToString(digest[:]) != artifact.SHA256 {
				return TaskArtifact{}, nil, 0, errors.New("captured artifact integrity check failed")
			}
			artifact.Content = content
			return artifact, io.NopCloser(bytes.NewReader(content)), int64(len(content)), nil
		}
		workspace, err := f.TaskExecutionDirectory(t)
		if err != nil {
			return TaskArtifact{}, nil, 0, err
		}
		ex, err := f.ExecutorFor(t)
		if err != nil {
			return TaskArtifact{}, nil, 0, err
		}
		ctx, cancel := workspaceContext()
		defer cancel()
		file, err := ex.ReadConfined(ctx, executor.ConfinedRead{Base: workspace, Name: artifact.Path, Hash: true})
		if err != nil || file.SHA256 != artifact.SHA256 {
			return TaskArtifact{}, nil, 0, ErrArtifactChanged
		}
		return artifact, &confinedReader{ex: ex, base: workspace, name: artifact.Path, size: file.Size}, file.Size, nil
	}
	return TaskArtifact{}, nil, 0, os.ErrNotExist
}

// ErrArtifactChanged 表示只登记路径的文件已被移动或改写，原版本无法再提供。
var ErrArtifactChanged = errors.New("文件已被移动或改写，这个版本无法再下载；需要时让 Agent 重新登记")

// confinedReader 按 4 MiB 分块读取工作目录里的大文件，文件可能在用户设备上。
// 每块都重新逐级校验路径；文件大小与登记不符时报错，不把改写后的内容当作原版本。
type confinedReader struct {
	ex      executor.Executor
	base    string
	name    string
	size    int64
	fetched int64
	pending []byte
}

const confinedChunk = 4 << 20

func (r *confinedReader) Read(p []byte) (int, error) {
	if len(r.pending) == 0 {
		if r.fetched >= r.size {
			return 0, io.EOF
		}
		ctx, cancel := workspaceContext()
		defer cancel()
		chunk, err := r.ex.ReadConfined(ctx, executor.ConfinedRead{Base: r.base, Name: r.name, Offset: r.fetched, Limit: confinedChunk})
		if err != nil {
			return 0, err
		}
		if chunk.Size != r.size || len(chunk.Content) == 0 {
			return 0, ErrArtifactChanged
		}
		r.pending = chunk.Content
		r.fetched += int64(len(chunk.Content))
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, nil
}

func (r *confinedReader) Close() error { return nil }
