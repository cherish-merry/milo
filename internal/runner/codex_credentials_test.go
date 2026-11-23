package runner

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const testProviderKey = "MILO_TEST_PROVIDER_KEY"

// useCodexConfig 让本测试读一份临时的 Codex 配置，并替换登录 shell 的读取结果。
func useCodexConfig(t *testing.T, config string, login map[string]string) {
	t.Helper()
	home := t.TempDir()
	if config != "" {
		if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("CODEX_HOME", home)
	t.Setenv(testProviderKey, "")
	stubLoginShell(t, login)
}

// stubLoginShell 替换登录 shell 的读取结果，并清掉前后的缓存。
func stubLoginShell(t *testing.T, login map[string]string) {
	t.Helper()
	previous := loginShellVariable
	loginShellVariable = func(_ context.Context, name string) (string, bool) {
		value, ok := login[name]
		return value, ok
	}
	loginEnvCache.Lock()
	loginEnvCache.entries = map[string]loginEnvEntry{}
	loginEnvCache.Unlock()
	t.Cleanup(func() {
		loginShellVariable = previous
		loginEnvCache.Lock()
		loginEnvCache.entries = map[string]loginEnvEntry{}
		loginEnvCache.Unlock()
	})
}

const tokenhubConfig = `model = "gpt-5.6-sol"
model_provider = "tokenhub"

[model_providers.tokenhub]
name = "TokenHub"
base_url = "https://gateway.example.com/v1"
env_key = "` + testProviderKey + `"
wire_api = "responses"
`

func TestCodexRequiredEnv(t *testing.T) {
	cases := []struct {
		name, config, want string
	}{
		{"selected provider", tokenhubConfig, testProviderKey},
		{"profile provider", `model_provider = "openai"
profile = "work"
[profiles.work]
model_provider = "tokenhub"
[model_providers.tokenhub]
env_key = "` + testProviderKey + `"
`, testProviderKey},
		{"built-in provider", `model_provider = "openai"`, ""},
		{"bearer token", `model_provider = "tokenhub"
[model_providers.tokenhub]
env_key = "` + testProviderKey + `"
experimental_bearer_token = "inline"
`, ""},
		{"invalid name", `model_provider = "tokenhub"
[model_providers.tokenhub]
env_key = "NOT A NAME"
`, ""},
		{"unreadable", `model_provider = [`, ""},
		{"no config", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			useCodexConfig(t, c.config, nil)
			if got := codexRequiredEnv().Name; got != c.want {
				t.Fatalf("required env = %q, want %q", got, c.want)
			}
		})
	}
}

func TestCodexConfiguredAuth(t *testing.T) {
	cases := []struct {
		name, config string
		want         bool
	}{
		{"bearer token", `model_provider = "tokenhub"
[model_providers.tokenhub]
experimental_bearer_token = "inline"
`, true},
		{"env key", tokenhubConfig, true},
		{"profile provider", `model_provider = "openai"
profile = "work"
[profiles.work]
model_provider = "tokenhub"
[model_providers.tokenhub]
env_key = "` + testProviderKey + `"
`, true},
		{"bearer token on profile", `model_provider = "openai"
profile = "work"
[profiles.work]
model_provider = "tokenhub"
[model_providers.tokenhub]
experimental_bearer_token = "inline"
`, true},
		{"built-in provider", `model_provider = "openai"`, false},
		{"provider without credentials", `model_provider = "tokenhub"
[model_providers.tokenhub]
base_url = "https://gateway.example.com/v1"
`, false},
		{"invalid env name", `model_provider = "tokenhub"
[model_providers.tokenhub]
env_key = "NOT A NAME"
`, false},
		{"unreadable", `model_provider = [`, false},
		{"no config", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			useCodexConfig(t, c.config, nil)
			if got := CodexConfiguredAuth(); got != c.want {
				t.Fatalf("configured auth = %v, want %v", got, c.want)
			}
		})
	}
}

func TestCodexNativeEnvironment(t *testing.T) {
	base := &modelRoutingRunner{}

	useCodexConfig(t, tokenhubConfig, nil)
	t.Setenv(testProviderKey, "from-backend")
	if runner, err := withCodexNativeEnvironment(context.Background(), base); err != nil || runner != base {
		t.Fatalf("variable in the backend environment: runner = %T, error = %v", runner, err)
	}

	useCodexConfig(t, tokenhubConfig, map[string]string{testProviderKey: "from-login-shell"})
	runner, err := withCodexNativeEnvironment(context.Background(), base)
	configured, ok := runner.(modelConfiguredRunner)
	if err != nil || !ok || configured.env[testProviderKey] != "from-login-shell" || len(configured.prefix) != 0 {
		t.Fatalf("variable from the login shell: runner = %#v, error = %v", runner, err)
	}
	if redacted := string(configured.redact([]byte("key from-login-shell"))); strings.Contains(redacted, "from-login-shell") {
		t.Fatalf("login shell value is not redacted: %q", redacted)
	}

	useCodexConfig(t, tokenhubConfig, nil)
	_, err = withCodexNativeEnvironment(context.Background(), base)
	var missing *MissingEnvironmentError
	if !errors.As(err, &missing) || missing.Name != testProviderKey || !missing.Checked || !strings.HasSuffix(missing.Source, "config.toml 的 model_providers.tokenhub") {
		t.Fatalf("missing variable: error = %#v", err)
	}
	if strings.Contains(missing.Error(), "from-") {
		t.Fatal("error text must not contain values")
	}
}

func TestLoginEnvCache(t *testing.T) {
	calls := 0
	useCodexConfig(t, "", nil)
	loginShellVariable = func(context.Context, string) (string, bool) { calls++; return "value", true }
	for range 3 {
		if value, ok := lookupLoginEnv(context.Background(), testProviderKey); !ok || value != "value" {
			t.Fatalf("lookup = %q, %v", value, ok)
		}
	}
	if calls != 1 {
		t.Fatalf("login shell started %d times, want 1", calls)
	}
}

func TestCodexMissingEnvironmentStopsBeforeStarting(t *testing.T) {
	useCodexConfig(t, tokenhubConfig, nil)
	base := &modelRoutingRunner{}
	agent := configuredCodexAgent(t, base)
	_, err := agent.Invoke(context.Background(), AgentRequest{Model: "gpt-5.6-sol", Workspace: t.TempDir(), SessionID: "11111111-1111-4111-8111-111111111111", Prompt: "hello"})
	var missing *MissingEnvironmentError
	if !errors.As(err, &missing) || missing.Alternative != "ark/gpt-6-astra" || !missing.Checked {
		t.Fatalf("error = %#v", err)
	}
	if base.args != nil {
		t.Fatalf("codex was started: %v", base.args)
	}
	// 自定义连接的模型不受影响。
	if _, err := agent.connection(context.Background(), "ark/gpt-6-astra", base); err != nil {
		t.Fatalf("custom connection: %v", err)
	}
}

// missingEnvExecRunner 模拟 Codex 自己报告缺少变量：日志带颜色码和时间戳，进程以失败退出。
type missingEnvExecRunner struct{}

func (missingEnvExecRunner) Run(context.Context, string, []string, string) ([]byte, []byte, error) {
	return nil, nil, errors.New("unexpected process invocation")
}

func (missingEnvExecRunner) RunStreamInput(context.Context, string, []string, string, io.Reader, func([]byte)) ([]byte, error) {
	stderr := "\x1b[2m2026-11-10T06:18:26.060034Z\x1b[0m \x1b[31mERROR\x1b[0m codex_models_manager::manager: failed to refresh available models\n" +
		"Error: Missing environment variable: `" + testProviderKey + "`.\n"
	return []byte(stderr), errors.New("signal: killed")
}

func TestCodexReportedMissingEnvironment(t *testing.T) {
	useCodexConfig(t, "", nil)
	agent := configuredCodexAgent(t, missingEnvExecRunner{})
	_, err := agent.Invoke(context.Background(), AgentRequest{Model: "gpt-5.6-sol", Workspace: t.TempDir(), SessionID: "11111111-1111-4111-8111-111111111111", Prompt: "hello"})
	var missing *MissingEnvironmentError
	if !errors.As(err, &missing) || missing.Name != testProviderKey || missing.Checked || missing.Alternative != "ark/gpt-6-astra" {
		t.Fatalf("error = %#v", err)
	}
	if text := err.Error(); strings.Contains(text, "signal") || strings.Contains(text, "\x1b") || strings.Contains(text, "ERROR") {
		t.Fatalf("error carries process noise: %q", text)
	}
}

func TestCodexDiscoveryMarksConnections(t *testing.T) {
	useCodexConfig(t, tokenhubConfig, nil)
	base := &modelRoutingRunner{}
	models, err := configuredCodexAgent(t, base).DiscoverModels(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if models.MissingEnv != testProviderKey {
		t.Fatalf("missing env = %q", models.MissingEnv)
	}
	want := map[string]string{"gpt-5.6-sol": ConnectionNative, "ark/gpt-6-astra": ConnectionCustom}
	for _, model := range models.Models {
		if want[model.Value] != model.Connection {
			t.Fatalf("%s connection = %q", model.Value, model.Connection)
		}
	}

	useCodexConfig(t, tokenhubConfig, map[string]string{testProviderKey: "from-login-shell"})
	base = &modelRoutingRunner{}
	models, err = configuredCodexAgent(t, base).DiscoverModels(context.Background(), t.TempDir())
	if err != nil || models.MissingEnv != "" || base.env[testProviderKey] != "from-login-shell" {
		t.Fatalf("discovery with the login shell value: models = %+v, env has key = %v, error = %v", models, base.env[testProviderKey] != "", err)
	}
}

func TestDiagnosticText(t *testing.T) {
	stderr := "\x1b[2m2026-11-10T06:18:26.060034Z\x1b[0m \x1b[31mERROR\x1b[0m failed to refresh\n" +
		"\x1b[2m2026-11-10T06:18:26.067625Z\x1b[0m \x1b[31mERROR\x1b[0m failed to refresh\n\n  second line  \n"
	if got, want := diagnosticText([]byte(stderr)), "ERROR failed to refresh\nsecond line"; got != want {
		t.Fatalf("diagnosticText = %q, want %q", got, want)
	}
}

func TestRunDuplexReportsProtocolErrorWithoutKillSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	protocol := errors.New("protocol failed")
	_, err := OSProcessRunner{}.RunDuplex(context.Background(), "sh", []string{"-c", "sleep 5"}, t.TempDir(), func(context.Context, func(any) error, []byte) error {
		return protocol
	})
	if !errors.Is(err, protocol) || strings.Contains(err.Error(), "signal") {
		t.Fatalf("error = %v", err)
	}
}
