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

// codexConnection 是一轮调用用的连接。
type codexConnection struct {
	// model 是传给 --model 的模型：自定义连接配置的模型，或原生连接的默认模型。
	model  string
	runner ProcessRunner
	// custom 表示走 Milo 自定义连接：这时总是用连接配置的模型（所选值可能是 milo-custom:<id>）。
	custom bool
	// alternative 是走原生连接时可以改用的自定义连接模型；没有自定义连接时为空。
	alternative string
}

// 自定义连接只属于它配置的模型（milo-custom:<id> 指定某一条，见 ModelSettings.ResolveConnection）。显式选择其他模型时沿用 Codex 原生连接，
// 避免本地目录发现的模型误用自定义 provider 的地址和凭据；原生连接要求的变量先补齐（见 codex_credentials.go）。
func (a CodexAgent) connection(ctx context.Context, model string, runner ProcessRunner) (codexConnection, error) {
	if runner == nil {
		runner = OSProcessRunner{}
	}
	settings, err := loadModelSettings(a.Settings, "codex")
	if err != nil {
		return codexConnection{}, err
	}
	custom, ok, err := settings.ResolveConnection(model, "")
	if err != nil {
		return codexConnection{}, err
	}
	if ok {
		configured, err := connectionRunner("codex", custom, runner)
		if err != nil {
			return codexConnection{}, err
		}
		return codexConnection{model: custom.Model, runner: configured, custom: true}, nil
	}
	connection := codexConnection{model: nativeModelOf(settings), runner: runner}
	for _, c := range settings.Connections {
		if c.Model != "" {
			connection.alternative = c.Model
			break
		}
	}
	native, err := withCodexNativeEnvironment(ctx, runner)
	if missing, ok := err.(*MissingEnvironmentError); ok {
		missing.Alternative = connection.alternative
		return connection, missing
	}
	if err != nil {
		return connection, err
	}
	connection.runner = native
	return connection, nil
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
	// Codex 运行时报告缺少变量时，换成只说明缺什么的错误，不再附带进程日志和退出信号。
	alternative := ""
	defer func() {
		var missing *MissingEnvironmentError
		if errors.As(invokeErr, &missing) && !missing.Checked {
			invokeErr = codexMissingEnvironment(missing.Name, alternative, false)
		}
	}()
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
	connection, connectionErr := a.connection(ctx, r.Model, runner)
	if connectionErr != nil {
		return AgentResponse{}, connectionErr
	}
	runner, alternative = connection.runner, connection.alternative
	if connection.custom || r.Model == "" {
		r.Model = connection.model
	}
	// Task 必须维护 task.json 与交付文件；显式限定为工作区和任务文件目录可写，
	// 仍保留 Codex 的审批策略，不授予其他位置的写权限。
	args := []string{"--cd", r.Workspace, "exec", "--sandbox", "workspace-write"}
	// 任务文件目录在 Milo 数据目录里、不在工作目录下：一并加为可写目录。
	for _, dir := range r.TaskDirs {
		args = append(args, "--add-dir", dir)
	}
	ctx = withWritableRoots(ctx, r.TaskDirs)
	ctx = withSkillsOff(ctx, r.SkillsOff)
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
	if r.Effort != "" {
		args = append([]string{"-c", "model_reasoning_effort=" + tomlString(r.Effort)}, args...)
	}
	args = append(codexSkillsOffArgs(r.SkillsOff), args...)
	for _, path := range imagePaths {
		args = append(args, "--image", path)
	}
	args = append(args, "-")
	prompt := r.Prompt
	if !ValidEffort(r.Effort) {
		return AgentResponse{}, errors.New("invalid effort level")
	}
	if r.Task {
		// 会话级说明作为 Codex 的开发者说明：新会话时记录一次，续聊时 Codex 沿用记录、不会重复注入，
		// 传入不同内容也会被忽略（中途变化由调用方用消息补发）。
		runner = modelConfiguredRunner{runner: runner, prefix: []string{"-c", "developer_instructions=" + tomlString(taskGuidance(r))}}
	}
	if r.PermissionHandler != nil {
		duplex, ok := runner.(DuplexProcessRunner)
		if !ok {
			return AgentResponse{}, errors.New("codex interactive approval requires a duplex process runner")
		}
		response, processStderr, err := invokeCodexPermission(ctx, duplex, binary, r.Workspace, r.SessionID, prompt, r.Model, r.Effort, r.OutputSchema, r.PermissionMode, r.Resume, imagePaths, r.Observe, r.PermissionHandler, r.Inbox, r.QuestionHandler, r.Progress, r.MiloTools...)
		stderr = processStderr
		if err != nil {
			var paused *MaxTurnsError
			if errors.As(err, &paused) {
				return response, &MaxTurnsError{Reason: paused.Reason, Diagnostic: processError(nil, stderr)}
			}
			var busy *SessionBusyError
			if errors.As(err, &busy) {
				return response, busy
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
		// 在通用错误格式化折叠换行之前识别，避免把其他诊断内容带入提示。
		if name := codexMissingVariable(string(stderr)); name != "" {
			return response, &MissingEnvironmentError{Name: name}
		}
		return response, fmt.Errorf("codex exec: %w: %s", err, processError(nil, stderr))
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
		// Items 是 todo_list 项的待办条目。
		Items json.RawMessage `json:"items"`
	} `json:"item"`
	Error   json.RawMessage `json:"error"`
	Message string          `json:"message"`
}

// 仅提取 CLI 报告的变量名，不读取配置或凭据，也不回显伴随错误的内容。
var codexMissingEnvironmentPattern = regexp.MustCompile("(?m)^\\s*(?:Error: )?Missing environment variable: `?([A-Za-z_][A-Za-z0-9_]*)`?\\.?\\s*$")

// codexMissingVariable 返回 Codex 报告缺少的环境变量名；不是这类错误时返回空。
func codexMissingVariable(message string) string {
	if match := codexMissingEnvironmentPattern.FindStringSubmatch(message); match != nil {
		return match[1]
	}
	return ""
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
	// 待办的勾选以 item.updated 送达，其余事件只看开始和完成。
	if e.Type != "item.started" && e.Type != "item.completed" && (e.Type != "item.updated" || e.Item.Type != "todo_list") {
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
	if e.Item.Type == "todo_list" {
		// 待办不是执行证据，只变成待办进度（见 todos.go）。
		if progress, ok := codexTodoListProgress(sid, e.Item.Items); ok {
			observe(progress)
		}
		return
	}
	// 未知事件不是执行证据。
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
		if name := codexMissingVariable(msg); name != "" {
			d.err = &MissingEnvironmentError{Name: name}
			return
		}
		d.err = errors.New("codex: " + msg)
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
