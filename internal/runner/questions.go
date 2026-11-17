package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// 运行器自带的提问（Claude Code 的 AskUserQuestion、Codex 的 item/tool/requestUserInput）
// 统一成 ProviderQuestion 交给 Milo，用户在问题卡上回答后，答案作为这次工具调用的结果回给运行器，
// Agent 不用结束这一轮就能接着做。

// QuestionOption 是一个可选答案；Label 也是回给运行器的答案文本。
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// QuestionItem 是一道题。ID 在本次提问内唯一，QuestionAnswer.Answers 按它取答案。
type QuestionItem struct {
	ID       string           `json:"id"`
	Header   string           `json:"header,omitempty"`
	Question string           `json:"question"`
	Options  []QuestionOption `json:"options,omitempty"`
	// Multi 为 true 时可以多选。
	Multi bool `json:"multi,omitempty"`
	// AllowOther 为 true 时用户可以不选选项、自己写答案。
	AllowOther bool `json:"allow_other,omitempty"`
	// Secret 为 true 时答案是敏感信息（Codex 的 isSecret），界面不应回显。
	Secret bool `json:"secret,omitempty"`
}

// ProviderQuestion 只能由运行器真实发起的提问产生；一次可带多道题。
type ProviderQuestion struct {
	RequestID string
	SessionID string
	ToolUseID string
	Questions []QuestionItem
}

// QuestionAnswer 是用户的回答：Answers 以 QuestionItem.ID 为键，值是选中的选项 Label 或自定义文本。
// Skipped 表示用户跳过、不回答。
type QuestionAnswer struct {
	Answers map[string][]string
	Skipped bool
}

// ProviderQuestionHandler 等待用户回答；ctx 结束（运行器撤回提问、进程退出、这一轮结束）时应尽快返回，
// 此时返回的答案会被丢弃。返回 error 等同于跳过。
type ProviderQuestionHandler func(context.Context, ProviderQuestion) (QuestionAnswer, error)

const claudeAskUserQuestionTool = "AskUserQuestion"

// questionUnansweredMessage 是用户没有回答时回给 Agent 的说明。
const questionUnansweredMessage = "用户没有回答这个问题；请按推荐项继续，或在回复里说明需要用户决定的事"

// claudeQuestionTool 返回要追加到 --tools 白名单的提问工具：只有能交互回答（有审批通道和提问处理）时才开放，
// 否则 Agent 调用了也没人能回答。
func claudeQuestionTool(r AgentRequest) string {
	if r.QuestionHandler == nil || r.PermissionHandler == nil {
		return ""
	}
	return "," + claudeAskUserQuestionTool
}

// answerValues 清理一道题的答案：去掉空白项，单选只保留第一个。
func answerValues(item QuestionItem, values []string) []string {
	var out []string
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			out = append(out, value)
		}
	}
	if !item.Multi && len(out) > 1 {
		out = out[:1]
	}
	return out
}

// answered 报告回答是否有效：未跳过、没有出错，并且至少答了一道题。
func answered(items []QuestionItem, answer QuestionAnswer, err error) bool {
	if err != nil || answer.Skipped {
		return false
	}
	for _, item := range items {
		if len(answerValues(item, answer.Answers[item.ID])) > 0 {
			return true
		}
	}
	return false
}

// parseClaudeQuestions 解析 AskUserQuestion 的输入：
// {"questions":[{"question","header","options":[{"label","description"}],"multiSelect"}]}。
// Claude 自动提供“其他”选项，所以每题都允许自定义回答；题目 ID 按顺序编号为 q1、q2……
func parseClaudeQuestions(input json.RawMessage) ([]QuestionItem, error) {
	var value struct {
		Questions []struct {
			Question string           `json:"question"`
			Header   string           `json:"header"`
			Options  []QuestionOption `json:"options"`
			Multi    bool             `json:"multiSelect"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(input, &value); err != nil {
		return nil, fmt.Errorf("invalid AskUserQuestion input: %w", err)
	}
	if len(value.Questions) == 0 {
		return nil, errors.New("AskUserQuestion input has no questions")
	}
	items := make([]QuestionItem, 0, len(value.Questions))
	seen := map[string]bool{}
	for i, q := range value.Questions {
		if strings.TrimSpace(q.Question) == "" || seen[q.Question] {
			// 答案按题目原文回传，题目为空或重复时无法对应。
			return nil, errors.New("AskUserQuestion input has an empty or duplicate question")
		}
		seen[q.Question] = true
		items = append(items, QuestionItem{ID: fmt.Sprintf("q%d", i+1), Header: q.Header, Question: q.Question, Options: q.Options, Multi: q.Multi, AllowOther: true})
	}
	return items, nil
}

// claudeQuestionDecision 生成 can_use_tool 的应答：回答了就放行，updatedInput 为原输入加上
// "answers": {题目原文: 答案}（多选用 ", " 连接，与 Claude Code 自己的问题卡一致）；跳过或出错则拒绝并说明。
func claudeQuestionDecision(input json.RawMessage, items []QuestionItem, answer QuestionAnswer, err error) map[string]any {
	deny := map[string]any{"behavior": "deny", "message": questionUnansweredMessage}
	if !answered(items, answer, err) {
		return deny
	}
	var updated map[string]any
	if json.Unmarshal(input, &updated) != nil || updated == nil {
		return deny
	}
	answers := map[string]string{}
	for _, item := range items {
		if values := answerValues(item, answer.Answers[item.ID]); len(values) > 0 {
			answers[item.Question] = strings.Join(values, ", ")
		}
	}
	updated["answers"] = answers
	return map[string]any{"behavior": "allow", "updatedInput": updated}
}

// parseCodexQuestions 解析 item/tool/requestUserInput 的参数（字段名按 codex app-server generate-json-schema 核对）：
// {"threadId","turnId","itemId","isBlocking","questions":[{"id","header","question","isOther","isSecret","options":[{"label","description"}]|null}]}。
// 没有选项的题只能自由回答。
func parseCodexQuestions(params json.RawMessage) (itemID, threadID string, items []QuestionItem, err error) {
	var value struct {
		ThreadID  string `json:"threadId"`
		ItemID    string `json:"itemId"`
		Questions []struct {
			ID       string           `json:"id"`
			Header   string           `json:"header"`
			Question string           `json:"question"`
			IsOther  bool             `json:"isOther"`
			IsSecret bool             `json:"isSecret"`
			Options  []QuestionOption `json:"options"`
		} `json:"questions"`
	}
	if err = json.Unmarshal(params, &value); err != nil {
		return "", "", nil, fmt.Errorf("invalid codex user input request: %w", err)
	}
	if value.ItemID == "" || value.ThreadID == "" || len(value.Questions) == 0 {
		return "", "", nil, errors.New("incomplete codex user input request")
	}
	seen := map[string]bool{}
	for _, q := range value.Questions {
		if q.ID == "" || seen[q.ID] {
			return "", "", nil, errors.New("codex user input request has an empty or duplicate question id")
		}
		seen[q.ID] = true
		items = append(items, QuestionItem{ID: q.ID, Header: q.Header, Question: q.Question, Options: q.Options, AllowOther: q.IsOther || len(q.Options) == 0, Secret: q.IsSecret})
	}
	return value.ItemID, value.ThreadID, items, nil
}

// codexQuestionResult 生成 requestUserInput 的应答：{"answers": {题目 id: {"answers": [...]}}}。
// 跳过或出错时回空答案，与没有提问处理时的行为一致。
func codexQuestionResult(items []QuestionItem, answer QuestionAnswer, err error) map[string]any {
	answers := map[string]any{}
	if answered(items, answer, err) {
		for _, item := range items {
			if values := answerValues(item, answer.Answers[item.ID]); len(values) > 0 {
				answers[item.ID] = map[string]any{"answers": values}
			}
		}
	}
	return map[string]any{"answers": answers}
}
