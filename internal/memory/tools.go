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

// 工具里的级别名：global 所有任务；directory 这个任务的工作目录；group 这个任务所在的群。
const (
	levelGlobal    = "global"
	levelDirectory = "directory"
	levelGroup     = "group"
)

// Visible 是一个任务能看到的记忆级别：全局总有，目录和群视任务而定（为空表示没有）。
type Visible struct {
	Dir   *Scope
	Group *Scope
}

// Scopes 按从近到远的顺序返回：群、目录、全局。同名时近的优先。
func (v Visible) Scopes() []Scope {
	var scopes []Scope
	if v.Group != nil {
		scopes = append(scopes, *v.Group)
	}
	if v.Dir != nil {
		scopes = append(scopes, *v.Dir)
	}
	return append(scopes, Global())
}

func (v Visible) levels() []string {
	levels := []string{levelGlobal}
	if v.Dir != nil {
		levels = append(levels, levelDirectory)
	}
	if v.Group != nil {
		levels = append(levels, levelGroup)
	}
	return levels
}

func (v Visible) scope(level string) (Scope, error) {
	switch level {
	case "", levelGlobal:
		return Global(), nil
	case levelDirectory:
		if v.Dir != nil {
			return *v.Dir, nil
		}
		return Scope{}, errors.New("这个任务没有选工作目录，不能记成目录级；改用 global")
	case levelGroup:
		if v.Group != nil {
			return *v.Group, nil
		}
		return Scope{}, errors.New("这个任务不在群里，不能记成群聊级；改用 global 或 directory")
	}
	return Scope{}, fmt.Errorf("scope 只能是 %s", strings.Join(v.levels(), " / "))
}

// LevelName 是级别在工具和说明里的叫法。
func LevelName(scope Scope) string {
	switch scope.Kind {
	case ScopeDir:
		return levelDirectory
	case ScopeGroup:
		return levelGroup
	}
	return levelGlobal
}

func (v Visible) rememberDefinition() map[string]any {
	levels := v.levels()
	return map[string]any{
		"name": RememberTool,
		"description": "Save or update one entry in the user's long-term memory, which Milo shares across tasks and all agents. " +
			"Save what will matter in future tasks: who the user is, their preferences, corrections they gave on delivered work, durable project facts, where to find things. " +
			"Not for this task's progress or anything the files, task.json or git already record. " +
			"Pick the narrowest scope that fits: global applies to every task; directory only to tasks in this task's working directory; group only to tasks in this task's group chat. " +
			"One fact per entry; check the memory index first and update the existing entry (same name and scope) instead of adding a near-duplicate. " +
			"For corrections and project facts, follow the fact with a 'Why:' line and a 'How to apply:' line. Write in the user's language.",
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"name", "description", "scope", "body"},
			"properties": map[string]any{
				"name":        map[string]any{"type": "string", "description": "Short kebab-case slug, also the file name; reuse an existing name to update it."},
				"description": map[string]any{"type": "string", "description": "One line, used to decide later whether this entry is relevant."},
				"scope":       map[string]any{"type": "string", "enum": levels, "description": "Who this memory applies to."},
				"body":        map[string]any{"type": "string", "description": "The fact itself, in Markdown."},
			},
		},
		"annotations": map[string]any{"title": "Remember", "readOnlyHint": false, "destructiveHint": false, "openWorldHint": false},
	}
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

func (v Visible) forgetDefinition() map[string]any {
	return map[string]any{
		"name":        ForgetTool,
		"description": "Remove an entry from the user's long-term memory when it turned out wrong or the user asks you to forget it. Milo keeps a recoverable copy.",
		"inputSchema": map[string]any{
			"type":     "object",
			"required": []string{"name"},
			"properties": map[string]any{
				"name":  map[string]any{"type": "string"},
				"scope": map[string]any{"type": "string", "enum": v.levels(), "description": "Only needed when the same name exists in more than one scope."},
			},
		},
		"annotations": map[string]any{"title": "Forget", "readOnlyHint": false, "destructiveHint": false, "openWorldHint": false},
	}
}

// find 在任务能看到的级别里按名字找记忆（群、目录、全局的顺序）。
func (s *Store) find(visible Visible, name string) []Entry {
	var found []Entry
	for _, scope := range visible.Scopes() {
		if entry, err := s.Get(scope, name); err == nil {
			found = append(found, entry)
		}
	}
	return found
}

// Tools 返回这一轮的记忆工具：visible 是任务能看到的级别，source 记在这一轮写下的记忆上。
func (s *Store) Tools(visible Visible, source Source) []runner.MiloTool {
	return []runner.MiloTool{
		{Definition: visible.rememberDefinition(), Handle: func(_ context.Context, arguments json.RawMessage) (string, error) {
			var input struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Scope       string `json:"scope"`
				Body        string `json:"body"`
			}
			if err := json.Unmarshal(arguments, &input); err != nil {
				return "", fmt.Errorf("输入不是合法 JSON：%v", err)
			}
			scope, err := visible.scope(input.Scope)
			if err != nil {
				return "", err
			}
			name := strings.TrimSpace(input.Name)
			created, err := s.Put(scope, Entry{Name: name, Description: input.Description, Body: input.Body, Source: source})
			if err != nil {
				return "", err
			}
			if created {
				return fmt.Sprintf("已记住「%s」（%s）。", name, LevelName(scope)), nil
			}
			return fmt.Sprintf("已更新「%s」（%s）。", name, LevelName(scope)), nil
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
				found := s.find(visible, name)
				if len(found) == 0 {
					parts = append(parts, "## "+name+"\n\n（没有这条记忆）")
				}
				for _, entry := range found {
					parts = append(parts, fmt.Sprintf("## %s（%s）\n%s\n\n%s", entry.Name, LevelName(entry.Scope), entry.Description, entry.Body))
				}
			}
			return strings.Join(parts, "\n\n"), nil
		}},
		{Definition: visible.forgetDefinition(), Handle: func(_ context.Context, arguments json.RawMessage) (string, error) {
			var input struct {
				Name  string `json:"name"`
				Scope string `json:"scope"`
			}
			if err := json.Unmarshal(arguments, &input); err != nil {
				return "", fmt.Errorf("输入不是合法 JSON：%v", err)
			}
			name := strings.TrimSpace(input.Name)
			var target Scope
			if input.Scope != "" {
				scope, err := visible.scope(input.Scope)
				if err != nil {
					return "", err
				}
				target = scope
			} else {
				found := s.find(visible, name)
				switch len(found) {
				case 0:
					return "", ErrNotFound
				case 1:
					target = found[0].Scope
				default:
					return "", errors.New("好几级都有这个名字，用 scope 指明删哪一条")
				}
			}
			if err := s.Delete(target, name); err != nil {
				return "", err
			}
			return fmt.Sprintf("已忘掉「%s」（%s）。", name, LevelName(target)), nil
		}},
	}
}
