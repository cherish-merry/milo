package task

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
)

// RemoveTaskWorkflow 按节点 ID 删除一条执行流程：计划节点、它们登记的产出和归档文件一并删除，不保留存档。
// 调用方负责任务记录的加锁与保存；这里只更新任务内存状态和工作目录文档。
func (f *Store) RemoveTaskWorkflow(t *Task, nodeIDs []string) error {
	if len(nodeIDs) == 0 {
		return errors.New("workflow deletion requires plan node IDs")
	}
	removed := map[string]bool{}
	for _, id := range nodeIDs {
		removed[id] = true
	}
	var plan []MilestoneUpdate
	orphaned := map[string]bool{}
	found := 0
	for _, m := range t.Plan {
		if removed[m.ID] {
			found++
			for _, artifact := range m.ArtifactIDs {
				orphaned[artifact] = true
			}
			continue
		}
		kept := m
		kept.DependsOn = nil
		for _, dep := range m.DependsOn {
			if !removed[dep] {
				kept.DependsOn = append(kept.DependsOn, dep)
			}
		}
		if m.DependsOn != nil && kept.DependsOn == nil {
			kept.DependsOn = []string{}
		}
		plan = append(plan, kept)
	}
	if found != len(removed) {
		return os.ErrNotExist
	}
	var outputs []TaskOutput
	for _, output := range t.Outputs {
		if removed[output.NodeID] {
			if output.ArtifactID != "" {
				orphaned[output.ArtifactID] = true
			}
			continue
		}
		outputs = append(outputs, output)
	}
	// 其他节点仍然引用的文件不删除。
	for _, m := range plan {
		for _, artifact := range m.ArtifactIDs {
			delete(orphaned, artifact)
		}
	}
	for _, output := range outputs {
		delete(orphaned, output.ArtifactID)
	}
	var artifacts []TaskArtifact
	for _, artifact := range t.Artifacts {
		if !orphaned[artifact.ID] {
			artifacts = append(artifacts, artifact)
		}
	}
	if err := f.removeTaskDocumentNodes(t, removed); err != nil {
		return err
	}
	t.Plan, t.Outputs, t.Artifacts = plan, outputs, artifacts
	return nil
}

// removeTaskDocumentNodes 重写工作目录文档的 plan，其余字段原样保留，Agent 下一轮不会恢复已删除的节点。
func (f *Store) removeTaskDocumentNodes(t *Task, removed map[string]bool) error {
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
		return nil
	}
	if err != nil {
		return err
	}
	fields, err := taskDocumentObject(data)
	if err != nil {
		return nil
	}
	raw, ok := fields["plan"]
	if !ok {
		return nil
	}
	var nodes []json.RawMessage
	if json.Unmarshal(raw, &nodes) != nil {
		return nil
	}
	kept := []json.RawMessage{}
	for _, node := range nodes {
		var entry map[string]json.RawMessage
		if json.Unmarshal(node, &entry) != nil {
			kept = append(kept, node)
			continue
		}
		var id string
		_ = json.Unmarshal(entry["id"], &id)
		if removed[id] {
			continue
		}
		if depends, present := entry["depends_on"]; present {
			var ids []string
			if json.Unmarshal(depends, &ids) == nil {
				filtered := []string{}
				for _, dep := range ids {
					if !removed[dep] {
						filtered = append(filtered, dep)
					}
				}
				if encoded, marshalErr := json.Marshal(filtered); marshalErr == nil {
					entry["depends_on"] = encoded
				}
			}
		}
		encoded, marshalErr := json.Marshal(entry)
		if marshalErr != nil {
			return marshalErr
		}
		kept = append(kept, encoded)
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return err
	}
	fields["plan"] = encoded
	document, err := json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	if err = doc.write(ctx, document); err != nil {
		return err
	}
	applyTaskDocument(t, document)
	return nil
}
