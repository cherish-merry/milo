package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/task"
)

// 用一段 shell 脚本冒充登录命令：先打印登录链接和“粘贴代码”的提示，读到代码后成功退出；读到 fail 就失败。
func fakeLoginCommand(t *testing.T) runtimeCommand {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake login script needs a POSIX shell")
	}
	script := "printf 'Opening https://example.com/oauth?x=1 in your browser\\n'; printf 'Paste code here if prompted > '; read code; if [ \"$code\" = fail ]; then echo boom >&2; exit 3; fi; echo done"
	return runtimeCommand{Display: "fake login", Name: "/bin/sh", Args: []string{"-c", script}}
}

// onboardingDiscover 冒充本机探测：Claude Code 装了没登录，Codex 没装。
func onboardingDiscover(context.Context) task.TaskProviders {
	return task.TaskProviders{
		task.LegacyTaskRuntime: {Info: task.RuntimeInfo{ID: task.LegacyTaskRuntime, Name: "Claude Code", Installed: true, Available: true, TaskCapable: true, Auth: task.AuthLoginRequired, Install: task.InstallManaged}, Agent: idleAgent{}},
		"codex":                {Info: task.RuntimeInfo{ID: "codex", Name: "Codex", Reason: "not_installed", Auth: task.AuthUnknown, Install: task.InstallManaged}, Agent: idleAgent{}},
	}
}

func newActionHarness(t *testing.T, command runtimeCommand) (*Service, http.Handler) {
	t.Helper()
	dir := t.TempDir()
	service := New(dir, dir)
	service.DiscoverRuntimes = onboardingDiscover
	service.runtimeCommandFor = func(id, kind string) (runtimeCommand, error) { return command, nil }
	return service, service.Handler()
}

func actionCall(h http.Handler, method, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://127.0.0.1:8766"+target, strings.NewReader(body))
	req.RemoteAddr, req.Host = "127.0.0.1:50000", "127.0.0.1:8766"
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func runtimeActionOf(t *testing.T, h http.Handler, id string) *runtimeAction {
	t.Helper()
	rec := actionCall(h, http.MethodGet, "/api/runtimes", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("list runtimes: %d %s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Runtimes []runtimeView `json:"runtimes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	for _, item := range payload.Runtimes {
		if item.ID == id {
			return item.Action
		}
	}
	t.Fatalf("runtime %s not listed", id)
	return nil
}

func waitAction(t *testing.T, h http.Handler, id string, want func(*runtimeAction) bool) *runtimeAction {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if action := runtimeActionOf(t, h, id); want(action) {
			return action
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("action for %s did not reach the expected state", id)
	return nil
}

func TestRuntimeLoginActionCompletes(t *testing.T) {
	service, h := newActionHarness(t, fakeLoginCommand(t))
	rec := actionCall(h, http.MethodPost, "/api/runtimes/claude-code/login", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("start login: %d %s", rec.Code, rec.Body.String())
	}
	// 同一时刻只允许一个动作。
	if rec := actionCall(h, http.MethodPost, "/api/runtimes/codex/install", ""); rec.Code != http.StatusConflict {
		t.Fatalf("second action: %d %s", rec.Code, rec.Body.String())
	}
	action := waitAction(t, h, "claude-code", func(a *runtimeAction) bool { return a != nil && a.NeedsCode && a.URL != "" })
	if action.State != "running" || action.URL != "https://example.com/oauth?x=1" || action.Kind != "login" {
		t.Fatalf("unexpected action: %+v", action)
	}
	if rec := actionCall(h, http.MethodPost, "/api/runtimes/claude-code/action/code", `{"code":"abc"}`); rec.Code != http.StatusOK {
		t.Fatalf("submit code: %d %s", rec.Code, rec.Body.String())
	}
	waitAction(t, h, "claude-code", func(a *runtimeAction) bool { return a == nil })
	data, err := os.ReadFile(filepath.Join(service.DataDir, "logs", "runtime-claude-code-login.log"))
	if err != nil || !strings.Contains(string(data), "done") || !strings.Contains(string(data), "[exit: <nil>]") {
		t.Fatalf("log: %v %q", err, data)
	}
	if rec := actionCall(h, http.MethodGet, "/api/runtimes/claude-code/action/log?kind=login", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "fake login") {
		t.Fatalf("log endpoint: %d %s", rec.Code, rec.Body.String())
	}
}

func TestRuntimeLoginActionFailsAndCancels(t *testing.T) {
	_, h := newActionHarness(t, fakeLoginCommand(t))
	if rec := actionCall(h, http.MethodPost, "/api/runtimes/codex/login", ""); rec.Code != http.StatusOK {
		t.Fatalf("start login: %d %s", rec.Code, rec.Body.String())
	}
	waitAction(t, h, "codex", func(a *runtimeAction) bool { return a != nil && a.NeedsCode })
	actionCall(h, http.MethodPost, "/api/runtimes/codex/action/code", `{"code":"fail"}`)
	action := waitAction(t, h, "codex", func(a *runtimeAction) bool { return a != nil && a.State == "failed" })
	// 提示没有换行，错误接在同一行后面：最后一行是两者拼起来的。
	if action.ExitCode == nil || *action.ExitCode != 3 || !strings.HasSuffix(action.LastLine, "boom") {
		t.Fatalf("unexpected failure: %+v", action)
	}
	// 失败记录可以清掉；之后再发起一个并取消。
	if rec := actionCall(h, http.MethodDelete, "/api/runtimes/codex/action", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("clear failed: %d", rec.Code)
	}
	if action := runtimeActionOf(t, h, "codex"); action != nil {
		t.Fatalf("still listed: %+v", action)
	}
	if rec := actionCall(h, http.MethodPost, "/api/runtimes/codex/login", ""); rec.Code != http.StatusOK {
		t.Fatalf("restart login: %d %s", rec.Code, rec.Body.String())
	}
	waitAction(t, h, "codex", func(a *runtimeAction) bool { return a != nil && a.NeedsCode })
	if rec := actionCall(h, http.MethodDelete, "/api/runtimes/codex/action", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("cancel: %d", rec.Code)
	}
	if action := runtimeActionOf(t, h, "codex"); action != nil {
		t.Fatalf("cancelled action still listed: %+v", action)
	}
	if rec := actionCall(h, http.MethodDelete, "/api/runtimes/codex/action", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("cancel again: %d", rec.Code)
	}
}

func TestRuntimeActionRejectsUnknownRuntime(t *testing.T) {
	_, h := newActionHarness(t, fakeLoginCommand(t))
	if rec := actionCall(h, http.MethodPost, "/api/runtimes/nope/install", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown runtime: %d", rec.Code)
	}
}

func TestInstallCommandsPerPlatform(t *testing.T) {
	if command, ok := installCommand("windows", "claude-code"); !ok || command.Name != "powershell" || !strings.Contains(command.Display, "install.ps1") {
		t.Fatalf("windows claude: %+v %v", command, ok)
	}
	if command, ok := installCommand("darwin", "codex"); !ok || !strings.Contains(command.Display, "chatgpt.com/codex/install.sh") || len(command.Args) == 0 || command.Args[len(command.Args)-1] != command.Display {
		t.Fatalf("darwin codex: %+v %v", command, ok)
	}
	if command, ok := installCommand("darwin", "grok"); !ok || !strings.Contains(command.Display, "x.ai/cli/install.sh") {
		t.Fatalf("darwin grok: %+v %v", command, ok)
	}
	if _, ok := installCommand("windows", "grok"); ok {
		t.Fatal("grok has no Windows installer")
	}
	if command, ok := installCommand("darwin", "deepseek"); !ok || !strings.Contains(command.Display, "@deepseek-ai/dsh") || !strings.Contains(command.Display, ".local/bin/dsh") {
		t.Fatalf("darwin deepseek: %+v %v", command, ok)
	}
	if command, ok := installCommand("windows", "deepseek"); !ok || command.Name != "powershell" || !strings.Contains(command.Display, "npm install -g @deepseek-ai/dsh") {
		t.Fatalf("windows deepseek: %+v %v", command, ok)
	}
}

func TestNodeSupportsDeepSeek(t *testing.T) {
	for out, want := range map[string]bool{"v24.9.0\n": true, "v24.10.1": true, "v25.0.0": true, "v24.8.9": false, "v22.12.0": false, "": false, "zsh: command not found: node": false} {
		if got := nodeSupportsDeepSeek(out); got != want {
			t.Errorf("%q: got %v want %v", out, got, want)
		}
	}
}

func TestOnboardingSettings(t *testing.T) {
	dir := t.TempDir()
	service := New(dir, dir)
	service.DiscoverRuntimes = onboardingDiscover
	h := service.Handler()
	if rec := actionCall(h, http.MethodGet, "/api/settings/onboarding", ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "completed_at") {
		t.Fatalf("initial: %d %s", rec.Code, rec.Body.String())
	}
	service.completeOnboarding("claude-code")
	rec := actionCall(h, http.MethodGet, "/api/settings/onboarding", "")
	if !strings.Contains(rec.Body.String(), `"completed_at"`) || !strings.Contains(rec.Body.String(), `"runtime":"claude-code"`) {
		t.Fatalf("after complete: %s", rec.Body.String())
	}
	// 已完成的不再改写。
	service.completeOnboarding("codex")
	if body := actionCall(h, http.MethodGet, "/api/settings/onboarding", "").Body.String(); !strings.Contains(body, `"runtime":"claude-code"`) {
		t.Fatalf("overwritten: %s", body)
	}
	if rec := actionCall(h, http.MethodDelete, "/api/settings/onboarding", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("clear: %d", rec.Code)
	}
	if body := actionCall(h, http.MethodGet, "/api/settings/onboarding", "").Body.String(); strings.Contains(body, "completed_at") {
		t.Fatalf("after clear: %s", body)
	}
	if rec := actionCall(h, http.MethodPut, "/api/settings/onboarding", `{"runtime":"remote"}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"runtime":"remote"`) {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
}

func TestLoginPageURLSkipsLocalCallbackAndSplitChunks(t *testing.T) {
	state := &runtimeActionState{actions: map[string]*runtimeAction{}}
	log, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	action := &runtimeAction{log: log}
	w := &runtimeActionWriter{state: state, action: action}
	// Codex 的真实输出：先是本机回调服务地址，登录页链接很长、可能被拆成两次写入。
	for _, chunk := range []string{
		"Starting local login server on http://localhost:1455.\r\nIf your browser did not open, navigate to this URL to authenticate:\r\n\r\nhttps://auth.openai.com/oauth/author",
		"ize?client_id=abc&state=xyz\r\n",
	} {
		_, _ = w.Write([]byte(chunk))
	}
	if want := "https://auth.openai.com/oauth/authorize?client_id=abc&state=xyz"; action.URL != want {
		t.Fatalf("url = %q, want %q", action.URL, want)
	}
}
