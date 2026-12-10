package task

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/runner"
)

// recordingAgent 记下每轮收到的请求和会话级说明；plan 非空时像真实 Agent 一样把计划写进 task.json。
type recordingAgent struct {
	prompts      []string
	instructions []string
	efforts      []string
	plan         []map[string]any
	// usage 是这一轮要上报的上下文用量事件。
	usage []runner.AgentProgress
	// files 是这一轮要写进工作目录的文件（相对路径 → 内容）。
	files map[string]string
}

func (a *recordingAgent) Invoke(_ context.Context, r runner.AgentRequest) (runner.AgentResponse, error) {
	a.prompts = append(a.prompts, r.Prompt)
	a.instructions = append(a.instructions, r.Instructions)
	a.efforts = append(a.efforts, r.Effort)
	for _, progress := range a.usage {
		r.Observe(progress)
	}
	for name, content := range a.files {
		if err := os.WriteFile(filepath.Join(r.Workspace, name), []byte(content), 0o600); err != nil {
			return runner.AgentResponse{}, err
		}
	}
	if a.plan != nil {
		path := filepath.Join(r.TaskDirs[0], "task.json")
		data, err := os.ReadFile(path)
		if err != nil {
			return runner.AgentResponse{}, err
		}
		var doc map[string]any
		if err = json.Unmarshal(data, &doc); err != nil {
			return runner.AgentResponse{}, err
		}
		doc["plan"] = a.plan
		data, _ = json.Marshal(doc)
		if err = os.WriteFile(path, data, 0o600); err != nil {
			return runner.AgentResponse{}, err
		}
		a.plan = nil
	}
	return runner.AgentResponse{SessionID: r.SessionID, Result: "好的"}, nil
}

type turnHarness struct {
	t     *testing.T
	store *Store
	id    string
	agent *recordingAgent
	rt    TaskRuntime
}

func newTurnHarness(t *testing.T, brief *string) *turnHarness {
	store := NewStore(t.TempDir())
	task, err := store.CreateTaskInWorkspace("整理周报", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	agent := &recordingAgent{}
	return &turnHarness{t: t, store: store, id: task.ID, agent: agent, rt: TaskRuntime{Store: store, Agent: agent, ConnectorBrief: func(context.Context) string { return *brief }}}
}

func (h *turnHarness) send(event AutonomousEvent) string {
	h.t.Helper()
	current, err := h.store.LoadTask(h.id)
	if err != nil {
		h.t.Fatal(err)
	}
	if err = h.store.TaskEvent(current, event); err != nil {
		h.t.Fatal(err)
	}
	if err = h.rt.Execute(context.Background(), h.id); err != nil {
		h.t.Fatal(err)
	}
	return h.agent.prompts[len(h.agent.prompts)-1]
}

func (h *turnHarness) say(text string) string {
	h.t.Helper()
	return h.send(AutonomousEvent{Kind: "user", Text: text})
}

func TestTurnsCarryRulesOnceAndFactsEveryTurn(t *testing.T) {
	brief := "# 已连接的平台\n\n- 飞书：已连接"
	h := newTurnHarness(t, &brief)

	// 新会话：规则全部在会话级说明里，消息只有用户的原话。
	if first := h.say("先看看上周的数据"); first != "先看看上周的数据" {
		t.Fatalf("first turn should carry only the request:\n%s", first)
	}
	instructions := h.agent.instructions[0]
	for _, want := range []string{"# Milo 会话规则", "## 清单", "## 执行", "## task.json", "「自动化运行」", "# 已连接的平台"} {
		if !strings.Contains(instructions, want) {
			t.Fatalf("session instructions are missing %q", want)
		}
	}

	if second := h.say("有几个异常值？"); second != "有几个异常值？" {
		t.Fatalf("second turn should carry only the request:\n%s", second)
	}
	if h.agent.instructions[1] != instructions {
		t.Fatal("session instructions should stay the same while nothing changes")
	}

	// Agent 在这一轮提出计划；它自己写的计划下一轮不必再告诉它。
	h.agent.plan = []map[string]any{{"id": "a", "name": "周报初稿", "event": "周报", "status": "proposed"}, {"id": "b", "name": "发到群里", "event": "周报", "status": "proposed"}}
	h.say("帮我写周报")
	if third := h.say("计划里第二步是做什么？"); third != "计划里第二步是做什么？" {
		t.Fatalf("unchanged plan should not be repeated:\n%s", third)
	}

	// 用户在两轮之间改了计划相关的事实（第一个成果改成了等待用户）：附上状态和摘要。
	current, err := h.store.LoadTask(h.id)
	if err != nil {
		t.Fatal(err)
	}
	current.Plan[0].Status = NodeBlocked
	if err = h.store.SaveTask(current); err != nil {
		t.Fatal(err)
	}
	fourth := h.say("进展如何？")
	if !strings.HasPrefix(fourth, "# 本轮任务状态\n\n") || !strings.Contains(fourth, "- `a` 周报初稿：blocked（周报）") || !strings.HasSuffix(fourth, "## 当前请求\n\n进展如何？") {
		t.Fatalf("fourth turn should carry the changed plan:\n%s", fourth)
	}

	// 连接说明在会话中途变化：这一轮补发，之后不再重复。
	brief = "# 已连接的平台\n\n- 飞书（账号：小明）：已连接"
	if fifth := h.say("好"); !strings.Contains(fifth, "账号：小明") {
		t.Fatalf("changed connector brief was not sent:\n%s", fifth)
	}
	if sixth := h.say("继续"); sixth != "继续" {
		t.Fatalf("connector brief repeated:\n%s", sixth)
	}

	// 自动化运行的规则在会话规则里，运行时只带这次运行的事实。
	run := AutonomousEvent{Kind: "scheduled", Text: "汇总今天的数据", Time: time.Now(), Origin: &EventOrigin{Kind: "automation", ID: "auto", Title: "日报"}}
	if firstRun := h.send(run); !strings.HasPrefix(firstRun, "（自动化运行：「日报」") || !strings.HasSuffix(firstRun, "汇总今天的数据") {
		t.Fatalf("automation runs carry only facts:\n%s", firstRun)
	}
}

func TestOldSessionReceivesUpdatedRulesOnce(t *testing.T) {
	brief := ""
	h := newTurnHarness(t, &brief)
	h.say("你好")
	// 模拟升级前开始的会话：会话没变，但没有记录当时收到的规则版本。
	current, err := h.store.LoadTask(h.id)
	if err != nil {
		t.Fatal(err)
	}
	current.ContextDelivery.Sent = nil
	if err = h.store.SaveTask(current); err != nil {
		t.Fatal(err)
	}
	updated := h.say("继续")
	if !strings.HasPrefix(updated, "# Milo 任务规则（已更新）") || !strings.Contains(updated, "# Milo 会话规则") || !strings.HasSuffix(updated, "## 当前请求\n\n继续") {
		t.Fatalf("old session should get the rules once:\n%s", updated)
	}
	if again := h.say("再继续"); again != "再继续" {
		t.Fatalf("rules repeated:\n%s", again)
	}
}

func TestTurnPassesEffortAndRecordsContext(t *testing.T) {
	brief := ""
	h := newTurnHarness(t, &brief)
	current, err := h.store.LoadTask(h.id)
	if err != nil {
		t.Fatal(err)
	}
	current.Effort = "xhigh"
	if err = h.store.SaveTask(current); err != nil {
		t.Fatal(err)
	}
	h.agent.usage = []runner.AgentProgress{{Kind: "context", ContextUsed: 1200}, {Kind: "context", ContextUsed: 3400, ContextWindow: 1000000}}
	h.say("你好")
	got, err := h.store.LoadTask(h.id)
	if err != nil {
		t.Fatal(err)
	}
	if h.agent.efforts[0] != "xhigh" || got.Context == nil || *got.Context != (TaskContextUsage{Used: 3400, Window: 1000000}) {
		t.Fatalf("effort = %q, context = %+v", h.agent.efforts[0], got.Context)
	}
	for _, event := range got.Events {
		if event.Progress != nil && event.Progress.Kind == "context" {
			t.Fatal("context usage must not become a progress event")
		}
	}
	// 只报了用量的轮次沿用已知的窗口。
	h.agent.usage = []runner.AgentProgress{{Kind: "context", ContextUsed: 5000}}
	h.say("继续")
	if got, _ = h.store.LoadTask(h.id); got.Context == nil || *got.Context != (TaskContextUsage{Used: 5000, Window: 1000000}) {
		t.Fatalf("context = %+v", got.Context)
	}
}

// steeringAgent 模拟支持追加消息的运行器：第一轮执行中用户发来两条消息，这一轮结束前 Agent 只读到第一条。
type steeringAgent struct {
	inbox   *TaskInbox
	prompts []string
	inputs  []runner.TurnInput
}

func (a *steeringAgent) Invoke(_ context.Context, r runner.AgentRequest) (runner.AgentResponse, error) {
	a.prompts = append(a.prompts, r.Prompt)
	response := runner.AgentResponse{SessionID: r.SessionID, Result: "好的"}
	if len(a.prompts) > 1 {
		return response, nil
	}
	r.Inbox.Open(func(input runner.TurnInput) error {
		a.inputs = append(a.inputs, input)
		// 第一条在送达时就被读到（回显先于消息记进对话），要补记成已读。
		if len(a.inputs) == 1 {
			r.Inbox.Read(input.ID)
		}
		return nil
	})
	for _, text := range []string{"顺便加上同比", "再加一张图"} {
		if err := a.inbox.Deliver(AutonomousEvent{Text: text}, nil); err != nil {
			return response, err
		}
	}
	r.Inbox.Close()
	if err := a.inbox.Deliver(AutonomousEvent{Text: "太晚了"}, nil); err != runner.ErrTurnNotSteerable {
		return response, fmt.Errorf("a closed turn accepted a message: %v", err)
	}
	response.Unconsumed = []string{a.inputs[1].ID}
	return response, nil
}

func TestSteeredMessagesJoinTheRunningTurn(t *testing.T) {
	store := NewStore(t.TempDir())
	created, err := store.CreateTaskInWorkspace("整理周报", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	inbox := &TaskInbox{}
	agent := &steeringAgent{inbox: inbox}
	rt := TaskRuntime{Store: store, Agent: agent, Inbox: inbox}
	current, _ := store.LoadTask(created.ID)
	if err = store.TaskEvent(current, AutonomousEvent{Kind: "user", Text: "写周报"}); err != nil {
		t.Fatal(err)
	}
	if err = rt.Execute(context.Background(), created.ID); err != nil {
		t.Fatal(err)
	}
	if len(agent.inputs) != 2 || agent.inputs[0].Text != "顺便加上同比" || agent.prompts[0] != "写周报" {
		t.Fatalf("inputs = %+v, prompts = %q", agent.inputs, agent.prompts)
	}
	current, _ = store.LoadTask(created.ID)
	var steered []string
	for _, event := range current.Events {
		if event.Kind == "user" && event.Steered {
			steered = append(steered, event.Text)
		}
	}
	if strings.Join(steered, "|") != "顺便加上同比|再加一张图" {
		t.Fatalf("steered messages should be in the conversation: %q", steered)
	}
	// 只有读到的那条有 steer_read，且指向它自己的 seq。
	var read []string
	for _, event := range current.Events {
		if event.Kind == "steer_read" {
			for _, target := range current.Events {
				if target.Seq == event.Ref {
					read = append(read, target.Text)
				}
			}
		}
	}
	if strings.Join(read, "|") != "顺便加上同比" {
		t.Fatalf("read markers = %q", read)
	}
	// 读到的那条不再重发；没读到的那条由下一轮发出。
	if !HasUnreadSteeredMessages(current) {
		t.Fatal("the unread message needs another turn")
	}
	if err = rt.Execute(context.Background(), created.ID); err != nil {
		t.Fatal(err)
	}
	if agent.prompts[1] != "再加一张图" {
		t.Fatalf("second turn = %q", agent.prompts[1])
	}
	current, _ = store.LoadTask(created.ID)
	if HasUnreadSteeredMessages(current) {
		t.Fatal("all messages were delivered")
	}
	if err = inbox.Deliver(AutonomousEvent{Text: "结束后"}, nil); err != runner.ErrTurnNotSteerable {
		t.Fatalf("no turn is running: %v", err)
	}
}

// 安全检查暂时不可用造成的拦截是临时故障：本轮照常结束；真正被拒的操作仍让本轮停在 blocked。
func TestClassifierUnavailableDenialDoesNotBlockTurn(t *testing.T) {
	brief := ""
	h := newTurnHarness(t, &brief)
	h.agent.usage = []runner.AgentProgress{{Kind: "denied", Tool: "Bash", ToolUseID: "t1", IsError: true, DiagnosticHint: "classifier_unavailable_reported"}}
	h.say("查一下")
	got, err := h.store.LoadTask(h.id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status == "blocked" {
		t.Fatalf("classifier outage must not block the turn: status = %q", got.Status)
	}
	h.agent.usage = []runner.AgentProgress{{Kind: "denied", Tool: "Bash", ToolUseID: "t2", Summary: "Bash rm -rf build/cache", IsError: true}}
	h.say("再查")
	if got, _ = h.store.LoadTask(h.id); got.Status != "blocked" {
		t.Fatalf("real denial must block the turn: status = %q", got.Status)
	}
	note := ""
	for _, event := range got.Events {
		if event.Kind == "blocked" {
			note = event.Text
		}
	}
	if !strings.Contains(note, "Bash rm -rf build/cache") || !strings.Contains(note, "授权") {
		t.Fatalf("blocked note should name the denied operation and the next step: %q", note)
	}
}

// 拒绝之后 Agent 问过用户，说明已经把决定交给用户：用户授权重试时，
// 终态结果里仍列着的第一次拒绝不再把整轮标成 blocked。
func TestDenialFollowedByQuestionDoesNotBlockTurn(t *testing.T) {
	brief := ""
	h := newTurnHarness(t, &brief)
	h.agent.usage = []runner.AgentProgress{
		{Kind: "tool_use", Tool: "Bash", ToolUseID: "t1", Summary: "Bash touch out.txt"},
		{Kind: "tool_result", Tool: "Bash", ToolUseID: "t1", IsError: true, Detail: "permission denied"},
		{Kind: "tool_use", Tool: runner.QuestionToolName, ToolUseID: "q1", Summary: "要授权重试吗"},
		{Kind: "tool_result", Tool: runner.QuestionToolName, ToolUseID: "q1", Detail: "「授权」：要"},
		{Kind: "denied", Tool: "Bash", ToolUseID: "t1", Summary: "Bash touch out.txt", IsError: true},
	}
	h.say("跑一下")
	got, err := h.store.LoadTask(h.id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status == "blocked" {
		t.Fatalf("a denial surfaced to the user must not block the turn: status = %q", got.Status)
	}
}
