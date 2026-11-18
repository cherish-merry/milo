package server

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// 自定义连接接口：同一运行时新增两条，按 id 修改其中一条，另一条不变；响应里从不出现密钥。
func TestModelConnectionsAPI(t *testing.T) {
	base := t.TempDir()
	s := New(base, base)
	mux := http.NewServeMux()
	s.registerModelSettings(mux)
	type result struct {
		Settings struct {
			Connections []struct{ ID, BaseURL, Model string } `json:"connections"`
		} `json:"settings"`
		Connection struct {
			ID string `json:"id"`
		} `json:"connection"`
	}
	call := func(method, path, body string, want int) result {
		t.Helper()
		rec := perfServe(mux, method, path, body)
		if rec.Code != want {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "key-") {
			t.Fatalf("response leaks a key: %s", rec.Body)
		}
		var value result
		_ = json.Unmarshal(rec.Body.Bytes(), &value)
		return value
	}
	a := call("POST", "/api/model-settings/codex/connections", `{"base_url":"https://a.example.com","model":"ark/gpt-6-astra","api_key":"key-a"}`, 200)
	b := call("POST", "/api/model-settings/codex/connections", `{"base_url":"https://b.example.com","model":"ark/gpt-6-astra","api_key":"key-b"}`, 200)
	if len(b.Settings.Connections) != 2 || a.Connection.ID == b.Connection.ID {
		t.Fatalf("after adding = %+v", b)
	}
	updated := call("PUT", "/api/model-settings/codex/connections/"+b.Connection.ID, `{"base_url":"https://b.example.com","model":"ark/gpt-6-astra-pro"}`, 200)
	if updated.Settings.Connections[0].Model != "ark/gpt-6-astra" || updated.Settings.Connections[1].Model != "ark/gpt-6-astra-pro" {
		t.Fatalf("after update = %+v", updated)
	}
	call("PUT", "/api/model-settings/codex/connections/missing", `{"base_url":"https://b.example.com","model":"x","api_key":"key-x"}`, 404)
	call("POST", "/api/model-settings/codex/connections", `{"base_url":"http://evil.example.com","model":"x","api_key":"key-x"}`, 400)
	rec := perfServe(mux, "GET", "/api/model-settings", "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "key-") || strings.Count(rec.Body.String(), `"id"`) != 2 {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	left := call("DELETE", "/api/model-settings/codex/connections/"+a.Connection.ID, "", 200)
	if len(left.Settings.Connections) != 1 || left.Settings.Connections[0].ID != b.Connection.ID {
		t.Fatalf("after delete = %+v", left)
	}
}
