package task

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/milo-dev/milo/internal/prompt"
)

// TaskCheck 是任务的交付检查（质量门）。它与成果节点分开：成果回答“用户得到什么”，
// 检查回答“交付前验过什么”。状态由 Agent 按实际结果填写，owner 为 user 的只由用户确认。
type TaskCheck struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	Criteria         string `json:"criteria,omitempty"`
	Owner            string `json:"owner,omitempty"`
	RequiresApproval bool   `json:"requires_approval,omitempty"`
	Workflow         string `json:"workflow,omitempty"`
	Status           string `json:"status"`
	Note             string `json:"note,omitempty"`
}

// TaskSuggestion 是 Agent 建议另开任务承载的新目标。
type TaskSuggestion struct {
	Goal string `json:"goal"`
}

// TaskAuthRequest 是 Agent 在 task.json 写下的登录/授权请求；界面只凭它显示授权卡片，不从回复文字里猜。
// 首版只有飞书（provider 为 lark），scopes 是报错里缺少的权限。
type TaskAuthRequest struct {
	Provider string   `json:"provider"`
	Scopes   []string `json:"scopes,omitempty"`
}

var taskAuthProviders = map[string]bool{"lark": true}

// 交付检查的负责人：user 由用户确认，agent 由 Agent 完成。
const (
	CheckOwnerAgent = "agent"
	CheckOwnerUser  = "user"
)

const (
	NodeProposed      = "proposed"
	NodePending       = "pending"
	NodeInProgress    = "in_progress"
	NodeCompleted     = "completed"
	NodeBlocked       = "blocked"
	NodeNotApplicable = "not_applicable"

	CheckPending = "pending"
	CheckPassed  = "passed"
	CheckFailed  = "failed"
	CheckSkipped = "skipped"
)

// 计划整体所处阶段，供界面展示和调度判断；不是业务验收结论。
const (
	PlanProposed = "proposed" // 计划待用户确认
	PlanReady    = "ready"    // 已确认，有待执行的成果
	PlanBlocked  = "blocked"  // 有成果等待用户
	PlanChecking = "checking" // 成果已完成，交付检查未完成
	PlanDone     = "done"     // 成果与检查都已完成
)

func NodeFinished(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case NodeCompleted, NodeNotApplicable, "reported", "done", "succeeded", "skipped":
		return true
	}
	return false
}

func normalizedStatus(status string) string { return strings.ToLower(strings.TrimSpace(status)) }

func checkFinished(status string) bool {
	switch normalizedStatus(status) {
	case CheckPassed, CheckSkipped:
		return true
	}
	return false
}

// PlanState 依据文档中的节点与检查推导阶段；没有计划时返回空串。
func (t *Task) PlanState() string {
	if t == nil || len(t.Plan) == 0 {
		return ""
	}
	blocked, open := false, false
	for _, node := range t.Plan {
		switch normalizedStatus(node.Status) {
		case NodeProposed:
			return PlanProposed
		case NodeBlocked, "failed":
			blocked = true
		default:
			if !NodeFinished(node.Status) {
				open = true
			}
		}
	}
	// 有成果等待用户时整体停下，让用户能先回答；其他成果在用户回复后继续。
	if blocked {
		return PlanBlocked
	}
	if open {
		return PlanReady
	}
	for _, check := range t.Checks {
		if !checkFinished(check.Status) {
			return PlanChecking
		}
	}
	return PlanDone
}

// maxNodesPerTurn 限制一轮连续交付的成果数：批次太大时单轮过长，出错重来的代价也更高。
const maxNodesPerTurn = 4

// readyNodes 选出本轮可以连续交付的成果：优先把所有进行中的节点接着做完，
// 否则取依赖都已满足的待执行节点。批次内的节点彼此没有依赖：支持子 Agent 的运行时由父 Agent
// 并行派发、再逐个收尾，否则在同一轮里顺序完成，都省掉每个成果重新建立上下文的开销。
func (t *Task) readyNodes(limit int) []MilestoneUpdate {
	finished := map[string]bool{}
	// 一个环节可以拆成几个成果；环节下还有没完成的成果时，它下游环节的成果不开始。
	unfinishedRefs := map[string]bool{}
	for _, node := range t.Plan {
		finished[node.ID] = NodeFinished(node.Status)
		if !finished[node.ID] && node.ReferenceNodeID != "" {
			unfinishedRefs[node.ReferenceNodeID] = true
		}
	}
	upstream := t.referenceUpstream()
	var running, ready []MilestoneUpdate
	for _, node := range t.Plan {
		switch normalizedStatus(node.Status) {
		case NodeInProgress, "running":
			running = append(running, node)
		case NodePending:
			blocked := false
			for _, dependency := range node.DependsOn {
				if !finished[dependency] {
					blocked = true
					break
				}
			}
			for ref := range upstream[node.ReferenceNodeID] {
				if unfinishedRefs[ref] {
					blocked = true
					break
				}
			}
			if !blocked {
				ready = append(ready, node)
			}
		}
	}
	// 上一轮没做完的成果优先，避免未完成的工作被新成果挤到后面。
	if len(running) > 0 {
		ready = running
	}
	if limit > 0 && len(ready) > limit {
		ready = ready[:limit]
	}
	return ready
}

// referenceUpstream 返回参考 Flow 中每个环节的全部上游环节（沿连线向前）。
// 跳过的环节没有成果，但它更前面的环节仍然算上游。
func (t *Task) referenceUpstream() map[string]map[string]bool {
	result := map[string]map[string]bool{}
	if t.FlowReference == nil {
		return result
	}
	direct := map[string][]string{}
	for _, node := range t.FlowReference.Nodes {
		direct[node.ID] = node.DependsOn
	}
	var walk func(id string, into map[string]bool)
	walk = func(id string, into map[string]bool) {
		for _, dep := range direct[id] {
			if !into[dep] {
				into[dep] = true
				walk(dep, into)
			}
		}
	}
	for id := range direct {
		into := map[string]bool{}
		walk(id, into)
		delete(into, id)
		result[id] = into
	}
	return result
}

// TaskStep 是 Milo 调度的一轮执行：一批彼此无依赖的成果节点，或成果全部完成后的交付检查。
type TaskStep struct {
	Kind string // node 或 checks
	// NodeID 是批次中的第一个成果，用于调度去重和本轮事件归属。
	NodeID  string
	NodeIDs []string
	Name    string
	Prompt  string
}

const TaskChecksStep = "checks"

// NextTaskStep 返回下一轮调度；计划待确认、成果等待用户或全部完成时返回 nil。
func NextTaskStep(store *prompt.PromptStore, t *Task) *TaskStep {
	if t == nil || len(t.Plan) == 0 {
		return nil
	}
	if state := t.PlanState(); state == PlanProposed || state == PlanBlocked {
		return nil
	}
	if nodes := t.readyNodes(maxNodesPerTurn); len(nodes) > 0 {
		ids, names := make([]string, len(nodes)), make([]string, len(nodes))
		for i, node := range nodes {
			ids[i], names[i] = node.ID, milestoneName(node)
		}
		return &TaskStep{Kind: "node", NodeID: ids[0], NodeIDs: ids, Name: strings.Join(names, "、"), Prompt: TaskNodesPrompt(store, t, nodes)}
	}
	for _, node := range t.Plan {
		if !NodeFinished(node.Status) {
			return nil
		}
	}
	var pending []TaskCheck
	for _, check := range t.Checks {
		if normalizedStatus(check.Status) == CheckPending && check.Owner != CheckOwnerUser {
			pending = append(pending, check)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	return &TaskStep{Kind: TaskChecksStep, NodeID: TaskChecksStep, Name: "交付检查", Prompt: TaskChecksPrompt(store, pending)}
}

func milestoneName(m MilestoneUpdate) string {
	for _, value := range []string{m.Name, m.Title, m.ID} {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

// NodeResult 是节点结果的统一读法：新格式是对象，旧格式可能是字符串或 {body, limitations}。
type NodeResult struct {
	Delivered string `json:"delivered,omitempty"`
	NeedsYou  string `json:"needs_you,omitempty"`
	Limits    string `json:"limits,omitempty"`
	Details   string `json:"details,omitempty"`
}

func ParseNodeResult(raw json.RawMessage) NodeResult {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return NodeResult{Delivered: strings.TrimSpace(text)}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return NodeResult{}
	}
	pick := func(keys ...string) string {
		for _, key := range keys {
			value, ok := fields[key]
			if !ok {
				continue
			}
			var s string
			if json.Unmarshal(value, &s) == nil && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
			var list []string
			if json.Unmarshal(value, &list) == nil && len(list) > 0 {
				return strings.Join(list, "\n")
			}
		}
		return ""
	}
	return NodeResult{Delivered: pick("delivered", "body", "conclusion", "content", "result"), NeedsYou: pick("needs_you"), Limits: pick("limits", "limitations"), Details: pick("details")}
}

// 文档读取：checks 与 new_task 和 plan 一样投影到任务记录；字段被删除时同步清空。
func applyTaskOutcomeFields(t *Task, fields map[string]json.RawMessage) {
	t.Checks = nil
	if value, ok := fields["checks"]; ok {
		var items []json.RawMessage
		if json.Unmarshal(value, &items) == nil {
			for _, item := range items {
				var check TaskCheck
				if json.Unmarshal(item, &check) == nil && check.ID != "" && strings.TrimSpace(check.Title) != "" {
					if check.Status == "" {
						check.Status = CheckPending
					}
					t.Checks = append(t.Checks, check)
				}
			}
		}
	}
	t.NewTask = nil
	if value, ok := fields["new_task"]; ok {
		var suggestion TaskSuggestion
		if json.Unmarshal(value, &suggestion) == nil && strings.TrimSpace(suggestion.Goal) != "" {
			suggestion.Goal = strings.TrimSpace(suggestion.Goal)
			t.NewTask = &suggestion
		}
	}
	t.AuthRequired = nil
	if value, ok := fields["auth_required"]; ok {
		var request TaskAuthRequest
		if json.Unmarshal(value, &request) == nil {
			request.Provider = strings.ToLower(strings.TrimSpace(request.Provider))
			if taskAuthProviders[request.Provider] {
				t.AuthRequired = &request
			}
		}
	}
}

// EditTaskDocument 在 Agent 未运行时由 Milo 改写任务文档（确认计划、开始节点、用户确认检查等）。
// 只改动指定字段，其余字段和未知字段原样保留；调用方负责持有任务执行租约并保存任务。
func (f *Store) EditTaskDocument(t *Task, edit func(fields map[string]json.RawMessage) error) error {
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
	if err != nil {
		return err
	}
	fields, err := taskDocumentObject(data)
	if err != nil {
		return errors.New("task document is not valid JSON; fix it before continuing")
	}
	if err = edit(fields); err != nil {
		return err
	}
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

// editDocumentList 逐项改写 plan 或 checks 中的对象，保留 Agent 写入的其他字段。
func editDocumentList(fields map[string]json.RawMessage, key string, edit func(item map[string]json.RawMessage) bool) (int, error) {
	raw, ok := fields[key]
	if !ok {
		return 0, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return 0, err
	}
	changed := 0
	for i, item := range items {
		var entry map[string]json.RawMessage
		if json.Unmarshal(item, &entry) != nil {
			continue
		}
		if !edit(entry) {
			continue
		}
		encoded, err := json.Marshal(entry)
		if err != nil {
			return changed, err
		}
		items[i] = encoded
		changed++
	}
	encoded, err := json.Marshal(items)
	if err != nil {
		return changed, err
	}
	fields[key] = encoded
	return changed, nil
}

func entryString(entry map[string]json.RawMessage, key string) string {
	var value string
	_ = json.Unmarshal(entry[key], &value)
	return value
}

func setEntryString(entry map[string]json.RawMessage, key, value string) {
	encoded, _ := json.Marshal(value)
	entry[key] = encoded
}

var ErrNoProposedPlan = errors.New("there is no proposed plan to approve")

// ApproveTaskPlan 把待确认的成果改为待执行。用户确认是唯一入口：按钮或在对话中确认。
func (f *Store) ApproveTaskPlan(t *Task) error {
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error {
		count, err := editDocumentList(fields, "plan", func(entry map[string]json.RawMessage) bool {
			if normalizedStatus(entryString(entry, "status")) != NodeProposed {
				return false
			}
			setEntryString(entry, "status", NodePending)
			return true
		})
		if err != nil {
			return err
		}
		if count == 0 {
			return ErrNoProposedPlan
		}
		return nil
	})
}

// StartTaskNode 在调度一轮前把节点标为进行中，界面立刻看到真实的当前成果。
func (f *Store) StartTaskNode(t *Task, id string) error {
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error {
		_, err := editDocumentList(fields, "plan", func(entry map[string]json.RawMessage) bool {
			if entryString(entry, "id") != id || normalizedStatus(entryString(entry, "status")) == NodeInProgress {
				return false
			}
			setEntryString(entry, "status", NodeInProgress)
			return true
		})
		return err
	})
}

var ErrUnknownCheck = errors.New("unknown delivery check")

// SetTaskCheck 记录用户对交付检查的确认。Agent 负责的检查同样允许用户改判（例如人工跳过）。
func (f *Store) SetTaskCheck(t *Task, id, status, note string) error {
	if status != CheckPassed && status != CheckFailed && status != CheckSkipped && status != CheckPending {
		return errors.New("invalid check status")
	}
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error {
		count, err := editDocumentList(fields, "checks", func(entry map[string]json.RawMessage) bool {
			if entryString(entry, "id") != id {
				return false
			}
			setEntryString(entry, "status", status)
			if strings.TrimSpace(note) != "" {
				setEntryString(entry, "note", strings.TrimSpace(note))
			}
			return true
		})
		if err != nil {
			return err
		}
		if count == 0 {
			return ErrUnknownCheck
		}
		return nil
	})
}

// ConsumeExecuteSignal 读取并清除 Agent 写入的 "execute": true。
// 这是对话轮次请求 Milo 开始或继续逐节点执行的唯一信号。
func (f *Store) ConsumeExecuteSignal(t *Task) (bool, error) {
	fields, err := taskDocumentObject(t.Document)
	if err != nil {
		return false, nil
	}
	var signal bool
	if json.Unmarshal(fields["execute"], &signal) != nil || !signal {
		if _, present := fields["execute"]; present {
			return false, f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error { delete(fields, "execute"); return nil })
		}
		return false, nil
	}
	return true, f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error { delete(fields, "execute"); return nil })
}

// DismissNewTask 清除另开任务的建议（用户已另开任务或决定留在本任务）。
func (f *Store) DismissNewTask(t *Task) error {
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error { delete(fields, "new_task"); return nil })
}

// ClearTaskAuthRequest 在新一轮开始时清掉上一轮的授权请求；仍缺权限时由 Agent 本轮重新写入。
func (f *Store) ClearTaskAuthRequest(t *Task) error {
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error { delete(fields, "auth_required"); return nil })
}

// InitializeTaskChecks 保留调用点：Flow 只有环节，不再给任务下发交付检查。
func (f *Store) InitializeTaskChecks(t *Task) error { return nil }
