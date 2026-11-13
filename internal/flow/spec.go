// Package flow 定义 Flow（环节、连线和使用说明），并负责本地 Flow 库的存储、修订与导入导出。
package flow

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"strings"
)

const APIVersion = "flow.milo.dev/v1"

type FlowSpec struct {
	Source                 *FlowSource      `json:"source,omitempty" yaml:"source,omitempty"`
	Readme                 string           `json:"readme,omitempty" yaml:"readme,omitempty"`
	Dependencies           FlowDependencies `json:"dependencies,omitempty" yaml:"dependencies,omitempty"`
	DeliverableDescription string           `json:"deliverable_description,omitempty" yaml:"deliverable_description,omitempty"`
	APIVersion             string           `json:"api_version" yaml:"api_version"`
	ID                     string           `json:"id" yaml:"id"`
	Revision               int              `json:"revision" yaml:"revision"`
	Name                   string           `json:"name" yaml:"name"`
	Summary                string           `json:"summary" yaml:"summary"`
	Objective              string           `json:"objective" yaml:"objective"`
	RequiredInputs         []RequiredInput  `json:"required_inputs,omitempty" yaml:"required_inputs,omitempty"`
	// Steps 是 Flow 的环节：名称、做什么、交付什么；DependsOn 即连线。
	Steps        []Step        `json:"steps" yaml:"steps"`
	Transitions  []Transition  `json:"transitions,omitempty" yaml:"transitions,omitempty"`
	Presentation *Presentation `json:"presentation,omitempty" yaml:"presentation,omitempty"`
}

type FlowDependencies struct {
	Skills []FlowSkillDependency `json:"skills,omitempty" yaml:"skills,omitempty"`
	CLIs   []FlowCLIDependency   `json:"cli,omitempty" yaml:"cli,omitempty"`
}

type FlowSkillDependency struct {
	ID         string   `json:"id" yaml:"id"`
	MinVersion string   `json:"min_version,omitempty" yaml:"min_version,omitempty"`
	RequiredBy []string `json:"required_by,omitempty" yaml:"required_by,omitempty"`
	Reason     string   `json:"reason,omitempty" yaml:"reason,omitempty"`
}

type FlowCLIDependency struct {
	Command    string   `json:"command" yaml:"command"`
	MinVersion string   `json:"min_version,omitempty" yaml:"min_version,omitempty"`
	RequiredBy []string `json:"required_by,omitempty" yaml:"required_by,omitempty"`
	Reason     string   `json:"reason,omitempty" yaml:"reason,omitempty"`
}

// FlowSource records the immutable registry package used to create a local Flow.
// It is provenance only and never changes execution semantics.
type FlowSource struct {
	Registry  string `json:"registry" yaml:"registry"`
	Namespace string `json:"namespace" yaml:"namespace"`
	Name      string `json:"name" yaml:"name"`
	Version   string `json:"version" yaml:"version"`
	Digest    string `json:"digest" yaml:"digest"`
}

// MarshalPackageJSON returns the canonical bytes covered by a MiloHub package
// digest. Registry provenance is intentionally excluded from package content.
func MarshalPackageJSON(spec FlowSpec) ([]byte, error) {
	spec.Source = nil
	return json.Marshal(spec)
}

// Presentation 是带版本的目录专用元数据，绝不属于执行策略。
type Presentation struct {
	NodeColors    map[string]string       `json:"node_colors,omitempty" yaml:"node_colors,omitempty"`
	NodePositions map[string]NodePosition `json:"node_positions,omitempty" yaml:"node_positions,omitempty"`
}

// NodePosition 是带版本的画布元数据，绝不属于执行策略。
type NodePosition struct {
	X float64 `json:"x" yaml:"x"`
	Y float64 `json:"y" yaml:"y"`
}

type RequiredInput struct {
	Name        string   `json:"name" yaml:"name"`
	Label       string   `json:"label" yaml:"label"`
	Type        string   `json:"type" yaml:"type"` // 可选类型：string、text、boolean、number、choice 或 string_list
	Description string   `json:"description,omitempty" yaml:"description,omitempty"`
	Required    bool     `json:"required" yaml:"required"`
	Options     []string `json:"options,omitempty" yaml:"options,omitempty"`
}

type Step struct {
	// RequiresHumanApproval 添加执行关卡；false 绝不覆盖风险策略。
	RequiresHumanApproval bool `json:"requires_human_approval" yaml:"requires_human_approval"`
	// Owner 为 user 时这个环节由用户自己完成，Milo 不派给 Agent；空或 agent 由 Agent 执行。
	Owner                  string   `json:"owner,omitempty" yaml:"owner,omitempty"`
	DeliverableDescription string   `json:"deliverable_description,omitempty" yaml:"deliverable_description,omitempty"`
	ReferenceMaterials     string   `json:"reference_materials,omitempty" yaml:"reference_materials,omitempty"`
	CompletionCriteria     string   `json:"completion_criteria,omitempty" yaml:"completion_criteria,omitempty"`
	ID                     string   `json:"id" yaml:"id"`
	Title                  string   `json:"title" yaml:"title"`
	Objective              string   `json:"objective" yaml:"objective"`
	DependsOn              []string `json:"depends_on,omitempty" yaml:"depends_on,omitempty"`
}

const (
	StepOwnerAgent = "agent"
	StepOwnerUser  = "user"
)

type Transition struct {
	ID       string `json:"id" yaml:"id"`
	From     string `json:"from" yaml:"from"`
	To       string `json:"to" yaml:"to"`
	On       string `json:"on" yaml:"on"` // success 或 failure
	MaxFires int    `json:"max_fires" yaml:"max_fires"`
}

func ValidID(s string) bool {
	return s != "" && s != "." && s != ".." && filepath.Base(s) == s && !strings.ContainsAny(s, "/\\\x00") && strings.TrimSpace(s) == s
}

var presentationColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (s FlowSpec) Validate() error {
	s = s.Normalized()
	if s.APIVersion != APIVersion || !ValidID(s.ID) || s.Revision < 1 {
		return errors.New("invalid flow identity or version")
	}
	if strings.TrimSpace(s.Name) == "" || strings.TrimSpace(s.Summary) == "" || strings.TrimSpace(s.Objective) == "" {
		return errors.New("name, summary and objective are required")
	}
	inputNames := map[string]bool{}
	for _, input := range s.RequiredInputs {
		if !ValidID(input.Name) || strings.TrimSpace(input.Label) == "" || inputNames[input.Name] {
			return fmt.Errorf("invalid required input %q", input.Name)
		}
		inputNames[input.Name] = true
		switch input.Type {
		case "string", "text", "boolean", "number", "string_list":
			if len(input.Options) != 0 {
				return fmt.Errorf("input %q cannot have options", input.Name)
			}
		case "choice":
			if len(input.Options) == 0 {
				return fmt.Errorf("choice input %q requires options", input.Name)
			}
			seen := map[string]bool{}
			for _, option := range input.Options {
				if strings.TrimSpace(option) == "" || seen[option] {
					return fmt.Errorf("invalid option for input %q", input.Name)
				}
				seen[option] = true
			}
		default:
			return fmt.Errorf("invalid input type %q", input.Type)
		}
	}
	ids := map[string]bool{}
	for _, step := range s.Steps {
		if !ValidID(step.ID) || ids[step.ID] || strings.TrimSpace(step.Title) == "" || strings.TrimSpace(step.Objective) == "" || (step.Owner != "" && step.Owner != StepOwnerAgent && step.Owner != StepOwnerUser) {
			return fmt.Errorf("invalid step %q", step.ID)
		}
		ids[step.ID] = true
	}
	dependencyIDs := map[string]bool{}
	for _, dependency := range s.Dependencies.Skills {
		if !validDependencyName(dependency.ID) || dependencyIDs["skill:"+dependency.ID] {
			return fmt.Errorf("invalid skill dependency %q", dependency.ID)
		}
		dependencyIDs["skill:"+dependency.ID] = true
		if err := validateDependencyNodes(dependency.RequiredBy, ids); err != nil {
			return err
		}
	}
	for _, dependency := range s.Dependencies.CLIs {
		if !validDependencyName(dependency.Command) || dependencyIDs["cli:"+dependency.Command] {
			return fmt.Errorf("invalid CLI dependency %q", dependency.Command)
		}
		dependencyIDs["cli:"+dependency.Command] = true
		if err := validateDependencyNodes(dependency.RequiredBy, ids); err != nil {
			return err
		}
	}
	if s.Presentation != nil {
		for id, color := range s.Presentation.NodeColors {
			if !ids[id] || !presentationColor.MatchString(color) {
				return fmt.Errorf("invalid presentation color for %q", id)
			}
		}
		for id, position := range s.Presentation.NodePositions {
			if !ids[id] || position.X < 0 || position.Y < 0 || math.IsNaN(position.X) || math.IsNaN(position.Y) || math.IsInf(position.X, 0) || math.IsInf(position.Y, 0) {
				return fmt.Errorf("invalid presentation position for %q", id)
			}
		}
	}
	// 仅依赖关系构成调度 DAG。
	// 转换可有意返回更早步骤，并受到独立限制。
	adjacency := map[string][]string{}
	for _, step := range s.Steps {
		seen := map[string]bool{}
		for _, dependency := range step.DependsOn {
			if !ids[dependency] || dependency == step.ID || seen[dependency] {
				return fmt.Errorf("invalid dependency %q of %q", dependency, step.ID)
			}
			seen[dependency] = true
			adjacency[dependency] = append(adjacency[dependency], step.ID)
		}

	}
	color := map[string]byte{}
	var visit func(string) error
	visit = func(id string) error {
		if color[id] == 1 {
			return fmt.Errorf("dependency cycle at %q", id)
		}
		if color[id] == 2 {
			return nil
		}
		color[id] = 1
		for _, next := range adjacency[id] {
			if err := visit(next); err != nil {
				return err
			}
		}
		color[id] = 2
		return nil
	}
	for id := range ids {
		if err := visit(id); err != nil {
			return err
		}
	}
	edges := map[string]bool{}
	for _, edge := range s.Transitions {
		if !ValidID(edge.ID) || edges[edge.ID] || !ids[edge.From] || !ids[edge.To] || (edge.On != "success" && edge.On != "failure") || edge.MaxFires < 1 {
			return fmt.Errorf("invalid transition %q", edge.ID)
		}
		edges[edge.ID] = true
	}
	return nil
}

var dependencyName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

func validDependencyName(value string) bool { return dependencyName.MatchString(value) }
func validateDependencyNodes(values []string, ids map[string]bool) error {
	seen := map[string]bool{}
	for _, id := range values {
		if !ids[id] || seen[id] {
			return fmt.Errorf("invalid dependency node %q", id)
		}
		seen[id] = true
	}
	return nil
}
