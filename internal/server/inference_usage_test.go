package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/milo-dev/milo/internal/runner"
)

// 用量由调度服务记账，本机后端带着令牌代为读取，令牌不经过浏览器。
func TestInferenceUsageReadsTheServiceLedger(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusOK)
	dispatcher := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/usage" || r.Header.Get("Authorization") != "Bearer milo-alice" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if code := int(status.Load()); code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"user": "alice", "from": r.URL.Query().Get("from"), "to": r.URL.Query().Get("to"), "total": map[string]int{"turns": 3}})
	}))
	t.Cleanup(dispatcher.Close)
	h := newAccountHarness(t, "")

	var view struct {
		Configured bool `json:"configured"`
		Usage      struct {
			User  string         `json:"user"`
			From  string         `json:"from"`
			To    string         `json:"to"`
			Total map[string]int `json:"total"`
		} `json:"usage"`
	}
	response := h.call(http.MethodGet, "/api/inference/usage", "", false)
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil || view.Configured {
		t.Fatalf("without a service: %d %s", response.Code, response.Body)
	}
	if _, err := (runner.ModelSettingsStore{Root: h.s.DataDir}).SaveInferenceService(runner.InferenceServiceUpdate{URL: dispatcher.URL, Token: "milo-alice"}); err != nil {
		t.Fatal(err)
	}
	response = h.call(http.MethodGet, "/api/inference/usage?from=2026-11-01&to=2026-11-04&user=bob", "", false)
	if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &view) != nil || !view.Configured || view.Usage.User != "alice" || view.Usage.From != "2026-11-01" || view.Usage.To != "2026-11-04" || view.Usage.Total["turns"] != 3 {
		t.Fatalf("usage: %d %s", response.Code, response.Body)
	}
	if strings.Contains(response.Body.String(), "milo-alice") {
		t.Fatal("the token must not reach the browser")
	}
	for code, want := range map[int32]string{http.StatusUnauthorized: "拒绝了令牌", http.StatusNotFound: "升级调度服务"} {
		status.Store(code)
		if response = h.call(http.MethodGet, "/api/inference/usage", "", false); response.Code != http.StatusBadGateway || !strings.Contains(response.Body.String(), want) {
			t.Fatalf("dispatcher %d: %d %s", code, response.Code, response.Body)
		}
	}
}
