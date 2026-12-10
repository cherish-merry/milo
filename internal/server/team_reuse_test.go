package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
	"github.com/milo-dev/milo/internal/team"
)

// reuseAgent：负责人先派 a 给成员；a 交回后验收，再把 b 派给同一个成员；b 交回后收尾。
type reuseAgent struct {
	mu      sync.Mutex
	role    string
	reviews int
	member  []string // 成员每一轮收到的话
}

func (a *reuseAgent) Invoke(_ context.Context, req runner.AgentRequest) (runner.AgentResponse, error) {
	text := req.Instructions + "\n" + req.Prompt
	write := func(value any) {
		data, _ := json.Marshal(value)
		dir := req.TaskDirs[0]
		_ = os.MkdirAll(dir, 0700)
		_ = os.WriteFile(filepath.Join(dir, "task.json"), data, 0600)
	}
	done := map[string]any{"delivered": "做好了", "evidence": []map[string]string{{"kind": "command", "ref": "t", "summary": "ok"}}}
	switch {
	case !strings.Contains(req.Prompt, "【成员交代】") && (strings.Contains(req.Prompt, "群主交给你的说明") || strings.Contains(req.Prompt, "群主又交给你一件新的")):
		a.mu.Lock()
		a.member = append(a.member, req.Prompt)
		n := len(a.member)
		a.mu.Unlock()
		write(map[string]any{"plan": []any{map[string]any{"id": "m" + string(rune('0'+n)), "name": "做", "status": "completed", "depends_on": []string{}, "result": done}}})
		return runner.AgentResponse{Result: "做好了"}, nil
	case strings.Contains(text, "【成员交代】"):
		a.mu.Lock()
		a.reviews++
		n := a.reviews
		a.mu.Unlock()
		if n == 1 {
			write(map[string]any{"plan": []any{
				map[string]any{"id": "a", "name": "第一件", "status": "completed", "depends_on": []string{}, "delegate": map[string]any{"role": a.role, "brief": "做第一件"}, "result": done},
				map[string]any{"id": "b", "name": "第二件", "status": "in_progress", "depends_on": []string{"a"}, "delegate": map[string]any{"role": a.role, "brief": "做第二件"}},
			}})
			return runner.AgentResponse{Result: "第二件交给同一个人"}, nil
		}
		write(map[string]any{"plan": []any{
			map[string]any{"id": "a", "name": "第一件", "status": "completed", "depends_on": []string{}, "delegate": map[string]any{"role": a.role, "brief": "做第一件"}, "result": done},
			map[string]any{"id": "b", "name": "第二件", "status": "completed", "depends_on": []string{"a"}, "delegate": map[string]any{"role": a.role, "brief": "做第二件"}, "result": done},
		}})
		return runner.AgentResponse{Result: "都好了"}, nil
	case strings.Contains(req.Prompt, "清单还有"):
		// Milo 的「接着做」提醒：成员还在做，什么都不改。
		return runner.AgentResponse{Result: "等成员"}, nil
	case strings.Contains(text, "这个任务挂在群下"):
		write(map[string]any{"plan": []any{map[string]any{"id": "a", "name": "第一件", "status": "in_progress", "depends_on": []string{}, "delegate": map[string]any{"role": a.role, "brief": "做第一件"}}}})
		return runner.AgentResponse{Result: "派出去了"}, nil
	}
	return runner.AgentResponse{Result: "?"}, nil
}

// 同一个成员先后接两件活：第二件接着它原来那段对话做，不再新开子任务；第一件仍显示做完了。
func TestSameMemberReusesSession(t *testing.T) {
	base := t.TempDir()
	agent := &reuseAgent{}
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
	rec := teamCall(t, handler, "POST", "/api/roles", `{"name":"开发","job":"写代码","binding":{"runtime":"codex","model":"","effort":""},"avatar":{"glyph":"码","color":"c3"}}`)
	var created struct {
		Role team.Role `json:"role"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	agent.role = created.Role.ID
	rec = teamCall(t, handler, "POST", "/api/groups", `{"name":"小队","owner":{"runtime":"claude-code"},"members":["`+created.Role.ID+`"]}`)
	var group struct {
		Group team.Group `json:"group"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &group)
	rec = teamCall(t, handler, "POST", "/api/groups/"+group.Group.ID+"/tasks", `{"goal":"做两件事"}`)
	var opened struct {
		Task struct {
			ID string `json:"id"`
		} `json:"task"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &opened)
	defer func() {
		if t.Failed() {
			all, _ := s.Store.ListTasks()
			for _, item := range all {
				t.Logf("task %s parent=%v status=%s plan=%d", clipRunes(item.Goal, 20), item.Parent, item.Status, len(item.Plan))
				for _, e := range item.Events {
					if e.Kind != "progress" {
						t.Logf("   %s %q", e.Kind, clipRunes(e.Text, 140))
					}
				}
			}
			for k, v := range s.readDelegations(opened.Task.ID) {
				t.Logf("delegation %s -> %s %s", k, v.TaskID, v.State)
			}
		}
	}()
	waitFor(t, "both items done", func() bool {
		current, _ := s.Store.LoadTask(opened.Task.ID)
		if current == nil || len(current.Plan) != 2 {
			return false
		}
		return current.Plan[0].Status == "completed" && current.Plan[1].Status == "completed" && s.ActiveTaskCount() == 0
	})
	items := s.readDelegations(opened.Task.ID)
	if items["a"].TaskID == "" || items["a"].TaskID != items["b"].TaskID {
		t.Fatalf("第二件应接着同一个子任务做：a=%q b=%q", items["a"].TaskID, items["b"].TaskID)
	}
	all, _ := s.Store.ListTasks()
	children := 0
	for _, item := range all {
		if item.Parent != nil && item.Parent.TaskID == opened.Task.ID {
			children++
			if item.Parent.NodeID != "b" {
				t.Fatalf("子任务应改挂到第二件上，实际 %q", item.Parent.NodeID)
			}
		}
	}
	if children != 1 {
		t.Fatalf("应只有 1 个成员子任务，实际 %d", children)
	}
	agent.mu.Lock()
	defer agent.mu.Unlock()
	if len(agent.member) != 2 || !strings.Contains(agent.member[1], "群主又交给你一件新的") {
		t.Fatalf("成员第二轮应收到「又交给你一件新的」：%q", agent.member)
	}
	view := s.projectDelegations(*mustLoad(t, s, opened.Task.ID))
	for _, node := range view.Plan {
		if node.ID == "a" && (node.Delegation == nil || node.Delegation.State != "finished") {
			t.Fatalf("第一件应仍显示做完了：%+v", node.Delegation)
		}
	}
}

func mustLoad(t *testing.T, s *Service, id string) *task.Task {
	t.Helper()
	current, err := s.Store.LoadTask(id)
	if err != nil {
		t.Fatal(err)
	}
	return current
}
