package memory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStoreRoundTripAndTools(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "memory")}
	if index, err := s.Index(); err != nil || index != "" {
		t.Fatalf("empty index = %q %v", index, err)
	}
	tools := s.Tools(Source{Task: "t1", Runtime: "codex"})
	call := func(name string, args any) (string, error) {
		raw, _ := json.Marshal(args)
		for _, tool := range tools {
			if tool.Name() == name {
				return tool.Handle(context.Background(), raw)
			}
		}
		t.Fatalf("no tool %s", name)
		return "", nil
	}
	if _, err := call(RememberTool, map[string]any{"name": "prefer-pnpm", "description": "前端用 pnpm", "type": "feedback", "body": "用 pnpm。\n\n**Why:** 团队统一"}); err != nil {
		t.Fatal(err)
	}
	if _, err := call(RememberTool, map[string]any{"name": "../escape", "description": "x", "type": "user", "body": "x"}); err == nil {
		t.Fatal("path-like name must be rejected")
	}
	entry, err := s.Get("prefer-pnpm")
	if err != nil || entry.Source.Runtime != "codex" || entry.Source.Task != "t1" || !strings.Contains(entry.Body, "Why") {
		t.Fatalf("entry = %+v %v", entry, err)
	}
	// 另一个运行时更新同一条：保留创建时间，来源换成最后写它的。
	other := s.Tools(Source{Task: "t2", Runtime: "grok"})
	raw, _ := json.Marshal(map[string]any{"name": "prefer-pnpm", "description": "前端统一用 pnpm", "type": "feedback", "body": "用 pnpm"})
	if text, err := other[0].Handle(context.Background(), raw); err != nil || !strings.Contains(text, "已更新") {
		t.Fatalf("update = %q %v", text, err)
	}
	updated, _ := s.Get("prefer-pnpm")
	if !updated.Created.Equal(entry.Created) || updated.Source.Runtime != "grok" {
		t.Fatalf("updated = %+v", updated)
	}
	index, _ := s.Index()
	if index != "- prefer-pnpm（feedback）— 前端统一用 pnpm" {
		t.Fatalf("index = %q", index)
	}
	if text, _ := call(RecallTool, map[string]any{"names": []string{"prefer-pnpm", "missing"}}); !strings.Contains(text, "用 pnpm") || !strings.Contains(text, "没有这条记忆") {
		t.Fatalf("recall = %q", text)
	}
	if data, _ := os.ReadFile(filepath.Join(s.Dir, "MEMORY.md")); !strings.Contains(string(data), "prefer-pnpm") {
		t.Fatalf("MEMORY.md = %s", data)
	}
	if _, err := call(ForgetTool, map[string]any{"name": "prefer-pnpm"}); err != nil {
		t.Fatal(err)
	}
	if entries, _ := s.List(); len(entries) != 0 {
		t.Fatalf("after forget = %+v", entries)
	}
	trash, _ := filepath.Glob(filepath.Join(s.Dir, ".trash", "prefer-pnpm.*.md"))
	if len(trash) != 1 {
		t.Fatalf("forgotten entry must be recoverable: %v", trash)
	}
}

func TestParseClaudeMemoryFile(t *testing.T) {
	entry, err := Parse([]byte("---\nname: x\ndescription: d\nmetadata:\n  type: feedback\n---\n\nbody line\n"))
	if err != nil || entry.Type != "feedback" || entry.Description != "d" || entry.Body != "body line" {
		t.Fatalf("entry = %+v %v", entry, err)
	}
}
