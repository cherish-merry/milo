package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/milo-dev/milo/internal/runner"
)

// 记忆工具：四个运行时在 Milo 任务里用同一组工具读写 Milo 的记忆，由 Milo 落盘、记来源，Agent 不直接改文件。
const (
	RememberTool = "Remember"
	RecallTool   = "Recall"
	ForgetTool   = "Forget"
)

var rememberDefinition = map[string]any{
	"name": RememberTool,
	"description": "Save or update one entry in the user's long-term memory, which Milo shares across all tasks and all agents. " +
		"Save what will matter in future tasks: who the user is, their preferences, corrections they gave on delivered work, durable project facts, where to find things. " +
		"Not for this task's progress or anything the files, task.json or git already record. " +
		"One fact per entry; check the memory index first and update the existing entry (same name) instead of adding a near-duplicate. " +
		"For feedback/project entries, follow the fact with a 'Why:' line and a 'How to apply:' line. Write in the user's language.",
	"inputSchema": map[string]any{
		"type":     "object",
		"required": []string{"name", "description", "type", "body"},
		"properties": map[string]any{
			"name":        map[string]any{"type": "string", "description": "Short kebab-case slug, also the file name; reuse an existing name to update it."},
			"description": map[string]any{"type": "string", "description": "One line, used to decide later whether this entry is relevant."},
			"type":        map[string]any{"type": "string", "enum": Types, "description": "user: who the user is; feedback: how the user wants work done; project: ongoing work and constraints; reference: pointers to external resources."},
			"body":        map[string]any{"type": "string", "description": "The fact itself, in Markdown."},
		},
	},
	"annotations": map[string]any{"title": "Remember", "readOnlyHint": false, "destructiveHint": false, "openWorldHint": false},
}

var recallDefinition = map[string]any{
	"name":        RecallTool,
	"description": "Read the full text of entries in the user's long-term memory by name (names are in the memory index you were given). Read the relevant ones before starting work they bear on.",
	"inputSchema": map[string]any{
		"type":     "object",
		"required": []string{"names"},
		"properties": map[string]any{
			"names": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "minItems": 1, "maxItems": 20},
		},
	},
	"annotations": map[string]any{"title": "Recall", "readOnlyHint": true, "destructiveHint": false, "openWorldHint": false},
}

var forgetDefinition = map[string]any{
	"name":        ForgetTool,
	"description": "Remove an entry from the user's long-term memory when it turned out wrong or the user asks you to forget it. Milo keeps a recoverable copy.",
	"inputSchema": map[string]any{
		"type":     "object",
		"required": []string{"name"},
		"properties": map[string]any{
			"name": map[string]any{"type": "string"},
		},
	},
	"annotations": map[string]any{"title": "Forget", "readOnlyHint": false, "destructiveHint": false, "openWorldHint": false},
}

// Tools 返回这一轮的记忆工具；source 记在这一轮写下的记忆上（哪个任务、哪个运行时）。
func (s *Store) Tools(source Source) []runner.MiloTool {
	return []runner.MiloTool{
		{Definition: rememberDefinition, Handle: func(_ context.Context, arguments json.RawMessage) (string, error) {
			var input struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Type        string `json:"type"`
				Body        string `json:"body"`
			}
			if err := json.Unmarshal(arguments, &input); err != nil {
				return "", fmt.Errorf("输入不是合法 JSON：%v", err)
			}
			created, err := s.Put(Entry{Name: input.Name, Description: input.Description, Type: input.Type, Body: input.Body, Source: source})
			if err != nil {
				return "", err
			}
			if created {
				return "已记住「" + strings.TrimSpace(input.Name) + "」，之后所有任务都能用到。", nil
			}
			return "已更新「" + strings.TrimSpace(input.Name) + "」。", nil
		}},
		{Definition: recallDefinition, Handle: func(_ context.Context, arguments json.RawMessage) (string, error) {
			var input struct {
				Names []string `json:"names"`
			}
			if err := json.Unmarshal(arguments, &input); err != nil {
				return "", fmt.Errorf("输入不是合法 JSON：%v", err)
			}
			if len(input.Names) == 0 {
				return "", errors.New("缺少 names")
			}
			var parts []string
			for _, name := range input.Names {
				name = strings.TrimSpace(name)
				entry, err := s.Get(name)
				if errors.Is(err, ErrNotFound) {
					parts = append(parts, "## "+name+"\n\n（没有这条记忆）")
					continue
				}
				if err != nil {
					return "", err
				}
				parts = append(parts, fmt.Sprintf("## %s（%s）\n%s\n\n%s", entry.Name, entry.Type, entry.Description, entry.Body))
			}
			return strings.Join(parts, "\n\n"), nil
		}},
		{Definition: forgetDefinition, Handle: func(_ context.Context, arguments json.RawMessage) (string, error) {
			var input struct {
				Name string `json:"name"`
			}
			if err := json.Unmarshal(arguments, &input); err != nil {
				return "", fmt.Errorf("输入不是合法 JSON：%v", err)
			}
			name := strings.TrimSpace(input.Name)
			if err := s.Delete(name); err != nil {
				return "", err
			}
			return "已忘掉「" + name + "」。", nil
		}},
	}
}
