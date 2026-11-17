package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"
	"sync"
)

// QuestionToolName 是执行步骤里「提问」这一步的工具名，界面按它显示名称和图标。
const QuestionToolName = "AskUser"

// miloAskTool 认出运行器自己为 Milo 的 AskUser MCP 工具记下的步骤（mcp__milo__AskUser、milo/AskUser 等），
// 不含 Claude 的 AskUserQuestion：那一步和提问共用 tool_use ID，在界面上合成一行。
var miloAskTool = regexp.MustCompile(`(^|[^A-Za-z])AskUser$`)

// ObserveQuestions 把每次提问记成一个执行步骤：等待回答时是进行中的工具调用，回答、跳过或撤回后完成。
// 返回包装后的提问处理和进度回调；运行器自己为 AskUser MCP 调用记的步骤会被过滤掉，避免同一次提问出现两行。
// 运行器带 tool_use ID 的提问（Claude 的 AskUserQuestion、Codex 的 request_user_input）沿用这个 ID。
func ObserveQuestions(ask ProviderQuestionHandler, observe func(AgentProgress), zh bool) (ProviderQuestionHandler, func(AgentProgress)) {
	if ask == nil || observe == nil {
		return ask, observe
	}
	var mu sync.Mutex
	dropped := map[string]bool{}
	filtered := func(p AgentProgress) {
		if p.Tool != QuestionToolName && (p.Kind == "tool_use" || p.Kind == "tool_result" || p.Kind == "tool_progress" || p.Kind == "denied") {
			mu.Lock()
			skip := dropped[p.ToolUseID]
			if !skip && p.ToolUseID != "" && (miloAskTool.MatchString(p.Tool) || miloAskTool.MatchString(p.Summary)) {
				dropped[p.ToolUseID], skip = true, true
			}
			mu.Unlock()
			if skip {
				return
			}
		}
		observe(p)
	}
	wrapped := func(ctx context.Context, q ProviderQuestion) (QuestionAnswer, error) {
		id := q.ToolUseID
		if id == "" || strings.HasPrefix(q.RequestID, "askuser-") {
			raw := make([]byte, 6)
			_, _ = rand.Read(raw)
			id = "ask-" + hex.EncodeToString(raw)
		}
		observe(AgentProgress{Kind: "tool_use", SessionID: q.SessionID, Tool: QuestionToolName, ToolUseID: id, Summary: questionStepSummary(q.Questions, zh)})
		answer, err := ask(ctx, q)
		observe(AgentProgress{Kind: "tool_result", SessionID: q.SessionID, Tool: QuestionToolName, ToolUseID: id, Detail: questionStepResult(q.Questions, answer, err, zh)})
		return answer, err
	}
	return wrapped, filtered
}

// questionStepSummary 是这一步的参数摘要：第一题的标签或题目，多题时注明题数。
func questionStepSummary(items []QuestionItem, zh bool) string {
	if len(items) == 0 {
		return ""
	}
	first := strings.TrimSpace(items[0].Header)
	if first == "" {
		first = strings.TrimSpace(items[0].Question)
	}
	if len(items) == 1 {
		return first
	}
	if zh {
		return fmt.Sprintf("%s 等 %d 个问题", first, len(items))
	}
	return fmt.Sprintf("%s (+%d more)", first, len(items)-1)
}

// questionStepResult 是这一步的结果：逐题列出回答，保密题只显示已填写；跳过、撤回各写一句。
func questionStepResult(items []QuestionItem, answer QuestionAnswer, err error, zh bool) string {
	if err != nil {
		if zh {
			return "提问已撤回"
		}
		return "Question withdrawn"
	}
	if answer.Skipped || !answered(items, answer, nil) {
		if zh {
			return "已跳过"
		}
		return "Skipped"
	}
	lines := make([]string, 0, len(items))
	for _, item := range items {
		values := answer.Answers[item.ID]
		text := strings.Join(values, "、")
		if !zh {
			text = strings.Join(values, ", ")
		}
		if item.Secret && len(values) > 0 {
			text = "••••••"
		}
		label := strings.TrimSpace(item.Header)
		if label == "" {
			label = strings.TrimSpace(item.Question)
		}
		if zh {
			lines = append(lines, "「"+label+"」："+text)
		} else {
			lines = append(lines, label+": "+text)
		}
	}
	return strings.Join(lines, "\n")
}
