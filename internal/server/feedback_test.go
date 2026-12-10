package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/remoteturn"
)

// 没连 Milo Cloud 也能提交反馈；服务端的拒绝原因原样告诉用户。
func TestSendFeedback(t *testing.T) {
	var got remoteturn.Feedback
	var token string
	status := http.StatusCreated
	cloud := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&got)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"error":"提交得太频繁了"}`))
	}))
	defer cloud.Close()
	t.Setenv("MILO_SERVER_URL", cloud.URL)
	s := &Service{DataDir: t.TempDir(), Version: "1.2.3"}
	send := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.sendFeedback(w, httptest.NewRequest(http.MethodPost, "/api/feedback", strings.NewReader(body)))
		return w
	}
	if w := send(`{"content":" 打不开 ","contact":"a","images":["aGk="]}`); w.Code != http.StatusNoContent {
		t.Fatalf("send %d %s", w.Code, w.Body)
	}
	if got.Content != "打不开" || got.Version != "1.2.3" || got.Platform == "" || len(got.Images) != 1 || string(got.Images[0]) != "hi" || token != "" {
		t.Fatalf("cloud got %+v token=%q", got, token)
	}
	for _, bad := range []string{`{"content":" "}`, `{"content":"x","images":["","","",""]}`, `{"content":"` + strings.Repeat("长", remoteturn.FeedbackMaxText+1) + `"}`} {
		if w := send(bad); w.Code != http.StatusBadRequest {
			t.Errorf("bad input answered %d", w.Code)
		}
	}
	status = http.StatusTooManyRequests
	if w := send(`{"content":"x"}`); w.Code != http.StatusBadGateway || !strings.Contains(w.Body.String(), "提交得太频繁了") {
		t.Fatalf("limited %d %s", w.Code, w.Body)
	}
}
