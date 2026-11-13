package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// 每次调用加载独立快照；仅子进程获得凭据，不修改宿主环境或 CLI 配置。
type modelProcessEnvironmentKey struct{}
type modelProcessEnvironment map[string]string

func modelCommandEnvironment(ctx context.Context) []string {
	overrides, ok := ctx.Value(modelProcessEnvironmentKey{}).(modelProcessEnvironment)
	if !ok {
		return nil
	}
	env := make([]string, 0, len(os.Environ())+len(overrides))
	for _, item := range os.Environ() {
		key, _, _ := strings.Cut(item, "=")
		if _, replaced := overrides[key]; !replaced {
			env = append(env, item)
		}
	}
	for key, value := range overrides {
		if value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func configuredModelRunner(store *ModelSettingsStore, runtime, fallback string, runner ProcessRunner) (string, ProcessRunner, error) {
	if runner == nil {
		runner = OSProcessRunner{}
	}
	if store == nil {
		return fallback, runner, nil
	}
	config, err := store.Load(runtime)
	if err != nil {
		return "", nil, err
	}
	model := config.Model
	if model == "" {
		model = fallback
	}
	if config.Provider == "native" {
		return model, runner, nil
	}
	env := modelProcessEnvironment{}
	var prefix []string
	switch config.Provider {
	case "anthropic":
		env["ANTHROPIC_API_KEY"] = config.APIKey
		env["ANTHROPIC_BASE_URL"] = config.BaseURL
		// 显式 API 连接不混用宿主 OAuth 或云提供方选择。
		for _, key := range []string{"ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY"} {
			env[key] = ""
		}
	case "openai-responses":
		env["MILO_MODEL_API_KEY"] = config.APIKey
		prefix = []string{"-c", `model_provider="milo"`, "-c", `model_providers.milo.name="Milo"`, "-c", "model_providers.milo.base_url=" + strconv.Quote(openAIResponsesBaseURL(config.BaseURL)), "-c", `model_providers.milo.env_key="MILO_MODEL_API_KEY"`, "-c", `model_providers.milo.wire_api="responses"`, "-c", `model_providers.milo.requires_openai_auth=false`}
	default:
		return "", nil, ErrModelSettingsValidation
	}
	return model, modelConfiguredRunner{runner: runner, env: env, prefix: prefix, secret: config.APIKey}, nil
}

// tomlString 把文本写成 TOML 基本字符串，供 codex -c key=value 使用：JSON 的转义（\n、\"、\uXXXX）在 TOML 里同样有效。
func tomlString(value string) string {
	var buf strings.Builder
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(value)
	return strings.TrimSuffix(buf.String(), "\n")
}

func openAIResponsesBaseURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Path != "" && u.Path != "/") {
		return raw
	}
	u.Path = "/v1"
	return strings.TrimSuffix(u.String(), "/")
}

type modelConfiguredRunner struct {
	runner ProcessRunner
	env    modelProcessEnvironment
	prefix []string
	secret string
}

func (r modelConfiguredRunner) context(ctx context.Context) context.Context {
	return withProcessEnvironment(ctx, r.env)
}

// withProcessEnvironment 给本次调用的子进程追加环境变量，与已有的覆盖合并，同名以 env 为准。
func withProcessEnvironment(ctx context.Context, env modelProcessEnvironment) context.Context {
	if len(env) == 0 {
		return ctx
	}
	merged := modelProcessEnvironment{}
	if existing, ok := ctx.Value(modelProcessEnvironmentKey{}).(modelProcessEnvironment); ok {
		for key, value := range existing {
			merged[key] = value
		}
	}
	for key, value := range env {
		merged[key] = value
	}
	return context.WithValue(ctx, modelProcessEnvironmentKey{}, merged)
}

// claudeCacheEnvironment 让 Claude Code 主对话的提示词缓存保留 1 小时（默认 5 分钟，订阅用户除外）：
// 任务经常要等用户确认计划或回复，间隔超过 5 分钟时整段对话要按写入价重新进缓存。
// 用户自己设置了缓存行为时不覆盖；FORCE_PROMPT_CACHING_5M 在 Claude Code 里本来就优先于它。
func claudeCacheEnvironment() modelProcessEnvironment {
	for _, key := range []string{"CLAUDE_CODE_PROMPT_CACHE_TTL", "FORCE_PROMPT_CACHING_5M", "ENABLE_PROMPT_CACHING_1H", "DISABLE_PROMPT_CACHING"} {
		if os.Getenv(key) != "" {
			return nil
		}
	}
	return modelProcessEnvironment{"CLAUDE_CODE_PROMPT_CACHE_TTL": "1h"}
}
func (r modelConfiguredRunner) args(args []string) []string {
	return append(append([]string{}, r.prefix...), args...)
}
func (r modelConfiguredRunner) redact(data []byte) []byte {
	if r.secret == "" {
		return data
	}
	text := string(data)
	// JSON 转义后的凭据也不可通过结构化进度进入持久化日志。
	encoded, _ := json.Marshal(r.secret)
	if len(encoded) > 2 {
		text = strings.ReplaceAll(text, string(encoded[1:len(encoded)-1]), "[REDACTED]")
	}
	return []byte(strings.ReplaceAll(text, r.secret, "[REDACTED]"))
}
func (r modelConfiguredRunner) err(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(string(r.redact([]byte(err.Error()))))
}
func (r modelConfiguredRunner) Run(ctx context.Context, name string, args []string, dir string) ([]byte, []byte, error) {
	out, stderr, err := r.runner.Run(r.context(ctx), name, r.args(args), dir)
	return r.redact(out), r.redact(stderr), r.err(err)
}
func (r modelConfiguredRunner) RunStream(ctx context.Context, name string, args []string, dir string, line func([]byte)) ([]byte, error) {
	if runner, ok := r.runner.(StreamingProcessRunner); ok {
		stderr, err := runner.RunStream(r.context(ctx), name, r.args(args), dir, func(data []byte) { line(r.redact(data)) })
		return r.redact(stderr), r.err(err)
	}
	out, stderr, err := r.Run(ctx, name, args, dir)
	for _, data := range strings.Split(string(out), "\n") {
		if data != "" {
			line([]byte(data))
		}
	}
	return stderr, err
}
func (r modelConfiguredRunner) RunStreamInput(ctx context.Context, name string, args []string, dir string, input io.Reader, line func([]byte)) ([]byte, error) {
	runner, ok := r.runner.(StreamingInputProcessRunner)
	if !ok {
		return nil, errors.New("configured runtime requires a streaming stdin process runner")
	}
	stderr, err := runner.RunStreamInput(r.context(ctx), name, r.args(args), dir, input, func(data []byte) { line(r.redact(data)) })
	return r.redact(stderr), r.err(err)
}

func (r modelConfiguredRunner) RunDuplex(ctx context.Context, name string, args []string, dir string, receive func(context.Context, func(any) error, []byte) error) ([]byte, error) {
	runner, ok := r.runner.(DuplexProcessRunner)
	if !ok {
		return nil, errors.New("configured runtime requires a duplex process runner")
	}
	stderr, err := runner.RunDuplex(r.context(ctx), name, r.args(args), dir, func(processCtx context.Context, send func(any) error, data []byte) error {
		if data == nil {
			return receive(processCtx, send, nil)
		}
		return receive(processCtx, send, r.redact(data))
	})
	return r.redact(stderr), r.err(err)
}
