package task

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// 仅快照描述性的经验。
// 有意排除策略、转换和授权设置：参考绝不变成调度器。
func (f *Store) TaskFlowReference(id string) (*TaskFlowReference, error) {
	if id == "" {
		return nil, nil
	}
	revisions, err := f.ListFlowRevisions(id)
	if err != nil {
		return nil, err
	}
	spec, err := f.LoadFlow(id, revisions[0].Revision)
	if err != nil {
		return nil, err
	}
	// 参考 Flow 只带环节（Nodes）：名称、做什么、交付什么和推荐顺序。
	ref := &TaskFlowReference{FlowID: spec.ID, Name: spec.Name, Version: strconv.Itoa(spec.Revision), Summary: spec.Summary, Objective: spec.Objective, DeliverableDescription: spec.DeliverableDescription, Readme: spec.Readme, Dependencies: spec.Dependencies}
	if spec.Presentation != nil {
		ref.NodePositions = spec.Presentation.NodePositions
	}
	for _, step := range spec.Steps {
		ref.Nodes = append(ref.Nodes, TaskReferenceNode{ID: step.ID, Title: step.Title, Objective: step.Objective, Deliverable: step.DeliverableDescription, Criteria: step.CompletionCriteria, ReferenceMaterials: step.ReferenceMaterials, DependsOn: step.DependsOn, Owner: step.Owner, RequiresApproval: step.RequiresHumanApproval})
	}
	for _, edge := range spec.Transitions {
		ref.Edges = append(ref.Edges, TaskReferenceEdge{From: edge.From, To: edge.To, On: edge.On})
	}
	return ref, nil
}

// ResolveTaskReference 是目录的只读投影。
// 它不修改任务、不映射执行，也不以最新修订替换固定修订。
func (f *Store) ResolveTaskReference(ref *TaskFlowReference) *TaskFlowReference {
	if ref == nil {
		return nil
	}
	version, err := strconv.Atoi(ref.Version)
	if err != nil || version < 1 {
		return nil
	}
	spec, err := f.LoadFlow(ref.FlowID, version)
	if err != nil || spec.ID != ref.FlowID || spec.Revision != version {
		return nil
	}
	if len(ref.Nodes) > 0 {
		// 仅从精确固定的修订恢复缺失的描述值。
		// 已有快照值优先；未知身份绝不按位置匹配。
		resolved := *ref
		resolved.Nodes = append([]TaskReferenceNode(nil), ref.Nodes...)
		changed := false
		if resolved.Summary == "" && spec.Summary != "" {
			resolved.Summary = spec.Summary
			changed = true
		}
		if resolved.Objective == "" && spec.Objective != "" {
			resolved.Objective = spec.Objective
			changed = true
		}
		if resolved.DeliverableDescription == "" && spec.DeliverableDescription != "" {
			resolved.DeliverableDescription = spec.DeliverableDescription
			changed = true
		}
		if resolved.Readme == "" && spec.Readme != "" {
			resolved.Readme = spec.Readme
			changed = true
		}
		if len(resolved.Dependencies.Skills) == 0 && len(resolved.Dependencies.CLIs) == 0 && (len(spec.Dependencies.Skills) > 0 || len(spec.Dependencies.CLIs) > 0) {
			resolved.Dependencies = spec.Dependencies
			changed = true
		}
		for i := range resolved.Nodes {
			n := &resolved.Nodes[i]
			for _, step := range spec.Steps {
				if n.ID != step.ID {
					continue
				}
				fill := func(dst *string, value string) {
					if *dst == "" && value != "" {
						*dst = value
						changed = true
					}
				}
				// 执行人与授权以固定修订为准，早期快照没有这两项时补上。
				if n.Owner != step.Owner || n.RequiresApproval != step.RequiresHumanApproval {
					n.Owner, n.RequiresApproval = step.Owner, step.RequiresHumanApproval
					changed = true
				}
				fill(&n.Deliverable, step.DeliverableDescription)
				fill(&n.Criteria, step.CompletionCriteria)
				fill(&n.ReferenceMaterials, step.ReferenceMaterials)
			}
		}
		if changed {
			return &resolved
		}
		return nil
	}
	var guidance struct {
		Outcomes []struct {
			Title       string `json:"title"`
			Objective   string `json:"objective"`
			Deliverable string `json:"deliverable"`
			Criteria    string `json:"criteria"`
		} `json:"outcomes"`
	}
	if json.Unmarshal([]byte(ref.Guidance), &guidance) != nil || len(spec.Steps) == 0 {
		return nil
	}
	// 早期“交付物 / 检查”模板的快照没有环节：固定修订读取时已转成环节，直接按它补全。
	early := len(guidance.Outcomes) == 0
	if !early && len(guidance.Outcomes) != len(spec.Steps) {
		return nil
	}
	resolved := *ref
	if resolved.DeliverableDescription == "" {
		resolved.DeliverableDescription = spec.DeliverableDescription
	}
	if resolved.Readme == "" {
		resolved.Readme = spec.Readme
	}
	for i, step := range spec.Steps {
		if early {
			resolved.Nodes = append(resolved.Nodes, TaskReferenceNode{ID: step.ID, Title: step.Title, Objective: step.Objective, Deliverable: step.DeliverableDescription, Criteria: step.CompletionCriteria, ReferenceMaterials: step.ReferenceMaterials, DependsOn: step.DependsOn, Owner: step.Owner, RequiresApproval: step.RequiresHumanApproval})
			continue
		}
		n := guidance.Outcomes[i]
		if n.Title != step.Title || n.Objective != step.Objective || n.Deliverable != step.DeliverableDescription || n.Criteria != step.CompletionCriteria {
			return nil
		}
		resolved.Nodes = append(resolved.Nodes, TaskReferenceNode{ID: step.ID, Title: step.Title, Objective: step.Objective, Deliverable: step.DeliverableDescription, Criteria: step.CompletionCriteria, ReferenceMaterials: step.ReferenceMaterials, DependsOn: step.DependsOn, Owner: step.Owner, RequiresApproval: step.RequiresHumanApproval})
	}
	for _, edge := range spec.Transitions {
		resolved.Edges = append(resolved.Edges, TaskReferenceEdge{From: edge.From, To: edge.To, On: edge.On})
	}
	if spec.Presentation != nil {
		resolved.NodePositions = spec.Presentation.NodePositions
	}
	return &resolved
}

// FlowUpdate 说明任务固定的参考 Flow 已有更新的版本。
type FlowUpdate struct {
	FlowID  string `json:"flow_id"`
	Name    string `json:"name"`
	Current string `json:"current"`
	Latest  string `json:"latest"`
}

// TaskFlowUpdate 在参考 Flow 出了新版本时返回提示信息；没有参考、Flow 已删除或已是最新时返回 nil。
// 只是提示：任务继续按固定的版本执行，用户选择切换时才重新固定。
func (f *Store) TaskFlowUpdate(t *Task) *FlowUpdate {
	if t == nil || t.FlowReference == nil {
		return nil
	}
	current, err := strconv.Atoi(t.FlowReference.Version)
	if err != nil {
		return nil
	}
	latest := f.latestFlowRevision(t.FlowReference.FlowID)
	if latest <= current {
		return nil
	}
	return &FlowUpdate{FlowID: t.FlowReference.FlowID, Name: t.FlowReference.Name, Current: t.FlowReference.Version, Latest: strconv.Itoa(latest)}
}

// latestFlowRevision 只看修订文件名取最新版本号；任务快照轮询频繁，不逐个读取修订内容。
func (f *Store) latestFlowRevision(id string) int {
	dir, err := f.FlowDir(id)
	if err != nil {
		return 0
	}
	entries, err := os.ReadDir(filepath.Join(dir, "revisions"))
	if err != nil {
		return 0
	}
	latest := 0
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok {
			continue
		}
		if revision, err := strconv.Atoi(name); err == nil && revision > latest {
			latest = revision
		}
	}
	return latest
}

// uncoveredSteps 列出参考 Flow 中既没有成果、也没被用户确认跳过的环节。没有计划时不计算。
func (t *Task) uncoveredSteps() []UncoveredStep {
	if t.FlowReference == nil || len(t.Plan) == 0 {
		return nil
	}
	covered := map[string]bool{}
	for _, node := range t.Plan {
		covered[node.ReferenceNodeID] = true
	}
	for _, id := range t.SkippedSteps {
		covered[id] = true
	}
	var steps []UncoveredStep
	for _, node := range t.FlowReference.Nodes {
		if !covered[node.ID] {
			steps = append(steps, UncoveredStep{ID: node.ID, Title: node.Title})
		}
	}
	return steps
}

var ErrUnknownStep = errors.New("参考 Flow 中没有这个环节")

// SkipTaskStep 记录用户确认跳过的环节；调用方保存任务。
func (t *Task) SkipTaskStep(id string) error {
	if t.FlowReference == nil {
		return ErrUnknownStep
	}
	for _, node := range t.FlowReference.Nodes {
		if node.ID == id {
			for _, skipped := range t.SkippedSteps {
				if skipped == id {
					return nil
				}
			}
			t.SkippedSteps = append(t.SkippedSteps, id)
			return nil
		}
	}
	return ErrUnknownStep
}
