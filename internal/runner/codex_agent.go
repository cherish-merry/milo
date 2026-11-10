package runner

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// 运行时会话兼容旧 UUID 和 Codex 原生 UUIDv7；不放宽内部业务 ID 校验。
var RuntimeSessionPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-57][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$`)

// CodexAgent 使用 exec/resume 的结构化任务协议，所有阶段继承用户原有权限。
type CodexAgent struct {
	Settings *ModelSettingsStore
	Binary   string
	Runner   ProcessRunner
}

// 自定义连接只属于它配置的模型。显式选择其他模型时沿用 Codex 原生连接，
// 避免本地目录发现的模型误用自定义 provider 的地址和凭据。
func (a CodexAgent) configuredRunner(model string, runner ProcessRunner) (string, ProcessRunner, error) {
	configuredModel, configuredRunner, err := configuredModelRunner(a.Settings, "codex", "", runner)
	if err != nil {
		return "", nil, err
	}
	if model != "" && model != configuredModel {
		return configuredModel, runner, nil
	}
	return configuredModel, configuredRunner, nil
}

func (a CodexAgent) Invoke(ctx context.Context, r AgentRequest) (result AgentResponse, invokeErr error) {
	// 没有通过校验的 thread.started 时，请求 UUID 不是可恢复的原生会话。
	defer func() {
		if invokeErr != nil && result.SessionID == "" {
			result.SessionUnconfirmed = true
		}
	}()
	var stderr []byte
	defer func() { result.SessionMissing = sessionMissing(r, result, invokeErr, stderr) }()
	if (r.Reporting || r.RequirementReadiness) && (!r.Task || r.OutputSchema == "") {
		return AgentResponse{}, errors.New("task stage requires an output schema")
	}
	// Codex 的命令和改文件能力内置在 CLI 里，换不成转发回本机的工具，推理服务器上只用 Claude Code。
	if r.Tools != nil || r.Gateway != nil {
		return AgentResponse{}, errors.New("codex cannot run with proxied tools or a model gateway")
	}
	if r.MaxBudgetUSD != 0 {
		return AgentResponse{}, errors.New("codex CLI cannot enforce a USD budget; no process started")
	}
	if r.Workspace == "" || !RuntimeSessionPattern.MatchString(r.SessionID) {
		return AgentResponse{}, errors.New("workspace and valid UUID session are required")
	}
	// 子进程 cwd 与 --cd 使用同一绝对路径，避免相对路径被解析两次。
	workspace, err := filepath.Abs(r.Workspace)
	if err != nil {
		return AgentResponse{}, err
	}
	r.Workspace = workspace
	if err := validateReplayImages(r.Images); err != nil {
		return AgentResponse{}, err
	}
	if r.OutputSchema != "" {
		var schema map[string]json.RawMessage
		if json.Unmarshal([]byte(r.OutputSchema), &schema) != nil || schema == nil {
			return AgentResponse{}, errors.New("codex output schema must be a JSON object")
		}
	}
	binary := a.Binary
	if binary == "" {
		binary = "codex"
	}
	runner := a.Runner
	if runner == nil {
		runner = OSProcessRunner{}
	}
	model, configuredRunner, settingsErr := a.configuredRunner(r.Model, runner)
	if settingsErr != nil {
		return AgentResponse{}, settingsErr
	}
	runner = configuredRunner
	if r.Model == "" {
		r.Model = model
	}
	// Task 必须维护工作区内的 task.json 与交付文件；显式限定为工作区可写，
	// 仍保留 Codex 的审批策略，不授予工作区外写权限。
	args := []string{"--cd", r.Workspace, "exec", "--sandbox", "workspace-write"}
	if r.Resume {
		args = append(args, "resume", r.SessionID)
	}
	args = append(args, "--json", "--skip-git-repo-check")
	// schema 与图片写入工作区外的私有临时目录，避免落入用户仓库被提交；Codex 以同一用户直接读取。
	var imagePaths []string
	if r.OutputSchema != "" || len(r.Images) > 0 {
		scratch, err := os.MkdirTemp("", "milo-codex-")
		if err != nil {
			return AgentResponse{}, err
		}
		defer os.RemoveAll(scratch)
		if r.OutputSchema != "" {
			schema, err := codexStrictSchema(r.OutputSchema)
			if err != nil {
				return AgentResponse{}, err
			}
			path := filepath.Join(scratch, "output-schema.json")
			if err = os.WriteFile(path, []byte(schema), 0600); err != nil {
				return AgentResponse{}, err
			}
			args = append(args, "--output-schema", path)
		}
		for i, image := range r.Images {
			data, _ := base64.StdEncoding.Strict().DecodeString(image.Data) // 已完整校验。
			extension := ".png"
			if image.MediaType == "image/jpeg" {
				extension = ".jpg"
			}
			path := filepath.Join(scratch, fmt.Sprintf("image-%d%s", i+1, extension))
			if err := os.WriteFile(path, data, 0600); err != nil {
				return AgentResponse{}, err
			}
			imagePaths = append(imagePaths, path)
		}
	}
	if r.Model != "" {
		args = append(args, "--model", r.Model)
	}
	for _, path := range imagePaths {
		args = append(args, "--image", path)
	}
	args = append(args, "-")
	prompt := r.Prompt
	if r.Task && !r.Resume {
		guidance := taskGuidance(r.Prompts, r)
		prompt = guidance + "\n" + prompt
	}
	if r.PermissionHandler != nil {
		duplex, ok := runner.(DuplexProcessRunner)
		if !ok {
			return AgentResponse{}, errors.New("codex interactive approval requires a duplex process runner")
		}
		response, processStderr, err := invokeCodexPermission(ctx, duplex, binary, r.Workspace, r.SessionID, prompt, r.Model, r.OutputSchema, r.PermissionMode, r.Resume, imagePaths, r.Observe, r.PermissionHandler)
		stderr = processStderr
		if err != nil {
			var paused *MaxTurnsError
			if errors.As(err, &paused) {
				return response, &MaxTurnsError{Reason: paused.Reason, Diagnostic: processError(nil, stderr)}
			}
			return response, fmt.Errorf("codex app-server: %w: %s", err, processError(nil, stderr))
		}
		return response, nil
	}
	sr, ok := runner.(StreamingInputProcessRunner)
	if !ok {
		return AgentResponse{}, errors.New("codex requires a streaming stdin process runner")
	}
	d := codexStreamDecoder{observe: r.Observe}
	if r.Resume {
		d.expectedSession = r.SessionID
	}
	// 先验证会话再发布证据；协议损坏后终止本次进程组，不继续运行工具。
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stderr, err = sr.RunStreamInput(runCtx, binary, args, r.Workspace, strings.NewReader(prompt), func(line []byte) {
		d.consume(line)
		if d.err != nil {
			cancel()
		}
	})
	response, parseErr := d.finish()
	if d.err != nil {
		return response, parseErr
	}
	if err != nil {
		message := processError(nil, stderr)
		// 在通用错误格式化折叠换行之前识别，避免把其他诊断内容带入提示。
		if codexMissingEnvironmentPattern.Match(stderr) {
			message = codexEnvironmentGuidance(string(stderr))
		}
		return response, fmt.Errorf("codex exec: %w: %s", err, message)
	}
	if parseErr != nil {
		return response, parseErr
	}
	if r.OutputSchema != "" && len(response.StructuredOutput) == 0 {
		return response, errors.New("codex did not return a JSON object for the output schema")
	}
	return response, nil
}

// Codex 的结构化输出要求对象字段全部必填；原可选字段以 null 表达缺省。
// 不改共享 schema，以免改变其他运行时的协议。
func codexStrictSchema(raw string) (string, error) {
	var schema map[string]any
	if err := json.Unmarshal([]byte(raw), &schema); err != nil {
		return "", err
	}
	var visit func(any)
	visit = func(value any) {
		switch node := value.(type) {
		case []any:
			for _, child := range node {
				visit(child)
			}
		case map[string]any:
			for _, child := range node {
				visit(child)
			}
			if node["type"] != "object" {
				return
			}
			properties, ok := node["properties"].(map[string]any)
			if !ok {
				properties = map[string]any{}
				node["properties"] = properties
			}
			existing := map[string]bool{}
			if required, ok := node["required"].([]any); ok {
				for _, key := range required {
					if name, ok := key.(string); ok {
						existing[name] = true
					}
				}
			}
			required := make([]string, 0, len(properties))
			for name, property := range properties {
				required = append(required, name)
				if !existing[name] {
					properties[name] = map[string]any{"anyOf": []any{property, map[string]any{"type": "null"}}}
				}
			}
			sort.Strings(required)
			node["required"] = required
			node["additionalProperties"] = false
		}
	}
	visit(schema)
	encoded, err := json.Marshal(schema)
	return string(encoded), err
}

type codexEvent struct {
	Type           string `json:"type"`
	ThreadID       string `json:"thread_id"`
	ConversationID string `json:"conversation_id"`
	Item           struct {
		Type     string          `json:"type"`
		ID       string          `json:"id"`
		Text     string          `json:"text"`
		Name     string          `json:"name"`
		Tool     string          `json:"tool"`
		Server   string          `json:"server"`
		Status   string          `json:"status"`
		Command  string          `json:"command"`
		Output   string          `json:"aggregated_output"`
		Changes  json.RawMessage `json:"changes"`
		Result   json.RawMessage `json:"result"`
		ExitCode *int            `json:"exit_code"`
		Error    json.RawMessage `json:"error"`
	} `json:"item"`
	Error   json.RawMessage `json:"error"`
	Message string          `json:"message"`
}

// 仅提取 CLI 报告的变量名，不读取配置或凭据，也不回显伴随错误的内容。
var codexMissingEnvironmentPattern = regexp.MustCompile("(?m)^\\s*(?:Error: )?Missing environment variable: `?([A-Za-z_][A-Za-z0-9_]*)`?\\.?\\s*$")

func codexEnvironmentGuidance(message string) string {
	match := codexMissingEnvironmentPattern.FindStringSubmatch(message)
	if match == nil {
		return message
	}
	return fmt.Sprintf("Missing environment variable: %s. Milo 的 Codex 子进程继承后端服务环境，不会加载交互终端的 shell 配置。请由服务所有者在启动环境中提供该 provider 配置要求的变量，并在确认后重启后端；仅在另一个终端 export 不会更新已运行的服务。不要在任务、日志或配置快照中粘贴凭据。", match[1])
}

func codexError(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var e struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &e) == nil {
		return e.Message
	}
	return ""
}
func emitCodexProgress(e codexEvent, observe func(AgentProgress)) {
	if observe == nil {
		return
	}
	sid := e.ThreadID
	if sid == "" {
		sid = e.ConversationID
	}
	if e.Type == "thread.started" {
		observe(AgentProgress{Kind: "session", SessionID: sid, Summary: "Codex session started"})
		return
	}
	if e.Type != "item.started" && e.Type != "item.completed" {
		return
	}
	if e.Item.Type == "agent_message" {
		if e.Type == "item.completed" {
			observe(AgentProgress{Kind: "text", SessionID: sid, Summary: e.Item.Text})
		}
		return
	}
	if e.Item.Type == "reasoning" {
		// 推理摘要只供界面展示，不是执行证据。
		if e.Type == "item.completed" && strings.TrimSpace(e.Item.Text) != "" {
			observe(AgentProgress{Kind: "thinking", SessionID: sid, Summary: e.Item.Text})
		}
		return
	}
	// 待办和未知事件均不是执行证据。
	switch e.Item.Type {
	case "command_execution", "file_change", "mcp_tool_call", "web_search":
	default:
		return
	}
	if e.Item.ID == "" {
		return
	}
	p := AgentProgress{Kind: "tool_use", SessionID: sid, Tool: e.Item.Type, ToolUseID: e.Item.ID, Summary: e.Item.Command}
	if p.Summary == "" {
		p.Summary = e.Item.Name
	}
	if p.Summary == "" && e.Item.Tool != "" {
		p.Summary = e.Item.Server + "/" + e.Item.Tool
	}
	if e.Type == "item.completed" {
		p.Kind = "tool_result"
		p.Detail = e.Item.Output
		if e.Item.Type == "file_change" {
			p.Detail = string(e.Item.Changes)
		} else if e.Item.Type == "mcp_tool_call" {
			p.Detail = string(e.Item.Result)
		}
		p.IsError = e.Item.Status != "completed" || (e.Item.ExitCode != nil && *e.Item.ExitCode != 0) || (len(e.Item.Error) > 0 && string(e.Item.Error) != "null")
		// 缺少退出码不是成功命令；失败诊断保留，不可升级为完成证据。
		if e.Item.Type == "command_execution" && e.Item.ExitCode == nil {
			p.IsError = true
		}
		if msg := codexError(e.Item.Error); msg != "" {
			p.Detail = strings.TrimSpace(p.Detail + "\n" + msg)
		}
		// 与 Claude 工具结果相同的 16 KB 上限；完整输出不进入持久任务记录。
		p.Detail = truncateToolOutput(p.Detail, 16*1024)
		// 只信任明确的结构化拒绝状态，不从模型措辞推测授权。
		if e.Item.Status == "denied" || e.Item.Status == "declined" {
			p.Kind = "denied"
			p.IsError = true
		}
	}
	observe(p)
}

type codexStreamDecoder struct {
	observe         func(AgentProgress)
	expectedSession string
	response        AgentResponse
	completed       bool
	err             error
}

func (d *codexStreamDecoder) consume(line []byte) {
	if d.err != nil || len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var e codexEvent
	if json.Unmarshal(line, &e) != nil || e.Type == "" {
		d.err = errors.New("codex emitted malformed JSON event")
		return
	}
	if d.completed {
		d.err = errors.New("codex emitted event after completed turn")
		return
	}
	sid := e.ThreadID
	if sid == "" {
		sid = e.ConversationID
	}
	if (e.ThreadID != "" && e.ConversationID != "" && e.ThreadID != e.ConversationID) ||
		(sid != "" && (!RuntimeSessionPattern.MatchString(sid) || (d.expectedSession != "" && sid != d.expectedSession) || (d.response.SessionID != "" && sid != d.response.SessionID))) {
		d.err = errors.New("codex returned unexpected session")
		return
	}
	if e.Type == "thread.started" {
		if sid == "" || d.response.SessionID != "" {
			d.err = errors.New("codex stream did not uniquely identify its session")
			return
		}
		d.response.SessionID = sid
	}
	if e.Type == "turn.failed" || e.Type == "error" {
		msg := codexError(e.Error)
		if msg == "" {
			msg = e.Message
		}
		if msg == "" {
			msg = codexError(e.Item.Error)
		}
		d.err = errors.New("codex: " + codexEnvironmentGuidance(msg))
		return
	}
	if d.response.SessionID == "" {
		d.err = errors.New("codex stream did not identify its session before turn events; no completed turn")
		return
	}
	if e.Type == "turn.completed" {
		d.completed = true
	}
	if e.Type == "item.completed" && e.Item.Type == "agent_message" {
		d.response.Result = e.Item.Text
	}
	e.ThreadID = d.response.SessionID
	emitCodexProgress(e, d.observe)
}

func (d *codexStreamDecoder) finish() (AgentResponse, error) {
	if d.err != nil {
		return d.response, d.err
	}
	if !d.completed || strings.TrimSpace(d.response.Result) == "" {
		return d.response, errors.New("codex stream ended without a completed turn and final message")
	}
	if strings.HasPrefix(strings.TrimSpace(d.response.Result), "{") && json.Valid([]byte(d.response.Result)) {
		d.response.StructuredOutput = json.RawMessage(d.response.Result)
	}
	return d.response, nil
}
