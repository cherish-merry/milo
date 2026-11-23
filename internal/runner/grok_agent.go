package runner

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// GrokRuntime 是 Grok Build CLI（grok）运行时的 ID。
const GrokRuntime = "grok"

// GrokAPIKeyProvider 是 Grok 运行时的 xAI API key 连接：地址由 grok 决定，Milo 只把密钥交给这次运行的 grok。
const GrokAPIKeyProvider = "xai-api-key"

// grokAPIKeyEnv 是 grok 读取 xAI API key 的环境变量。
const grokAPIKeyEnv = "XAI_API_KEY"

// grokAPIKeyAuth 是 grok ACP 用环境变量里的 API key 认证的方式；登录过的 grok 用缓存的令牌，不需要 authenticate。
const grokAPIKeyAuth = "xai.api_key"

// GrokAgent 通过 `grok agent stdio` 的 ACP 服务驱动 Grok Build：每一轮启动一次 grok，新建或恢复会话，
// 发一条提示词，等这一轮结束后关闭会话（与 DeepSeekAgent 共用 acpTurn）。读写文件和执行命令由 grok 自己的工具
// 在任务工作目录里完成；需要批准的操作经 Milo 询问用户，完全访问时 grok 不再询问。
type GrokAgent struct {
	Settings *ModelSettingsStore
	Binary   string
	Runner   ProcessRunner
}

func (a GrokAgent) binary() string {
	if a.Binary != "" {
		return a.Binary
	}
	return "grok"
}

func (a GrokAgent) runner() ProcessRunner {
	if a.Runner != nil {
		return a.Runner
	}
	return OSProcessRunner{}
}

// grokConnection 是 Milo 设置里给 Grok 配的连接：默认模型和可选的 xAI API key。
type grokConnection struct {
	model  string
	apiKey string
}

func (a GrokAgent) connection() (grokConnection, error) {
	if a.Settings == nil {
		return grokConnection{}, nil
	}
	config, err := a.Settings.Load(GrokRuntime)
	if err != nil {
		return grokConnection{}, err
	}
	return grokConnection{model: config.Model, apiKey: config.APIKey}, nil
}

func (c grokConnection) environment() modelProcessEnvironment {
	if c.apiKey == "" {
		return nil
	}
	return modelProcessEnvironment{grokAPIKeyEnv: c.apiKey}
}

// authFor 选认证方式：Milo 里填了 key 就用它；否则 grok 已登录（有默认认证方式）时直接建会话；
// 都没有但环境里有 XAI_API_KEY 时用环境变量。绝不触发浏览器登录。
func (c grokConnection) authFor(initialize json.RawMessage) string {
	if c.apiKey != "" {
		return grokAPIKeyAuth
	}
	var value struct {
		Meta struct {
			DefaultAuthMethodID string `json:"defaultAuthMethodId"`
		} `json:"_meta"`
	}
	_ = json.Unmarshal(initialize, &value)
	if value.Meta.DefaultAuthMethodID == "" && strings.TrimSpace(os.Getenv(grokAPIKeyEnv)) != "" {
		return grokAPIKeyAuth
	}
	return ""
}

// grokArgs 是一轮用的命令行：不自动更新、不连共享 leader（工具要在这个进程、这个工作目录里执行）；完全访问时 always-approve。
func grokArgs(permissionMode string) []string {
	args := []string{"--no-auto-update", "agent", "--no-leader"}
	if permissionMode == "full" {
		args = append(args, "--always-approve")
	}
	return append(args, "stdio")
}

// grokSessionMeta 是 session/new 和 session/resume 的 _meta：会话规则进系统提示，权限模式对应 grok 的模式——
// 请求批准用 grok 默认的询问模式，帮我批准用 grok 的自动审查（判断不了的仍转给 Milo），完全访问用 always-approve。
func grokSessionMeta(guidance, permissionMode string) map[string]any {
	meta := map[string]any{}
	if guidance = strings.TrimSpace(guidance); guidance != "" {
		meta["rules"] = guidance
	}
	switch permissionMode {
	case "full":
		meta["yoloMode"] = true
	case "auto", "":
		meta["autoMode"] = true
	}
	return meta
}

func (a GrokAgent) Invoke(ctx context.Context, r AgentRequest) (result AgentResponse, invokeErr error) {
	defer func() {
		if invokeErr != nil && result.SessionID == "" {
			result.SessionUnconfirmed = true
		}
	}()
	if (r.Reporting || r.RequirementReadiness) && (!r.Task || r.OutputSchema == "") {
		return AgentResponse{}, errors.New("task stage requires an output schema")
	}
	// grok 的文件和命令工具内置在它自己的进程里，换不成转发回本机的工具，推理服务器上只用 Claude Code。
	if r.Tools != nil || r.Gateway != nil {
		return AgentResponse{}, errors.New("grok cannot run with proxied tools or a model gateway")
	}
	if r.MaxBudgetUSD != 0 {
		return AgentResponse{}, errors.New("grok cannot enforce a USD budget; no process started")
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
			return AgentResponse{}, errors.New("grok output schema must be a JSON object")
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
		return AgentResponse{}, errors.New("grok requires a duplex process runner")
	}
	turn := newACPTurn(r, workspace, model, "grok", "Grok")
	turn.authFor = connection.authFor
	turn.sessionMeta = grokSessionMeta(taskGuidance(r), r.PermissionMode)
	turn.turnError = grokTurnError
	turn.toolName = grokToolName
	if env := connection.environment(); env != nil {
		ctx = withProcessEnvironment(ctx, env)
	}
	// Milo 任务用 Milo 自己的共享记忆，Grok 自带的跨会话记忆关掉。
	ctx = withProcessEnvironment(ctx, modelProcessEnvironment{"GROK_MEMORY": "0"})
	return runACPTurn(ctx, duplex, a.binary(), grokArgs(r.PermissionMode), turn)
}

// grokTurnError 把 grok 报告的失败整理成用户能处理的说明，原文保留在后面便于诊断。
func grokTurnError(detail string) error {
	lower := strings.ToLower(detail)
	if strings.Contains(lower, "authentication required") || strings.Contains(lower, "not authenticated") || strings.Contains(lower, "token expired") {
		return errors.New("Grok 未登录或登录已过期：在终端运行 `grok login` 后重试，或在 Grok 的连接设置里填 xAI API key。（" + detail + "）")
	}
	if strings.Contains(lower, "api key") && (strings.Contains(lower, "incorrect") || strings.Contains(lower, "invalid") || strings.Contains(lower, "401")) {
		return errors.New("xAI API key 不可用：在 Grok 的连接设置里换一个 key，或改用原生连接（grok login 的账号）。（" + detail + "）")
	}
	return errors.New(detail)
}

// grokToolNames 把 grok 的工具名对到 Milo 界面和证据用的名字（与 Claude Code 一致）。
var grokToolNames = map[string]string{
	"run_terminal_command": "Bash", "bash": "Bash", "read_file": "Read", "read": "Read", "write": "Write", "write_file": "Write",
	"edit": "Edit", "edit_file": "Edit", "search_replace": "Edit", "multi_edit": "Edit", "grep": "Grep", "glob": "Glob",
	"list_dir": "Glob", "ls": "Glob", "web_search": "WebSearch", "web_fetch": "WebFetch", "task": "Agent", "spawn_agent": "Agent",
}

// grokToolKinds 是工具名不认识时按 ACP 工具类别给的名字。
var grokToolKinds = map[string]string{"execute": "Bash", "read": "Read", "edit": "Edit", "delete": "Edit", "move": "Edit", "search": "Grep", "fetch": "WebFetch"}

func grokToolName(title, kind string) string {
	if name, ok := grokToolNames[strings.ToLower(strings.TrimSpace(title))]; ok {
		return name
	}
	if name, ok := grokToolKinds[kind]; ok {
		return name
	}
	return acpToolName(title)
}

// DiscoverModels 从 grok ACP initialize 结果里的模型目录（_meta.modelState）读取当前可用的模型和思考强度：
// 不建会话、不调用模型，未登录时也能读到。workspace 只用作 grok 的工作目录。
func (a GrokAgent) DiscoverModels(ctx context.Context, workspace string) (RuntimeModels, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	connection, err := a.connection()
	if err != nil {
		return RuntimeModels{}, ErrModelDiscovery
	}
	duplex, ok := a.runner().(DuplexProcessRunner)
	if !ok {
		return RuntimeModels{}, ErrModelDiscovery
	}
	if workspace == "" {
		if workspace, err = os.MkdirTemp("", "milo-grok-models-"); err != nil {
			return RuntimeModels{}, ErrModelDiscovery
		}
		defer os.RemoveAll(workspace)
	}
	if env := connection.environment(); env != nil {
		ctx = withProcessEnvironment(ctx, env)
	}
	var state grokModelState
	received := false
	_, err = duplex.RunDuplex(ctx, a.binary(), []string{"--no-auto-update", "agent", "--no-leader", "stdio"}, workspace, func(_ context.Context, send func(any) error, line []byte) error {
		if line == nil {
			return send(map[string]any{"jsonrpc": "2.0", "id": acpInitializeID, "method": "initialize", "params": map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}, "clientInfo": map[string]string{"name": "milo", "version": "1"}}})
		}
		var message acpRPC
		if json.Unmarshal(line, &message) != nil {
			return ErrModelDiscovery
		}
		if string(message.ID) != "1" || message.Method != "" {
			return nil
		}
		var value struct {
			Meta struct {
				ModelState grokModelState `json:"modelState"`
			} `json:"_meta"`
		}
		if message.Error != nil || json.Unmarshal(message.Result, &value) != nil {
			return ErrModelDiscovery
		}
		state, received = value.Meta.ModelState, true
		return errClaudeTurnComplete
	})
	if !received || (err != nil && ctx.Err() != nil) {
		return RuntimeModels{}, ErrModelDiscovery
	}
	result := state.models()
	if len(result.Models) == 0 {
		return RuntimeModels{}, ErrModelDiscovery
	}
	if connection.model != "" && containsRuntimeModel(result.Models, connection.model) {
		result.DefaultModel = connection.model
	}
	return result, nil
}

type grokModelState struct {
	CurrentModelID  string `json:"currentModelId"`
	AvailableModels []struct {
		ModelID string `json:"modelId"`
		Name    string `json:"name"`
		Meta    struct {
			SupportsReasoningEffort bool   `json:"supportsReasoningEffort"`
			ReasoningEffort         string `json:"reasoningEffort"`
			ReasoningEfforts        []struct {
				Value   string `json:"value"`
				Default bool   `json:"default"`
			} `json:"reasoningEfforts"`
		} `json:"_meta"`
	} `json:"availableModels"`
}

// models 转成 Milo 的模型目录；grok 按由高到低列思考强度，Milo 要由低到高。
func (s grokModelState) models() RuntimeModels {
	result := RuntimeModels{DefaultModel: s.CurrentModelID}
	for _, item := range s.AvailableModels {
		name := strings.TrimSpace(item.Name)
		if name == "" {
			name = item.ModelID
		}
		if item.ModelID == "" || !ValidTaskModel(item.ModelID) || !ValidTaskModel(name) {
			continue
		}
		model := RuntimeModel{Value: item.ModelID, DisplayName: name, Connection: ConnectionNative}
		if item.Meta.SupportsReasoningEffort {
			var levels []string
			defaultEffort := item.Meta.ReasoningEffort
			for _, effort := range item.Meta.ReasoningEfforts {
				levels = append(levels, effort.Value)
				if effort.Default {
					defaultEffort = effort.Value
				}
			}
			slices.Reverse(levels)
			model.Efforts = validEfforts(levels)
			if len(model.Efforts) > 0 && slices.Contains(model.Efforts, defaultEffort) {
				model.DefaultEffort = defaultEffort
			}
		}
		result.Models = append(result.Models, model)
	}
	if !containsRuntimeModel(result.Models, result.DefaultModel) && len(result.Models) > 0 {
		result.DefaultModel = result.Models[0].Value
	}
	return result
}
