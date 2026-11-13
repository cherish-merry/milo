package runner

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestClaudeDecoderReportsContext(t *testing.T) {
	var got []AgentProgress
	decoder := newClaudeStreamDecoder(func(p AgentProgress) {
		if p.Kind == "context" {
			got = append(got, p)
		}
	})
	// 模型名只在这个测试里用，避免进程内记住的窗口影响其他测试。
	first := `{"type":"assistant","message":{"model":"claude-context-test","usage":{"input_tokens":10,"cache_creation_input_tokens":100,"cache_read_input_tokens":1000,"output_tokens":5},"content":[{"type":"text","text":"看一下"}]}}`
	for _, line := range []string{
		first,
		// 子 Agent 的调用有自己的上下文，不算进主会话。
		`{"type":"assistant","parent_tool_use_id":"agent-1","message":{"model":"claude-haiku-4-5","usage":{"input_tokens":50000,"output_tokens":1},"content":[]}}`,
		`{"type":"result","subtype":"success","session_id":"11111111-1111-4111-8111-111111111111","result":"ok","modelUsage":{"claude-haiku-4-5":{"contextWindow":200000},"claude-context-test":{"contextWindow":1000000}}}`,
	} {
		decoder.consume([]byte(line))
	}
	want := []AgentProgress{{Kind: "context", ContextUsed: 1115}, {Kind: "context", ContextUsed: 1115, ContextWindow: 1000000}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("context progress = %+v", got)
	}

	// 之后的会话在第一次模型调用时就带上这个模型报告过的窗口，不必等到本轮结束。
	got = nil
	decoder = newClaudeStreamDecoder(func(p AgentProgress) {
		if p.Kind == "context" {
			got = append(got, p)
		}
	})
	decoder.consume([]byte(first))
	if want := []AgentProgress{{Kind: "context", ContextUsed: 1115, ContextWindow: 1000000}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("context progress before result = %+v", got)
	}
}

// appServerTurnRunner 扮演 codex app-server：完成一轮对话，记下 turn/start 的参数。
type appServerTurnRunner struct {
	turnStart map[string]any
}

func (r *appServerTurnRunner) Run(context.Context, string, []string, string) ([]byte, []byte, error) {
	return nil, nil, nil
}

func (r *appServerTurnRunner) RunDuplex(ctx context.Context, _ string, _ []string, _ string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	send := func(value any) error {
		message := value.(map[string]any)
		if message["method"] == "turn/start" {
			r.turnStart = message["params"].(map[string]any)
		}
		return nil
	}
	thread := "11111111-1111-4111-8111-111111111111"
	for _, line := range []string{
		"",
		`{"id":1,"result":{}}`,
		`{"id":2,"result":{"thread":{"id":"` + thread + `"}}}`,
		`{"id":3,"result":{}}`,
		`{"method":"thread/tokenUsage/updated","params":{"threadId":"` + thread + `","tokenUsage":{"last":{"inputTokens":26783,"cachedInputTokens":4224,"outputTokens":5},"modelContextWindow":258400}}}`,
		`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"m1","text":"ok"}}}`,
		`{"method":"turn/completed","params":{"turn":{"status":"completed"}}}`,
	} {
		var data []byte
		if line != "" {
			data = []byte(line)
		}
		if err := receive(ctx, send, data); err != nil {
			if err == errClaudeTurnComplete {
				return nil, nil
			}
			return nil, err
		}
	}
	return nil, nil
}

func TestCodexAppServerEffortAndContext(t *testing.T) {
	runner := &appServerTurnRunner{}
	var context_ []AgentProgress
	request := AgentRequest{Task: true, Effort: "high", Prompt: "你好", Workspace: t.TempDir(), SessionID: "11111111-1111-4111-8111-111111111111",
		Observe: func(p AgentProgress) {
			if p.Kind == "context" {
				context_ = append(context_, p)
			}
		},
		PermissionHandler: func(context.Context, ProviderPermissionRequest) (PermissionDecision, error) {
			return PermissionDeny, nil
		},
	}
	if _, err := (CodexAgent{Runner: runner}).Invoke(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if runner.turnStart["effort"] != "high" {
		t.Fatalf("turn/start params = %v", runner.turnStart)
	}
	if len(context_) != 1 || context_[0].ContextUsed != 26788 || context_[0].ContextWindow != 258400 {
		t.Fatalf("context progress = %+v", context_)
	}
	request.Effort = "Not An Effort"
	if _, err := (CodexAgent{Runner: &appServerTurnRunner{}}).Invoke(context.Background(), request); err == nil {
		t.Fatal("invalid effort must be rejected before starting codex")
	}
}

func TestCodexExecPassesEffortAsConfig(t *testing.T) {
	runner := &codexExecRunner{}
	request := AgentRequest{Effort: "xhigh", Prompt: "你好", Workspace: t.TempDir(), SessionID: "11111111-1111-4111-8111-111111111111"}
	if _, err := (CodexAgent{Runner: runner}).Invoke(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if len(runner.args) < 2 || runner.args[0] != "-c" || runner.args[1] != `model_reasoning_effort="xhigh"` {
		t.Fatalf("args = %q", runner.args)
	}
}

// effortCatalogRunner 回放带思考强度的模型目录：Claude 的 initialize 或 Codex 的 model/list。
type effortCatalogRunner struct{ lines []string }

func (r effortCatalogRunner) Run(context.Context, string, []string, string) ([]byte, []byte, error) {
	return nil, nil, nil
}

func (r effortCatalogRunner) RunDuplex(ctx context.Context, _ string, _ []string, _ string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	send := func(any) error { return nil }
	for _, line := range append([]string{""}, r.lines...) {
		var data []byte
		if line != "" {
			data = []byte(line)
		}
		if err := receive(ctx, send, data); err != nil {
			if err == errClaudeTurnComplete {
				return nil, nil
			}
			return nil, err
		}
	}
	return nil, nil
}

func TestDiscoveredModelsCarryEfforts(t *testing.T) {
	models := []map[string]any{
		{"value": "opus", "displayName": "Opus 5.5", "supportsEffort": true, "supportedEffortLevels": []string{"low", "high", "xhigh", "Bad Level", "high"}},
		{"value": "haiku", "displayName": "Haiku 4.5", "supportsThinkingOff": true},
	}
	response, _ := json.Marshal(map[string]any{"type": "control_response", "response": map[string]any{"request_id": "milo-model-discovery", "subtype": "success", "response": map[string]any{"models": models}}})
	claude, err := (ClaudeCodeAgent{Runner: effortCatalogRunner{lines: []string{string(response)}}}).DiscoverModels(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(claude.Models[0].Efforts, []string{"low", "high", "xhigh"}) || claude.Models[1].Efforts != nil {
		t.Fatalf("claude efforts = %+v", claude.Models)
	}

	codex, err := (CodexAgent{Runner: effortCatalogRunner{lines: []string{
		`{"id":1,"result":{}}`,
		`{"id":2,"result":{"data":[{"model":"gpt-5.6-sol","displayName":"GPT-5.6-Sol","isDefault":true,"supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"max"},{"reasoningEffort":"ultra"}],"defaultReasoningEffort":"low"}]}}`,
	}}}).DiscoverModels(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if model := codex.Models[0]; !reflect.DeepEqual(model.Efforts, []string{"low", "max", "ultra"}) || model.DefaultEffort != "low" {
		t.Fatalf("codex model = %+v", model)
	}
}

// claudeArgsRunner 记下 claude 的参数，并回放一轮成功的结果。
type claudeArgsRunner struct{ args []string }

func (r *claudeArgsRunner) Run(context.Context, string, []string, string) ([]byte, []byte, error) {
	return nil, nil, nil
}

func (r *claudeArgsRunner) RunStream(_ context.Context, _ string, args []string, _ string, line func([]byte)) ([]byte, error) {
	r.args = append([]string(nil), args...)
	line([]byte(`{"type":"result","subtype":"success","session_id":"11111111-1111-4111-8111-111111111111","result":"ok"}`))
	return nil, nil
}

func TestClaudePassesEffort(t *testing.T) {
	runner := &claudeArgsRunner{}
	request := AgentRequest{Effort: "xhigh", Prompt: "你好", Workspace: t.TempDir(), SessionID: "11111111-1111-4111-8111-111111111111"}
	if _, err := (ClaudeCodeAgent{Runner: runner}).Invoke(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	for i, arg := range runner.args {
		if arg == "--effort" && i+1 < len(runner.args) && runner.args[i+1] == "xhigh" {
			return
		}
	}
	t.Fatalf("args = %q", runner.args)
}
