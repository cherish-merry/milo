package runner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestInferenceServiceSettings(t *testing.T) {
	store := ModelSettingsStore{Root: t.TempDir()}
	if value, err := store.LoadInferenceService(); err != nil || value.URL != "" || value.HasToken {
		t.Fatalf("empty store: %+v %v", value, err)
	}
	for _, url := range []string{"http://example.com", "ftp://10.0.0.2", "https://user:pw@example.com", "https://example.com?x=1"} {
		if _, err := store.SaveInferenceService(InferenceServiceUpdate{URL: url, Token: "t"}); !errors.Is(err, ErrModelSettingsValidation) {
			t.Fatalf("%s should be rejected, got %v", url, err)
		}
	}
	if _, err := store.SaveInferenceService(InferenceServiceUpdate{URL: "http://10.1.2.3:8790"}); !errors.Is(err, ErrModelSettingsValidation) {
		t.Fatalf("missing token should be rejected, got %v", err)
	}
	saved, err := store.SaveInferenceService(InferenceServiceUpdate{URL: "http://10.1.2.3:8790/", Token: "secret"})
	if err != nil || saved.URL != "http://10.1.2.3:8790" || !saved.HasToken {
		t.Fatalf("private http: %+v %v", saved, err)
	}
	encoded, _ := json.Marshal(saved)
	if strings.Contains(string(encoded), "secret") {
		t.Fatalf("token leaked into public JSON: %s", encoded)
	}
	if _, err = store.SaveInferenceService(InferenceServiceUpdate{URL: "https://gateway.example.com"}); !errors.Is(err, ErrModelSettingsValidation) {
		t.Fatalf("token must not follow a new origin, got %v", err)
	}
	if kept, err := store.SaveInferenceService(InferenceServiceUpdate{URL: "http://10.1.2.3:8790"}); err != nil || kept.Token != "secret" {
		t.Fatalf("same origin keeps the token: %+v %v", kept, err)
	}
	if cleared, err := store.SaveInferenceService(InferenceServiceUpdate{}); err != nil || cleared.URL != "" || cleared.HasToken {
		t.Fatalf("disconnect: %+v %v", cleared, err)
	}
}

type recordingRunner struct {
	env      []string
	args     []string
	settings map[string]any
}

func (r *recordingRunner) Run(ctx context.Context, _ string, args []string, _ string) ([]byte, []byte, error) {
	r.env, r.args = modelCommandEnvironment(ctx), args
	for i, arg := range args {
		if arg == "--settings" && i+1 < len(args) {
			data, err := os.ReadFile(args[i+1])
			if err != nil {
				return nil, nil, err
			}
			info, _ := os.Stat(args[i+1])
			// Windows 不保留 Unix 权限位，文件私有性由用户目录的 ACL 决定。
			if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
				return nil, nil, errors.New("settings file must be private")
			}
			_ = json.Unmarshal(data, &r.settings)
		}
	}
	return nil, nil, nil
}

func TestServiceCatalog(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer user-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"models":[{"id":"flash","name":"Flash","context_window":128000},{"id":"sonnet","name":"Sonnet"}],"default_model":"sonnet"}`))
	}))
	defer gateway.Close()
	catalog, err := FetchServiceCatalog(context.Background(), InferenceService{URL: gateway.URL, Token: "user-token"}, true)
	if err != nil || catalog.DefaultModel != "service:sonnet" || len(catalog.Models) != 2 || catalog.Models[0].Value != "service:flash" || catalog.Models[0].ContextWindow != 128000 {
		t.Fatalf("catalog %+v %v", catalog, err)
	}
	if _, err = FetchServiceCatalog(context.Background(), InferenceService{URL: gateway.URL, Token: "wrong"}, true); err == nil {
		t.Fatal("wrong token should fail")
	}
}

func TestGatewayModelRunner(t *testing.T) {
	if _, _, err := gatewayModelRunner(ModelGateway{}, "flash", nil, nil); err == nil {
		t.Fatal("missing gateway should fail")
	}
	t.Setenv("MILO_SERVER_SECRET_FOR_TEST", "do-not-leak")
	t.Setenv("LC_ALL", "C.UTF-8")
	recorder := &recordingRunner{}
	tools := &ProxiedTools{MemoryDir: "/data/users/alice/memory/ws-1234"}
	runner, cleanup, err := gatewayModelRunner(ModelGateway{URL: "http://gateway:8790", Token: "server-token", ContextWindow: 128000}, "flash", tools.settings(), recorder)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = runner.Run(context.Background(), "claude", []string{"-p"}, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	env := recorder.settings["env"].(map[string]any)
	for key, want := range map[string]string{"ANTHROPIC_BASE_URL": "http://gateway:8790", "ANTHROPIC_AUTH_TOKEN": "server-token", "ANTHROPIC_MODEL": "flash", "ANTHROPIC_DEFAULT_HAIKU_MODEL": "flash", "CLAUDE_CODE_SUBAGENT_MODEL": "flash", "CLAUDE_CODE_MAX_CONTEXT_TOKENS": "128000"} {
		if env[key] != want {
			t.Fatalf("settings env %s = %v, want %s", key, env[key], want)
		}
	}
	// 推理服务器上：技能里的动态命令不执行，自动记忆读同步来的副本。
	if recorder.settings["disableSkillShellExecution"] != true || recorder.settings["disableAllHooks"] != true || recorder.settings["autoMemoryDirectory"] != "/data/users/alice/memory/ws-1234" {
		t.Fatalf("settings = %v", recorder.settings)
	}
	if _, present := env["ANTHROPIC_API_KEY"]; present {
		t.Fatal("blank variables must not be written to the settings file")
	}
	for _, arg := range recorder.args {
		if strings.Contains(arg, "server-token") {
			t.Fatal("token must not appear in command-line arguments")
		}
	}
	joined := strings.Join(recorder.env, "\n")
	if !strings.Contains(joined, "ANTHROPIC_AUTH_TOKEN=server-token") || strings.Contains(joined, "ANTHROPIC_API_KEY=") {
		t.Fatalf("process env should carry the gateway token and drop API keys:\n%s", joined)
	}
	// 服务器进程环境里的其他变量不带给 Claude Code，运行必需的（PATH、语言区域）保留。
	if strings.Contains(joined, "do-not-leak") || !strings.Contains(joined, "LC_ALL=C.UTF-8") || !strings.Contains(joined, "PATH=") {
		t.Fatalf("process env should keep only what Claude Code needs:\n%s", joined)
	}
	settingsPath := recorder.args[1]
	cleanup()
	if _, err = os.Stat(settingsPath); !os.IsNotExist(err) {
		t.Fatalf("settings file should be removed after the turn: %v", err)
	}
}

func TestServiceModelID(t *testing.T) {
	if id, ok := ServiceModelID("service:flash"); !ok || id != "flash" {
		t.Fatal("service model not recognised")
	}
	for _, value := range []string{"", "opus", "service:", "claude-sonnet-5-5"} {
		if _, ok := ServiceModelID(value); ok {
			t.Fatalf("%q is not a service model", value)
		}
	}
}

func TestTaskRuntimeFor(t *testing.T) {
	// 推理服务模型不区分运行时，总在远程运行时执行；本机模型沿用所选运行时。
	cases := []struct{ runtime, model, want string }{
		{"codex", "service:flash", ServiceRuntime},
		{"claude-code", "service:flash", ServiceRuntime},
		{"codex", "gpt-6", "codex"},
		{"claude-code", "opus", "claude-code"},
		{"codex", "", "codex"},
	}
	for _, c := range cases {
		if got := TaskRuntimeFor(c.runtime, c.model); got != c.want {
			t.Errorf("TaskRuntimeFor(%q, %q) = %q, want %q", c.runtime, c.model, got, c.want)
		}
	}
}

func TestSessionMissing(t *testing.T) {
	const id = "11111111-2222-4333-8444-555555555555"
	failure := errors.New("claude code: No conversation found with session ID: " + id)
	resume := AgentRequest{Resume: true, SessionID: id}
	// Claude Code 2.1.31x 找不到会话时仍输出带原会话 ID 的错误结果。
	for _, echoed := range []string{"", id} {
		if !sessionMissing(resume, AgentResponse{SessionID: echoed}, failure, nil) {
			t.Fatalf("echoed %q should count as a missing session", echoed)
		}
	}
	if sessionMissing(resume, AgentResponse{SessionID: "99999999-2222-4333-8444-555555555555"}, failure, nil) {
		t.Fatal("a different session id means a session was created")
	}
	if sessionMissing(AgentRequest{SessionID: id}, AgentResponse{}, failure, nil) || sessionMissing(resume, AgentResponse{}, errors.New("rate limited"), nil) {
		t.Fatal("only failed resumes with the missing-session message count")
	}
}
