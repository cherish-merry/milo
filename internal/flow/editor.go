package flow

import (
	"fmt"
	"strings"
)

// CatalogEdit 不包含策略、身份和输入模式。
// 已有运行保留不可变快照；目录编辑始终创建新修订版本。
type CatalogEdit struct {
	Name                   *string       `json:"name,omitempty"`
	Readme                 *string       `json:"readme,omitempty"`
	Source                 *FlowSource   `json:"source,omitempty"`
	DeliverableDescription *string       `json:"deliverable_description,omitempty"`
	BaseRevision           int           `json:"base_revision"`
	Description            *string       `json:"description,omitempty"`
	Node                   *NodeEdit     `json:"node,omitempty"`
	Nodes                  *[]NodeEdit   `json:"nodes,omitempty"`
	Transitions            *[]Transition `json:"transitions,omitempty"`
	Presentation           *Presentation `json:"presentation,omitempty"`
	Objective              *string       `json:"objective,omitempty"`
}

type NodeEdit struct {
	RequiresHumanApproval  *bool    `json:"requires_human_approval,omitempty"`
	Owner                  *string  `json:"owner,omitempty"`
	DeliverableDescription *string  `json:"deliverable_description,omitempty"`
	ReferenceMaterials     *string  `json:"reference_materials,omitempty"`
	CompletionCriteria     *string  `json:"completion_criteria,omitempty"`
	ID                     string   `json:"id"`
	Title                  string   `json:"title"`
	Objective              string   `json:"objective"`
	Dependencies           []string `json:"dependencies"`
	TemplateID             string   `json:"template_id,omitempty"`
}

func (f *Store) EditFlow(id string, edit CatalogEdit) (FlowSpec, error) {
	if edit.BaseRevision < 1 || (edit.Name == nil && edit.Readme == nil && edit.Source == nil && edit.DeliverableDescription == nil && edit.Description == nil && edit.Node == nil && edit.Nodes == nil && edit.Transitions == nil && edit.Presentation == nil && edit.Objective == nil) {
		return FlowSpec{}, fmt.Errorf("base revision and an edit are required")
	}
	if edit.Node != nil && edit.Nodes != nil {
		return FlowSpec{}, fmt.Errorf("node and nodes are mutually exclusive")
	}
	base, err := f.LoadFlow(id, edit.BaseRevision)
	if err != nil {
		return FlowSpec{}, err
	}
	if edit.Name != nil {
		base.Name = strings.TrimSpace(*edit.Name)
	}
	if edit.Readme != nil {
		base.Readme = *edit.Readme
	}
	if edit.Source != nil {
		base.Source = edit.Source
	}
	if edit.Description != nil {
		base.Summary = *edit.Description
	}
	if edit.DeliverableDescription != nil {
		base.DeliverableDescription = *edit.DeliverableDescription
	}
	if edit.Objective != nil {
		base.Objective = strings.TrimSpace(*edit.Objective)
	}
	originals := map[string]Step{}
	for _, step := range base.Steps {
		originals[step.ID] = step
	}
	apply := func(node NodeEdit, step Step) Step {
		step.ID = node.ID
		step.Title = node.Title
		step.Objective = node.Objective
		if node.DeliverableDescription != nil {
			step.DeliverableDescription = *node.DeliverableDescription
		}
		if node.ReferenceMaterials != nil {
			step.ReferenceMaterials = *node.ReferenceMaterials
		}
		if node.CompletionCriteria != nil {
			step.CompletionCriteria = *node.CompletionCriteria
		}
		if node.RequiresHumanApproval != nil {
			step.RequiresHumanApproval = *node.RequiresHumanApproval
		}
		if node.Owner != nil {
			step.Owner = *node.Owner
			if step.Owner == StepOwnerAgent {
				step.Owner = ""
			}
		}
		step.DependsOn = node.Dependencies
		return step
	}
	if edit.Node != nil {
		old, ok := originals[edit.Node.ID]
		if !ok {
			return FlowSpec{}, fmt.Errorf("unknown node %q", edit.Node.ID)
		}
		for i := range base.Steps {
			if base.Steps[i].ID == edit.Node.ID {
				base.Steps[i] = apply(*edit.Node, old)
			}
		}
	}
	if edit.Nodes != nil {
		// Flow 只有一种格式：环节（名称、做什么、交付什么）加连线。整体保存环节时
		// 连线以 depends_on 为准，清掉旧的流转与输入项。
		base.Transitions, base.RequiredInputs = nil, nil
		base.Steps = nil
		for _, node := range *edit.Nodes {
			old, ok := originals[node.ID]
			if !ok {
				old = Step{}
				if node.TemplateID != "" {
					var exists bool
					old, exists = originals[node.TemplateID]
					if !exists {
						return FlowSpec{}, fmt.Errorf("unknown template %q", node.TemplateID)
					}
				}
			}
			base.Steps = append(base.Steps, apply(node, old))
		}
	}
	if edit.Transitions != nil {
		base.Transitions = *edit.Transitions
	}
	if edit.Presentation != nil {
		base.Presentation = edit.Presentation
	}
	if edit.Nodes != nil {
		ids := map[string]bool{}
		for _, step := range base.Steps {
			ids[step.ID] = true
		}
		base.Presentation = retainPresentation(base.Presentation, ids)
		// 删掉的环节不再出现在依赖的 required_by 里。
		keep := func(values []string) []string {
			var kept []string
			for _, value := range values {
				if ids[value] {
					kept = append(kept, value)
				}
			}
			return kept
		}
		for i := range base.Dependencies.Skills {
			base.Dependencies.Skills[i].RequiredBy = keep(base.Dependencies.Skills[i].RequiredBy)
		}
		for i := range base.Dependencies.CLIs {
			base.Dependencies.CLIs[i].RequiredBy = keep(base.Dependencies.CLIs[i].RequiredBy)
		}
	}
	base.Revision++
	if err = f.saveFlow(base, &edit.BaseRevision); err != nil {
		return FlowSpec{}, err
	}
	return base, nil
}

// retainPresentation 丢弃已不存在的条目的画布数据，避免存档保留指向空标识的排版。
func retainPresentation(presentation *Presentation, ids map[string]bool) *Presentation {
	if presentation == nil {
		return nil
	}
	kept := Presentation{}
	for id, color := range presentation.NodeColors {
		if !ids[id] {
			continue
		}
		if kept.NodeColors == nil {
			kept.NodeColors = map[string]string{}
		}
		kept.NodeColors[id] = color
	}
	for id, position := range presentation.NodePositions {
		if !ids[id] {
			continue
		}
		if kept.NodePositions == nil {
			kept.NodePositions = map[string]NodePosition{}
		}
		kept.NodePositions[id] = position
	}
	if kept.NodeColors == nil && kept.NodePositions == nil {
		return nil
	}
	return &kept
}
