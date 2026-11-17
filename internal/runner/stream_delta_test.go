package runner

import (
	"context"
	"reflect"
	"testing"
)

// streamed 只留下流式增量（正文/思考），便于核对界面逐段收到的内容。
func streamed(progress []AgentProgress) []AgentProgress {
	var out []AgentProgress
	for _, p := range progress {
		switch p.Kind {
		case "text_delta", "thinking_delta", "text", "thinking":
			out = append(out, AgentProgress{Kind: p.Kind, Summary: p.Summary})
		}
	}
	return out
}

// ACP 运行器（grok/dsh）同一条消息逐段到达时，每段立即作为增量交给界面，不等整条消息结束；
// 同类的新一条消息前补空行，工具调用之后不补。
func TestACPStreamsChunksAsTheyArrive(t *testing.T) {
	fake := &fakeACP{}
	fake.handle = fakeGrok("cached_token", func(f *fakeACP, message acpRPC) []string {
		return []string{
			grokUpdate(`{"sessionUpdate":"agent_thought_chunk","messageId":"t1","content":{"type":"text","text":"pla"}}`),
			grokUpdate(`{"sessionUpdate":"agent_thought_chunk","messageId":"t1","content":{"type":"text","text":"n"}}`),
			grokUpdate(`{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"Hel"}}`),
			grokUpdate(`{"sessionUpdate":"agent_message_chunk","messageId":"m1","content":{"type":"text","text":"lo"}}`),
			grokUpdate(`{"sessionUpdate":"agent_message_chunk","messageId":"m2","content":{"type":"text","text":"Second"}}`),
			grokUpdate(`{"sessionUpdate":"tool_call","toolCallId":"call-1","title":"run_terminal_command","rawInput":{"command":"ls"}}`),
			grokUpdate(`{"sessionUpdate":"tool_call_update","toolCallId":"call-1","status":"completed","content":[{"type":"content","content":{"type":"text","text":"a.txt"}}]}`),
			grokUpdate(`{"sessionUpdate":"agent_message_chunk","messageId":"m3","content":{"type":"text","text":"DO"}}`),
			grokUpdate(`{"sessionUpdate":"agent_message_chunk","messageId":"m3","content":{"type":"text","text":"NE"}}`),
			reply(message, `{"stopReason":"end_turn"}`),
		}
	}, nil)
	var progress []AgentProgress
	response, err := GrokAgent{Runner: fake}.Invoke(context.Background(), AgentRequest{Workspace: t.TempDir(), Prompt: "hi",
		Observe: func(p AgentProgress) { progress = append(progress, p) }})
	if err != nil {
		t.Fatal(err)
	}
	if response.Result != "DONE" {
		t.Fatalf("result = %q", response.Result)
	}
	want := []AgentProgress{
		{Kind: "thinking_delta", Summary: "pla"}, {Kind: "thinking_delta", Summary: "n"},
		{Kind: "text_delta", Summary: "Hel"}, {Kind: "text_delta", Summary: "lo"}, {Kind: "text_delta", Summary: "\n\nSecond"},
		{Kind: "text_delta", Summary: "DO"}, {Kind: "text_delta", Summary: "NE"},
	}
	if got := streamed(progress); !reflect.DeepEqual(got, want) {
		t.Fatalf("streamed = %+v", got)
	}
}

// codexLinesRunner 扮演 codex app-server，按给定的通知完成一轮。
type codexLinesRunner struct{ lines []string }

func (r codexLinesRunner) Run(context.Context, string, []string, string) ([]byte, []byte, error) {
	return nil, nil, nil
}

func (r codexLinesRunner) RunDuplex(ctx context.Context, _ string, _ []string, _ string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	send := func(any) error { return nil }
	thread := "11111111-1111-4111-8111-111111111111"
	lines := append([]string{"", `{"id":1,"result":{}}`, `{"id":2,"result":{"thread":{"id":"` + thread + `"}}}`, `{"id":3,"result":{}}`}, r.lines...)
	for _, line := range append(lines, `{"method":"turn/completed","params":{"turn":{"status":"completed"}}}`) {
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

// Codex app-server 的正文和推理摘要按 item/agentMessage/delta、item/reasoning/summaryTextDelta 逐段交给界面；
// 已经流式发过的条目完成时不再整段重发，没流式发过的（老版本 codex）仍整段发。
func TestCodexAppServerStreamsDeltas(t *testing.T) {
	var progress []AgentProgress
	request := AgentRequest{Task: true, Prompt: "你好", Workspace: t.TempDir(), SessionID: "11111111-1111-4111-8111-111111111111",
		Observe: func(p AgentProgress) { progress = append(progress, p) },
		PermissionHandler: func(context.Context, ProviderPermissionRequest) (PermissionDecision, error) {
			return PermissionDeny, nil
		},
	}
	runner := codexLinesRunner{lines: []string{
		`{"method":"item/reasoning/summaryTextDelta","params":{"itemId":"r1","delta":"thin"}}`,
		`{"method":"item/reasoning/summaryTextDelta","params":{"itemId":"r1","delta":"k"}}`,
		`{"method":"item/completed","params":{"item":{"type":"reasoning","id":"r1","summary":["think"]}}}`,
		`{"method":"item/agentMessage/delta","params":{"itemId":"m1","delta":"Hel"}}`,
		`{"method":"item/agentMessage/delta","params":{"itemId":"m1","delta":"lo"}}`,
		`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"m1","text":"Hello"}}}`,
		`{"method":"item/agentMessage/delta","params":{"itemId":"m2","delta":"Bye"}}`,
		`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"m2","text":"Bye"}}}`,
		`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"m3","text":"Old style"}}}`,
	}}
	response, err := (CodexAgent{Runner: runner}).Invoke(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if response.Result != "Old style" {
		t.Fatalf("result = %q", response.Result)
	}
	got := streamed(progress)
	want := []AgentProgress{
		{Kind: "thinking_delta", Summary: "thin"}, {Kind: "thinking_delta", Summary: "k"},
		{Kind: "text_delta", Summary: "Hel"}, {Kind: "text_delta", Summary: "lo"}, {Kind: "text_delta", Summary: "\n\nBye"},
		{Kind: "text", Summary: "Old style"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("streamed = %+v", got)
	}
}
