package server

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// replyingAgent 每轮按顺序给出一条答复，并记下每轮收到的消息。
type replyingAgent struct {
	mu      sync.Mutex
	replies []string
	prompts []string
}

func (a *replyingAgent) Invoke(_ context.Context, r runner.AgentRequest) (runner.AgentResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	reply := "好的。"
	if n := len(a.prompts); n < len(a.replies) {
		reply = a.replies[n]
	}
	a.prompts = append(a.prompts, r.Prompt)
	return runner.AgentResponse{Result: reply, SessionID: "11111111-1111-4111-8111-111111111111"}, nil
}

func autoContinueTask(t *testing.T, s *Service, mutate func(fields map[string]json.RawMessage)) *task.Task {
	t.Helper()
	created, err := s.Store.CreateTaskInWorkspace("打包客户端", task.LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Store.TaskEvent(created, task.AutonomousEvent{Kind: "user", Text: "打包客户端"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Store.EditTaskDocument(created, func(fields map[string]json.RawMessage) error {
		fields["plan"] = json.RawMessage(`[{"id":"build","name":"打出安装包","status":"in_progress","depends_on":[]},{"id":"check","name":"验收安装包","status":"pending","depends_on":["build"]}]`)
		if mutate != nil {
			mutate(fields)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return created
}

func runAutoContinue(t *testing.T, s *Service, id string, agent *replyingAgent) *task.Task {
	t.Helper()
	rt := task.TaskRuntime{Prompts: s.runtimePrompts(), Store: s.Store, Agent: agent, Locale: "zh-CN"}
	if err := s.runTask(context.Background(), rt, id); err != nil {
		t.Fatal(err)
	}
	latest, err := s.Store.LoadTask(id)
	if err != nil {
		t.Fatal(err)
	}
	return latest
}

func TestUnfinishedChecklistGetsOneAutomaticContinue(t *testing.T) {
	s := New(t.TempDir(), t.TempDir())
	created := autoContinueTask(t, s, nil)
	agent := &replyingAgent{replies: []string{"已经重新开始编译。", "编译还在跑。"}}
	latest := runAutoContinue(t, s, created.ID, agent)

	if len(agent.prompts) != 2 {
		t.Fatalf("expected exactly one automatic continue (2 turns), got %d", len(agent.prompts))
	}
	if !strings.Contains(agent.prompts[1], "清单还有 2 项没完成") {
		t.Fatalf("the second turn should carry the reminder: %q", agent.prompts[1])
	}
	reminders := 0
	for _, event := range latest.Events {
		if event.Kind == "user" && event.Origin != nil && event.Origin.Kind == "system" && event.Origin.Trigger == autoContinueTrigger {
			reminders++
			if event.Origin.Title != "Milo 提醒" {
				t.Fatalf("reminder should be labelled as Milo: %+v", event.Origin)
			}
		}
	}
	if reminders != 1 || latest.Status != "paused" {
		t.Fatalf("reminders = %d, status = %s", reminders, latest.Status)
	}
}

func TestNoAutomaticContinueWhenWaitingOnUser(t *testing.T) {
	cases := map[string]struct {
		reply  string
		mutate func(map[string]json.RawMessage)
	}{
		"reply asks a question": {reply: "要不要两层一起做？"},
		"watch is set": {reply: "编译在后台跑，已挂定时检查。", mutate: func(f map[string]json.RawMessage) {
			f["watch"] = json.RawMessage(`{"title":"编译完成后汇报","check":"test -f out.dmg && echo done","every_minutes":5}`)
		}},
		"item blocked on user": {reply: "需要你授权。", mutate: func(f map[string]json.RawMessage) {
			f["plan"] = json.RawMessage(`[{"id":"build","name":"打出安装包","status":"blocked","depends_on":[]},{"id":"check","name":"验收安装包","status":"pending","depends_on":["build"]}]`)
		}},
		"plan finished": {reply: "做完了。", mutate: func(f map[string]json.RawMessage) {
			f["plan"] = json.RawMessage(`[{"id":"build","name":"打出安装包","status":"completed","depends_on":[]}]`)
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := New(t.TempDir(), t.TempDir())
			created := autoContinueTask(t, s, c.mutate)
			agent := &replyingAgent{replies: []string{c.reply}}
			runAutoContinue(t, s, created.ID, agent)
			if len(agent.prompts) != 1 {
				t.Fatalf("should stop after one turn, got %d", len(agent.prompts))
			}
		})
	}
}
