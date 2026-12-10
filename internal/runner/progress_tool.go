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
	"description": "Create or update one checklist item in the task's progress view right away; Milo merges it into task.json, so never read or edit task.json for this. " +
		"To create an item, call with a new id plus name, acceptance and event (one call per item, at the start, alongside your first commands). " +
		"When the user asks to rework something already done, set that existing item back to in_progress instead of creating another. Call again the moment you start an item (status in_progress) and the moment it is done (status completed, with delivered; add checked if you tested it). " +
		"Sub-steps come from your own todo list, files you put in the deliverables folder are registered as outputs, and the commands and screenshots of any check you ran are attached as evidence, all automatically. " +
		"Do not save status changes for the end of the turn.",
	"inputSchema": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id":         map[string]any{"type": "string", "description": "The plan item id: a short stable slug. A new id together with name creates the item."},
			"name":       map[string]any{"type": "string", "description": "What the user gets, starting with a verb, 4-12 characters. Required when creating."},
			"outcome":    map[string]any{"type": "string", "description": "One sentence describing the result the user will have."},
			"acceptance": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "1-3 checks the user could try themselves."},
			"depends_on": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Ids of items this one waits for."},
			"origin":     map[string]any{"type": "string", "enum": []string{"user", "agent"}, "description": "agent when the user did not ask for this item."},
			"event":      map[string]any{"type": "string", "description": "The thing the user is after that this item belongs to, named as the user would say it, 4-14 characters. Give it when creating. Follow-ups, corrections, fixes of what it broke, repackaging and \"continue\" belong to the same event: reuse its exact name. Use a new name only when the user's goal changes."},
			"event_note": map[string]any{"type": "string", "description": "One plain sentence, at most 24 characters, on where that event stands now for the user. Send it when completing an item; it replaces the previous one."},
			"events": map[string]any{"type": "array", "description": "Only to sort existing items that have no event yet, or to fix a wrong grouping; id can be omitted. Oldest first.", "items": map[string]any{"type": "object", "required": []string{"name", "items"}, "properties": map[string]any{
				"name":  map[string]any{"type": "string"},
				"note":  map[string]any{"type": "string", "description": "Where it stands now, one sentence, at most 24 characters."},
				"items": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Item ids."},
			}}},
			"status":      map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "completed", "blocked", "not_applicable"}},
			"steps_done":  map[string]any{"type": "integer", "minimum": 0, "description": "Only when you keep no todo list: sub-steps finished so far."},
			"steps_total": map[string]any{"type": "integer", "minimum": 1, "description": "Only when you keep no todo list: total sub-steps."},
			"delivered":   map[string]any{"type": "string", "description": "1-2 sentences of what the user got; write it when completing."},
			"checked":     map[string]any{"type": "string", "description": "One sentence: what you tried and how it went, if you tested it."},
			"limits":      map[string]any{"type": "string", "description": "What does not work or was not verified, if anything."},
			"decided":     map[string]any{"type": "string", "description": "A choice you made for the user, plus the cost if it is wrong."},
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
