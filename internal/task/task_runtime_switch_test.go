package task

import (
	"context"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/runner"
)

// sessionAgent 像真实运行时一样只认自己开过的会话：续接别人的会话 ID 直接报错。
type sessionAgent struct {
	recordingAgent
	name     string
	sessions map[string]bool
	resumes  []bool
	reply    func(prompt string) string
}

func (a *sessionAgent) Invoke(ctx context.Context, r runner.AgentRequest) (runner.AgentResponse, error) {
	if r.Resume && !a.sessions[r.SessionID] {
		return runner.AgentResponse{}, &unknownSession{a.name, r.SessionID}
	}
	if a.sessions == nil {
		a.sessions = map[string]bool{}
	}
	a.sessions[r.SessionID] = true
	a.resumes = append(a.resumes, r.Resume)
	response, err := a.recordingAgent.Invoke(ctx, r)
	if a.reply != nil {
		response.Result = a.reply(r.Prompt)
	}
	return response, err
}

type unknownSession struct{ runtime, session string }

func (e *unknownSession) Error() string { return e.runtime + " does not know session " + e.session }

func provider(agent runner.Agent, id string) TaskProvider {
	return TaskProvider{Info: RuntimeInfo{ID: id, TaskCapable: true, Available: true, Installed: true}, Agent: agent}
}

type switchHarness struct {
	*turnHarness
	agents map[string]*sessionAgent
}

func newSwitchHarness(t *testing.T) *switchHarness {
	brief := ""
	h := newTurnHarness(t, &brief)
	agents := map[string]*sessionAgent{}
	providers := TaskProviders{}
	for _, id := range []string{LegacyTaskRuntime, runner.DeepSeekRuntime, runner.GrokRuntime} {
		name := id
		agents[id] = &sessionAgent{name: id, reply: func(prompt string) string { return name + " 答复" }}
		providers[id] = provider(agents[id], id)
	}
	h.rt.Providers = providers
	return &switchHarness{turnHarness: h, agents: agents}
}

func (h *switchHarness) last(runtime string) string {
	prompts := h.agents[runtime].prompts
	if len(prompts) == 0 {
		h.t.Fatalf("%s was never invoked", runtime)
	}
	return prompts[len(prompts)-1]
}

func (h *switchHarness) switchTo(runtime, model string) *Task {
	h.t.Helper()
	current, err := h.store.LoadTask(h.id)
	if err != nil {
		h.t.Fatal(err)
	}
	if err = h.store.SwitchTaskRuntime(current, runtime, model, ""); err != nil {
		h.t.Fatal(err)
	}
	// 切换后照常保存（服务端 manage 动作最后也会 SaveTask），不能被当成非法改动拒绝。
	if err = h.store.SaveTask(current); err != nil {
		h.t.Fatal(err)
	}
	return current
}

func (h *switchHarness) say(text string) {
	h.t.Helper()
	current, err := h.store.LoadTask(h.id)
	if err != nil {
		h.t.Fatal(err)
	}
	if err = h.store.TaskEvent(current, AutonomousEvent{Kind: "user", Text: text}); err != nil {
		h.t.Fatal(err)
	}
	if err = h.rt.Execute(context.Background(), h.id); err != nil {
		h.t.Fatal(err)
	}
	if current, err = h.store.LoadTask(h.id); err != nil {
		h.t.Fatal(err)
	}
	if current.Status == "failed" {
		h.t.Fatalf("turn failed: %s", current.Events[len(current.Events)-1].Text)
	}
}

func TestSwitchRuntimeSeedsNewSessionAndResumesOldOne(t *testing.T) {
	h := newSwitchHarness(t)
	h.say("我叫小明，帮我记住暗号是蓝鲸")
	h.say("暗号再加一个：海豚")
	first, _ := h.store.LoadTask(h.id)
	claudeSession := first.Session

	// 切到 DeepSeek：新会话，Milo 转述之前的对话，消息里只有新的请求一次。
	switched := h.switchTo(runner.DeepSeekRuntime, "deepseek-v4")
	if switched.Runtime != runner.DeepSeekRuntime || switched.Session != "" || switched.Model != "deepseek-v4" {
		t.Fatalf("switch should start the new runtime without a session: %+v", switched)
	}
	if parked := switched.RuntimeSessions[LegacyTaskRuntime]; parked.Session != claudeSession || parked.Delivery == nil {
		t.Fatalf("claude session should be parked with its delivery cursor: %+v", switched.RuntimeSessions)
	}
	last := switched.Events[len(switched.Events)-1]
	if last.Kind != "runtime_switched" || last.Runtime != runner.DeepSeekRuntime || last.PreviousRuntime != LegacyTaskRuntime || last.Resumed {
		t.Fatalf("switch should be recorded in the conversation: %+v", last)
	}
	h.say("暗号是什么？")
	prompt := h.last(runner.DeepSeekRuntime)
	for _, want := range []string{"之前的对话（Milo 转述）", "我叫小明，帮我记住暗号是蓝鲸", "暗号再加一个：海豚", "助手（Claude Code）", "claude-code 答复", "从 Claude Code 切换到 DeepSeek", "## 当前请求\n\n暗号是什么？"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("seeded prompt is missing %q:\n%s", want, prompt)
		}
	}
	if strings.Count(prompt, "暗号是什么？") != 1 {
		t.Fatalf("the pending request should appear once:\n%s", prompt)
	}
	if h.agents[runner.DeepSeekRuntime].resumes[0] {
		t.Fatal("the first DeepSeek turn must start a new session")
	}
	if !strings.Contains(h.agents[runner.DeepSeekRuntime].instructions[0], "# Milo 会话规则") {
		t.Fatal("a new session gets the full session instructions")
	}
	// 同一运行时的下一轮照常续接，只发新消息。
	h.say("好的谢谢")
	if got := h.last(runner.DeepSeekRuntime); got != "好的谢谢" {
		t.Fatalf("a follow-up on the same runtime should carry only the request:\n%s", got)
	}

	// 切到 Grok 再切回 Claude Code：Claude 续接原来的会话，只补它错过的那段（DeepSeek 和 Grok 期间）。
	h.switchTo(runner.GrokRuntime, "")
	h.say("用 Grok 说一句")
	if prompt := h.last(runner.GrokRuntime); !strings.Contains(prompt, "助手（DeepSeek）") || !strings.Contains(prompt, "deepseek 答复") || !strings.Contains(prompt, "助手（Claude Code）") {
		t.Fatalf("grok should get the whole conversation, labelled by runtime:\n%s", prompt)
	}
	back := h.switchTo(LegacyTaskRuntime, "")
	if back.Session != claudeSession || !back.Events[len(back.Events)-1].Resumed {
		t.Fatalf("switching back should restore the parked claude session: %q vs %q", back.Session, claudeSession)
	}
	if len(back.RuntimeSessions) != 2 {
		t.Fatalf("deepseek and grok sessions should both be parked: %+v", back.RuntimeSessions)
	}
	h.say("回到 Claude 了")
	prompt = h.last(LegacyTaskRuntime)
	if resumes := h.agents[LegacyTaskRuntime].resumes; !resumes[len(resumes)-1] {
		t.Fatal("claude should resume its own session")
	}
	for _, want := range []string{"你错过的对话（Milo 转述）", "暗号是什么？", "deepseek 答复", "用 Grok 说一句", "grok 答复", "## 当前请求\n\n回到 Claude 了"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("resumed prompt is missing %q:\n%s", want, prompt)
		}
	}
	if strings.Contains(prompt, "我叫小明") {
		t.Fatalf("claude already saw its own turns; they should not be relayed again:\n%s", prompt)
	}
}

func TestSwitchRuntimeAfterFailedTurnResendsPendingMessage(t *testing.T) {
	h := newSwitchHarness(t)
	h.say("第一句")
	// 下一轮 Claude 失败：消息没被答复，换到 Grok 后应当作为当前请求重发。
	current, _ := h.store.LoadTask(h.id)
	if err := h.store.TaskEvent(current, AutonomousEvent{Kind: "user", Text: "没答复的问题"}); err != nil {
		t.Fatal(err)
	}
	h.rt.Providers[LegacyTaskRuntime] = provider(failingAgent{}, LegacyTaskRuntime)
	if err := h.rt.Execute(context.Background(), h.id); err != nil {
		t.Fatal(err)
	}
	h.switchTo(runner.GrokRuntime, "")
	if err := h.rt.Execute(context.Background(), h.id); err != nil {
		t.Fatal(err)
	}
	prompt := h.last(runner.GrokRuntime)
	if !strings.Contains(prompt, "第一句") || !strings.HasSuffix(prompt, "## 当前请求\n\n没答复的问题") {
		t.Fatalf("the unanswered message should be the current request after the relayed history:\n%s", prompt)
	}
}

type failingAgent struct{}

func (failingAgent) Invoke(context.Context, runner.AgentRequest) (runner.AgentResponse, error) {
	return runner.AgentResponse{}, &unknownSession{"claude", "boom"}
}

func TestSwitchRuntimeGuards(t *testing.T) {
	h := newSwitchHarness(t)
	h.say("你好")
	current, _ := h.store.LoadTask(h.id)
	if err := h.store.SwitchTaskRuntime(current, LegacyTaskRuntime, "", ""); err != ErrSameRuntime {
		t.Fatalf("switching to the same runtime should be rejected: %v", err)
	}
	// 切换前载入的旧副本不能把运行时改回去或者用旧会话覆盖。
	stale, _ := h.store.LoadTask(h.id)
	current.PermissionMode = "full"
	if err := h.store.SaveTask(current); err != nil {
		t.Fatal(err)
	}
	if err := h.store.SwitchTaskRuntime(current, LegacyTaskRuntime+"-x", "", ""); err != nil {
		t.Fatal(err)
	}
	if current.PermissionMode != DefaultTaskPermissionMode {
		t.Fatalf("full access should fall back for a runtime without it: %q", current.PermissionMode)
	}
	stale.Name = "旧副本"
	if err := h.store.SaveTask(stale); err == nil {
		t.Fatal("a stale copy from before the switch must not overwrite the runtime")
	}
	fresh, _ := h.store.LoadTask(h.id)
	fresh.Runtime = runner.GrokRuntime
	if err := h.store.SaveTask(fresh); err == nil {
		t.Fatal("saving without SwitchTaskRuntime must still reject a runtime change")
	}
}

func TestConversationSeedBudgetKeepsRecentEntries(t *testing.T) {
	var events []AutonomousEvent
	for i := 0; i < 40; i++ {
		events = append(events, AutonomousEvent{Kind: "user", Text: strings.Repeat("问", 1000) + string(rune('A'+i%26))})
		events = append(events, AutonomousEvent{Kind: "progress", Progress: &runner.AgentProgress{Kind: "tool_use", Summary: "Bash " + strings.Repeat("x", 500)}})
		events = append(events, AutonomousEvent{Kind: "progress", Progress: &runner.AgentProgress{Kind: "tool_result", Summary: "ok"}})
		events = append(events, AutonomousEvent{Kind: "proposal", Text: "答" + strings.Repeat("复", 6000)})
	}
	seed := conversationSeed(events, runner.DeepSeekRuntime, runner.GrokRuntime, true, "")
	if size := len([]rune(seed)); size > seedTotalLimit+1000 {
		t.Fatalf("seed exceeds the budget: %d", size)
	}
	if !strings.Contains(seed, "更早的") || !strings.Contains(seed, "已截断") || !strings.Contains(seed, "🔧 Bash") || strings.Contains(seed, "\n- ✗ ok") {
		t.Fatalf("seed should drop old entries, clip long ones and summarize tools:\n%s", seed[:500])
	}
	if !strings.HasSuffix(strings.TrimSpace(seed), "…（已截断）") {
		t.Fatal("the most recent reply should be kept")
	}
	if conversationSeed(nil, "a", "b", true, "") != "" {
		t.Fatal("empty history needs no seed")
	}
}
