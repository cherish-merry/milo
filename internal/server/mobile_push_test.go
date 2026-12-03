package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/hostlink"
	"github.com/milo-dev/milo/internal/mobilelink"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// 手机登记通知地址后：任务在等用户回答时发一条「在等你」，这一轮做完发一条「做完了」；
// 通知里只有任务名，不带对话内容；手机网页（没有手机编号）登记不了。
func TestPhoneGetsNotifiedWhenATaskWaitsAndFinishes(t *testing.T) {
	s, local := directService(t, "", "")
	localCall(t, local, "PUT", "/api/settings/mobile/direct", `{"enabled":true}`)
	_, body := localCall(t, local, "POST", "/api/settings/mobile/direct/pair", "")
	offer := decodeOffer(t, body)
	var view mobileDirectView
	_, body = localCall(t, local, "GET", "/api/settings/mobile/direct", "")
	_ = json.Unmarshal([]byte(body), &view)
	conn, err := hostlink.DialWS("ws://127.0.0.1:"+view.portString()+mobileLinkPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	app, err := appConnect(conn, offer.Key, map[string]any{"type": "pair", "code": offer.Code, "device": map[string]any{"id": "pixel-0001", "name": "Pixel 9", "platform": "android"}})
	if err != nil {
		t.Fatal(err)
	}
	if status, answer := phoneCall(t, app.session, "POST", mobilePushRegisterPath, `{"token":"ExponentPushToken[abc]","platform":"android"}`); status != http.StatusNoContent {
		t.Fatalf("register a push token: %d %s", status, answer)
	}
	if _, body = localCall(t, local, "GET", "/api/settings/mobile/direct", ""); !strings.Contains(body, `"push_token":"registered"`) || strings.Contains(body, "ExponentPushToken") {
		t.Fatalf("devices after registering: %s", body)
	}
	// 没有手机编号的请求（手机网页那条路）登记不了通知地址。
	if recorder := questionCall(s.mobileHandler(), "POST", mobilePushRegisterPath, `{"token":"x"}`); recorder.Code != http.StatusForbidden {
		t.Fatalf("the web page registered a push token: %d", recorder.Code)
	}

	notes := make(chan pushNote, 8)
	pusher := s.mobilePusher()
	pusher.send = func(_ context.Context, note pushNote, targets []mobilelink.PushTarget) error {
		if len(targets) != 1 || targets[0].Token != "ExponentPushToken[abc]" || targets[0].Platform != "android" {
			t.Errorf("targets %+v", targets)
		}
		notes <- note
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go pusher.run(ctx)
	time.Sleep(50 * time.Millisecond)

	agent := &askingAgent{steps: []func(context.Context, runner.AgentRequest) string{
		func(ctx context.Context, r runner.AgentRequest) string {
			if _, err := r.QuestionHandler(ctx, sampleQuestion); err != nil {
				return "error: " + err.Error()
			}
			return "这是一段不应该出现在通知里的回复正文"
		},
	}}
	s.DiscoverRuntimes = func(context.Context) task.TaskProviders {
		return task.TaskProviders{task.LegacyTaskRuntime: {Info: task.RuntimeInfo{ID: task.LegacyTaskRuntime, Installed: true, Available: true, TaskCapable: true}, Agent: agent}}
	}
	created, err := s.Store.CreateTaskInWorkspace("给新项目选数据库\n第二行不进通知", task.LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	if status, answer := phoneCall(t, app.session, "POST", "/api/tasks/"+created.ID+"/messages", `{"message":"开始"}`); status >= 300 {
		t.Fatalf("start: %d %s", status, answer)
	}
	expect := func(category string) pushNote {
		t.Helper()
		select {
		case note := <-notes:
			if note.Category != category || note.TaskID != created.ID || note.Title != "给新项目选数据库" || strings.Contains(note.Body, "正文") {
				t.Fatalf("want %s, got %+v", category, note)
			}
			return note
		case <-time.After(10 * time.Second):
			t.Fatalf("no %s notification", category)
			return pushNote{}
		}
	}
	expect(pushWaiting)
	var questions []struct{ ID string }
	_, body = phoneCall(t, app.session, "GET", "/api/tasks/"+created.ID+"/questions", "")
	if _ = json.Unmarshal([]byte(body), &questions); len(questions) != 1 {
		t.Fatalf("questions: %s", body)
	}
	if status, answer := phoneCall(t, app.session, "POST", "/api/tasks/"+created.ID+"/questions/"+questions[0].ID+"/answer", `{"answers":{"q1":["Postgres"],"q2":["导出"]},"skipped":false}`); status != http.StatusOK {
		t.Fatalf("answer: %d %s", status, answer)
	}
	expect(pushDone)
	select {
	case note := <-notes:
		t.Fatalf("an extra notification: %+v", note)
	case <-time.After(300 * time.Millisecond):
	}
}
