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
	"time"

	"github.com/milo-dev/milo/internal/clientpath"
	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/storage"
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
			// 轮次归 Milo 记：已有的项沿用原来的，新出现的项记当前这一轮。
			before := map[string]MilestoneUpdate{}
			for _, m := range t.Plan {
				before[m.ID] = m
			}
			now := time.Now().UTC()
			for i := range plan {
				plan[i].recordTimes(before[plan[i].ID], now)
				if old, ok := before[plan[i].ID]; ok {
					plan[i].Round, plan[i].Touched = old.Round, old.Touched
					// 用户在界面上关掉或恢复一项不算这件事又有了进展。
					moved := normalizedStatus(old.Status) != normalizedStatus(plan[i].Status) && old.Dismissed == plan[i].Dismissed
					// 没动状态、只更新了这件事的现状也算接着做；给旧项归事件时带的现状不算。
					noted := old.Event != "" && old.Event == plan[i].Event && plan[i].EventNote != "" && old.EventNote != plan[i].EventNote
					if moved || noted {
						plan[i].Touched = max(1, t.Rounds)
					}
				} else {
					plan[i].Touched = 0
					// 第一条消息之前就定好的项（开任务时带的清单）算第一轮。
					plan[i].Round = max(1, t.Rounds)
				}
			}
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
	dir, err := f.TaskFilesDir(t)
	if err != nil {
		return "", err
	}
	return clientpath.Join(dir, "task.json"), nil
}

// refreshTaskDocument 忽略编辑中的半截 JSON，但绝不以旧快照修复或覆盖它.
// 设备离线时读不到文档，保留上次的投影。
func (f *Store) refreshTaskDocument(t *Task) bool {
	data, ok := f.readTaskDocument(t)
	return ok && adoptTaskDocument(t, data)
}

// readTaskDocument 只读取工作目录里的任务文档，不改动任务；文档在远程设备上时是一次往返，
// 执行中的观察者在不持锁时调用它，再持锁用 adoptTaskDocument 采纳。
func (f *Store) readTaskDocument(t *Task) ([]byte, bool) {
	path, err := f.taskDocumentPath(t)
	if err != nil {
		return nil, false
	}
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return nil, false
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	data, err := ex.ReadFile(ctx, path, 0)
	if err != nil {
		return nil, false
	}
	return data, true
}

// adoptTaskDocument 校验文档属于这个任务后采纳它，返回任务是否因此改变。
func adoptTaskDocument(t *Task, data []byte) bool {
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
	if err := d.ex.MkdirAll(ctx, clientpath.Dir(d.path), 0700); err != nil {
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
	return nil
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
	unlock, err := storage.LockTaskStorage(f.Root, id)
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
	if err = f.externalizeArtifacts(t); err != nil {
		return nil, err
	}
	snapshot, err := json.Marshal(t)
	if err != nil {
		return nil, err
	}
	dir, _ := f.TaskDir(id)
	if err = storage.SyncWrite(filepath.Join(dir, "task.json"), snapshot, 0600); err != nil {
		return nil, err
	}
	f.changed(id)
	return t, nil
}

// taskGuideFile 是任务文件目录里「task.json 怎么写」的细则文件名，和会话规则里写的一致。
const taskGuideFile = "task-json.md"

// writeTaskGuide 把细则写到 task.json 旁边；内容没变就不写。
func (f *Store) writeTaskGuide(t *Task, text string) {
	doc, err := f.openTaskDocument(t)
	if err != nil {
		return
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	target := clientpath.Join(clientpath.Dir(doc.path), taskGuideFile)
	if current, readErr := doc.ex.ReadFile(ctx, target, 0); readErr == nil && string(current) == text {
		return
	}
	if err = doc.ex.MkdirAll(ctx, clientpath.Dir(target), 0700); err != nil {
		return
	}
	_ = doc.ex.WriteFile(ctx, target, []byte(text), 0600)
}
