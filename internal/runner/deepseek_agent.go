package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// DeepSeekRuntime 是 DeepSeek Harness（dsh）运行时的 ID。
const DeepSeekRuntime = "deepseek"

// DeepSeekAgent 通过 dsh 的 ACP（Agent Client Protocol）stdio 服务驱动 DeepSeek Harness：
// 每一轮启动一次 `dsh --profile acp`，新建或恢复持久会话，发一条提示词，等这一轮结束后关闭会话。
// 读写文件和执行命令由 dsh 自己的工具在任务工作目录里完成，沙箱和审批沿用 dsh 的权限预设。
type DeepSeekAgent struct {
	Settings *ModelSettingsStore
	Binary   string
	Runner   ProcessRunner
}

// deepSeekPersonaPrefix 与 dsh acp 组合包里的写法一致：补丁会替换 system-prompt 的整份配置，必须一起带上。
const deepSeekPersonaPrefix = "You are a coding agent powered by the {{model}} model."

// deepSeekAPIKeyEnv 是 dsh 读取 DeepSeek API key 的环境变量；dsh 自己保存过的 key 优先于它。
const deepSeekAPIKeyEnv = "DEEPSEEK_API_KEY"

func (a DeepSeekAgent) binary() string {
	if a.Binary != "" {
		return a.Binary
	}
	return "dsh"
}

func (a DeepSeekAgent) runner() ProcessRunner {
	if a.Runner != nil {
		return a.Runner
	}
	return OSProcessRunner{}
}

// deepSeekConnection 是 Milo 设置里给 DeepSeek 配的连接：默认模型和可选的 API key。
type deepSeekConnection struct {
	model  string
	apiKey string
}

func (a DeepSeekAgent) connection() (deepSeekConnection, error) {
	if a.Settings == nil {
		return deepSeekConnection{}, nil
	}
	config, err := a.Settings.Load(DeepSeekRuntime)
	if err != nil {
		return deepSeekConnection{}, err
	}
	return deepSeekConnection{model: config.Model, apiKey: config.APIKey}, nil
}

// environment 是传给 dsh 子进程的环境：权限预设，以及 Milo 里填的 API key。
func (c deepSeekConnection) environment(permissionMode string) modelProcessEnvironment {
	env := modelProcessEnvironment{"DSH_PERMISSION_MODE": deepSeekPermissionPreset(permissionMode)}
	if c.apiKey != "" {
		env[deepSeekAPIKeyEnv] = c.apiKey
	}
	return env
}

// hasAPIKey 判断 API key 路由能否在没有 dsh 已保存 key 的情况下使用。
func (c deepSeekConnection) hasAPIKey() bool {
	return c.apiKey != "" || strings.TrimSpace(os.Getenv(deepSeekAPIKeyEnv)) != ""
}

// deepSeekPermissionPreset 把 Milo 的权限模式映射到 dsh 的权限预设：工作目录内可写、越界操作经 Milo 询问用户；
// 完全访问不设沙箱、不再询问。dsh 没有「帮我批准」那样的自动审查，越界请求都会转给 Milo。
func deepSeekPermissionPreset(mode string) string {
	if mode == "full" {
		return "danger-full-access"
	}
	return "workspace-write"
}

func (a DeepSeekAgent) Invoke(ctx context.Context, r AgentRequest) (result AgentResponse, invokeErr error) {
	defer func() {
		if invokeErr != nil && result.SessionID == "" {
			result.SessionUnconfirmed = true
		}
	}()
	if (r.Reporting || r.RequirementReadiness) && (!r.Task || r.OutputSchema == "") {
		return AgentResponse{}, errors.New("task stage requires an output schema")
	}
	// dsh 的文件和命令工具内置在它自己的进程里，换不成转发回本机的工具，推理服务器上只用 Claude Code。
	if r.Tools != nil || r.Gateway != nil {
		return AgentResponse{}, errors.New("deepseek cannot run with proxied tools or a model gateway")
	}
	if r.MaxBudgetUSD != 0 {
		return AgentResponse{}, errors.New("deepseek harness cannot enforce a USD budget; no process started")
	}
	if r.Workspace == "" || (r.Resume && !RuntimeSessionPattern.MatchString(r.SessionID)) {
		return AgentResponse{}, errors.New("workspace and valid UUID session are required")
	}
	workspace, err := filepath.Abs(r.Workspace)
	if err != nil {
		return AgentResponse{}, err
	}
	if err := validateReplayImages(r.Images); err != nil {
		return AgentResponse{}, err
	}
	if !ValidEffort(r.Effort) || !ValidTaskModel(r.Model) {
		return AgentResponse{}, errors.New("invalid model or effort")
	}
	if r.OutputSchema != "" {
		var schema map[string]json.RawMessage
		if json.Unmarshal([]byte(r.OutputSchema), &schema) != nil || schema == nil {
			return AgentResponse{}, errors.New("deepseek output schema must be a JSON object")
		}
	}
	connection, err := a.connection()
	if err != nil {
		return AgentResponse{}, err
	}
	model := strings.TrimSpace(r.Model)
	if model == "" {
		model = connection.model
	}
	duplex, ok := a.runner().(DuplexProcessRunner)
	if !ok {
		return AgentResponse{}, errors.New("deepseek requires a duplex process runner")
	}
	// 会话级说明放进 dsh 系统提示的人设后缀：每次启动都按这次传入的内容组装，压缩对话后也不会丢。
	patch, release, err := deepSeekPatchFile(taskGuidance(r))
	if err != nil {
		return AgentResponse{}, err
	}
	defer release()
	turn := newACPTurn(r, workspace, model, "deepseek harness", "DeepSeek")
	// 没选模型、也没有 API key 时避开会失败的默认 API key 路由（见 deepSeekFallbackModel）。
	if model == "" && !r.Resume && !connection.hasAPIKey() {
		turn.fallbackModel = deepSeekFallbackModel
	}
	turn.turnError = deepSeekTurnError
	ctx = withProcessEnvironment(ctx, connection.environment(r.PermissionMode))
	return runACPTurn(ctx, duplex, a.binary(), []string{"--profile", "acp", "--patch", patch}, turn)
}

// deepSeekPatch 写一份 dsh 配置补丁（JSON 也是合法的 YAML），只替换 system-prompt 的人设部分。
// deepSeekPatchFile 写出这一轮的系统提示补丁。运行器进程复用时（见 acp_pool.go），补丁按内容放在固定位置：
// 同样的说明得到同一个路径，命令行相同才能共用进程，进程启动后也还能读到它；说明变了就是新路径、新进程。
// 不复用时照旧写进临时目录，这一轮结束就删掉。
func deepSeekPatchFile(guidance string) (string, func(), error) {
	if !acpReuseEnabled() {
		scratch, err := os.MkdirTemp("", "milo-deepseek-")
		if err != nil {
			return "", func() {}, err
		}
		path, err := deepSeekPatch(scratch, guidance)
		return path, func() { os.RemoveAll(scratch) }, err
	}
	digest := sha256.Sum256([]byte(deepSeekPersonaPrefix + "\x00" + guidance))
	dir := filepath.Join(os.TempDir(), "milo-deepseek-patches-"+strconv.Itoa(os.Getuid()), hex.EncodeToString(digest[:8]))
	path := filepath.Join(dir, "milo.cordis.yml")
	if _, err := os.Stat(path); err == nil {
		// 内容由路径里的摘要决定，已存在就不重写，免得正在启动的 dsh 读到写了一半的文件。
		return path, func() {}, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", func() {}, err
	}
	staging, err := os.MkdirTemp(dir, ".staging-")
	if err != nil {
		return "", func() {}, err
	}
	defer os.RemoveAll(staging)
	written, err := deepSeekPatch(staging, guidance)
	if err != nil {
		return "", func() {}, err
	}
	if err = os.Rename(written, path); err != nil {
		return "", func() {}, err
	}
	return path, func() {}, nil
}

func deepSeekPatch(dir, guidance string) (string, error) {
	config := map[string]any{"personaPrefix": deepSeekPersonaPrefix}
	if guidance = strings.TrimSpace(guidance); guidance != "" {
		config["personaSuffix"] = deepSeekLiteralPrompt(guidance)
	}
	data, err := json.Marshal([]map[string]any{{"id": "system-prompt", "config": config}})
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, "milo.cordis.yml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// deepSeekLiteralPrompt 让说明原样进入系统提示：dsh 把 {{name}} 当作模板变量，未注册的名字会让组装失败，
// 所以在每个 {{ 中间插入零宽空格，模型看到的文字不变。
func deepSeekLiteralPrompt(text string) string {
	return strings.ReplaceAll(text, "{{", "{​{")
}

// deepSeekAccountGroup / deepSeekOfficialGroup 是 dsh 的两条 DeepSeek 路由：账号登录，或 API key。
const (
	deepSeekAccountGroup  = "deepseek-account"
	deepSeekOfficialGroup = "deepseek-official"
)

// deepSeekFallbackModel 在没有 API key 时避开默认的 API key 路由：dsh 默认模型走 deepseek-official，
// 没有 key 会在第一次调用时失败；登录了 DeepSeek 账号时改用账号下的第一个模型。没有更好的选择时返回空。
func deepSeekFallbackModel(model acpConfigOption) string {
	choices := model.choices()
	current := ""
	for _, choice := range choices {
		if choice.Value == model.CurrentValue {
			current = choice.Group
		}
	}
	if current != deepSeekOfficialGroup {
		return ""
	}
	for _, choice := range choices {
		if choice.Group == deepSeekAccountGroup {
			return choice.Value
		}
	}
	return ""
}

// deepSeekTurnError 把 dsh 报告的失败整理成用户能处理的说明，原文保留在后面便于诊断。
func deepSeekTurnError(detail string) error {
	detail = strings.TrimPrefix(detail, "turn failed: ")
	lower := strings.ToLower(detail)
	if strings.Contains(lower, "no api key") || (strings.Contains(lower, "api key") && (strings.Contains(lower, "invalid") || strings.Contains(lower, "401"))) {
		return errors.New("DeepSeek API key 不可用：在模型菜单里选「DeepSeek Account」下的模型（需要先在 dsh 里登录 DeepSeek 账号），或在 DeepSeek 的连接设置里填 API key。（" + detail + "）")
	}
	if strings.Contains(lower, "not signed in") || strings.Contains(lower, "sign in again") || strings.Contains(lower, "unauthorized") {
		return errors.New("DeepSeek 账号未登录或登录已过期：在终端运行 `dsh web` 登录后重试，或在 DeepSeek 的连接设置里填 API key。（" + detail + "）")
	}
	return errors.New(detail)
}
