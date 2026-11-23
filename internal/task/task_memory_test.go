package task

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/memory"
	"github.com/milo-dev/milo/internal/runner"
)

func TestMemoryInstructionBlockFollowsTheIndex(t *testing.T) {
	mem := &memory.Store{Dir: filepath.Join(t.TempDir(), "memory")}
	empty, ok := memoryInstructionBlock(nil, mem)
	if !ok || !strings.Contains(empty.text, "还没有记忆") || !strings.Contains(empty.text, "Remember") {
		t.Fatalf("empty block = %+v", empty)
	}
	if _, err := mem.Put(memory.Entry{Name: "prefer-pnpm", Description: "前端用 pnpm", Type: "feedback", Body: "用 pnpm"}); err != nil {
		t.Fatal(err)
	}
	filled, _ := memoryInstructionBlock(nil, mem)
	if strings.Contains(filled.text, "还没有记忆") || !strings.Contains(filled.text, "- prefer-pnpm（feedback）— 前端用 pnpm") || filled.key == empty.key {
		t.Fatalf("filled block = %+v", filled)
	}
	if usesMiloMemory(&Task{Runtime: runner.ServiceRuntime}) || !usesMiloMemory(&Task{Runtime: "grok"}) {
		t.Fatal("remote turns keep the server-side memory; local runtimes share Milo memory")
	}
}
