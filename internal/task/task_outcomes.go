package task

import (
	"encoding/json"
	"errors"
	"strings"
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
	aside := t.SetAside()
	for _, node := range t.Plan {
		if aside[node.ID] {
			continue
		}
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
	// Decided 是替用户定的事、Skipped 是没做的：数组字段按行合并。
	Decided string `json:"decided,omitempty"`
	Skipped string `json:"skipped,omitempty"`
	Details string `json:"details,omitempty"`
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
	return NodeResult{Delivered: pick("delivered", "body", "conclusion", "content", "result"), NeedsYou: pick("needs_you"), Limits: pick("limits", "limitations"), Decided: pick("decided"), Skipped: pick("skipped"), Details: pick("details")}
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
	t.Watch = nil
	if value, ok := fields["watch"]; ok {
		var request TaskWatchRequest
		if json.Unmarshal(value, &request) == nil && strings.TrimSpace(request.Title) != "" && strings.TrimSpace(request.Check) != "" {
			request.Title, request.Check, request.Prompt = strings.TrimSpace(request.Title), strings.TrimSpace(request.Check), strings.TrimSpace(request.Prompt)
			t.Watch = &request
		}
	}
	t.OpenTask = nil
	if value, ok := fields["task"]; ok {
		var request TaskOpenRequest
		if json.Unmarshal(value, &request) == nil && strings.TrimSpace(request.Goal) != "" {
			request.Goal, request.Name, request.Context = strings.TrimSpace(request.Goal), strings.TrimSpace(request.Name), strings.TrimSpace(request.Context)
			// 预先定好的清单：没有标识或名字的项丢掉，最多 7 项；派活请求没写成员或说明的当作没派。
			items := request.Items[:0]
			seen := map[string]bool{}
			for _, item := range request.Items {
				item.ID, item.Name = strings.TrimSpace(item.ID), strings.TrimSpace(item.Name)
				if item.ID == "" || item.Name == "" || seen[item.ID] || len(items) >= 7 {
					continue
				}
				if item.Delegate != nil && (strings.TrimSpace(item.Delegate.Role) == "" || strings.TrimSpace(item.Delegate.Brief) == "") {
					item.Delegate = nil
				}
				seen[item.ID] = true
				items = append(items, item)
			}
			request.Items = items
			t.OpenTask = &request
		}
	}
	t.Forward = nil
	if value, ok := fields["forward"]; ok {
		var request TaskForwardRequest
		if json.Unmarshal(value, &request) == nil && strings.TrimSpace(request.Task) != "" && strings.TrimSpace(request.Text) != "" {
			request.Task, request.Text = strings.TrimSpace(request.Task), strings.TrimSpace(request.Text)
			t.Forward = &request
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

// DismissNewTask 清除另开任务的建议（用户已另开任务或决定留在本任务）。
func (f *Store) DismissNewTask(t *Task) error {
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error { delete(fields, "new_task"); return nil })
}

// ClearTaskWatchRequest 在 Milo 按请求创建定时检查后清掉 watch 字段，避免重复创建。
func (f *Store) ClearTaskWatchRequest(t *Task) error {
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error { delete(fields, "watch"); return nil })
}

// ClearTaskOpenRequest 在 Milo 按请求开了任务后清掉群聊文档里的 task 字段，避免重复创建。
func (f *Store) ClearTaskOpenRequest(t *Task) error {
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error { delete(fields, "task"); return nil })
}

// ClearTaskForwardRequest 在 Milo 把话转进任务后清掉群聊文档里的 forward 字段，避免重复送达。
func (f *Store) ClearTaskForwardRequest(t *Task) error {
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error { delete(fields, "forward"); return nil })
}

// ClearTaskAuthRequest 在新一轮开始时清掉上一轮的授权请求；仍缺权限时由 Agent 本轮重新写入。
func (f *Store) ClearTaskAuthRequest(t *Task) error {
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error { delete(fields, "auth_required"); return nil })
}

// InitializeTaskChecks 保留调用点：目前不给任务下发交付检查。
func (f *Store) InitializeTaskChecks(t *Task) error { return nil }
