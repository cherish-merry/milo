package task

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/prompt"
	"github.com/milo-dev/milo/internal/runner"
)

// 文档由用户和 Agent 编辑；运行时快照与执行日志不能反向覆盖文档。
func taskDocumentObject(data []byte) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return nil, err
	}
	if fields == nil {
		return nil, errors.New("task document must be a JSON object")
	}
	return fields, nil
}

func applyTaskDocument(t *Task, data []byte) bool {
	fields, err := taskDocumentObject(data)
	if err != nil {
		return false
	}
	// 快照序列化会压缩 RawMessage；纯排版变化不是业务变更，
	// 否则每次保存都会以文档中的旧 questions 覆盖运行时的新回答。
	var previous, current bytes.Buffer
	_ = json.Compact(&previous, t.Document)
	_ = json.Compact(&current, data)
	changed := !bytes.Equal(previous.Bytes(), current.Bytes())
	if !changed {
		return false
	}
	t.Document = append(json.RawMessage(nil), data...)
	// 删除字段也必须清除旧投影；未知字段保留，已知字段类型不兼容时保留最后可展示值。
	if _, ok := fields["plan"]; !ok {
		t.Plan = nil
	}
	if value, ok := fields["plan"]; ok {
		if plan, err := taskDocumentPlan(value); err == nil {
			t.Plan = plan
		}
	}
	applyTaskOutcomeFields(t, fields)
	return changed
}

// 文档中的证据允许结构化内容；旧执行协议的 Evidence 仍只接受字符串 ID。
// 仅在展示投影中将结构化证据编码为文本，原文保留在 Document，不据此核验完成。
func taskDocumentPlan(data []byte) ([]MilestoneUpdate, error) {
	var nodes []json.RawMessage
	if err := json.Unmarshal(data, &nodes); err != nil {
		return nil, err
	}
	var plan []MilestoneUpdate
	for _, node := range nodes {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(node, &fields); err != nil {
			return nil, err
		}
		evidence := fields["evidence"]
		delete(fields, "evidence")
		raw, err := json.Marshal(fields)
		if err != nil {
			return nil, err
		}
		var milestone MilestoneUpdate
		if err = json.Unmarshal(raw, &milestone); err != nil {
			return nil, err
		}
		if len(evidence) > 0 && string(evidence) != "null" {
			var entries []json.RawMessage
			if err = json.Unmarshal(evidence, &entries); err != nil {
				entries = []json.RawMessage{evidence}
			}
			for _, entry := range entries {
				var text string
				if json.Unmarshal(entry, &text) != nil {
					var compact bytes.Buffer
					_ = json.Compact(&compact, entry)
					text = compact.String()
				}
				milestone.Evidence = append(milestone.Evidence, text)
			}
		}
		plan = append(plan, milestone)
	}
	return plan, nil
}

func (f *Store) taskDocumentPath(t *Task) (string, error) {
	var workspace string
	if t.Workspace != nil {
		workspace = t.Workspace.Path
	} else {
		dir, err := f.TaskDir(t.ID)
		if err != nil {
			return "", err
		}
		workspace = filepath.Join(dir, "workspace")
	}
	// 共享项目保持原 cwd，但每个任务拥有独立的元数据命名空间。
	if t.Workspace != nil {
		if !runner.UUIDPattern.MatchString(t.ID) {
			return "", errors.New("invalid task ID")
		}
		return filepath.Join(workspace, ".milo", "tasks", t.ID, "task.json"), nil
	}
	return filepath.Join(workspace, ".milo", "task.json"), nil
}

// refreshTaskDocument 忽略编辑中的半截 JSON，但绝不以旧快照修复或覆盖它.
// 设备离线时读不到文档，保留上次的投影。
func (f *Store) refreshTaskDocument(t *Task) bool {
	path, err := f.taskDocumentPath(t)
	if err != nil {
		return false
	}
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return false
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	data, err := ex.ReadFile(ctx, path, 0)
	if err != nil {
		return false
	}
	fields, err := taskDocumentObject(data)
	if err != nil {
		return false
	}
	var owner string
	_ = json.Unmarshal(fields["task_id"], &owner)
	if owner != "" && owner != t.ID {
		return false
	}
	return applyTaskDocument(t, data)
}

// taskDocument 是任务文档所在设备的执行器和路径。
type taskDocument struct {
	ex   executor.Executor
	path string
}

func (f *Store) openTaskDocument(t *Task) (taskDocument, error) {
	path, err := f.taskDocumentPath(t)
	if err != nil {
		return taskDocument{}, err
	}
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return taskDocument{}, err
	}
	return taskDocument{ex: ex, path: path}, nil
}

// lock 串行化同一工作目录的初始化和 API 保存：同一目录可能被不同任务同时选择，
// 防止两个任务都通过不存在检查后互相覆盖。外部编辑器仍需自行原子保存。
func (d taskDocument) lock(ctx context.Context) (func(), error) {
	if err := d.ex.MkdirAll(ctx, filepath.Dir(d.path), 0700); err != nil {
		return nil, err
	}
	return d.ex.Lock(ctx, d.path)
}

func (d taskDocument) read(ctx context.Context) ([]byte, error) {
	return d.ex.ReadFile(ctx, d.path, 0)
}

func (d taskDocument) write(ctx context.Context, data []byte) error {
	return d.ex.WriteFile(ctx, d.path, data, 0600)
}

func (f *Store) PrepareTaskFiles(t *Task) error {
	doc, err := f.openTaskDocument(t)
	if err != nil {
		return err
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	unlock, err := doc.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	dir := filepath.Dir(doc.path)
	data, err := doc.read(ctx)
	if errors.Is(err, fs.ErrNotExist) {
		data, err = json.MarshalIndent(map[string]any{"task_id": t.ID, "goal": t.Goal, "plan": t.Plan, "checks": []any{}, "outputs": []any{}}, "", "  ")
		if err != nil {
			return err
		}
		if err = doc.write(ctx, data); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	fields, err := taskDocumentObject(data)
	if err == nil {
		// Structured confirmation data belonged to the removed ASK protocol.
		// Drop it before the agent reads the task document.
		if _, legacy := fields["decisions"]; legacy {
			delete(fields, "decisions")
			data, err = json.MarshalIndent(fields, "", "  ")
			if err != nil {
				return err
			}
			if err = doc.write(ctx, data); err != nil {
				return err
			}
		}
		var owner string
		_ = json.Unmarshal(fields["task_id"], &owner)
		if owner != "" && owner != t.ID {
			return errors.New("workspace .milo/task.json belongs to another task; select a separate task workspace")
		}
		applyTaskDocument(t, data)
	}
	// 参考和工具说明是启动时的辅助文件，不是执行合同或权限授予。
	referenceValue := t.FlowReference
	if resolved := f.ResolveTaskReference(t.FlowReference); resolved != nil {
		referenceValue = resolved
	}
	if referenceValue != nil {
		// 画布坐标与执行无关，不交给 Agent；连线（depends_on）保留为建议顺序。
		flat := *referenceValue
		flat.NodePositions = nil
		// 用户确认跳过的环节标出来，Agent 不再安排或询问。
		if len(t.SkippedSteps) > 0 {
			skipped := map[string]bool{}
			for _, id := range t.SkippedSteps {
				skipped[id] = true
			}
			flat.Nodes = append([]TaskReferenceNode(nil), flat.Nodes...)
			for i := range flat.Nodes {
				flat.Nodes[i].Skipped = skipped[flat.Nodes[i].ID]
			}
		}
		referenceValue = &flat
	}
	reference, err := json.MarshalIndent(referenceValue, "", "  ")
	if err != nil {
		return err
	}
	if err = doc.ex.WriteFile(ctx, filepath.Join(dir, "reference-flow.json"), reference, 0600); err != nil {
		return err
	}
	tools, err := json.Marshal(map[string]string{
		"note":               "Use the tools available in your agent runtime. Tool permissions are controlled by that runtime; this file grants no permissions.",
		"task_plan":          taskPlanContract,
		"task_checks":        taskChecksContract,
		"task_outputs":       prompt.TaskOutputs,
		"task_communication": taskCommunicationContract,
	})
	if err != nil {
		return err
	}
	return doc.ex.WriteFile(ctx, filepath.Join(dir, "tools.json"), tools, 0600)
}

// SaveTaskDocument 直接保存任意 JSON 对象，不执行 Agent，也不要求计划或完成字段。
// TaskDocumentRevision 为前端整份保存提供乐观并发版本。
func TaskDocumentRevision(data []byte) string {
	var canonical bytes.Buffer
	if json.Compact(&canonical, data) == nil {
		data = canonical.Bytes()
	}
	return fmt.Sprintf(`"%x"`, sha256.Sum256(data))
}

var ErrTaskDocumentConflict = errors.New("task document changed; reload before saving")

func (f *Store) SaveTaskDocumentVersion(id string, data []byte, revision string) (*Task, error) {
	if revision == "" {
		return nil, ErrTaskDocumentConflict
	}
	return f.saveTaskDocument(id, data, revision)
}

func (f *Store) saveTaskDocument(id string, data []byte, revision string) (*Task, error) {
	fields, err := taskDocumentObject(data)
	if err != nil {
		return nil, err
	}
	var owner string
	_ = json.Unmarshal(fields["task_id"], &owner)
	if owner != "" && owner != id {
		return nil, errors.New("task_id does not match task")
	}
	unlock, err := flow.LockTaskStorage(f.Root, id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	t, err := f.LoadTask(id)
	if err != nil {
		return nil, err
	}
	doc, err := f.openTaskDocument(t)
	if err != nil {
		return nil, err
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	unlockDocument, err := doc.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlockDocument()
	if existing, readErr := doc.read(ctx); readErr == nil {
		if revision != "" && revision != TaskDocumentRevision(existing) {
			return nil, ErrTaskDocumentConflict
		}
		if current, parseErr := taskDocumentObject(existing); parseErr == nil {
			var currentOwner string
			_ = json.Unmarshal(current["task_id"], &currentOwner)
			if currentOwner != "" && currentOwner != id {
				return nil, errors.New("workspace .milo/task.json belongs to another task; select a separate task workspace")
			}
		}
	} else if !errors.Is(readErr, fs.ErrNotExist) {
		return nil, readErr
	}
	if err = doc.write(ctx, data); err != nil {
		return nil, err
	}
	applyTaskDocument(t, data)
	t.UpdatedAt = f.Now().UTC()
	snapshot, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	dir, _ := f.TaskDir(id)
	if err = flow.SyncWrite(filepath.Join(dir, "task.json"), snapshot, 0600); err != nil {
		return nil, err
	}
	return t, nil
}
