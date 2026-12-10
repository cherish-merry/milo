package task

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/runner"
)

type MilestoneUpdate struct {
	Name       string   `json:"name,omitempty"`
	Outcome    string   `json:"outcome,omitempty"`
	Acceptance TextList `json:"acceptance,omitempty"`
	Workflow   string   `json:"workflow,omitempty"`
	Title      string   `json:"title,omitempty"`
	DependsOn  []string `json:"depends_on"`
	// Steps 是这一项的子步骤进度，Origin 标记是用户要的（user）还是 Agent 自己加的（agent）；都只用于界面展示。
	Steps  *StepProgress `json:"steps,omitempty"`
	Origin string        `json:"origin,omitempty"`
	// Round 是这一项第一次出现在清单里时任务的轮次（Task.Rounds），由 Milo 记，文档里写的不算。
	Round int `json:"round,omitempty"`
	// Event 是这一项属于哪件事（名字，同名算同一件），EventNote 是那件事现在怎样的一句话；见 task_item_events.go。
	Event     string `json:"event,omitempty"`
	EventNote string `json:"event_note,omitempty"`
	// Touched 是这一项的状态最近一次变化时的轮次，由 Milo 记：以前的一件事又接着做时，它重新成为当前那件。
	Touched int `json:"touched,omitempty"`
	// StartedAt、FinishedAt 是这一项最近一次开始做和停下来（做完、等用户、不做了）的时间，由 Milo 记：
	// 没写 depends_on 的项，进度图靠它分清先后还是同时；返工会重新计。
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	// Dismissed 是用户在界面上关掉这一项之前的状态，恢复时用；没关过为空。
	Dismissed string `json:"dismissed,omitempty"`
	// Delegate 是群主写的派活请求；Delegation 只在投影里出现，是 Milo 对这次派活的记录（见 TaskDelegation）。
	Delegate            *DelegateRequest `json:"delegate,omitempty"`
	Delegation          *TaskDelegation  `json:"delegation,omitempty"`
	ArtifactIDs         []string         `json:"artifact_ids,omitempty"`
	ArtifactEvidenceIDs []string         `json:"artifact_evidence_ids,omitempty"`
	ID                  string           `json:"id"`
	Status              string           `json:"status"`
	Summary             string           `json:"summary"`
	Result              json.RawMessage  `json:"result,omitempty"`
	Evidence            []string         `json:"evidence"`
}

// StepProgress 是一项成果的子步骤进度：total 总数、done 已完成数。
type StepProgress struct {
	Total int `json:"total"`
	Done  int `json:"done"`
}

type RunProposal struct {
	CompletionClaim bool              `json:"completion_claim,omitempty"`
	Text            string            `json:"text"`
	Milestones      []MilestoneUpdate `json:"milestones"`
	Continue        bool              `json:"continue"`
}

// AutonomousEvent is the persisted task conversation event format. The name is
// retained because it is already part of task.json and changing it provides no
// user-visible benefit.
type AutonomousEvent struct {
	MilestoneIDs []string              `json:"milestone_ids,omitempty"`
	Images       []runner.ChatImage    `json:"images,omitempty"`
	Files        []ChatFile            `json:"files,omitempty"`
	Seq          int                   `json:"seq"`
	Time         time.Time             `json:"time"`
	Kind         string                `json:"kind"`
	Text         string                `json:"text,omitempty"`
	Diagnostic   string                `json:"diagnostic,omitempty"`
	Scope        string                `json:"scope,omitempty"`
	Session      string                `json:"session,omitempty"`
	Progress     *runner.AgentProgress `json:"progress,omitempty"`
	Proposal     *RunProposal          `json:"proposal,omitempty"`
	// NodeID 是早期版本标记的成果（代码变更归属、Milo 调度的成果轮次），只为读旧记录保留；
	// item_started 事件用它记下哪一项刚开始做（进度图据此算这一项的用时）。
	NodeID string `json:"node_id,omitempty"`
	// Todos 是 todos 事件里运行时自带待办的整份清单（见 runner/todos.go），进度图据此画清单项的子进度。
	Todos []runner.TodoItem `json:"todos,omitempty"`
	// Origin 标记自动化等非用户亲手发出的消息；CostUSD 记在每轮的结束事件上（运行器报告时）。
	Origin  *EventOrigin `json:"origin,omitempty"`
	CostUSD float64      `json:"cost_usd,omitempty"`
	// Steered 标记执行中送进正在进行的那一轮的用户消息（见 TaskInbox）。
	Steered bool `json:"steered,omitempty"`
	// Ref 是 steer_read 事件指向的那条追加消息的 seq：Agent 已在这一轮里读到它。
	Ref int `json:"ref,omitempty"`
	// Runtime、PreviousRuntime、Model 和 Resumed 随 runtime_switched 记录切换到的运行时、原来的运行时、
	// 新模型，以及是否续接了这个运行时之前的会话。
	Runtime         string `json:"runtime,omitempty"`
	PreviousRuntime string `json:"previous_runtime,omitempty"`
	Model           string `json:"model,omitempty"`
	Resumed         bool   `json:"resumed,omitempty"`
}

// TextList 接受字符串数组，也接受 Agent 偶尔写成的单个字符串，避免一处格式偏差让整份计划无法读取。
type TextList []string

func (l *TextList) UnmarshalJSON(data []byte) error {
	var items []string
	if err := json.Unmarshal(data, &items); err == nil {
		*l = items
		return nil
	}
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		*l = nil
		return nil
	}
	*l = nil
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "-*•")); line != "" {
			*l = append(*l, line)
		}
	}
	return nil
}

const taskProposalBaseSchema = `{"type":"object","additionalProperties":false,"required":["text","milestones","continue"],"properties":{"text":{"type":"string"},"continue":{"type":"boolean"},"milestones":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["id","status","summary","evidence"],"properties":{"id":{"type":"string"},"status":{"enum":["reported","blocked","not_applicable"]},"summary":{"type":"string"},"evidence":{"type":"array","items":{"type":"string"}}}}}}}`
