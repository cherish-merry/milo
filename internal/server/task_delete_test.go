package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/task"
	"github.com/milo-dev/milo/internal/team"
)

// 删掉群下的一件任务：它和派给成员的子任务一起消失，群聊和群本身还在。
func TestDeleteGroupTaskRemovesChildren(t *testing.T) {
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
		// 最后那一轮收尾时还会往任务目录里写几笔（灰字、历史），等它写完再让临时目录被清掉。
		time.Sleep(1500 * time.Millisecond)
	})
	rec := teamCall(t, handler, "POST", "/api/roles", `{"name":"代码助手","job":"写代码","binding":{"runtime":"codex","model":"","effort":""},"avatar":{"glyph":"","color":"c2"},"skills_off":["modao"," radii-design ","modao"]}`)
	if rec.Code != 200 {
		t.Fatalf("create role: %d %s", rec.Code, rec.Body)
	}
	var created struct {
		Role team.Role `json:"role"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	agent.role = created.Role.ID
	rec = teamCall(t, handler, "POST", "/api/groups", `{"name":"清理用的群","owner":{"runtime":"claude-code"},"members":["`+created.Role.ID+`"]}`)
	if rec.Code != 201 {
		t.Fatalf("create group: %d %s", rec.Code, rec.Body)
	}
	var group struct {
		Group team.Group `json:"group"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &group)
	chatID := group.Group.ChatTask
	if rec = teamCall(t, handler, "POST", "/api/tasks/"+chatID+"/messages", `{"message":"帮我做个网页"}`); rec.Code >= 300 {
		t.Fatalf("message: %d %s", rec.Code, rec.Body)
	}
	var parent *task.Task
	var childID string
	waitFor(t, "group task and member child", func() bool {
		all, _ := s.Store.ListTaskSummaries()
		parent, childID = nil, ""
		for i := range all {
			if all[i].Parent != nil {
				childID = all[i].ID
			} else if all[i].GroupID == group.Group.ID && !all[i].ChatOnly() {
				parent = &all[i]
			}
		}
		return parent != nil && childID != ""
	})
	waitFor(t, "turns to finish", func() bool { return s.ActiveTaskCount() == 0 })
	// 角色取消勾选的技能随成员那一轮带给运行时（去重、去空格），群主那几轮不受影响。
	// 子任务建好到它真正开跑之间有个空当，那时「没有任务在跑」也成立，所以先等成员那一轮来过。
	waitFor(t, "the member's turn", func() bool {
		agent.mu.Lock()
		defer agent.mu.Unlock()
		return len(agent.memberSkillsOff) > 0
	})
	waitFor(t, "turns to finish", func() bool { return s.ActiveTaskCount() == 0 })
	agent.mu.Lock()
	off := strings.Join(agent.memberSkillsOff, ",")
	agent.mu.Unlock()
	if off != "modao,radii-design" || strings.Join(created.Role.SkillsOff, ",") != "modao,radii-design" {
		t.Fatalf("member skills off = %q, role = %q", off, created.Role.SkillsOff)
	}
	name := parent.Name
	if name == "" {
		name = parent.Goal
	}
	before, _ := s.Store.LoadTask(chatID)
	oldSession := before.Session
	if oldSession == "" {
		t.Fatal("the group chat should have a session before the delete")
	}
	body, _ := json.Marshal(map[string]string{"action": "delete", "name": name})
	rec = teamCall(t, handler, "POST", "/api/tasks/"+parent.ID+"/manage", string(body))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"deleted":true`) || !strings.Contains(rec.Body.String(), `"children":1`) {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	for _, id := range []string{parent.ID, childID} {
		if _, err := s.Store.LoadTask(id); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("task %s must be gone: %v", id, err)
		}
	}
	if _, err := s.Store.LoadTask(chatID); err != nil {
		t.Fatalf("the group chat must stay: %v", err)
	}
	if rec = teamCall(t, handler, "GET", "/api/tasks/"+chatID, ""); rec.Code != 200 {
		t.Fatalf("group chat must still open: %d %s", rec.Code, rec.Body)
	}
	// 群聊里不留这件任务的任何内容：当时那句话、群主的回复、任务卡片都没有了，序号从 1 连续。
	chat, err := s.Store.LoadTask(chatID)
	if err != nil {
		t.Fatal(err)
	}
	for i, event := range chat.Events {
		if event.Seq != i+1 {
			t.Fatalf("seq must stay continuous: %d at %d", event.Seq, i)
		}
		if event.Kind == "group_task" || event.Kind == "user" || strings.Contains(event.Text, "帮我做个网页") || event.Origin != nil && (event.Origin.ID == parent.ID || event.Origin.Topic == parent.ID) {
			t.Fatalf("leftover in the group chat: %+v", event)
		}
	}
	// 群主也忘掉它：原来的模型会话丢掉，history.md 里翻不到，下一轮收到的内容里没有当时那句话。
	if chat.Session != "" {
		t.Fatalf("the owner's session must be dropped after the prune: %q", chat.Session)
	}
	if dir, dirErr := s.Store.TaskFilesDir(chat); dirErr == nil {
		if history, _ := os.ReadFile(filepath.Join(dir, "history.md")); strings.Contains(string(history), "帮我做个网页") {
			t.Fatalf("history.md still has the deleted task: %s", history)
		}
	}
	agent.mu.Lock()
	seen := len(agent.prompts)
	agent.mu.Unlock()
	if rec = teamCall(t, handler, "POST", "/api/tasks/"+chatID+"/messages", `{"message":"今天先到这"}`); rec.Code >= 300 {
		t.Fatalf("message after delete: %d %s", rec.Code, rec.Body)
	}
	waitFor(t, "the owner to answer", func() bool {
		agent.mu.Lock()
		defer agent.mu.Unlock()
		return len(agent.prompts) > seen
	})
	waitFor(t, "turns to finish", func() bool { return s.ActiveTaskCount() == 0 })
	agent.mu.Lock()
	later := strings.Join(agent.prompts[seen:], "\n")
	agent.mu.Unlock()
	if !strings.Contains(later, "今天先到这") || strings.Contains(later, "帮我做个网页") || strings.Contains(later, parent.ID[:8]) {
		t.Fatalf("the owner must not see the deleted task any more: %s", later)
	}
	if again, _ := s.Store.LoadTask(chatID); again == nil || again.Session == "" || again.Session == oldSession {
		t.Fatalf("the owner must answer in a fresh session")
	}
	// 界面还拿着删之前的条数来续取：整份重发，而不是给一段接不上的增量。
	rec = teamCall(t, handler, "GET", "/api/tasks/"+chatID+"?since_seq=999&plan_revision=x", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"events_from":0`) {
		t.Fatalf("stale cursor must get a full reload: %d %s", rec.Code, rec.Body)
	}
}
