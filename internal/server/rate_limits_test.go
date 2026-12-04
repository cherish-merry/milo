package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDeepSeekBalance(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"is_available":true,"balance_infos":[{"currency":"USD","total_balance":"1.00","granted_balance":"0","topped_up_balance":"1.00"},{"currency":"CNY","total_balance":"23.40","granted_balance":"3.40","topped_up_balance":"20.00"}]}`))
	}))
	defer server.Close()
	old := deepSeekBalanceURL
	deepSeekBalanceURL = server.URL
	defer func() { deepSeekBalanceURL = old }()
	s := &Service{DataDir: t.TempDir()}
	t.Setenv("DSH_HOME", t.TempDir())

	t.Setenv("DEEPSEEK_API_KEY", "")
	if p := s.fetchDeepSeekBalance(context.Background()); p.Status != "unavailable" {
		t.Fatalf("no key should be unavailable: %+v", p)
	}
	t.Setenv("DEEPSEEK_API_KEY", "sk-test")
	p := s.fetchDeepSeekBalance(context.Background())
	if p.Status != "ok" || p.Balance == nil || p.Balance.Currency != "CNY" || p.Balance.Total != 23.4 || p.Balance.Granted != 3.4 || !p.Balance.Available {
		t.Fatalf("unexpected balance: %+v %+v", p, p.Balance)
	}
	t.Setenv("DEEPSEEK_API_KEY", "sk-wrong")
	if p := s.fetchDeepSeekBalance(context.Background()); p.Status != "error" || p.Message == "" {
		t.Fatalf("bad key should be an error: %+v", p)
	}
}

func TestDSHAPIKey(t *testing.T) {
	home := t.TempDir()
	t.Setenv("DSH_HOME", home)
	write := func(content string) {
		if err := os.WriteFile(filepath.Join(home, ".credentials.yaml"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := readDSHAPIKey(); got != "" {
		t.Fatalf("no file should give no key, got %q", got)
	}
	// 只有账号登录：不算 API key。
	write("version: 1\nrecords:\n  deepseek-account-platform/default:\n    kind: grant\n    payload:\n      token: tok\n")
	if got := readDSHAPIKey(); got != "" {
		t.Fatalf("account grant is not an API key, got %q", got)
	}
	write("version: 1\nrefs:\n  DEEPSEEK_API_KEY: sk-ref\n")
	if got := readDSHAPIKey(); got != "sk-ref" {
		t.Fatalf("refs key: got %q", got)
	}
	write("version: 1\nrecords:\n  llm/other:\n    kind: api-key\n    key: sk-other\n    env: OTHER_KEY\n  llm/deepseek:\n    kind: api-key\n    key: sk-record\n    env: DEEPSEEK_API_KEY\n")
	if got := readDSHAPIKey(); got != "sk-record" {
		t.Fatalf("record key: got %q", got)
	}
}

func TestDeepSeekBalanceUsesDSHKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-dsh" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"is_available":true,"balance_infos":[{"currency":"CNY","total_balance":"8.00","granted_balance":"0","topped_up_balance":"8.00"}]}`))
	}))
	defer server.Close()
	old := deepSeekBalanceURL
	deepSeekBalanceURL = server.URL
	defer func() { deepSeekBalanceURL = old }()
	home := t.TempDir()
	t.Setenv("DSH_HOME", home)
	t.Setenv("DEEPSEEK_API_KEY", "")
	if err := os.WriteFile(filepath.Join(home, ".credentials.yaml"), []byte("version: 1\nrefs:\n  DEEPSEEK_API_KEY: sk-dsh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := (&Service{DataDir: t.TempDir()}).fetchDeepSeekBalance(context.Background())
	if p.Status != "ok" || p.Balance == nil || p.Balance.Total != 8 {
		t.Fatalf("unexpected: %+v %+v", p, p.Balance)
	}
}
