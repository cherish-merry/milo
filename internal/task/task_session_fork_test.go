package task

import (
	"context"
	"testing"

	"github.com/milo-dev/milo/internal/runner"
)

// forkingAgent 在续聊时报告原会话被占用、已在分出的新会话里完成这一轮。
type forkingAgent struct {
	recordingAgent
	fork    string
	resumed []string
}

func (a *forkingAgent) Invoke(ctx context.Context, r runner.AgentRequest) (runner.AgentResponse, error) {
	response, err := a.recordingAgent.Invoke(ctx, r)
	if r.Resume {
		a.resumed = append(a.resumed, r.SessionID)
		if a.fork != "" {
			response.SessionID, response.ForkedFrom = a.fork, r.SessionID
			a.fork = ""
		}
	}
	return response, err
}

// 会话被占用而分出新会话时，任务改绑新会话，下一轮接着它，之前的消息不重发。
func TestTaskFollowsForkedSession(t *testing.T) {
	brief := ""
	h := newTurnHarness(t, &brief)
	const fork = "22222222-2222-4222-8222-222222222222"
	agent := &forkingAgent{}
	h.rt.Agent = agent
	say := func(text string) string {
		t.Helper()
		current, err := h.store.LoadTask(h.id)
		if err != nil {
			t.Fatal(err)
		}
		if err = h.store.TaskEvent(current, AutonomousEvent{Kind: "user", Text: text}); err != nil {
			t.Fatal(err)
		}
		if err = h.rt.Execute(context.Background(), h.id); err != nil {
			t.Fatal(err)
		}
		return agent.prompts[len(agent.prompts)-1]
	}
	say("第一句")
	agent.fork = fork
	say("第二句")
	current, err := h.store.LoadTask(h.id)
	if err != nil || current.Session != fork {
		t.Fatalf("session = %q, %v", current.Session, err)
	}
	if got := say("第三句"); got != "第三句" || agent.resumed[len(agent.resumed)-1] != fork {
		t.Fatalf("next turn: prompt %q, resumed %v", got, agent.resumed)
	}
}
