package runner

import (
	"context"
	"encoding/json"
	"strings"
)

// progress_tool.go 是 Milo 的进度工具 UpdateProgress：Agent 开始或做完清单里的一项时调一次，
// 由 Milo 合并进 task.json，不用先读整份文件、也不会把文件写坏。和 AskUser 放在同一个每轮的 MCP 服务里，
// Claude、Codex、DeepSeek、Grok 都能用（见 ask_tool.go）。

// UpdateProgressToolName 是进度工具的名字；Codex/ACP 里全名 mcp__milo__UpdateProgress，Claude 里 mcp__milo_task__UpdateProgress。
const UpdateProgressToolName = "UpdateProgress"

// ProgressHandler 处理一次 UpdateProgress 调用：arguments 是工具输入原文，返回给 Agent 的一句结果；出错时 Agent 会看到原因。
type ProgressHandler func(ctx context.Context, arguments json.RawMessage) (string, error)

var updateProgressToolDefinition = map[string]any{
	"name": UpdateProgressToolName,
	"description": "Update one checklist item in the task's progress view right away. Call it the moment you start an item (status in_progress), " +
		"each time you finish a sub-step (steps_done/steps_total), and the moment an item passes its acceptance (status completed, with delivered). " +
		"One call is enough: no need to read task.json first. Do not save status changes for the end of the turn. " +
		"Adding or rewriting items, outputs or evidence still goes through task.json.",
	"inputSchema": map[string]any{
		"type":     "object",
		"required": []string{"id"},
		"properties": map[string]any{
			"id":          map[string]any{"type": "string", "description": "The plan item id in task.json."},
			"status":      map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "completed", "blocked", "not_applicable"}},
			"steps_done":  map[string]any{"type": "integer", "minimum": 0, "description": "Sub-steps finished so far."},
			"steps_total": map[string]any{"type": "integer", "minimum": 1, "description": "Total sub-steps of this item."},
			"delivered":   map[string]any{"type": "string", "description": "1-2 sentences of what the user got; write it when completing."},
		},
	},
	"annotations": map[string]any{"title": "Update progress", "readOnlyHint": false, "destructiveHint": false, "openWorldHint": false},
}

// MiloTool 是 Milo 提供给 Agent 的一件额外工具（例如共享记忆的 Remember / Recall / Forget）：
// 和 AskUser、UpdateProgress 放在同一个每轮的 MCP 服务里，四个运行时都能用，调用不用问用户。
type MiloTool struct {
	// Definition 是 MCP tools/list 里的定义，name 字段就是工具名。
	Definition map[string]any
	Handle     func(ctx context.Context, arguments json.RawMessage) (string, error)
}

// Name 是工具名。
func (t MiloTool) Name() string {
	name, _ := t.Definition["name"].(string)
	return name
}

// isMiloToolName 判断工具名（或含工具名的标题）是不是这一轮 Milo 自己的工具：进度工具和额外工具都不用问用户。
func isMiloToolName(title string, progress bool, extra []MiloTool) bool {
	if progress && strings.Contains(title, UpdateProgressToolName) {
		return true
	}
	for _, tool := range extra {
		if name := tool.Name(); name != "" && strings.Contains(title, name) {
			return true
		}
	}
	return false
}
