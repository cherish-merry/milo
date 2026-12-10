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

// memberAskAgent：成员做到一半提问并等答案；群主收到【成员提问】后按 mode 处理：answer 直接答、silent 不理、ask 去问用户。
type memberAskAgent struct {
	mu         sync.Mutex
	role, mode string
	secret     bool
	asked      []string // 群主收到的成员提问
	got        []string // 成员拿到的答案
	ownerGot   []string // 群主提问拿到的答案
}

func (a *memberAskAgent) Invoke(ctx context.Context, req runner.AgentRequest) (runner.AgentResponse, error) {
	text := req.Instructions + "\n" + req.Prompt
	path := filepath.Join(req.TaskDirs[0], "task.json")
	write := func(value any) {
		data, _ := json.Marshal(value)
		_ = os.MkdirAll(req.TaskDirs[0], 0700)
		_ = os.WriteFile(path, data, 0600)
	}
	node := map[string]any{"id": "page", "name": "写页面", "status": "in_progress", "depends_on": []string{}, "delegate": map[string]any{"role": a.role, "brief": "写一个页面"}}
	record := func(list *[]string, value string) { a.mu.Lock(); *list = append(*list, value); a.mu.Unlock() }
	evidence := []map[string]string{{"kind": "command", "ref": "test", "summary": "ok"}}
	switch {
	case strings.Contains(text, "群主交给你的说明"):
		answer, _ := req.QuestionHandler(ctx, runner.ProviderQuestion{RequestID: "m1", Questions: []runner.QuestionItem{{ID: "k", Question: "原话：用哪种鉴权中间件？", Secret: a.secret, AllowOther: true, Options: []runner.QuestionOption{{Label: "沿用", Description: "不改现有登录"}, {Label: "重写"}}}}})
		record(&a.got, strings.Join(answer.Answers["k"], "、"))
		write(map[string]any{"plan": []any{map[string]any{"id": "s1", "name": "写页面", "status": "completed", "depends_on": []string{}, "result": map[string]any{"delivered": "好了", "evidence": evidence}}}})
		return runner.AgentResponse{Result: "好了"}, nil
	case strings.Contains(req.Prompt, "【成员交代】"):
		node["status"], node["result"] = "completed", map[string]any{"delivered": "验收了", "evidence": evidence}
		write(map[string]any{"plan": []any{node}})
		return runner.AgentResponse{Result: "验收完成"}, nil
	case strings.Contains(req.Prompt, "【成员提问】"):
		record(&a.asked, req.Prompt)
		switch a.mode {
		case "answer":
			write(map[string]any{"plan": []any{node}, "messages": []any{map[string]any{"node": "page", "text": "沿用"}}})
		case "ask":
			answer, _ := req.QuestionHandler(ctx, runner.ProviderQuestion{RequestID: "o1", Questions: []runner.QuestionItem{{ID: "o", Question: "登录方式要不要改？", AllowOther: true, Options: []runner.QuestionOption{{Label: "不改"}, {Label: "改"}}}}})
			record(&a.ownerGot, strings.Join(answer.Answers["o"], "、"))
		}
		return runner.AgentResponse{Result: "嗯"}, nil
	case strings.Contains(text, "这个任务挂在群下"):
		write(map[string]any{"plan": []any{node}})
		return runner.AgentResponse{Result: "交给成员了"}, nil
	case strings.Contains(text, "你是这个群的群主"):
		write(map[string]any{"task": map[string]any{"goal": "做一个网页"}})
		return runner.AgentResponse{Result: "开了任务"}, nil
	}
	return runner.AgentResponse{Result: "?"}, nil
}

func (a *memberAskAgent) read(list *[]string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), *list...)
}

// 成员提问只由群主问用户一次（用户 12-07）：群主处理期间看不到原话；用户直接答了成员，群主不再问；漏答先再叫一次，再交给用户。
func TestMemberQuestionGoesThroughOwnerOnce(t *testing.T) {
	for _, mode := range []string{"answer", "silent", "ask", "secret"} {
		t.Run(mode, func(t *testing.T) {
			base := t.TempDir()
			agent := &memberAskAgent{mode: mode, secret: mode == "secret"}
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
				time.Sleep(400 * time.Millisecond)
			})
			var role struct {
				Role team.Role `json:"role"`
			}
			_ = json.Unmarshal(teamCall(t, handler, "POST", "/api/roles", `{"name":"代码助手","job":"写代码","binding":{"runtime":"codex"},"avatar":{"color":"c2"}}`).Body.Bytes(), &role)
			agent.role = role.Role.ID
			var group struct {
				Group team.Group `json:"group"`
			}
			_ = json.Unmarshal(teamCall(t, handler, "POST", "/api/groups", `{"name":"群","owner":{"runtime":"claude-code"},"members":["`+agent.role+`"]}`).Body.Bytes(), &group)
			if rec := teamCall(t, handler, "POST", "/api/tasks/"+group.Group.ChatTask+"/messages", `{"message":"帮我做个网页"}`); rec.Code >= 300 {
				t.Fatalf("message: %d %s", rec.Code, rec.Body)
			}
			var parentID, childID string
			waitFor(t, "member started", func() bool {
				for _, item := range s.groupTaskSummaries(group.Group.ID) {
					parentID = item.ID
					childID = s.readDelegations(item.ID)["page"].TaskID
				}
				return childID != ""
			})
			// raw 是任务页收件箱里用户看得到的成员提问。
			raw := func() *inboxItem {
				parent, _ := s.Store.LoadTask(parentID)
				for _, item := range s.inbox(parent) {
					if item.Question != nil && item.Via != "owner" {
						return &item
					}
				}
				return nil
			}
			answerMember := func() {
				question := s.questionList(childID)[0]
				if rec := teamCall(t, handler, "POST", "/api/tasks/"+childID+"/questions/"+question.ID+"/answer", `{"answers":{"k":["重写"]}}`); rec.Code != 200 {
					t.Fatalf("answer member: %d %s", rec.Code, rec.Body)
				}
			}
			memberGot := func(want string) {
				t.Helper()
				waitFor(t, "member's answer", func() bool { return len(agent.read(&agent.got)) == 1 })
				if got := agent.read(&agent.got); got[0] != want {
					t.Fatalf("member got %q, want %q", got[0], want)
				}
			}
			switch mode {
			case "answer":
				memberGot("沿用")
				asked := agent.read(&agent.asked)
				if len(asked) != 1 || !strings.Contains(asked[0], "选项「沿用」：不改现有登录") {
					t.Fatalf("owner should get the question once, with option descriptions: %q", asked)
				}
			case "silent":
				waitFor(t, "raw question released to the user", func() bool { return raw() != nil })
				if asked := agent.read(&agent.asked); len(asked) != 2 || !strings.Contains(asked[1], "上一轮没有答它") {
					t.Fatalf("owner should be reminded once before the user is asked: %q", asked)
				}
				answerMember()
				memberGot("重写")
			case "ask":
				waitFor(t, "owner's own question", func() bool { return len(s.questionList(parentID)) == 1 })
				if item := raw(); item != nil {
					t.Fatalf("member's words reached the user while the owner is asking: %+v", item)
				}
				if names := s.waitingMembers(parentID); len(names) != 0 {
					t.Fatalf("member shown as waiting for the user: %v", names)
				}
				// 用户在成员页面直接答了：群主开着的提问跟着结束，不再问第二遍。
				answerMember()
				memberGot("重写")
				waitFor(t, "owner's question closed", func() bool { return len(agent.read(&agent.ownerGot)) == 1 })
				if got := agent.read(&agent.ownerGot)[0]; !strings.Contains(got, "【成员提问已答】") || !strings.Contains(got, "重写") {
					t.Fatalf("owner got %q", got)
				}
			case "secret":
				waitFor(t, "secret question shown to the user", func() bool { return raw() != nil })
				if asked := agent.read(&agent.asked); len(asked) != 0 {
					t.Fatalf("secret question went through the owner: %q", asked)
				}
				answerMember()
				memberGot("重写")
			}
		})
	}
}
