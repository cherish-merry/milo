package runner

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// scriptedDuplex 按脚本模拟 CLI：next 取 Milo 写给 CLI 的下一条消息，feed 把 CLI 的一行输出交给 Milo。
type scriptedDuplex struct {
	script func(t *testing.T, feed func(string) error, next func() map[string]any)
	t      *testing.T
}

func (d scriptedDuplex) RunDuplex(ctx context.Context, _ string, _ []string, _ string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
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
	next := func() map[string]any {
		select {
		case message := <-messages:
			return message
		case <-time.After(2 * time.Second):
			d.t.Fatal("timed out waiting for a message to the CLI")
			return nil
		}
	}
	d.script(d.t, feed, next)
	return nil, nil
}

func allowAll(context.Context, ProviderPermissionRequest) (PermissionDecision, error) {
	return PermissionAllowOnce, nil
}

func userText(message map[string]any) string {
	content, _ := message["message"].(map[string]any)["content"].([]any)
	for _, block := range content {
		if block := block.(map[string]any); block["type"] == "text" {
			return block["text"].(string)
		}
	}
	return ""
}

func TestClaudeTurnWaitsUntilSteeredMessagesAreRead(t *testing.T) {
	var read []string
	inbox := &TurnInbox{OnRead: func(id string) { read = append(read, id) }}
	script := func(t *testing.T, feed func(string) error, next func() map[string]any) {
		if next()["type"] != "control_request" {
			t.Fatal("expected initialize")
		}
		if err := feed(`{"type":"control_response","response":{"subtype":"success","request_id":"milo-initialize"}}`); err != nil {
			t.Fatal(err)
		}
		if userText(next()) != "写周报" {
			t.Fatal("expected the first message")
		}
		if err := inbox.Send(TurnInput{ID: "m1", Text: "加上同比"}); err != nil {
			t.Fatal(err)
		}
		if userText(next()) != "加上同比" {
			t.Fatal("the steered message should be written to the CLI")
		}
		_ = feed(`{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"写周报"}]}}`)
		// 结果出来时追加的消息还没读到：CLI 会接着处理，这一轮还没结束。
		if err := feed(`{"type":"result","subtype":"success","result":"初稿好了","session_id":"s"}`); err != nil {
			t.Fatalf("the turn ended before the steered message was read: %v", err)
		}
		_ = feed(`{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"加上同比"}]}}`)
		if err := feed(`{"type":"result","subtype":"success","result":"加好了","session_id":"s"}`); !errors.Is(err, errClaudeTurnComplete) {
			t.Fatalf("the turn should end once every message was read: %v", err)
		}
		if err := inbox.Send(TurnInput{ID: "m2", Text: "太晚了"}); !errors.Is(err, ErrTurnNotSteerable) {
			t.Fatalf("a finished turn accepted a message: %v", err)
		}
	}
	response, _, err := invokeClaudePermission(context.Background(), scriptedDuplex{script: script, t: t}, "claude", []string{"-p"}, t.TempDir(), "s", "写周报", "", nil, nil, allowAll, inbox, nil)
	if err != nil || response.Result != "加好了" || len(response.Unconsumed) != 0 {
		t.Fatalf("response = %+v, %v", response, err)
	}
	if len(read) != 1 || read[0] != "m1" {
		t.Fatalf("read notifications = %q", read)
	}
}

func TestCodexSteersTheRunningTurnAndReportsUnreadMessages(t *testing.T) {
	var read []string
	inbox := &TurnInbox{OnRead: func(id string) { read = append(read, id) }}
	type sent struct {
		id  string
		err error
	}
	results := make(chan sent, 3)
	steer := func(id string) { results <- sent{id, inbox.Send(TurnInput{ID: id, Text: "补充 " + id})} }
	script := func(t *testing.T, feed func(string) error, next func() map[string]any) {
		next() // initialize
		_ = feed(`{"id":1,"result":{}}`)
		next() // initialized
		next() // thread/start
		_ = feed(`{"id":2,"result":{"thread":{"id":"th"}}}`)
		next() // turn/start
		_ = feed(`{"id":3,"result":{"turn":{"id":"tu"}}}`)
		for i, reply := range []string{`"result":{"turnId":"tu"}`, `"error":{"message":"no active turn"}`, `"result":{"turnId":"tu"}`} {
			go steer([]string{"m1", "m2", "m3"}[i])
			request := next()
			params := request["params"].(map[string]any)
			if request["method"] != "turn/steer" || params["expectedTurnId"] != "tu" || params["threadId"] != "th" {
				t.Fatalf("steer request = %v", request)
			}
			id, _ := json.Marshal(request["id"])
			_ = feed(`{"id":` + string(id) + `,` + reply + `}`)
			if result := <-results; (result.err == nil) != (i != 1) {
				t.Fatalf("steer %s = %v", result.id, result.err)
			}
		}
		_ = feed(`{"method":"item/completed","params":{"item":{"type":"userMessage","clientId":"m1"}}}`)
		_ = feed(`{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"a","text":"完成"}}}`)
		if err := feed(`{"method":"turn/completed","params":{"turn":{"status":"completed"}}}`); !errors.Is(err, errClaudeTurnComplete) {
			t.Fatalf("turn completion = %v", err)
		}
	}
	response, _, err := invokeCodexPermission(context.Background(), scriptedDuplex{script: script, t: t}, "codex", t.TempDir(), "", "写周报", "", "", "", "", false, nil, nil, allowAll, inbox, nil, nil)
	// m2 被拒、由调用方另行处理；m3 送进去了但这一轮没读到。
	if err != nil || len(response.Unconsumed) != 1 || response.Unconsumed[0] != "m3" {
		t.Fatalf("response = %+v, %v", response, err)
	}
	// 被拒的 m2 不算读到。
	if len(read) != 1 || read[0] != "m1" {
		t.Fatalf("read notifications = %q", read)
	}
	if err = inbox.Send(TurnInput{ID: "m4"}); !errors.Is(err, ErrTurnNotSteerable) {
		t.Fatalf("a finished turn accepted a message: %v", err)
	}
}
