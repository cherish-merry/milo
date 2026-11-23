package server

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 成果模式默认打开；明确关掉后新建的是基础对话任务，成果模式的操作被拒绝；关掉的选择会保存下来。
func TestFeatureSettingsDefaultOnAndGuardChatTasks(t *testing.T) {
	s := New(t.TempDir(), t.TempDir())
	if !s.Store.OutcomesEnabled() {
		t.Fatal("outcomes mode should be on by default")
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
	if rec := call(http.MethodGet, "/api/settings/features", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"outcomes":true`) {
		t.Fatalf("GET features = %d %s", rec.Code, rec.Body)
	}
	if outcome, err := s.Store.CreateTaskInWorkspace("整理一下", "claude-code", nil); err != nil || outcome.ChatOnly() {
		t.Fatalf("default task mode = %+v, error = %v", outcome, err)
	}
	if rec := call(http.MethodPut, "/api/settings/features", `{"outcomes":false}`); rec.Code != 200 {
		t.Fatalf("PUT features off = %d %s", rec.Code, rec.Body)
	}
	if s.Store.OutcomesEnabled() || newFeatureStore(s.DataDir).Get().Outcomes {
		t.Fatal("switching off should take effect and be persisted")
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

// 设置文件缺项或损坏时取默认值（打开）；只有明确写了 false 才算关闭。
func TestFeatureSettingsFileDefaults(t *testing.T) {
	dir := t.TempDir()
	write := func(content string) *featureStore {
		t.Helper()
		store := newFeatureStore(dir)
		if err := os.MkdirAll(filepath.Dir(store.path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(store.path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return store
	}
	for content, want := range map[string]bool{`{}`: true, `{"outcomes":false}`: false, `{"outcomes":true}`: true, `not json`: true} {
		if got := write(content).Get().Outcomes; got != want {
			t.Fatalf("features.json %s: outcomes = %v, want %v", content, got, want)
		}
	}
}
