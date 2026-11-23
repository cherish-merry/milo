package runner

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// todos.go 把各运行时自带的待办统一成一种进度：Claude Code 的任务工具（TaskCreate/TaskUpdate）、
// Codex 的计划（app-server 的 turn/plan/updated，exec 的 todo_list 项）、Grok 的 ACP 计划更新、
// DeepSeek 的 todo_write 工具。Agent 随做随勾，Milo 据此把进度画到清单上（见 task 包的 todos 事件）。
// 这些调用只是记账，不作为执行步骤显示，也不是执行证据。

// TodoItem 是待办里的一条。Status 统一为 pending / in_progress / completed；合并时 deleted 表示删掉这一条。
type TodoItem struct {
	ID     string `json:"id,omitempty"`
	Text   string `json:"text,omitempty"`
	Status string `json:"status,omitempty"`
}

// claudeTodoTools 是 Claude Code 的任务工具：建、改、列、查。只有建和改会改变待办。
var claudeTodoTools = map[string]bool{"TaskCreate": true, "TaskUpdate": true, "TaskList": true, "TaskGet": true}

// NormalizeTodoStatus 把各家的状态写法统一成 pending / in_progress / completed（deleted 原样保留，供合并时删除）。
func NormalizeTodoStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(strings.NewReplacer("-", "_", " ", "_").Replace(status))) {
	case "in_progress", "inprogress", "active", "running", "doing":
		return "in_progress"
	case "completed", "complete", "done", "finished":
		return "completed"
	case "deleted", "removed":
		return "deleted"
	case "":
		return ""
	default:
		return "pending"
	}
}

// todoProgress 是一次整份替换的待办进度；ID 按顺序编号（各家整份发送时不带稳定 ID）。
func todoProgress(session string, texts []string, statuses []string) AgentProgress {
	items := make([]TodoItem, 0, len(texts))
	for i, text := range texts {
		text = strings.TrimSpace(text)
		if text == "" {
			continue
		}
		status := NormalizeTodoStatus(statuses[i])
		if status == "" || status == "deleted" {
			status = "pending"
		}
		items = append(items, TodoItem{ID: strconv.Itoa(len(items) + 1), Text: truncateProgress(text, 300), Status: status})
	}
	return AgentProgress{Kind: "todos", SessionID: session, Todos: items}
}

// todoWriteProgress 解析 todo_write 一类工具的参数 {"todos": [{"content", "status"}]}。
// 每条都带文字时是整份清单（DeepSeek 每次都这样发）；有条目缺文字说明只是局部更新（Grok 按自己的 ID 改状态，
// 整份清单另由 ACP 计划更新给出），这时不处理，返回 false。
func todoWriteProgress(session string, raw json.RawMessage) (AgentProgress, bool) {
	var input struct {
		Todos []struct {
			Content string `json:"content"`
			Text    string `json:"text"`
			Status  string `json:"status"`
		} `json:"todos"`
	}
	if json.Unmarshal(raw, &input) != nil || len(input.Todos) == 0 {
		return AgentProgress{}, false
	}
	texts, statuses := make([]string, len(input.Todos)), make([]string, len(input.Todos))
	for i, todo := range input.Todos {
		texts[i], statuses[i] = todo.Content, todo.Status
		if texts[i] == "" {
			texts[i] = todo.Text
		}
		if strings.TrimSpace(texts[i]) == "" {
			return AgentProgress{}, false
		}
	}
	return todoProgress(session, texts, statuses), true
}

// isTodoTool 判断 ACP 工具调用是不是在写待办：Grok 标 kind=plan，DeepSeek 的工具名是 todo_write。
func isTodoTool(title, kind string) bool {
	name := strings.ToLower(strings.TrimSpace(title))
	return kind == "plan" || name == "todo_write" || name == "todowrite" || name == "write_todos"
}

// acpPlanProgress 解析 ACP 的计划更新 {"entries": [{"content", "status", "priority"}]}：总是整份清单。
func acpPlanProgress(session string, entries json.RawMessage) (AgentProgress, bool) {
	var items []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	}
	if json.Unmarshal(entries, &items) != nil {
		return AgentProgress{}, false
	}
	texts, statuses := make([]string, len(items)), make([]string, len(items))
	for i, item := range items {
		texts[i], statuses[i] = item.Content, item.Status
	}
	return todoProgress(session, texts, statuses), true
}

// codexPlanProgress 解析 Codex app-server 的 turn/plan/updated：{"plan": [{"step", "status"}]}，整份清单。
func codexPlanProgress(session string, params json.RawMessage) (AgentProgress, bool) {
	var p struct {
		Plan []struct {
			Step   string `json:"step"`
			Status string `json:"status"`
		} `json:"plan"`
	}
	if json.Unmarshal(params, &p) != nil {
		return AgentProgress{}, false
	}
	texts, statuses := make([]string, len(p.Plan)), make([]string, len(p.Plan))
	for i, step := range p.Plan {
		texts[i], statuses[i] = step.Step, step.Status
	}
	return todoProgress(session, texts, statuses), true
}

// codexTodoListProgress 解析 codex exec 的 todo_list 项：{"items": [{"text", "completed"}]}，整份清单。
// exec 不区分进行中，第一条没做完的就是正在做的。
func codexTodoListProgress(session string, raw json.RawMessage) (AgentProgress, bool) {
	var items []struct {
		Text      string `json:"text"`
		Completed bool   `json:"completed"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return AgentProgress{}, false
	}
	texts, statuses := make([]string, len(items)), make([]string, len(items))
	current := false
	for i, item := range items {
		texts[i], statuses[i] = item.Text, "pending"
		if item.Completed {
			statuses[i] = "completed"
		} else if !current {
			statuses[i], current = "in_progress", true
		}
	}
	return todoProgress(session, texts, statuses), true
}

var claudeTaskCreated = regexp.MustCompile(`(?i)task\s+#?([A-Za-z0-9_-]+)\s+created`)

// claudeTodoProgress 把 Claude 任务工具的一次调用和它的结果变成待办合并：建立时从结果里取编号，
// 修改时按编号改状态或文字。列出和查看不改变待办，返回 false。
func claudeTodoProgress(name string, input json.RawMessage, result string) (AgentProgress, bool) {
	var in struct {
		Subject    string          `json:"subject"`
		ActiveForm string          `json:"activeForm"`
		TaskID     json.RawMessage `json:"taskId"`
		Status     string          `json:"status"`
	}
	_ = json.Unmarshal(input, &in)
	switch name {
	case "TaskCreate":
		match := claudeTaskCreated.FindStringSubmatch(result)
		if match == nil || strings.TrimSpace(in.Subject) == "" {
			return AgentProgress{}, false
		}
		return AgentProgress{Kind: "todos", TodoMerge: true, Todos: []TodoItem{{ID: match[1], Text: truncateProgress(strings.TrimSpace(in.Subject), 300), Status: "pending"}}}, true
	case "TaskUpdate":
		id := strings.Trim(string(in.TaskID), `" `)
		if id == "" || id == "null" {
			return AgentProgress{}, false
		}
		item := TodoItem{ID: id, Text: truncateProgress(strings.TrimSpace(in.Subject), 300), Status: NormalizeTodoStatus(in.Status)}
		if item.Text == "" && item.Status == "" {
			return AgentProgress{}, false
		}
		return AgentProgress{Kind: "todos", TodoMerge: true, Todos: []TodoItem{item}}, true
	}
	return AgentProgress{}, false
}
