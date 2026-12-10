package server

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/task"
	"github.com/milo-dev/milo/internal/team"
)

// 群里一句话直接开出任务：不经过群聊里的群主，任务的负责人自己派活、验收；群的记录本里有这张任务卡片。
func TestGroupOpensTaskDirectly(t *testing.T) {
	base := t.TempDir()
	agent := &teamAgent{}
	s := New(base, base)
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		providers := task.TaskProviders{}
		for _, id := range []string{task.LegacyTaskRuntime, "codex"} {
			providers[id] = task.TaskProvider{Info: task.RuntimeInfo{ID: id, Installed: true, Available: true, TaskCapable: true}, Agent: agent}
		}
		return providers
	}
	handler := s.Handler()
	t.Cleanup(func() {
		waitFor(t, "all turns to finish", func() bool { return s.ActiveTaskCount() == 0 })
		time.Sleep(1500 * time.Millisecond)
	})
	rec := teamCall(t, handler, "POST", "/api/roles", `{"name":"代码助手","job":"写代码","binding":{"runtime":"codex","model":"","effort":""},"avatar":{"glyph":"","color":"c2"}}`)
	var created struct {
		Role team.Role `json:"role"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	agent.role = created.Role.ID
	rec = teamCall(t, handler, "POST", "/api/groups", `{"name":"周会小网页","owner":{"runtime":"claude-code"},"members":["`+created.Role.ID+`"]}`)
	if rec.Code != 201 {
		t.Fatalf("create group: %d %s", rec.Code, rec.Body)
	}
	var group struct {
		Group team.Group `json:"group"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &group)

	if rec = teamCall(t, handler, "POST", "/api/groups/"+group.Group.ID+"/tasks", `{"goal":"  "}`); rec.Code != 400 {
		t.Fatalf("empty goal should be rejected: %d %s", rec.Code, rec.Body)
	}
	rec = teamCall(t, handler, "POST", "/api/groups/"+group.Group.ID+"/tasks", `{"goal":"帮我做个网页"}`)
	if rec.Code != 201 {
		t.Fatalf("open task: %d %s", rec.Code, rec.Body)
	}
	var opened struct {
		Task struct {
			ID      string `json:"id"`
			GroupID string `json:"group_id"`
		} `json:"task"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &opened)
	if opened.Task.ID == "" {
		t.Fatalf("no task in response: %s", rec.Body)
	}
	opening, err := s.Store.LoadTask(opened.Task.ID)
	if err != nil || opening.GroupID != group.Group.ID || opening.ChatOnly() || opening.Parent != nil {
		t.Fatalf("opened task: %v %+v", err, opening)
	}
	// 负责人派活、成员交回、负责人验收，一路走完。
	waitFor(t, "task completes through its lead", func() bool {
		current, _ := s.Store.LoadTask(opened.Task.ID)
		return current != nil && len(current.Plan) == 1 && current.Plan[0].Status == "completed" && s.ActiveTaskCount() == 0
	})
	chat, _ := s.Store.LoadTask(group.Group.ChatTask)
	cards := 0
	for _, event := range chat.Events {
		switch {
		case event.Kind == "group_task" && event.Origin != nil && event.Origin.ID == opened.Task.ID:
			cards++
		case event.Kind == "user" || event.Kind == "assistant":
			t.Fatalf("群聊里的群主不该再有一轮：%s %q", event.Kind, event.Text)
		}
	}
	if cards != 1 {
		t.Fatalf("记录本里应有一张任务卡片，实际 %d", cards)
	}
	agent.mu.Lock()
	defer agent.mu.Unlock()
	lead, member := false, false
	for _, prompt := range agent.prompts {
		if strings.Contains(prompt, "你是这个群的群主") {
			t.Fatal("群聊里的群主被叫起来了")
		}
		lead = lead || strings.Contains(prompt, "这个任务挂在群下")
		member = member || strings.Contains(prompt, "群主交给你的说明")
	}
	if !lead || !member {
		t.Fatalf("负责人和成员都该跑过：lead=%v member=%v", lead, member)
	}
}
