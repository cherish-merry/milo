package memory

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)


func run(t *testing.T, s *Store, visible Visible, name string, args any) (string, error) {
	t.Helper()
	raw, _ := json.Marshal(args)
	for _, tool := range s.Tools(visible, Source{Task: "t1", Runtime: "codex"}) {
		if tool.Name() == name {
			return tool.Handle(context.Background(), raw)
		}
	}
	t.Fatalf("no tool %s", name)
	return "", nil
}

func TestScopesKeepTasksApart(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "memory")}
	dirA, dirB, group := Dir("", "/work/a"), Dir("", "/work/b"), Group("g1")
	inA := Visible{Dir: &dirA}
	inB := Visible{Dir: &dirB}
	inGroup := Visible{Dir: &dirA, Group: &group}
	if _, err := run(t, s, inA, RememberTool, map[string]any{"name": "pnpm", "description": "这个项目用 pnpm", "scope": "directory", "body": "用 pnpm"}); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, s, inGroup, RememberTool, map[string]any{"name": "owner-c", "description": "C 负责网页", "scope": "group", "body": "C 做网页"}); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, s, inB, RememberTool, map[string]any{"name": "chinese", "description": "用中文", "scope": "global", "body": "中文"}); err != nil {
		t.Fatal(err)
	}
	if _, err := run(t, s, inB, RememberTool, map[string]any{"name": "x", "description": "x", "scope": "group", "body": "x"}); err == nil {
		t.Fatal("a task outside any group cannot write group memory")
	}
	if text, _ := run(t, s, inA, RecallTool, map[string]any{"names": []string{"pnpm", "chinese", "owner-c"}}); !strings.Contains(text, "用 pnpm") || !strings.Contains(text, "中文") || strings.Contains(text, "C 做网页") {
		t.Fatalf("dir A sees its dir + global, not the group: %s", text)
	}
	if text, _ := run(t, s, inB, RecallTool, map[string]any{"names": []string{"pnpm"}}); strings.Contains(text, "用 pnpm") {
		t.Fatalf("dir B must not see dir A: %s", text)
	}
	if text, _ := run(t, s, inGroup, RecallTool, map[string]any{"names": []string{"owner-c"}}); !strings.Contains(text, "C 做网页") {
		t.Fatalf("group task sees group memory: %s", text)
	}
	scopes, _ := s.Scopes()
	if len(scopes) != 3 {
		t.Fatalf("scopes = %+v", scopes)
	}
	all, _ := s.ListAll()
	if len(all) != 3 || all[0].Scope.Kind != ScopeGlobal {
		t.Fatalf("all = %+v", all)
	}
	if _, err := run(t, s, inA, ForgetTool, map[string]any{"name": "pnpm"}); err != nil {
		t.Fatal(err)
	}
	if entries, _ := s.List(dirA); len(entries) != 0 {
		t.Fatalf("after forget = %+v", entries)
	}
	if trash, _ := filepath.Glob(filepath.Join(s.Dir, ".trash", "dir-pnpm.*.md")); len(trash) != 1 {
		t.Fatalf("forgotten entry must be recoverable: %v", trash)
	}
}

func TestFlatMemoriesMoveToGlobal(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "memory")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "old.md"), []byte("---\nname: old\ndescription: d\ntype: feedback\n---\n\nbody\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("- old"), 0o600)
	s := &Store{Dir: dir}
	entries, err := s.List(Global())
	if err != nil || len(entries) != 1 || entries[0].Body != "body" || entries[0].Description != "d" {
		t.Fatalf("entries = %+v %v", entries, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.md")); !os.IsNotExist(err) {
		t.Fatal("flat file must be moved")
	}
}
