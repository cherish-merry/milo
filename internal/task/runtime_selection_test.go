package task

import (
	"errors"
	"strings"
	"testing"
)

func TestParseVersion(t *testing.T) {
	cases := map[string]string{
		"2.1.329 (Claude Code)\n": "2.1.329",
		"codex-cli 0.148.0\n":     "0.148.0",
		"1.2.3-beta.1":            "1.2.3-beta.1",
		"no version here":         "",
	}
	for in, want := range cases {
		if got := parseVersion([]byte(in)); got != want {
			t.Errorf("parseVersion(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestClaudeAuth(t *testing.T) {
	auth, account := claudeAuth([]byte("{\n  \"loggedIn\": true,\n  \"email\": \"alice@example.com\",\n  \"extra\": 1\n}\n"), nil)
	if auth != AuthSignedIn || account != "alice@example.com" {
		t.Fatalf("signed in: got %q %q", auth, account)
	}
	if auth, _ := claudeAuth([]byte(`{"loggedIn": false}`), errors.New("exit status 1")); auth != AuthLoginRequired {
		t.Fatalf("logged out: got %q", auth)
	}
	// 老版本没有 auth 子命令：输出是帮助或报错文本，不是 JSON。
	if auth, _ := claudeAuth([]byte("error: unknown command 'auth'"), errors.New("exit status 1")); auth != AuthUnknown {
		t.Fatalf("unknown command: got %q", auth)
	}
	if auth, _ := claudeAuth([]byte(`{"email": "x"}`), nil); auth != AuthUnknown {
		t.Fatalf("missing loggedIn: got %q", auth)
	}
}

func TestCodexAuth(t *testing.T) {
	if got := codexAuth([]byte("Logged in using ChatGPT\n"), nil); got != AuthSignedIn {
		t.Fatalf("signed in: got %q", got)
	}
	if got := codexAuth([]byte("Not logged in\n"), errors.New("exit status 1")); got != AuthLoginRequired {
		t.Fatalf("logged out: got %q", got)
	}
	if got := codexAuth([]byte("error: unrecognized subcommand 'status'"), errors.New("exit status 2")); got != AuthUnknown {
		t.Fatalf("old cli: got %q", got)
	}
}

func TestCodexAuthStatus(t *testing.T) {
	// API key 模式的 provider 不需要 `codex login`，配置里有凭据就按已登录处理。
	if got := codexAuthStatus([]byte("Not logged in\n"), errors.New("exit status 1"), true); got != AuthSignedIn {
		t.Fatalf("configured provider: got %q", got)
	}
	if got := codexAuthStatus([]byte("Not logged in\n"), errors.New("exit status 1"), false); got != AuthLoginRequired {
		t.Fatalf("unconfigured provider: got %q", got)
	}
	if got := codexAuthStatus(nil, errors.New("timeout"), false); got != AuthUnknown {
		t.Fatalf("unknown probe: got %q", got)
	}
}

func TestResolveExplainsUnavailableRuntime(t *testing.T) {
	providers := TaskProviders{
		"codex": {Info: RuntimeInfo{ID: "codex", Name: "Codex", Installed: true, Reason: "probe_failed"}},
		"grok":  {Info: RuntimeInfo{ID: "grok", Name: "Grok", Reason: "not_installed"}},
	}
	cases := []struct{ id, locale, want string }{
		{"codex", "zh-CN", "Codex 本机检测没有通过"},
		{"grok", "zh-CN", "本机没有找到 Grok"},
		{"codex", "en", "The local check for Codex failed"},
		{"grok", "", "Grok was not found"},
	}
	for _, c := range cases {
		_, err := providers.Resolve(c.id)
		got := LocalizeError(err, c.locale)
		if got == nil || !strings.Contains(got.Error(), c.want) || strings.Contains(got.Error(), "task protocol") {
			t.Errorf("Resolve(%s) in %q = %v, want message containing %q", c.id, c.locale, got, c.want)
		}
	}
	if LocalizeError(nil, "zh-CN") != nil {
		t.Error("nil stays nil")
	}
}
