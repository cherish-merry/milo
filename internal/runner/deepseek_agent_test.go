package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeACP 模拟 dsh 的 ACP stdio 服务：Milo 发出的每条消息交给 handle，handle 返回 dsh 接着要写的行。
type fakeACP struct {
	handle func(f *fakeACP, message acpRPC) []string
	mu     sync.Mutex
	sent   []acpRPC
	args   []string
	dir    string
	env    modelProcessEnvironment
	patch  string
}

func (f *fakeACP) Run(context.Context, string, []string, string) ([]byte, []byte, error) {
	return nil, nil, nil
}

func (f *fakeACP) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var methods []string
	for _, message := range f.sent {
		if message.Method != "" {
			methods = append(methods, message.Method)
		}
	}
	return methods
}

func (f *fakeACP) RunDuplex(ctx context.Context, _ string, args []string, dir string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	f.args, f.dir = append([]string(nil), args...), dir
	if env, ok := ctx.Value(modelProcessEnvironmentKey{}).(modelProcessEnvironment); ok {
		f.env = env
	}
	for i, arg := range args {
		if arg == "--patch" && i+1 < len(args) {
			data, _ := os.ReadFile(args[i+1])
			f.patch = string(data)
		}
	}
	outgoing := make(chan []byte, 64)
	send := func(message any) error {
		data, err := json.Marshal(message)
		if err == nil {
			outgoing <- data
		}
		return err
	}
	if err := receive(ctx, send, nil); err != nil {
		return nil, err
	}
	for {
		var data []byte
		select {
		case data = <-outgoing:
		case <-time.After(2 * time.Second):
			return nil, errors.New("fake acp: client went quiet")
		}
		var message acpRPC
		if err := json.Unmarshal(data, &message); err != nil {
			return nil, err
		}
		f.mu.Lock()
		f.sent = append(f.sent, message)
		f.mu.Unlock()
		for _, line := range f.handle(f, message) {
			err := receive(ctx, send, []byte(line))
			if errors.Is(err, errClaudeTurnComplete) {
				return nil, nil
			}
			if err != nil {
				return nil, err
			}
		}
	}
}

func params(message acpRPC) map[string]any {
	var value map[string]any
	_ = json.Unmarshal(message.Params, &value)
	return value
}

const fakeSession = "dfac093b-cec3-42cb-882c-69f5f2529f3a"

// fakeOptions 与真实 dsh 一致：API key 路由不可用（official 为 false）时，只在它是当前模型时才列出。
func fakeOptions(model, effort string, official bool) string {
	group := ""
	if official || model == officialFlash {
		group = `{"group":"deepseek-official","name":"DeepSeek","options":[{"value":"[\"deepseek-official\",\"deepseek-v4-flash\"]","name":"deepseek-v4-flash"}]},`
	}
	return `{"configOptions":[{"id":"model","currentValue":` + jsonString(model) + `,"options":[` + group +
		`{"group":"deepseek-account","name":"DeepSeek Account","options":[{"value":"[\"deepseek-account\",\"deepseek-flash\"]","name":"DeepSeek-V4.1-Flash"},{"value":"[\"deepseek-account\",\"deepseek-v4-pro\"]","name":"DeepSeek-V4-Pro"}]}]},` +
		`{"id":"reasoning_effort","currentValue":` + jsonString(effort) + `,"options":[{"value":"off","name":"Off"},{"value":"low","name":"Low"},{"value":"high","name":"High"},{"value":"max","name":"Max"}]}]}`
}

func jsonString(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}

const (
	officialFlash = `["deepseek-official","deepseek-v4-flash"]`
	accountFlash  = `["deepseek-account","deepseek-flash"]`
	accountPro    = `["deepseek-account","deepseek-v4-pro"]`
)

func reply(message acpRPC, result string) string {
	return `{"jsonrpc":"2.0","id":` + string(message.ID) + `,"result":` + result + `}`
}

func update(body string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + fakeSession + `","update":` + body + `}}`
}

// standardACP 回答初始化、会话和配置请求；prompt 交给 onPrompt。
func standardACP(onPrompt func(f *fakeACP, message acpRPC) []string, other func(f *fakeACP, message acpRPC) []string) func(f *fakeACP, message acpRPC) []string {
	return acpWithRoute(false, onPrompt, other)
}

func acpWithRoute(official bool, onPrompt func(f *fakeACP, message acpRPC) []string, other func(f *fakeACP, message acpRPC) []string) func(f *fakeACP, message acpRPC) []string {
	model, effort := officialFlash, "high"
	return func(f *fakeACP, message acpRPC) []string {
		switch message.Method {
		case "initialize":
			return []string{reply(message, `{"protocolVersion":1,"agentCapabilities":{"promptCapabilities":{"image":false},"sessionCapabilities":{"close":{},"list":{},"resume":{}}}}`)}
		case "session/new":
			return []string{reply(message, `{"sessionId":"`+fakeSession+`",`+fakeOptions(model, effort, official)[1:])}
		case "session/resume":
			return []string{reply(message, fakeOptions(model, effort, official))}
		case "session/set_config_option":
			p := params(message)
			if p["configId"] == "model" {
				model, effort = p["value"].(string), "high"
			} else {
				effort = p["value"].(string)
			}
			return []string{reply(message, fakeOptions(model, effort, official))}
		case "session/prompt":
			return onPrompt(f, message)
		case "session/close":
			return []string{reply(message, `{}`)}
		}
		if other != nil {
			return other(f, message)
		}
		return nil
	}
}

func TestDeepSeekNewSessionRunsOneTurn(t *testing.T) {
	t.Setenv(deepSeekAPIKeyEnv, "")
	var promptText string
	fake := &fakeACP{}
	fake.handle = standardACP(func(f *fakeACP, message acpRPC) []string {
		blocks := params(message)["prompt"].([]any)
		promptText = blocks[0].(map[string]any)["text"].(string)
		return []string{
			update(`{"sessionUpdate":"agent_thought_chunk","messageId":"m1","content":{"type":"text","text":"plan"}}`),
			update(`{"sessionUpdate":"tool_call","toolCallId":"call_1","title":"write","kind":"other","status":"in_progress","rawInput":{"file_path":"/w/hello.txt","content":"hi"}}`),
			update(`{"sessionUpdate":"tool_call_update","toolCallId":"call_1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"Created file"}}]}`),
			update(`{"sessionUpdate":"agent_message_chunk","messageId":"m2","content":{"type":"text","text":"DO"}}`),
			update(`{"sessionUpdate":"agent_message_chunk","messageId":"m2","content":{"type":"text","text":"NE"}}`),
			update(`{"sessionUpdate":"usage_update","used":9441,"size":1048576}`),
			reply(message, `{"stopReason":"end_turn"}`),
		}
	}, nil)
	var progress []AgentProgress
	agent := DeepSeekAgent{Runner: fake}
	response, err := agent.Invoke(context.Background(), AgentRequest{
		Workspace: t.TempDir(), SessionID: "11111111-1111-4111-8111-111111111111", Prompt: "make hello", Effort: "low",
		Instructions: "Milo rules {{task_dir}}", Task: true, Observe: func(p AgentProgress) { progress = append(progress, p) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.SessionID != fakeSession || response.Result != "DONE" || response.SessionUnconfirmed {
		t.Fatalf("response = %+v", response)
	}
	if promptText != "make hello" {
		t.Fatalf("prompt = %q", promptText)
	}
	if strings.Join(fake.args[:2], " ") != "--profile acp" || fake.env["DSH_PERMISSION_MODE"] != "workspace-write" {
		t.Fatalf("args = %v env = %v", fake.args, fake.env)
	}
	// 说明进系统提示的人设后缀，{{ 被拆开避免当成 dsh 模板变量。
	if !strings.Contains(fake.patch, `"id":"system-prompt"`) || !strings.Contains(fake.patch, "Milo rules {​{task_dir}}") || !strings.Contains(fake.patch, "{{model}}") {
		t.Fatalf("patch = %s", fake.patch)
	}
	// 没有 API key：从默认的 API key 路由改到账号下的模型，再设思考强度，最后关闭会话。
	var configs []string
	for _, message := range fake.sent {
		if message.Method == "session/set_config_option" {
			p := params(message)
			configs = append(configs, p["configId"].(string)+"="+p["value"].(string))
		}
	}
	if strings.Join(configs, ",") != "model="+accountFlash+",reasoning_effort=low" {
		t.Fatalf("configs = %v", configs)
	}
	methods := fake.methods()
	if methods[len(methods)-1] != "session/close" {
		t.Fatalf("methods = %v", methods)
	}
	kinds := map[string]AgentProgress{}
	streamed := map[string]string{}
	for _, p := range progress {
		kinds[p.Kind] = p
		streamed[p.Kind] += p.Summary
	}
	// 正文和思考逐段流式交给界面（text_delta / thinking_delta），拼起来是完整内容。
	if kinds["tool_use"].Tool != "Write" || kinds["tool_result"].Detail != "Created file" || kinds["tool_result"].IsError || streamed["thinking_delta"] != "plan" || kinds["context"].ContextUsed != 9441 || streamed["text_delta"] != "DONE" {
		t.Fatalf("progress = %+v", progress)
	}
	if !strings.Contains(kinds["tool_use"].InputEvidence, "hello.txt") || strings.Contains(kinds["tool_use"].InputEvidence, `"hi"`) {
		t.Fatalf("evidence = %q", kinds["tool_use"].InputEvidence)
	}
}

func TestDeepSeekKeepsDefaultRouteWhenDshHasKey(t *testing.T) {
	t.Setenv(deepSeekAPIKeyEnv, "")
	fake := &fakeACP{}
	fake.handle = acpWithRoute(true, func(f *fakeACP, message acpRPC) []string {
		return []string{update(`{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"text","text":"ok"}}`), reply(message, `{"stopReason":"end_turn"}`)}
	}, nil)
	if _, err := (DeepSeekAgent{Runner: fake}).Invoke(context.Background(), AgentRequest{Workspace: t.TempDir(), Prompt: "hi"}); err != nil {
		t.Fatal(err)
	}
	var models []string
	for _, message := range fake.sent {
		if message.Method == "session/set_config_option" {
			models = append(models, params(message)["value"].(string))
		}
	}
	if strings.Join(models, " ") != accountFlash+" "+officialFlash {
		t.Fatalf("models = %v", models)
	}
}

func TestDeepSeekKeepsExplicitModelAndAPIKeyRoute(t *testing.T) {
	store := &ModelSettingsStore{Root: t.TempDir()}
	if _, err := store.Save(DeepSeekRuntime, ModelSettingsUpdate{Provider: DeepSeekAPIKeyProvider, APIKey: "sk-test"}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeACP{}
	fake.handle = standardACP(func(f *fakeACP, message acpRPC) []string {
		return []string{update(`{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"text","text":"ok"}}`), reply(message, `{"stopReason":"end_turn"}`)}
	}, nil)
	agent := DeepSeekAgent{Runner: fake, Settings: store}
	if _, err := agent.Invoke(context.Background(), AgentRequest{Workspace: t.TempDir(), Prompt: "hi", PermissionMode: "full"}); err != nil {
		t.Fatal(err)
	}
	if fake.env[deepSeekAPIKeyEnv] != "sk-test" || fake.env["DSH_PERMISSION_MODE"] != "danger-full-access" {
		t.Fatalf("env = %v", fake.env)
	}
	for _, message := range fake.sent {
		if message.Method == "session/set_config_option" {
			t.Fatalf("API key configured: default route must be kept, got %s", message.Params)
		}
	}
	// 显式选择的模型照选。
	fake.sent = nil
	if _, err := agent.Invoke(context.Background(), AgentRequest{Workspace: t.TempDir(), Prompt: "hi", Model: accountPro}); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, message := range fake.sent {
		if message.Method == "session/set_config_option" && params(message)["value"] == accountPro {
			found = true
		}
	}
	if !found {
		t.Fatalf("model was not selected: %v", fake.methods())
	}
}

func TestDeepSeekPermissionDenialIsForwarded(t *testing.T) {
	t.Setenv(deepSeekAPIKeyEnv, "x")
	fake := &fakeACP{}
	fake.handle = standardACP(func(f *fakeACP, message acpRPC) []string {
		return []string{
			update(`{"sessionUpdate":"tool_call","toolCallId":"call_9","title":"bash","status":"in_progress","rawInput":{"command":"rm -rf /tmp/x"}}`),
			`{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"` + fakeSession + `","toolCall":{"toolCallId":"call_9"},"options":[{"optionId":"allow-once","kind":"allow_once"},{"optionId":"reject-once","kind":"reject_once"}]}}`,
		}
	}, func(f *fakeACP, message acpRPC) []string {
		// Milo 对权限请求的回答。
		if string(message.ID) != "0" || message.Method != "" {
			return nil
		}
		var answer struct {
			Outcome struct{ Outcome, OptionID string } `json:"outcome"`
		}
		_ = json.Unmarshal(message.Result, &answer)
		if answer.Outcome.OptionID != "reject-once" {
			return []string{`not json`}
		}
		return []string{
			update(`{"sessionUpdate":"tool_call_update","toolCallId":"call_9","status":"failed","content":[{"type":"content","content":{"type":"text","text":"rejected by user"}}]}`),
			update(`{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"text","text":"I could not run it."}}`),
			`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`,
		}
	})
	var asked ProviderPermissionRequest
	var progress []AgentProgress
	agent := DeepSeekAgent{Runner: fake}
	response, err := agent.Invoke(context.Background(), AgentRequest{
		Workspace: t.TempDir(), Prompt: "clean", Observe: func(p AgentProgress) { progress = append(progress, p) },
		PermissionHandler: func(_ context.Context, request ProviderPermissionRequest) (PermissionDecision, error) {
			asked = request
			return PermissionDeny, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if asked.Tool != "Bash" || asked.ToolUseID != "call_9" || !strings.Contains(string(asked.Input), "rm -rf") || response.Result != "I could not run it." {
		t.Fatalf("asked = %+v response = %+v", asked, response)
	}
	denied := false
	for _, p := range progress {
		denied = denied || (p.Kind == "denied" && p.ToolUseID == "call_9")
	}
	if !denied {
		t.Fatalf("progress = %+v", progress)
	}
}

func TestDeepSeekResumeMissingSession(t *testing.T) {
	fake := &fakeACP{}
	fake.handle = func(f *fakeACP, message acpRPC) []string {
		switch message.Method {
		case "initialize":
			return []string{reply(message, `{"agentCapabilities":{"sessionCapabilities":{"resume":{}}}}`)}
		case "session/resume":
			return []string{`{"jsonrpc":"2.0","id":2,"error":{"code":-32602,"message":"Invalid params: session not found"}}`}
		}
		return nil
	}
	agent := DeepSeekAgent{Runner: fake}
	response, err := agent.Invoke(context.Background(), AgentRequest{Workspace: t.TempDir(), Prompt: "again", SessionID: fakeSession, Resume: true})
	if err == nil || !response.SessionMissing || !response.SessionUnconfirmed {
		t.Fatalf("response = %+v err = %v", response, err)
	}
	if p := params(fake.sent[1]); p["sessionId"] != fakeSession {
		t.Fatalf("resume params = %v", p)
	}
}

func TestDeepSeekMissingAPIKeyExplainsFix(t *testing.T) {
	t.Setenv(deepSeekAPIKeyEnv, "x")
	fake := &fakeACP{}
	fake.handle = standardACP(func(f *fakeACP, message acpRPC) []string {
		return []string{`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"Internal error: turn failed: llm-deepseek: no API key for provider route \"deepseek-official\""}}`}
	}, nil)
	_, err := DeepSeekAgent{Runner: fake}.Invoke(context.Background(), AgentRequest{Workspace: t.TempDir(), Prompt: "hi"})
	if err == nil || !strings.Contains(err.Error(), "DeepSeek Account") {
		t.Fatalf("err = %v", err)
	}
	// 失败的轮次也要关闭会话，让 dsh 写盘。
	if methods := fake.methods(); methods[len(methods)-1] != "session/close" {
		t.Fatalf("methods = %v", methods)
	}
}

func TestDeepSeekRejectsUnsupportedRequests(t *testing.T) {
	agent := DeepSeekAgent{Runner: &fakeACP{}}
	for _, request := range []AgentRequest{
		{Workspace: "/w", Prompt: "x", Tools: &ProxiedTools{}},
		{Workspace: "/w", Prompt: "x", MaxBudgetUSD: 1},
		{Workspace: "/w", Prompt: "x", Resume: true, SessionID: "not-a-uuid"},
		{Prompt: "x"},
	} {
		if _, err := agent.Invoke(context.Background(), request); err == nil {
			t.Fatalf("request %+v should fail", request)
		}
	}
}

func TestDeepSeekModelSettingsValidation(t *testing.T) {
	store := &ModelSettingsStore{Root: t.TempDir()}
	if _, err := store.Save(DeepSeekRuntime, ModelSettingsUpdate{Provider: DeepSeekAPIKeyProvider, BaseURL: "https://api.deepseek.com", APIKey: "k"}); !errors.Is(err, ErrModelSettingsValidation) {
		t.Fatalf("base URL must be rejected, got %v", err)
	}
	if _, err := store.Save(DeepSeekRuntime, ModelSettingsUpdate{Provider: "anthropic", APIKey: "k"}); !errors.Is(err, ErrModelSettingsValidation) {
		t.Fatalf("foreign provider must be rejected, got %v", err)
	}
	saved, err := store.Save(DeepSeekRuntime, ModelSettingsUpdate{Provider: DeepSeekAPIKeyProvider, APIKey: "k"})
	if err != nil || !saved.HasAPIKey {
		t.Fatalf("saved = %+v err = %v", saved, err)
	}
	// 留空保留已保存的密钥。
	if kept, err := store.Save(DeepSeekRuntime, ModelSettingsUpdate{Provider: DeepSeekAPIKeyProvider}); err != nil || kept.APIKey != "k" {
		t.Fatalf("kept = %+v err = %v", kept, err)
	}
}

func TestDeepSeekDiscoverModels(t *testing.T) {
	t.Setenv(deepSeekAPIKeyEnv, "")
	fake := &fakeACP{}
	fake.handle = standardACP(nil, func(f *fakeACP, message acpRPC) []string {
		if message.Method == "session/list" {
			return []string{reply(message, `{"sessions":[]}`)}
		}
		return nil
	})
	models, err := DeepSeekAgent{Runner: fake}.DiscoverModels(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// 没有 API key：默认路由只是作为当前值列出，实际不可用，不进菜单；默认改为账号下的第一个模型。
	if models.DefaultModel != accountFlash || len(models.Models) != 2 || models.Models[0].Value != accountFlash {
		t.Fatalf("models = %+v", models)
	}
	if strings.Join(models.Models[1].Efforts, ",") != "off,low,high,max" || models.Models[1].DefaultEffort != "high" {
		t.Fatalf("models = %+v", models.Models)
	}
	if methods := fake.methods(); methods[len(methods)-1] != "session/close" {
		t.Fatalf("methods = %v", methods)
	}

	// dsh 自己有 API key：默认路由切走后仍可选，进菜单并作为默认；复用已有的探测会话。
	keyed := &fakeACP{}
	keyed.handle = acpWithRoute(true, nil, func(f *fakeACP, message acpRPC) []string {
		if message.Method == "session/list" {
			return []string{reply(message, `{"sessions":[{"sessionId":"`+fakeSession+`"}]}`)}
		}
		return nil
	})
	models, err = DeepSeekAgent{Runner: keyed}.DiscoverModels(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if models.DefaultModel != officialFlash || len(models.Models) != 3 || models.Models[0].DisplayName != "deepseek-v4-flash · DeepSeek" {
		t.Fatalf("models = %+v", models)
	}
	if keyed.methods()[2] != "session/resume" {
		t.Fatalf("methods = %v", keyed.methods())
	}
}

func TestDeepSeekJSONObject(t *testing.T) {
	for input, ok := range map[string]bool{`{"a":1}`: true, "```json\n{\"a\":1}\n```": true, `[1]`: false, `sure: {"a":1}`: false} {
		if got := acpJSONObject(input) != nil; got != ok {
			t.Fatalf("%q: got %v", input, got)
		}
	}
}

// 用户停止：发 session/cancel、撤回等待中的审批，等 dsh 以 cancelled 结束这一轮后照常关闭会话，会话 ID 保留供下一轮恢复。
func TestDeepSeekCancelStopsTurnGracefully(t *testing.T) {
	t.Setenv(deepSeekAPIKeyEnv, "x")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var cancelled, withdrawn bool
	fake := &fakeACP{}
	fake.handle = standardACP(func(f *fakeACP, message acpRPC) []string {
		return []string{
			update(`{"sessionUpdate":"tool_call","toolCallId":"call_1","title":"bash","status":"in_progress","rawInput":{"command":"sleep 100"}}`),
			`{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"` + fakeSession + `","toolCall":{"toolCallId":"call_1"},"options":[{"optionId":"allow-once","kind":"allow_once"},{"optionId":"reject-once","kind":"reject_once"}]}}`,
		}
	}, func(f *fakeACP, message acpRPC) []string {
		if message.Method == "session/cancel" {
			cancelled = params(message)["sessionId"] == fakeSession
			return nil
		}
		if string(message.ID) != "0" || message.Method != "" {
			return nil
		}
		var answer struct {
			Outcome struct{ Outcome string } `json:"outcome"`
		}
		_ = json.Unmarshal(message.Result, &answer)
		withdrawn = answer.Outcome.Outcome == "cancelled"
		return []string{`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"cancelled"}}`}
	})
	agent := DeepSeekAgent{Runner: fake}
	response, err := agent.Invoke(ctx, AgentRequest{
		Workspace: t.TempDir(), Prompt: "wait",
		PermissionHandler: func(permissionCtx context.Context, _ ProviderPermissionRequest) (PermissionDecision, error) {
			cancel()
			<-permissionCtx.Done()
			return PermissionDeny, permissionCtx.Err()
		},
	})
	if !errors.Is(err, context.Canceled) || response.SessionID != fakeSession || response.SessionUnconfirmed {
		t.Fatalf("response = %+v err = %v", response, err)
	}
	if !cancelled || !withdrawn {
		t.Fatalf("cancelled = %v withdrawn = %v methods = %v", cancelled, withdrawn, fake.methods())
	}
	if methods := fake.methods(); methods[len(methods)-1] != "session/close" {
		t.Fatalf("methods = %v", methods)
	}
}

// 还没发出 prompt 就取消：没有可取消的一轮，直接结束进程。
func TestDeepSeekCancelBeforePromptStopsProcess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	fake := &fakeACP{}
	fake.handle = func(f *fakeACP, message acpRPC) []string {
		if message.Method == "initialize" {
			cancel()
		}
		return nil
	}
	done := make(chan error, 1)
	go func() {
		_, err := DeepSeekAgent{Runner: &stoppableACP{fake}}.Invoke(ctx, AgentRequest{Workspace: t.TempDir(), Prompt: "hi"})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancel before prompt did not stop the process")
	}
}

// stoppableACP 像真实进程一样在 ctx 结束时退出。
type stoppableACP struct{ *fakeACP }

func (s *stoppableACP) RunDuplex(ctx context.Context, name string, args []string, dir string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	result := make(chan error, 1)
	go func() { _, err := s.fakeACP.RunDuplex(ctx, name, args, dir, receive); result <- err }()
	select {
	case err := <-result:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// 成员在任务目录里建交付目录的命令不再问用户（用户 12-04：群聊一直要授权）；删除照旧问。
func TestDeepSeekTaskDirMkdirIsAllowed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("builds a POSIX mkdir command; taskDirFileCommand rejects backslashed Windows paths")
	}
	t.Setenv(deepSeekAPIKeyEnv, "x")
	work := filepath.Join(t.TempDir(), "work")
	command, _ := json.Marshal("mkdir -p " + filepath.Join(work, "deliverables"))
	fake := &fakeACP{}
	fake.handle = standardACP(func(f *fakeACP, message acpRPC) []string {
		return []string{
			update(`{"sessionUpdate":"tool_call","toolCallId":"call_7","title":"bash","kind":"execute","status":"in_progress","rawInput":{"command":` + string(command) + `}}`),
			`{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"` + fakeSession + `","toolCall":{"toolCallId":"call_7"},"options":[{"optionId":"allow-once","kind":"allow_once"},{"optionId":"reject-once","kind":"reject_once"}]}}`,
		}
	}, func(f *fakeACP, message acpRPC) []string {
		if string(message.ID) != "0" || message.Method != "" {
			return nil
		}
		var answer struct {
			Outcome struct{ Outcome, OptionID string } `json:"outcome"`
		}
		_ = json.Unmarshal(message.Result, &answer)
		if answer.Outcome.OptionID != "allow-once" {
			return []string{`not json`}
		}
		return []string{
			update(`{"sessionUpdate":"tool_call_update","toolCallId":"call_7","status":"completed"}`),
			update(`{"sessionUpdate":"agent_message_chunk","messageId":"m","content":{"type":"text","text":"done"}}`),
			`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`,
		}
	})
	asked := false
	response, err := DeepSeekAgent{Runner: fake}.Invoke(context.Background(), AgentRequest{
		Workspace: t.TempDir(), TaskDirs: []string{work}, Prompt: "save",
		PermissionHandler: func(context.Context, ProviderPermissionRequest) (PermissionDecision, error) {
			asked = true
			return PermissionDeny, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if asked || response.Result != "done" {
		t.Fatalf("asked = %v response = %+v", asked, response)
	}
}
