package runner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const grokSession = "01a1e456-e084-70d1-a2d8-24bad811979a"

// grokInitialize 与 grok 1.0.77 一致：模型目录在 _meta.modelState，思考强度由高到低。
func grokInitialize(defaultAuth string) string {
	auth := "null"
	if defaultAuth != "" {
		auth = jsonString(defaultAuth)
	}
	return `{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true},"sessionCapabilities":{"list":{},"resume":{},"close":{}}},` +
		`"authMethods":[{"id":"grok.com","name":"Grok"}],"_meta":{"defaultAuthMethodId":` + auth + `,"modelState":{"currentModelId":"grok-4.7","availableModels":[` +
		`{"modelId":"grok-4.7","name":"Grok 4.7","_meta":{"totalContextTokens":256000,"supportsReasoningEffort":true,"reasoningEffort":"high","reasoningEfforts":[{"value":"xhigh"},{"value":"high","default":true},{"value":"medium"},{"value":"low"}]}},` +
		`{"modelId":"grok-4.7-build-fast","name":"Grok 4.7 Build Fast","_meta":{"supportsReasoningEffort":false}}]}}}`
}

func grokOptions(model, effort string) string {
	return `"models":{"currentModelId":` + jsonString(model) + `,"availableModels":[{"modelId":"grok-4.7","_meta":{"totalContextTokens":256000}}]},` +
		`"configOptions":[{"id":"model","currentValue":` + jsonString(model) + `,"options":[{"value":"grok-4.7","name":"Grok 4.7"},{"value":"grok-4.7-build-fast","name":"Grok 4.7 Build Fast"}]},` +
		`{"id":"reasoning_effort","currentValue":` + jsonString(effort) + `,"options":[{"value":"xhigh"},{"value":"high"},{"value":"medium"},{"value":"low"}]}]`
}

func grokUpdate(body string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + grokSession + `","update":` + body + `}}`
}

func fakeGrok(defaultAuth string, onPrompt func(f *fakeACP, message acpRPC) []string, other func(f *fakeACP, message acpRPC) []string) func(f *fakeACP, message acpRPC) []string {
	model, effort := "grok-4.7", "high"
	return func(f *fakeACP, message acpRPC) []string {
		switch message.Method {
		case "initialize":
			return []string{reply(message, grokInitialize(defaultAuth))}
		case "authenticate":
			return []string{reply(message, `{}`)}
		case "session/new":
			return []string{reply(message, `{"sessionId":"`+grokSession+`",`+grokOptions(model, effort)+`}`)}
		case "session/resume":
			return []string{reply(message, `{`+grokOptions(model, effort)+`}`)}
		case "session/set_config_option":
			p := params(message)
			if p["configId"] == "model" {
				model = p["value"].(string)
			} else {
				effort = p["value"].(string)
			}
			return []string{reply(message, `{`+grokOptions(model, effort)+`}`)}
		case "session/prompt":
			return onPrompt(f, message)
		case "session/close":
			return []string{reply(message, `{"_meta":{"x.ai/closeOutcome":"closed"}}`)}
		}
		if other != nil {
			return other(f, message)
		}
		return nil
	}
}

func TestGrokNewSessionRunsOneTurn(t *testing.T) {
	t.Setenv(grokAPIKeyEnv, "")
	fake := &fakeACP{}
	fake.handle = fakeGrok("cached_token", func(f *fakeACP, message acpRPC) []string {
		return []string{
			grokUpdate(`{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"plan"}}`),
			grokUpdate(`{"sessionUpdate":"tool_call","toolCallId":"call-1","title":"run_terminal_command","rawInput":{"command":"ls -la ."}}`),
			grokUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"call-1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"hello.txt"}}]}`),
			grokUpdate(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"DO"}}`),
			grokUpdate(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"NE"}}`),
			reply(message, `{"stopReason":"end_turn","_meta":{"inputTokens":19679,"outputTokens":225}}`),
		}
	}, nil)
	var progress []AgentProgress
	response, err := GrokAgent{Runner: fake}.Invoke(context.Background(), AgentRequest{
		Workspace: t.TempDir(), Prompt: "list", Effort: "low", Model: "grok-4.7-build-fast", Instructions: "Milo rules {{task_dir}}",
		Observe: func(p AgentProgress) { progress = append(progress, p) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.SessionID != grokSession || response.Result != "DONE" {
		t.Fatalf("response = %+v", response)
	}
	if strings.Join(fake.args, " ") != "--no-auto-update agent --no-leader stdio" || fake.env[grokAPIKeyEnv] != "" {
		t.Fatalf("args = %v env = %v", fake.args, fake.env)
	}
	methods := strings.Join(fake.methods(), ",")
	// 已登录：不 authenticate，直接建会话；会话规则原样进 _meta.rules，默认权限模式是 grok 的自动审查。
	if strings.Contains(methods, "authenticate") || !strings.HasSuffix(methods, "session/close") {
		t.Fatalf("methods = %s", methods)
	}
	for _, message := range fake.sent {
		if message.Method == "session/new" {
			meta, _ := params(message)["_meta"].(map[string]any)
			if meta["rules"] != "Milo rules {{task_dir}}" || meta["autoMode"] != true || meta["yoloMode"] != nil {
				t.Fatalf("meta = %v", meta)
			}
		}
	}
	kinds := map[string]AgentProgress{}
	for _, p := range progress {
		kinds[p.Kind] = p
	}
	if kinds["tool_use"].Tool != "Bash" || kinds["tool_result"].Detail != "hello.txt" || kinds["context"].ContextUsed != 19904 || kinds["context"].ContextWindow != 0 && kinds["context"].ContextWindow != 256000 || kinds["session"].Summary != "Grok session started" {
		t.Fatalf("progress = %+v", progress)
	}
}

func TestGrokAPIKeyAndFullAccess(t *testing.T) {
	store := &ModelSettingsStore{Root: t.TempDir()}
	if _, err := store.Save(GrokRuntime, ModelSettingsUpdate{Provider: GrokAPIKeyProvider, APIKey: "xai-test"}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeACP{}
	fake.handle = fakeGrok("cached_token", func(f *fakeACP, message acpRPC) []string {
		return []string{grokUpdate(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ok"}}`), reply(message, `{"stopReason":"end_turn"}`)}
	}, nil)
	if _, err := (GrokAgent{Runner: fake, Settings: store}).Invoke(context.Background(), AgentRequest{Workspace: t.TempDir(), Prompt: "hi", PermissionMode: "full"}); err != nil {
		t.Fatal(err)
	}
	if fake.env[grokAPIKeyEnv] != "xai-test" || !strings.Contains(strings.Join(fake.args, " "), "--always-approve stdio") {
		t.Fatalf("args = %v env = %v", fake.args, fake.env)
	}
	methods := fake.methods()
	if len(methods) < 3 || methods[1] != "authenticate" || methods[2] != "session/new" {
		t.Fatalf("methods = %v", methods)
	}
	if params(fake.sent[1])["methodId"] != grokAPIKeyAuth {
		t.Fatalf("auth = %v", params(fake.sent[1]))
	}
	meta, _ := params(fake.sent[2])["_meta"].(map[string]any)
	if meta["yoloMode"] != true || meta["autoMode"] != nil {
		t.Fatalf("meta = %v", meta)
	}
}

func TestGrokAskModeAndPermissionKind(t *testing.T) {
	t.Setenv(grokAPIKeyEnv, "")
	fake := &fakeACP{}
	fake.handle = fakeGrok("cached_token", func(f *fakeACP, message acpRPC) []string {
		return []string{`{"jsonrpc":"2.0","id":0,"method":"session/request_permission","params":{"sessionId":"` + grokSession + `","toolCall":{"toolCallId":"call-9","kind":"edit","title":"Write ` + "`/w/a.txt`" + `","rawInput":{"file_path":"/w/a.txt"}},"options":[{"optionId":"allow-edits-session","kind":"allow_always"},{"optionId":"allow-once","kind":"allow_once"},{"optionId":"reject-once","kind":"reject_once"}]}}`}
	}, func(f *fakeACP, message acpRPC) []string {
		if string(message.ID) != "0" || message.Method != "" {
			return nil
		}
		var answer struct {
			Outcome struct{ OptionID string } `json:"outcome"`
		}
		_ = json.Unmarshal(message.Result, &answer)
		if answer.Outcome.OptionID != "allow-once" {
			return []string{`not json`}
		}
		return []string{grokUpdate(`{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"written"}}`), `{"jsonrpc":"2.0","id":4,"result":{"stopReason":"end_turn"}}`}
	})
	var asked ProviderPermissionRequest
	response, err := GrokAgent{Runner: fake}.Invoke(context.Background(), AgentRequest{Workspace: t.TempDir(), Prompt: "write", PermissionMode: "ask",
		PermissionHandler: func(_ context.Context, request ProviderPermissionRequest) (PermissionDecision, error) {
			asked = request
			return PermissionAllowOnce, nil
		}})
	if err != nil || response.Result != "written" || asked.Tool != "Edit" {
		t.Fatalf("response = %+v asked = %+v err = %v", response, asked, err)
	}
	for _, message := range fake.sent {
		if message.Method == "session/new" {
			if meta, _ := params(message)["_meta"].(map[string]any); meta["autoMode"] != nil || meta["yoloMode"] != nil {
				t.Fatalf("ask mode meta = %v", meta)
			}
		}
	}
}

func TestGrokNotLoggedInExplainsFix(t *testing.T) {
	t.Setenv(grokAPIKeyEnv, "")
	fake := &fakeACP{}
	fake.handle = func(f *fakeACP, message acpRPC) []string {
		switch message.Method {
		case "initialize":
			return []string{reply(message, grokInitialize(""))}
		case "session/new":
			return []string{`{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"Authentication required","data":"no auth method id provided"}}`}
		}
		return nil
	}
	_, err := GrokAgent{Runner: fake}.Invoke(context.Background(), AgentRequest{Workspace: t.TempDir(), Prompt: "hi"})
	if err == nil || !strings.Contains(err.Error(), "grok login") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(strings.Join(fake.methods(), ","), "authenticate") {
		t.Fatalf("must not start an interactive login: %v", fake.methods())
	}
}

func TestGrokModelErrorUsesData(t *testing.T) {
	t.Setenv(grokAPIKeyEnv, "")
	fake := &fakeACP{}
	fake.handle = fakeGrok("cached_token", func(f *fakeACP, message acpRPC) []string {
		return []string{`{"jsonrpc":"2.0","id":4,"error":{"code":-32603,"message":"Internal error","data":{"message":"API error (status 400 Bad Request): invalid-argument: Incorrect API key provided.","http_status":400}}}`}
	}, nil)
	_, err := GrokAgent{Runner: fake}.Invoke(context.Background(), AgentRequest{Workspace: t.TempDir(), Prompt: "hi"})
	if err == nil || !strings.Contains(err.Error(), "xAI API key 不可用") || !strings.Contains(err.Error(), "Incorrect API key") {
		t.Fatalf("err = %v", err)
	}
	if methods := fake.methods(); methods[len(methods)-1] != "session/close" {
		t.Fatalf("methods = %v", methods)
	}
}

func TestGrokCancelKeepsSession(t *testing.T) {
	t.Setenv(grokAPIKeyEnv, "")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var cancelled bool
	fake := &fakeACP{}
	fake.handle = fakeGrok("cached_token", func(f *fakeACP, message acpRPC) []string {
		cancel()
		return nil
	}, func(f *fakeACP, message acpRPC) []string {
		if message.Method == "session/cancel" {
			cancelled = true
			return []string{`{"jsonrpc":"2.0","id":4,"result":{"stopReason":"cancelled"}}`}
		}
		return nil
	})
	response, err := GrokAgent{Runner: fake}.Invoke(ctx, AgentRequest{Workspace: t.TempDir(), Prompt: "wait"})
	if !errors.Is(err, context.Canceled) || response.SessionID != grokSession || !cancelled {
		t.Fatalf("response = %+v err = %v cancelled = %v", response, err, cancelled)
	}
	if methods := fake.methods(); methods[len(methods)-1] != "session/close" {
		t.Fatalf("methods = %v", methods)
	}
}

func TestGrokDiscoverModels(t *testing.T) {
	fake := &fakeACP{}
	fake.handle = func(f *fakeACP, message acpRPC) []string {
		if message.Method == "initialize" {
			return []string{reply(message, grokInitialize(""))}
		}
		return nil
	}
	store := &ModelSettingsStore{Root: t.TempDir()}
	models, err := GrokAgent{Runner: fake, Settings: store}.DiscoverModels(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if models.DefaultModel != "grok-4.7" || len(models.Models) != 2 || strings.Join(models.Models[0].Efforts, ",") != "low,medium,high,xhigh" || models.Models[0].DefaultEffort != "high" || models.Models[1].Efforts != nil {
		t.Fatalf("models = %+v", models)
	}
	// 只读 initialize：不建会话。
	if methods := fake.methods(); len(methods) != 1 {
		t.Fatalf("methods = %v", methods)
	}
	// 设置里选的默认模型在目录里时作为默认。
	if _, err := store.Save(GrokRuntime, ModelSettingsUpdate{Provider: "native", Model: "grok-4.7-build-fast"}); err != nil {
		t.Fatal(err)
	}
	if models, err = (GrokAgent{Runner: fake, Settings: store}).DiscoverModels(context.Background(), t.TempDir()); err != nil || models.DefaultModel != "grok-4.7-build-fast" {
		t.Fatalf("models = %+v err = %v", models, err)
	}
}

func TestGrokModelSettingsValidation(t *testing.T) {
	store := &ModelSettingsStore{Root: t.TempDir()}
	if _, err := store.Save(GrokRuntime, ModelSettingsUpdate{Provider: GrokAPIKeyProvider, BaseURL: "https://api.x.ai", APIKey: "k"}); !errors.Is(err, ErrModelSettingsValidation) {
		t.Fatalf("base URL must be rejected, got %v", err)
	}
	if _, err := store.Save(GrokRuntime, ModelSettingsUpdate{Provider: DeepSeekAPIKeyProvider, APIKey: "k"}); !errors.Is(err, ErrModelSettingsValidation) {
		t.Fatalf("foreign provider must be rejected, got %v", err)
	}
	if saved, err := store.Save(GrokRuntime, ModelSettingsUpdate{Provider: GrokAPIKeyProvider, APIKey: "k"}); err != nil || !saved.HasAPIKey {
		t.Fatalf("saved = %+v err = %v", saved, err)
	}
}
