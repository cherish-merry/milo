package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFeatureSettingsDefaultOffAndGuardChatTasks(t *testing.T) {
	s := New(t.TempDir(), t.TempDir())
	if s.Store.OutcomesEnabled() {
		t.Fatal("outcomes mode should be off by default")
	}
	h := s.Handler()
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(body))
		req.Host = "127.0.0.1"
		req.RemoteAddr = "127.0.0.1:1234"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := call(http.MethodGet, "/api/settings/features", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"outcomes":false`) {
		t.Fatalf("GET features = %d %s", rec.Code, rec.Body)
	}
	chat, err := s.Store.CreateTaskInWorkspace("你好", "claude-code", nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec := call(http.MethodPost, "/api/tasks/"+chat.ID+"/manage", `{"action":"approve_plan"}`); rec.Code != http.StatusConflict {
		t.Fatalf("approve_plan on a chat task = %d %s", rec.Code, rec.Body)
	}
	if rec := call(http.MethodPut, "/api/settings/features", `{"outcomes":true}`); rec.Code != 200 {
		t.Fatalf("PUT features = %d %s", rec.Code, rec.Body)
	}
	if !s.Store.OutcomesEnabled() || !newFeatureStore(s.DataDir).Get().Outcomes {
		t.Fatal("switch should be on and persisted")
	}
}
