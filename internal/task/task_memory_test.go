package task

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/memory"
	"github.com/milo-dev/milo/internal/runner"
)

func TestMemoryBlockShowsTheTasksLevels(t *testing.T) {
	mem := &memory.Store{Dir: filepath.Join(t.TempDir(), "memory")}
	plain := &Task{Runtime: "grok"}
	block, ok := memoryInstructionBlock(nil, mem, plain)
	if !ok || !strings.Contains(block.text, "（还没有）") || strings.Contains(block.text, "## 这个工作目录") || strings.Contains(block.text, "## 这个群") {
		t.Fatalf("plain task block = %s", block.text)
	}
	// 用平台的绝对路径：memoryInstructionBlock 按 filepath 规则清洗，Windows 上 "/work/a" 会变成反斜杠。
	workA := filepath.Join(t.TempDir(), "work", "a")
	workB := filepath.Join(t.TempDir(), "work", "b")
	inGroup := &Task{Runtime: "codex", GroupID: "g1", Workspace: &TaskWorkspace{Path: workA}}
	mem.Put(memory.Dir("", workA), memory.Entry{Name: "pnpm", Description: "这个项目用 pnpm", Body: "x"})
	mem.Put(memory.Group("g1"), memory.Entry{Name: "owner", Description: "C 负责网页", Body: "x"})
	mem.Put(memory.Dir("", workB), memory.Entry{Name: "other", Description: "别的目录", Body: "x"})
	block, _ = memoryInstructionBlock(nil, mem, inGroup)
	for _, want := range []string{"directory：" + workA, "- pnpm — 这个项目用 pnpm", "## 这个群", "- owner — C 负责网页"} {
		if !strings.Contains(block.text, want) {
			t.Fatalf("missing %q in\n%s", want, block.text)
		}
	}
	if strings.Contains(block.text, "别的目录") {
		t.Fatalf("other directories must not leak:\n%s", block.text)
	}
	managed := &Task{Workspace: &TaskWorkspace{Path: "/data/tasks/x/workspace", Managed: true}}
	if memoryVisible(managed).Dir != nil {
		t.Fatal("a directory Milo created for one task has no directory-level memory")
	}
	member := &Task{Parent: &TaskParent{GroupID: "g1"}}
	if v := memoryVisible(member); v.Group == nil || v.Group.Key != "g1" {
		t.Fatal("member subtasks see their group's memory")
	}
	if usesMiloMemory(&Task{Runtime: runner.ServiceRuntime}) || !usesMiloMemory(&Task{Runtime: "grok"}) {
		t.Fatal("remote turns keep the server-side memory; local runtimes share Milo memory")
	}
}
