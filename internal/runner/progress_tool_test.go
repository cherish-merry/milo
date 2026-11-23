package runner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestUpdateProgressToolIsServedAndCalled(t *testing.T) {
	var got json.RawMessage
	server, err := startMiloToolServer(context.Background(), "s", nil, func(_ context.Context, args json.RawMessage) (string, error) {
		got = args
		return "ok", nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	list := askRPC(t, server.URL, "tools/list", nil)
	tools, _ := list["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != UpdateProgressToolName {
		t.Fatalf("only UpdateProgress should be listed without a question handler: %v", list)
	}
	call := askRPC(t, server.URL, "tools/call", map[string]any{"name": UpdateProgressToolName, "arguments": map[string]any{"id": "a", "status": "completed"}})
	result, _ := call["result"].(map[string]any)
	if result["isError"] != false || !strings.Contains(string(got), `"completed"`) {
		t.Fatalf("call = %v, args = %s", call, got)
	}
	// 没有提问处理时 AskUser 不可用。
	ask := askRPC(t, server.URL, "tools/call", map[string]any{"name": AskUserToolName, "arguments": map[string]any{}})
	if result, _ := ask["result"].(map[string]any); result["isError"] != true {
		t.Fatalf("AskUser must be unavailable: %v", ask)
	}
}

func TestUpdateProgressToolReportsHandlerErrors(t *testing.T) {
	server, err := startMiloToolServer(context.Background(), "s", nil, func(context.Context, json.RawMessage) (string, error) {
		return "", errors.New("清单里没有 x")
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	call := askRPC(t, server.URL, "tools/call", map[string]any{"name": UpdateProgressToolName, "arguments": map[string]any{"id": "x"}})
	result, _ := call["result"].(map[string]any)
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if result["isError"] != true || !strings.Contains(text, "清单里没有 x") {
		t.Fatalf("call = %v", call)
	}
}

func TestClaudeToolArgsAttachTheProgressServer(t *testing.T) {
	noop := func(context.Context, json.RawMessage) (string, error) { return "", nil }
	memoryTool := MiloTool{Definition: map[string]any{"name": "Remember"}}
	args, _, err := claudeToolArgs(AgentRequest{Workspace: t.TempDir(), Progress: noop, MiloTools: []MiloTool{memoryTool}}, "http://127.0.0.1:1/mcp/t")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	if !strings.Contains(joined, `"milo_task"`) || !strings.Contains(joined, claudeProgressTool) || !strings.Contains(joined, "mcp__milo_task__Remember") {
		t.Fatalf("args = %v", args)
	}
	args, _, _ = claudeToolArgs(AgentRequest{Workspace: t.TempDir()})
	if strings.Contains(strings.Join(args, " "), "--mcp-config") {
		t.Fatalf("no progress server means no MCP config: %v", args)
	}
}
