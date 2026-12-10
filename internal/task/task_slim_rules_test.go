package task

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/memory"
)

// 成员的开场比负责任务的人小：不带按事件分卡片和成果两节，也不带项目记忆的整份索引；task.json 细则所有人都改成按需读。
func TestMemberGetsSlimRules(t *testing.T) {
	lead := taskInstructionBlocks(nil, &Task{ID: "a", Runtime: "codex"}, "/w", "/data/tasks/a/work/", "", "zh-CN")[0].text
	member := taskInstructionBlocks(nil, &Task{ID: "b", Runtime: "codex", Parent: &TaskParent{TaskID: "a"}}, "/w", "/data/tasks/b/work/", "", "zh-CN")[0].text
	for _, want := range []string{"进度条按事件显示", "## 成果"} {
		if !strings.Contains(lead, want) || strings.Contains(member, want) {
			t.Fatalf("%q must be in the lead's rules only", want)
		}
	}
	for _, rules := range []string{lead, member} {
		if !strings.Contains(rules, "task-json.md") || strings.Contains(rules, "every_minutes") || !strings.Contains(rules, "mcp__milo__UpdateProgress") {
			t.Fatalf("the task.json details must move to the guide file:\n%s", rules)
		}
	}
	if len(member) >= len(lead) {
		t.Fatalf("member rules (%d) must be smaller than the lead's (%d)", len(member), len(lead))
	}
	guide := TaskJSONGuide(nil, &Task{ID: "a", Runtime: "codex"}, "/data/tasks/a/work/")
	for _, want := range []string{"every_minutes", "auth_required", "new_task", "/data/tasks/a/work/task.json", "mcp__milo__UpdateProgress"} {
		if !strings.Contains(guide, want) {
			t.Fatalf("guide misses %q:\n%s", want, guide)
		}
	}

	mem := &memory.Store{Dir: filepath.Join(t.TempDir(), "memory")}
	work := filepath.Join(t.TempDir(), "work")
	mem.Put(memory.Global(), memory.Entry{Name: "reply", Description: "用中文回复", Body: "x"})
	mem.Put(memory.Dir("", work), memory.Entry{Name: "pnpm", Description: "这个项目用 pnpm", Body: "x"})
	block, _ := memoryInstructionBlock(nil, mem, &Task{Runtime: "codex", Workspace: &TaskWorkspace{Path: work}, Parent: &TaskParent{TaskID: "a"}})
	if !strings.Contains(block.text, "- reply — 用中文回复") || strings.Contains(block.text, "pnpm") || !strings.Contains(block.text, "按名字读") {
		t.Fatalf("a member keeps global memories and reads project ones by name:\n%s", block.text)
	}
}

// 细则写成任务文件目录里的一个文件，内容没变不重写。
func TestTaskGuideFile(t *testing.T) {
	store := NewStore(t.TempDir())
	created, err := store.CreateTaskInWorkspace("写报告", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.PrepareTaskFiles(created); err != nil {
		t.Fatal(err)
	}
	dir, err := store.TaskFilesDir(created)
	if err != nil {
		t.Fatal(err)
	}
	store.writeTaskGuide(created, "细则一\n")
	path := filepath.Join(dir, taskGuideFile)
	if data, readErr := os.ReadFile(path); readErr != nil || string(data) != "细则一\n" {
		t.Fatalf("guide file: %q %v", data, readErr)
	}
	before, _ := os.Stat(path)
	store.writeTaskGuide(created, "细则一\n")
	if after, _ := os.Stat(path); !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("an unchanged guide must not be rewritten")
	}
}
