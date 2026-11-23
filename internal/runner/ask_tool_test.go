package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func askRPC(t *testing.T, url, method string, params any) map[string]any {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	response, err := http.Post(url, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var value map[string]any
	if err := json.NewDecoder(response.Body).Decode(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func askCallText(t *testing.T, value map[string]any) (string, bool) {
	t.Helper()
	result, _ := value["result"].(map[string]any)
	content, _ := result["content"].([]any)
	if len(content) != 1 {
		t.Fatalf("tool result = %v", value)
	}
	failed, _ := result["isError"].(bool)
	return content[0].(map[string]any)["text"].(string), failed
}

var askUserArguments = map[string]any{"questions": []any{
	map[string]any{"question": "用哪个数据库？", "header": "数据库", "multiSelect": false, "options": []any{map[string]any{"label": "Postgres", "description": "推荐"}, map[string]any{"label": "SQLite", "description": "轻量"}}},
	map[string]any{"question": "要哪些功能？", "header": "功能", "multiSelect": true, "options": []any{map[string]any{"label": "导出", "description": ""}, map[string]any{"label": "搜索", "description": ""}}},
}}

func TestAskUserToolServesTheMCPHandshakeAndToolList(t *testing.T) {
	server, err := startAskToolServer(context.Background(), "s", func(context.Context, ProviderQuestion) (QuestionAnswer, error) { return QuestionAnswer{}, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if !strings.HasPrefix(server.URL, "http://127.0.0.1:") {
		t.Fatalf("the AskUser server must listen on loopback only: %s", server.URL)
	}
	initialize := askRPC(t, server.URL, "initialize", map[string]any{"protocolVersion": "2025-06-18"})
	if result, _ := initialize["result"].(map[string]any); result["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize = %v", initialize)
	}
	list := askRPC(t, server.URL, "tools/list", nil)
	tools, _ := list["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 1 || tools[0].(map[string]any)["name"] != AskUserToolName {
		t.Fatalf("tools/list = %v", list)
	}
	if unknown := askRPC(t, server.URL, "resources/list", nil); unknown["error"] == nil {
		t.Fatalf("unknown methods must be rejected: %v", unknown)
	}
	// 没有令牌的地址不提供服务。
	if response, err := http.Post(strings.Split(server.URL, "/mcp/")[0]+"/mcp/other", "application/json", strings.NewReader(`{}`)); err != nil || response.StatusCode != http.StatusNotFound {
		t.Fatalf("a wrong token was served: %v %v", response, err)
	}
}

func TestAskUserToolWaitsForTheAnswer(t *testing.T) {
	var got ProviderQuestion
	ask := func(_ context.Context, q ProviderQuestion) (QuestionAnswer, error) {
		got = q
		return QuestionAnswer{Answers: map[string][]string{"q1": {"SQLite"}, "q2": {"导出", "搜索"}}}, nil
	}
	server, err := startAskToolServer(context.Background(), "s", ask)
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	text, failed := askCallText(t, askRPC(t, server.URL, "tools/call", map[string]any{"name": AskUserToolName, "arguments": askUserArguments}))
	if failed || text != "用户的回答：\n「用哪个数据库？」：SQLite\n「要哪些功能？」：导出, 搜索" {
		t.Fatalf("result = %q (failed %v)", text, failed)
	}
	if got.SessionID != "s" || !strings.HasPrefix(got.RequestID, "askuser-") || len(got.Questions) != 2 || !got.Questions[0].AllowOther || !got.Questions[1].Multi {
		t.Fatalf("question = %+v", got)
	}
}

func TestAskUserToolReportsSkippedAndInvalidQuestions(t *testing.T) {
	server, err := startAskToolServer(context.Background(), "s", func(context.Context, ProviderQuestion) (QuestionAnswer, error) {
		return QuestionAnswer{Skipped: true}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	if text, failed := askCallText(t, askRPC(t, server.URL, "tools/call", map[string]any{"name": AskUserToolName, "arguments": askUserArguments})); failed || text != questionUnansweredMessage {
		t.Fatalf("skipped result = %q (failed %v)", text, failed)
	}
	if text, failed := askCallText(t, askRPC(t, server.URL, "tools/call", map[string]any{"name": AskUserToolName, "arguments": map[string]any{"questions": []any{}}})); !failed || !strings.Contains(text, "Invalid AskUser input") {
		t.Fatalf("invalid result = %q (failed %v)", text, failed)
	}
}

func TestAskUserToolWithdrawsTheQuestionWhenTheTurnEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	asked, withdrawn := make(chan struct{}), make(chan struct{})
	server, err := startAskToolServer(ctx, "s", blockingAsk(asked, withdrawn))
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	done := make(chan struct{})
	go func() {
		defer close(done)
		body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": AskUserToolName, "arguments": askUserArguments}})
		if response, err := http.Post(server.URL, "application/json", bytes.NewReader(body)); err == nil {
			response.Body.Close()
		}
	}()
	waitClosed(t, asked, "question asked")
	cancel()
	waitClosed(t, withdrawn, "question withdrawn")
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the pending tool call was not released")
	}
}

func TestAskUserToolIsOfferedToCodexAndACPRunners(t *testing.T) {
	args := strings.Join(codexAskToolArgs("http://127.0.0.1:1/mcp/x"), " ")
	for _, want := range []string{`mcp_servers.milo.url="http://127.0.0.1:1/mcp/x"`, "mcp_servers.milo.tool_timeout_sec=86400", `mcp_servers.milo.default_tools_approval_mode="approve"`} {
		if !strings.Contains(args, want) {
			t.Fatalf("codex args %q lack %q", args, want)
		}
	}
	turn := &acpTurn{askURL: "http://127.0.0.1:1/mcp/x"}
	if servers := turn.mcpServers(); len(servers) != 0 {
		t.Fatalf("a runner without HTTP MCP got %v", servers)
	}
	turn.askHTTP = true
	servers := turn.mcpServers()
	if len(servers) != 1 || servers[0].(map[string]any)["url"] != turn.askURL || servers[0].(map[string]any)["type"] != "http" {
		t.Fatalf("mcpServers = %v", servers)
	}
}

// argsDuplex 记下启动参数，其余交给 questionDuplex。
type argsDuplex struct {
	questionDuplex
	args *[]string
}

func (d argsDuplex) RunDuplex(ctx context.Context, name string, args []string, dir string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	*d.args = append([]string(nil), args...)
	return d.questionDuplex.RunDuplex(ctx, name, args, dir, receive)
}

func TestCodexAppServerGetsTheAskUserToolOnlyWithAQuestionHandler(t *testing.T) {
	for _, withHandler := range []bool{true, false} {
		var ask ProviderQuestionHandler
		if withHandler {
			ask = func(context.Context, ProviderQuestion) (QuestionAnswer, error) { return QuestionAnswer{}, nil }
		}
		var args []string
		script := func(feed func(string) error, next func() map[string]any, _ func() map[string]any) {
			next()
			_ = feed(`{"id":1,"result":{}}`)
			next()
			next()
			_ = feed(`{"id":2,"result":{"thread":{"id":"th"}}}`)
			next()
			_ = feed(`{"id":3,"result":{"turn":{"id":"tu"}}}`)
			finishCodex(t, feed)
		}
		duplex := argsDuplex{questionDuplex{script: script, t: t}, &args}
		if _, _, err := invokeCodexPermission(context.Background(), duplex, "codex", t.TempDir(), "", "写周报", "", "", "", "", false, nil, nil, allowAll, &TurnInbox{}, ask, nil); err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(args, " ")
		if got := strings.Contains(joined, "mcp_servers.milo.url="); got != withHandler || args[len(args)-2] != "app-server" || args[len(args)-1] != "--stdio" {
			t.Fatalf("handler %v: args = %q", withHandler, args)
		}
	}
}
