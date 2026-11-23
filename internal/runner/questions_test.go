package runner

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

// questionDuplex 和 scriptedDuplex 一样按脚本模拟 CLI，另提供 idle：短时间内没有消息写给 CLI 时返回 nil，
// 用来确认被撤回的提问不会再收到应答。
type questionDuplex struct {
	script func(feed func(string) error, next func() map[string]any, idle func() map[string]any)
	t      *testing.T
}

func (d questionDuplex) RunDuplex(ctx context.Context, _ string, _ []string, _ string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	messages := make(chan map[string]any, 16)
	send := func(message any) error {
		data, err := json.Marshal(message)
		if err != nil {
			return err
		}
		var value map[string]any
		_ = json.Unmarshal(data, &value)
		messages <- value
		return nil
	}
	if err := receive(ctx, send, nil); err != nil {
		return nil, err
	}
	feed := func(line string) error { return receive(ctx, send, []byte(line)) }
	wait := func(limit time.Duration, fatal bool) map[string]any {
		select {
		case message := <-messages:
			return message
		case <-time.After(limit):
			if fatal {
				d.t.Fatal("timed out waiting for a message to the CLI")
			}
			return nil
		}
	}
	d.script(feed, func() map[string]any { return wait(2*time.Second, true) }, func() map[string]any { return wait(200*time.Millisecond, false) })
	return nil, nil
}

const claudeAskLine = `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","tool_use_id":"tu1","input":{"questions":[{"question":"用哪个数据库？","header":"数据库","options":[{"label":"Postgres","description":"推荐"},{"label":"SQLite","description":"轻量"}],"multiSelect":false},{"question":"要哪些功能？","header":"功能","options":[{"label":"导出","description":""},{"label":"搜索","description":""}],"multiSelect":true}]}}}`

func claudeQuestionTurn(t *testing.T, ask ProviderQuestionHandler, approve ProviderPermissionHandler, body func(feed func(string) error, next func() map[string]any, idle func() map[string]any)) (AgentResponse, error) {
	t.Helper()
	script := func(feed func(string) error, next func() map[string]any, idle func() map[string]any) {
		if next()["type"] != "control_request" {
			t.Fatal("expected initialize")
		}
		if err := feed(`{"type":"control_response","response":{"subtype":"success","request_id":"milo-initialize"}}`); err != nil {
			t.Fatal(err)
		}
		if userText(next()) != "写周报" {
			t.Fatal("expected the first message")
		}
		body(feed, next, idle)
	}
	if approve == nil {
		approve = func(context.Context, ProviderPermissionRequest) (PermissionDecision, error) {
			t.Error("the question was sent to the permission handler")
			return PermissionDeny, nil
		}
	}
	response, _, err := invokeClaudePermission(context.Background(), questionDuplex{script: script, t: t}, "claude", []string{"-p"}, t.TempDir(), "s", "写周报", "", nil, nil, approve, &TurnInbox{}, ask)
	return response, err
}

func controlDecision(t *testing.T, message map[string]any) map[string]any {
	t.Helper()
	response, _ := message["response"].(map[string]any)
	if message["type"] != "control_response" || response["request_id"] != "r1" {
		t.Fatalf("expected the control response for r1, got %v", message)
	}
	decision, _ := response["response"].(map[string]any)
	return decision
}

func finishClaude(t *testing.T, feed func(string) error) {
	t.Helper()
	if err := feed(`{"type":"result","subtype":"success","result":"好了","session_id":"s"}`); !errors.Is(err, errClaudeTurnComplete) {
		t.Fatalf("turn completion = %v", err)
	}
}

func TestClaudeAskUserQuestionIsAnsweredThroughTheQuestionHandler(t *testing.T) {
	var got ProviderQuestion
	ask := func(_ context.Context, q ProviderQuestion) (QuestionAnswer, error) {
		got = q
		return QuestionAnswer{Answers: map[string][]string{"q1": {"Postgres", "SQLite"}, "q2": {"导出", " ", "搜索"}}}, nil
	}
	response, err := claudeQuestionTurn(t, ask, nil, func(feed func(string) error, next func() map[string]any, _ func() map[string]any) {
		if err := feed(claudeAskLine); err != nil {
			t.Fatal(err)
		}
		decision := controlDecision(t, next())
		if decision["behavior"] != "allow" {
			t.Fatalf("decision = %v", decision)
		}
		input, _ := decision["updatedInput"].(map[string]any)
		answers, _ := input["answers"].(map[string]any)
		// 单选只取第一个；多选用 ", " 连接，空白项去掉；原来的 questions 原样保留。
		if answers["用哪个数据库？"] != "Postgres" || answers["要哪些功能？"] != "导出, 搜索" || len(answers) != 2 {
			t.Fatalf("answers = %v", answers)
		}
		if questions, _ := input["questions"].([]any); len(questions) != 2 {
			t.Fatalf("the original questions were not kept: %v", input)
		}
		finishClaude(t, feed)
	})
	if err != nil || response.Result != "好了" {
		t.Fatalf("response = %+v, %v", response, err)
	}
	if got.RequestID != "r1" || got.ToolUseID != "tu1" || got.SessionID != "s" || len(got.Questions) != 2 {
		t.Fatalf("question = %+v", got)
	}
	first, second := got.Questions[0], got.Questions[1]
	if first.ID != "q1" || first.Header != "数据库" || first.Multi || !first.AllowOther || len(first.Options) != 2 || first.Options[0].Label != "Postgres" || first.Options[0].Description != "推荐" {
		t.Fatalf("first question = %+v", first)
	}
	if second.ID != "q2" || !second.Multi {
		t.Fatalf("second question = %+v", second)
	}
}

func TestClaudeSkippedQuestionIsDeniedWithAnExplanation(t *testing.T) {
	for name, ask := range map[string]ProviderQuestionHandler{
		"skipped": func(context.Context, ProviderQuestion) (QuestionAnswer, error) {
			return QuestionAnswer{Skipped: true}, nil
		},
		"error": func(context.Context, ProviderQuestion) (QuestionAnswer, error) {
			return QuestionAnswer{}, errors.New("boom")
		},
		"no answer": func(context.Context, ProviderQuestion) (QuestionAnswer, error) {
			return QuestionAnswer{Answers: map[string][]string{"q1": {""}}}, nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := claudeQuestionTurn(t, ask, nil, func(feed func(string) error, next func() map[string]any, _ func() map[string]any) {
				_ = feed(claudeAskLine)
				decision := controlDecision(t, next())
				if decision["behavior"] != "deny" || decision["message"] != questionUnansweredMessage {
					t.Fatalf("decision = %v", decision)
				}
				finishClaude(t, feed)
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// blockingAsk 一直等到提问被撤回，然后仍返回一个回答：这个迟到的回答必须被丢弃。
func blockingAsk(asked, withdrawn chan struct{}) ProviderQuestionHandler {
	return func(ctx context.Context, _ ProviderQuestion) (QuestionAnswer, error) {
		close(asked)
		<-ctx.Done()
		close(withdrawn)
		return QuestionAnswer{Answers: map[string][]string{"q1": {"Postgres"}}}, nil
	}
}

func waitClosed(t *testing.T, ch chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting: %s", what)
	}
}

func TestClaudeQuestionIsWithdrawnByCancelRequestAndTurnEnd(t *testing.T) {
	for _, withdraw := range []string{"cancel", "result"} {
		t.Run(withdraw, func(t *testing.T) {
			asked, withdrawn := make(chan struct{}), make(chan struct{})
			_, err := claudeQuestionTurn(t, blockingAsk(asked, withdrawn), nil, func(feed func(string) error, _ func() map[string]any, idle func() map[string]any) {
				_ = feed(claudeAskLine)
				waitClosed(t, asked, "question asked")
				if withdraw == "cancel" {
					if err := feed(`{"type":"control_cancel_request","request_id":"r1"}`); err != nil {
						t.Fatal(err)
					}
					waitClosed(t, withdrawn, "question withdrawn")
					if message := idle(); message != nil {
						t.Fatalf("a withdrawn question was answered: %v", message)
					}
					finishClaude(t, feed)
					return
				}
				finishClaude(t, feed)
				waitClosed(t, withdrawn, "question withdrawn")
				if message := idle(); message != nil {
					t.Fatalf("a question was answered after the turn ended: %v", message)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestClaudeQuestionIsWithdrawnWhenTheProcessExits(t *testing.T) {
	asked, withdrawn := make(chan struct{}), make(chan struct{})
	_, _ = claudeQuestionTurn(t, blockingAsk(asked, withdrawn), nil, func(feed func(string) error, _ func() map[string]any, _ func() map[string]any) {
		_ = feed(claudeAskLine)
		waitClosed(t, asked, "question asked")
		// 脚本返回即进程退出，没有终态结果。
	})
	waitClosed(t, withdrawn, "question withdrawn on exit")
}

func TestClaudeDuplicateQuestionRequestIsRejected(t *testing.T) {
	asked, withdrawn := make(chan struct{}), make(chan struct{})
	_, _ = claudeQuestionTurn(t, blockingAsk(asked, withdrawn), nil, func(feed func(string) error, _ func() map[string]any, _ func() map[string]any) {
		_ = feed(claudeAskLine)
		waitClosed(t, asked, "question asked")
		if err := feed(claudeAskLine); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("duplicate request = %v", err)
		}
	})
	waitClosed(t, withdrawn, "question withdrawn on exit")
}

func TestClaudeAskUserQuestionWithoutQuestionHandlerKeepsThePermissionFlow(t *testing.T) {
	var tool string
	approve := func(_ context.Context, request ProviderPermissionRequest) (PermissionDecision, error) {
		tool = request.Tool
		return PermissionDeny, nil
	}
	_, err := claudeQuestionTurn(t, nil, approve, func(feed func(string) error, next func() map[string]any, _ func() map[string]any) {
		_ = feed(claudeAskLine)
		if decision := controlDecision(t, next()); decision["behavior"] != "deny" {
			t.Fatalf("decision = %v", decision)
		}
		finishClaude(t, feed)
	})
	if err != nil || tool != "AskUserQuestion" {
		t.Fatalf("tool = %q, err = %v", tool, err)
	}
}

func TestClaudeToolArgsOfferAskUserQuestionOnlyWhenItCanBeAnswered(t *testing.T) {
	ask := func(context.Context, ProviderQuestion) (QuestionAnswer, error) { return QuestionAnswer{}, nil }
	for _, c := range []struct {
		request AgentRequest
		want    bool
	}{
		{AgentRequest{}, false},
		{AgentRequest{PermissionHandler: allowAll}, false},
		{AgentRequest{QuestionHandler: ask}, false},
		{AgentRequest{PermissionHandler: allowAll, QuestionHandler: ask}, true},
	} {
		args, _, err := claudeToolArgs(c.request)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(strings.Join(args, " "), "AskUserQuestion"); got != c.want {
			t.Fatalf("args = %q, want AskUserQuestion = %v", args, c.want)
		}
	}
}

const codexAskLine = `{"id":7,"method":"item/tool/requestUserInput","params":{"threadId":"th","turnId":"tu","itemId":"it1","isBlocking":true,"questions":[{"id":"db","header":"数据库","question":"用哪个数据库？","isOther":true,"options":[{"label":"Postgres","description":"推荐"},{"label":"SQLite","description":"轻量"}]},{"id":"token","header":"令牌","question":"API 令牌？","isSecret":true,"options":null}]}}`

func codexQuestionTurn(t *testing.T, ask ProviderQuestionHandler, body func(feed func(string) error, next func() map[string]any, idle func() map[string]any)) (AgentResponse, error) {
	t.Helper()
	script := func(feed func(string) error, next func() map[string]any, idle func() map[string]any) {
		next() // initialize
		_ = feed(`{"id":1,"result":{}}`)
		next() // initialized
		next() // thread/start
		_ = feed(`{"id":2,"result":{"thread":{"id":"th"}}}`)
		next() // turn/start
		_ = feed(`{"id":3,"result":{"turn":{"id":"tu"}}}`)
		body(feed, next, idle)
	}
	response, _, err := invokeCodexPermission(context.Background(), questionDuplex{script: script, t: t}, "codex", t.TempDir(), "", "写周报", "", "", "", "", false, nil, nil, allowAll, &TurnInbox{}, ask, nil)
	return response, err
}

func finishCodex(t *testing.T, feed func(string) error) {
	t.Helper()
	_ = feed(`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"a","text":"完成"}}}`)
	if err := feed(`{"method":"turn/completed","params":{"turn":{"status":"completed"}}}`); !errors.Is(err, errClaudeTurnComplete) {
		t.Fatalf("turn completion = %v", err)
	}
}

func codexAnswers(t *testing.T, message map[string]any) map[string]any {
	t.Helper()
	result, _ := message["result"].(map[string]any)
	answers, ok := result["answers"].(map[string]any)
	if message["id"] != float64(7) || !ok {
		t.Fatalf("expected the reply to request 7, got %v", message)
	}
	return answers
}

func TestCodexRequestUserInputIsAnsweredThroughTheQuestionHandler(t *testing.T) {
	var got ProviderQuestion
	ask := func(_ context.Context, q ProviderQuestion) (QuestionAnswer, error) {
		got = q
		return QuestionAnswer{Answers: map[string][]string{"db": {"SQLite"}, "token": {"abc"}}}, nil
	}
	response, err := codexQuestionTurn(t, ask, func(feed func(string) error, next func() map[string]any, _ func() map[string]any) {
		if err := feed(codexAskLine); err != nil {
			t.Fatal(err)
		}
		answers := codexAnswers(t, next())
		db, _ := answers["db"].(map[string]any)["answers"].([]any)
		token, _ := answers["token"].(map[string]any)["answers"].([]any)
		if len(db) != 1 || db[0] != "SQLite" || len(token) != 1 || token[0] != "abc" {
			t.Fatalf("answers = %v", answers)
		}
		finishCodex(t, feed)
	})
	if err != nil || response.Result != "完成" {
		t.Fatalf("response = %+v, %v", response, err)
	}
	if got.RequestID != "7" || got.ToolUseID != "it1" || got.SessionID != "th" || len(got.Questions) != 2 {
		t.Fatalf("question = %+v", got)
	}
	db, token := got.Questions[0], got.Questions[1]
	if db.ID != "db" || db.Header != "数据库" || !db.AllowOther || db.Multi || len(db.Options) != 2 || db.Options[1].Label != "SQLite" {
		t.Fatalf("db question = %+v", db)
	}
	// 没有选项的题只能自由回答；isSecret 原样带上。
	if token.ID != "token" || !token.AllowOther || !token.Secret || len(token.Options) != 0 {
		t.Fatalf("token question = %+v", token)
	}
}

func TestCodexSkippedQuestionGetsEmptyAnswers(t *testing.T) {
	ask := func(context.Context, ProviderQuestion) (QuestionAnswer, error) {
		return QuestionAnswer{Skipped: true}, nil
	}
	_, err := codexQuestionTurn(t, ask, func(feed func(string) error, next func() map[string]any, _ func() map[string]any) {
		_ = feed(codexAskLine)
		if answers := codexAnswers(t, next()); len(answers) != 0 {
			t.Fatalf("answers = %v", answers)
		}
		finishCodex(t, feed)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCodexQuestionIsWithdrawnByResolutionAndTurnEnd(t *testing.T) {
	for _, withdraw := range []string{"resolved", "turn"} {
		t.Run(withdraw, func(t *testing.T) {
			asked, withdrawn := make(chan struct{}), make(chan struct{})
			_, err := codexQuestionTurn(t, blockingAsk(asked, withdrawn), func(feed func(string) error, _ func() map[string]any, idle func() map[string]any) {
				_ = feed(codexAskLine)
				waitClosed(t, asked, "question asked")
				if withdraw == "resolved" {
					if err := feed(`{"method":"serverRequest/resolved","params":{"threadId":"th","requestId":7}}`); err != nil {
						t.Fatal(err)
					}
					waitClosed(t, withdrawn, "question withdrawn")
					if message := idle(); message != nil {
						t.Fatalf("a withdrawn question was answered: %v", message)
					}
					finishCodex(t, feed)
					return
				}
				finishCodex(t, feed)
				waitClosed(t, withdrawn, "question withdrawn")
				if message := idle(); message != nil {
					t.Fatalf("a question was answered after the turn ended: %v", message)
				}
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCodexQuestionIsWithdrawnWhenTheProcessExits(t *testing.T) {
	asked, withdrawn := make(chan struct{}), make(chan struct{})
	_, _ = codexQuestionTurn(t, blockingAsk(asked, withdrawn), func(feed func(string) error, _ func() map[string]any, _ func() map[string]any) {
		_ = feed(codexAskLine)
		waitClosed(t, asked, "question asked")
	})
	waitClosed(t, withdrawn, "question withdrawn on exit")
}

func TestCodexDuplicateQuestionRequestIsRejected(t *testing.T) {
	asked, withdrawn := make(chan struct{}), make(chan struct{})
	_, _ = codexQuestionTurn(t, blockingAsk(asked, withdrawn), func(feed func(string) error, _ func() map[string]any, _ func() map[string]any) {
		_ = feed(codexAskLine)
		waitClosed(t, asked, "question asked")
		if err := feed(codexAskLine); err == nil || !strings.Contains(err.Error(), "duplicate") {
			t.Fatalf("duplicate request = %v", err)
		}
	})
	waitClosed(t, withdrawn, "question withdrawn on exit")
}

func TestCodexRequestUserInputFallsBackToEmptyAnswers(t *testing.T) {
	cases := map[string]struct {
		ask  ProviderQuestionHandler
		line string
	}{
		"no handler": {nil, codexAskLine},
		"other thread": {func(context.Context, ProviderQuestion) (QuestionAnswer, error) {
			t.Error("asked")
			return QuestionAnswer{}, nil
		}, strings.Replace(codexAskLine, `"threadId":"th"`, `"threadId":"other"`, 1)},
		"malformed request": {func(context.Context, ProviderQuestion) (QuestionAnswer, error) {
			t.Error("asked")
			return QuestionAnswer{}, nil
		}, `{"id":7,"method":"item/tool/requestUserInput","params":{"threadId":"th","questions":[]}}`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := codexQuestionTurn(t, c.ask, func(feed func(string) error, next func() map[string]any, _ func() map[string]any) {
				if err := feed(c.line); err != nil {
					t.Fatal(err)
				}
				if answers := codexAnswers(t, next()); len(answers) != 0 {
					t.Fatalf("answers = %v", answers)
				}
				finishCodex(t, feed)
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// CLI 在收到提问回答后可能额外回一条 control_response，不应中断这一轮。
func TestClaudeUnexpectedControlResponseAfterAnswerIsIgnored(t *testing.T) {
	ask := func(context.Context, ProviderQuestion) (QuestionAnswer, error) {
		return QuestionAnswer{Answers: map[string][]string{"q1": {"Postgres"}}}, nil
	}
	response, err := claudeQuestionTurn(t, ask, nil, func(feed func(string) error, next func() map[string]any, _ func() map[string]any) {
		if err := feed(claudeAskLine); err != nil {
			t.Fatal(err)
		}
		if decision := controlDecision(t, next()); decision["behavior"] != "allow" {
			t.Fatalf("decision = %v", decision)
		}
		if err := feed(`{"type":"control_response","response":{"subtype":"success","request_id":"r1"}}`); err != nil {
			t.Fatalf("unexpected control_response aborted the turn: %v", err)
		}
		if err := feed(`{"type":"control_response","response":{"subtype":"success","request_id":"milo-initialize"}}`); err != nil {
			t.Fatalf("repeated initialize response aborted the turn: %v", err)
		}
		finishClaude(t, feed)
	})
	if err != nil || response.Result != "好了" {
		t.Fatalf("response = %+v, %v", response, err)
	}
}
