package runner

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestObserveQuestionsRecordsStep(t *testing.T) {
	var got []AgentProgress
	items := []QuestionItem{{ID: "q1", Header: "平台", Question: "在哪运行？"}, {ID: "q2", Question: "密钥？", Secret: true}}
	ask := func(context.Context, ProviderQuestion) (QuestionAnswer, error) {
		return QuestionAnswer{Answers: map[string][]string{"q1": {"浏览器"}, "q2": {"sk-123"}}}, nil
	}
	handler, observe := ObserveQuestions(ask, func(p AgentProgress) { got = append(got, p) }, true)
	// 运行器自己为 AskUser MCP 记的步骤被过滤，其他工具照常。
	observe(AgentProgress{Kind: "tool_result", Tool: "mcp_tool_call", ToolUseID: "item-1", Summary: "milo/AskUser"})
	observe(AgentProgress{Kind: "tool_use", Tool: "mcp__milo__AskUser", ToolUseID: "tu-2"})
	observe(AgentProgress{Kind: "tool_result", ToolUseID: "tu-2"})
	observe(AgentProgress{Kind: "tool_use", Tool: "AskUserQuestion", ToolUseID: "toolu_1"})
	observe(AgentProgress{Kind: "tool_use", Tool: "Bash", ToolUseID: "b1"})
	if _, err := handler(context.Background(), ProviderQuestion{RequestID: "r1", ToolUseID: "call_9", Questions: items}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[0].Tool != "AskUserQuestion" || got[1].Tool != "Bash" {
		t.Fatalf("progress = %+v", got)
	}
	use, result := got[2], got[3]
	if use.Kind != "tool_use" || use.Tool != QuestionToolName || use.ToolUseID != "call_9" || use.Summary != "平台 等 2 个问题" {
		t.Fatalf("use = %+v", use)
	}
	if result.Kind != "tool_result" || result.ToolUseID != "call_9" || strings.Contains(result.Detail, "sk-123") || !strings.Contains(result.Detail, "「平台」：浏览器") || !strings.Contains(result.Detail, "••••••") {
		t.Fatalf("result = %+v", result)
	}
}

func TestObserveQuestionsSkipAndWithdraw(t *testing.T) {
	var got []AgentProgress
	items := []QuestionItem{{ID: "q1", Question: "Where?"}}
	for _, c := range []struct {
		answer QuestionAnswer
		err    error
		want   string
	}{{QuestionAnswer{Skipped: true}, nil, "Skipped"}, {QuestionAnswer{}, errors.New("gone"), "Question withdrawn"}} {
		got = nil
		handler, _ := ObserveQuestions(func(context.Context, ProviderQuestion) (QuestionAnswer, error) { return c.answer, c.err }, func(p AgentProgress) { got = append(got, p) }, false)
		_, _ = handler(context.Background(), ProviderQuestion{RequestID: "askuser-1", ToolUseID: "1", Questions: items})
		if len(got) != 2 || got[1].Detail != c.want || !strings.HasPrefix(got[0].ToolUseID, "ask-") || got[0].ToolUseID != got[1].ToolUseID {
			t.Fatalf("progress = %+v", got)
		}
	}
	if h, o := ObserveQuestions(nil, func(AgentProgress) {}, true); h != nil || o == nil {
		t.Fatal("nil handler must stay nil")
	}
}
