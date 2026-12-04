package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/task"
)

// 输入框里用 / 引用技能：技能写成说明附在消息后面，任务标题只留用户的话。
func TestMessageRefs(t *testing.T) {
	base := t.TempDir()
	home := filepath.Join(base, "home")
	t.Setenv("HOME", home)
	if runtime.GOOS == "windows" {
		// Windows 的用户目录读 USERPROFILE，不认 HOME。
		t.Setenv("USERPROFILE", home)
	}
	skillDir := filepath.Join(home, ".agents", "skills", "weekly-report")
	if err := os.MkdirAll(skillDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: weekly-report\ndescription: 写周报\n---\n正文"), 0600); err != nil {
		t.Fatal(err)
	}
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		return task.TaskProviders{task.LegacyTaskRuntime: task.TaskProvider{Info: task.RuntimeInfo{ID: task.LegacyTaskRuntime, Installed: true, Available: true, TaskCapable: true}, Agent: &teamAgent{}}}
	}
	handler := s.Handler()

	body, _ := json.Marshal(map[string]any{"goal": "整理周报", "runtime": "claude-code", "refs": map[string]any{"skills": []string{"weekly-report", "weekly-report"}}})
	rec := teamCall(t, handler, "POST", "/api/tasks", string(body))
	if rec.Code != 201 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		Task task.Task `json:"task"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	id := created.Task.ID
	waitFor(t, "first turn", func() bool { return !s.taskActive(id) })
	got, err := s.Store.LoadTask(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Goal != "整理周报" {
		t.Fatalf("goal keeps the user's words only: %q", got.Goal)
	}
	first := got.Events[slices.IndexFunc(got.Events, func(e task.AutonomousEvent) bool { return e.Kind == "user" })]
	if !strings.Contains(first.Text, RefsMarker) || strings.Count(first.Text, "技能 weekly-report") != 1 || !strings.Contains(first.Text, filepath.Join(skillDir, "SKILL.md")) {
		t.Fatalf("note in first message: %q", first.Text)
	}

	// 后续消息也能带；没装的技能拒绝。
	body, _ = json.Marshal(map[string]any{"message": "再写一版", "refs": map[string]any{"skills": []string{"weekly-report"}}})
	if rec = teamCall(t, handler, "POST", "/api/tasks/"+id+"/messages", string(body)); rec.Code != 202 {
		t.Fatalf("message: %d %s", rec.Code, rec.Body)
	}
	waitFor(t, "second turn", func() bool { return !s.taskActive(id) })
	body, _ = json.Marshal(map[string]any{"message": "x", "refs": map[string]any{"skills": []string{"nope"}}})
	if rec = teamCall(t, handler, "POST", "/api/tasks/"+id+"/messages", string(body)); rec.Code != 400 {
		t.Fatalf("missing skill: %d %s", rec.Code, rec.Body)
	}
}
