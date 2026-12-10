package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

const busyThread, forkedThread = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"

// busyThreadRunner 扮演 codex app-server：前 busy 次 thread/resume 报会话被占用。
type busyThreadRunner struct {
	busy    int
	noFork  bool
	methods []string
}

func (r *busyThreadRunner) Run(context.Context, string, []string, string) ([]byte, []byte, error) {
	return nil, nil, nil
}

func (r *busyThreadRunner) RunDuplex(ctx context.Context, _ string, _ []string, _ string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	var queue []string
	send := func(value any) error {
		data, _ := json.Marshal(value)
		var m struct{ Method string }
		_ = json.Unmarshal(data, &m)
		refused := fmt.Sprintf(`{"id":2,"error":{"code":-32600,"message":"thread %s already has an active writer"}}`, busyThread)
		switch m.Method {
		case "initialize":
			queue = append(queue, `{"id":1,"result":{}}`)
		case "thread/resume":
			r.methods = append(r.methods, m.Method)
			if r.busy > 0 {
				r.busy--
				queue = append(queue, refused)
			} else {
				queue = append(queue, `{"id":2,"result":{"thread":{"id":"`+busyThread+`"}}}`)
			}
		case "thread/fork":
			r.methods = append(r.methods, m.Method)
			if r.noFork {
				queue = append(queue, refused)
			} else {
				queue = append(queue, `{"id":2,"result":{"thread":{"id":"`+forkedThread+`"}}}`)
			}
		case "turn/start":
			queue = append(queue, `{"id":3,"result":{}}`, `{"method":"item/completed","params":{"item":{"type":"agentMessage","id":"m1","text":"ok"}}}`, `{"method":"turn/completed","params":{"turn":{"status":"completed"}}}`)
		}
		return nil
	}
	err := receive(ctx, send, nil)
	for err == nil && len(queue) > 0 {
		line := queue[0]
		queue = queue[1:]
		err = receive(ctx, send, []byte(line))
	}
	if errors.Is(err, errClaudeTurnComplete) {
		err = nil
	}
	return []byte("ERROR codex_core::session: thread-store conflict"), err
}

func TestCodexResumeBusyThread(t *testing.T) {
	old := codexBusyDelay
	codexBusyDelay = time.Millisecond
	defer func() { codexBusyDelay = old }()
	invoke := func(r *busyThreadRunner) (AgentResponse, error) {
		return (CodexAgent{Runner: r}).Invoke(context.Background(), AgentRequest{Task: true, Resume: true, Prompt: "你好", Workspace: t.TempDir(), SessionID: busyThread,
			PermissionHandler: func(context.Context, ProviderPermissionRequest) (PermissionDecision, error) {
				return PermissionDeny, nil
			}})
	}
	// 很快释放：仍在原会话里继续。
	r := &busyThreadRunner{busy: 2}
	if got, err := invoke(r); err != nil || got.SessionID != busyThread || got.ForkedFrom != "" || len(r.methods) != 3 {
		t.Fatalf("short hold: %+v %v %v", got, err, r.methods)
	}
	// 一直占用：分出新会话继续。
	r = &busyThreadRunner{busy: 100}
	if got, err := invoke(r); err != nil || got.SessionID != forkedThread || got.ForkedFrom != busyThread || got.Result != "ok" || r.methods[len(r.methods)-1] != "thread/fork" {
		t.Fatalf("long hold: %+v %v %v", got, err, r.methods)
	}
	// 分不出来：只给用户一句能看懂的话，不带进程日志。
	_, err := invoke(&busyThreadRunner{busy: 100, noFork: true})
	var busy *SessionBusyError
	if !errors.As(err, &busy) || strings.Contains(err.Error(), "codex_core") || strings.Contains(err.Error(), "writer") {
		t.Fatalf("fork refused: %v", err)
	}
}
