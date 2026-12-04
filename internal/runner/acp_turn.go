package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// acp_turn.go 是 ACP（Agent Client Protocol）stdio 客户端的公共部分：DeepSeek（dsh）和 Grok 都用它跑一轮——
// 初始化、（可选）认证、新建或恢复会话、选模型和思考强度、发提示词、转发审批、取消，最后关闭会话让运行器写盘。
// acpCancelGrace 是用户停止后等运行器收尾的时间：session/cancel 后运行器结束这一轮、把会话写盘，
// 下一轮才能接着这段对话；超时仍未结束就直接结束进程。
const acpCancelGrace = 10 * time.Second

// ACP 请求 ID：固定步骤用小编号，逐个设置配置项从 acpConfigBaseID 起编号。
const (
	acpInitializeID = 1
	acpSessionID    = 2
	acpListID       = 3
	acpPromptID     = 4
	acpCloseID      = 5
	acpAuthID       = 6
	acpConfigBaseID = 100
)

// newACPTurn 准备一轮 ACP 对话；label 用在报错里（例如 "deepseek harness"、"grok"）。
func newACPTurn(r AgentRequest, workspace, model, label, name string) *acpTurn {
	return &acpTurn{
		name:       name,
		request:    r,
		workspace:  workspace,
		model:      model,
		label:      label,
		observe:    r.Observe,
		approve:    r.PermissionHandler,
		toolCalls:  map[string]acpToolCall{},
		pending:    map[string]context.CancelFunc{},
		rejected:   map[string]bool{},
		configWait: map[string]string{},
	}
}

// runACPTurn 启动运行器进程跑完这一轮。进程不直接跟着调用方的 ctx 结束：用户停止时先按 ACP 发 session/cancel，
// 让运行器结束这一轮并写盘会话，宽限期内没收尾再结束进程（见 watchCancel）。
func runACPTurn(ctx context.Context, duplex DuplexProcessRunner, binary string, args []string, turn *acpTurn) (AgentResponse, error) {
	processCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()
	turn.stop = stop
	finished := make(chan struct{})
	go turn.watchCancel(ctx, finished)
	if turn.request.QuestionHandler != nil || turn.request.Progress != nil || len(turn.request.MiloTools) > 0 {
		// ACP 没有标准的提问请求：这一轮接入 Milo 的 AskUser 工具，用户停止或这一轮结束时撤回未回答的提问；
		// 同一个服务里还有更新进度的 UpdateProgress。
		server, err := startMiloToolServer(ctx, turn.request.SessionID, turn.request.QuestionHandler, turn.request.Progress, turn.request.MiloTools...)
		if err != nil {
			return AgentResponse{}, err
		}
		defer server.Close()
		turn.askURL = server.URL
	}
	stderr, runErr := duplex.RunDuplex(withACPReuse(processCtx), binary, args, turn.workspace, turn.receive)
	close(finished)
	turn.cancelPending()
	turn.workers.Wait()
	response := turn.response
	if turn.err != nil {
		runErr = turn.err
	}
	if ctx.Err() != nil {
		// 用户停止或服务退出：报告取消原因本身，会话 ID 保留，下一轮可以恢复。
		return response, fmt.Errorf("%s: %w", turn.label, context.Cause(ctx))
	}
	if runErr != nil {
		response.SessionMissing = turn.sessionMissing
		var paused *MaxTurnsError
		if errors.As(runErr, &paused) {
			return response, &MaxTurnsError{Reason: paused.Reason, Diagnostic: processError(nil, stderr)}
		}
		if detail := strings.TrimSpace(processError(nil, stderr)); detail != "" && !turn.protocolReported {
			return response, fmt.Errorf("%s: %w: %s", turn.label, runErr, detail)
		}
		return response, fmt.Errorf("%s: %w", turn.label, runErr)
	}
	if !turn.completed || strings.TrimSpace(response.Result) == "" {
		return response, errors.New(turn.label + " ended without a completed turn and final message")
	}
	if turn.request.OutputSchema != "" {
		structured := acpJSONObject(response.Result)
		if structured == nil {
			return response, errors.New(turn.label + " did not return a JSON object for the output schema")
		}
		response.StructuredOutput = structured
	}
	return response, nil
}

// acpContextWindow 从会话结果的 models 列表（Grok 的扩展）读出模型的上下文窗口；model 为空时用当前模型，读不到时为 0。
func acpContextWindow(raw json.RawMessage, model string) int {
	var value struct {
		Models struct {
			CurrentModelID  string `json:"currentModelId"`
			AvailableModels []struct {
				ModelID string `json:"modelId"`
				Meta    struct {
					TotalContextTokens int `json:"totalContextTokens"`
				} `json:"_meta"`
			} `json:"availableModels"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &value) != nil {
		return 0
	}
	if model == "" {
		model = value.Models.CurrentModelID
	}
	for _, item := range value.Models.AvailableModels {
		if item.ModelID == model {
			return item.Meta.TotalContextTokens
		}
	}
	return 0
}

// acpJSONObject 从最终回复里取出 JSON 对象：允许包在 ```json 代码块里，不接受其他形状。
func acpJSONObject(text string) json.RawMessage {
	text = strings.TrimSpace(text)
	if strings.HasPrefix(text, "```") {
		text = strings.TrimPrefix(text, "```json")
		text = strings.TrimPrefix(text, "```")
		text = strings.TrimSuffix(strings.TrimSpace(text), "```")
		text = strings.TrimSpace(text)
	}
	var object map[string]json.RawMessage
	if !strings.HasPrefix(text, "{") || json.Unmarshal([]byte(text), &object) != nil || object == nil {
		return nil
	}
	return json.RawMessage(text)
}

type acpRPC struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	} `json:"error"`
}

// errorDetail 是 ACP 错误的说明：通用的 "Internal error" 时改用 data 里更具体的 message（Grok 这样报告模型调用失败）。
func (m acpRPC) errorDetail() string {
	detail := strings.TrimPrefix(m.Error.Message, "Internal error: ")
	var data struct {
		Message string `json:"message"`
	}
	if (detail == "Internal error" || detail == "") && json.Unmarshal(m.Error.Data, &data) == nil && data.Message != "" {
		return data.Message
	}
	if detail == m.Error.Message && len(m.Error.Data) > 0 {
		var text string
		if json.Unmarshal(m.Error.Data, &text) == nil && text != "" {
			return detail + ": " + text
		}
	}
	return detail
}

// acpConfigOption 是 ACP 会话配置项（model、reasoning_effort）；选项可以按组嵌套。
type acpConfigOption struct {
	ID           string          `json:"id"`
	CurrentValue string          `json:"currentValue"`
	Options      []acpOptionNode `json:"options"`
}

type acpOptionNode struct {
	Value   string          `json:"value"`
	Name    string          `json:"name"`
	Group   string          `json:"group"`
	Options []acpOptionNode `json:"options"`
}

// acpChoice 是展开后的一个可选值；Group 是它所在组（模型的提供方路由）。
type acpChoice struct {
	Value, Name, Group, GroupName string
}

func (o acpConfigOption) choices() []acpChoice {
	var result []acpChoice
	for _, node := range o.Options {
		if len(node.Options) == 0 && node.Value != "" {
			result = append(result, acpChoice{Value: node.Value, Name: node.Name})
			continue
		}
		for _, child := range node.Options {
			if child.Value != "" {
				result = append(result, acpChoice{Value: child.Value, Name: child.Name, Group: node.Group, GroupName: node.Name})
			}
		}
	}
	return result
}

func (o acpConfigOption) has(value string) bool {
	for _, choice := range o.choices() {
		if choice.Value == value {
			return true
		}
	}
	return false
}

func acpOptions(raw json.RawMessage) (map[string]acpConfigOption, error) {
	var value struct {
		ConfigOptions []acpConfigOption `json:"configOptions"`
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, err
	}
	options := map[string]acpConfigOption{}
	for _, option := range value.ConfigOptions {
		options[option.ID] = option
	}
	return options, nil
}

type acpToolCall struct {
	title string
	input json.RawMessage
}

// acpTurn 是一轮 ACP 对话的状态；receive 在读取协议的协程里串行调用，审批在单独的协程里等待。
type acpTurn struct {
	request   AgentRequest
	workspace string
	model     string
	label     string
	// name 是界面上的运行时名称（DeepSeek、Grok）。
	name string
	// 以下是各运行器的差异，零值即 DeepSeek（dsh）的行为。
	// fallbackModel 非空时，没指定模型就用它从会话的模型选项里挑一个（dsh 避开没有 key 的 API key 路由）。
	fallbackModel func(acpConfigOption) string
	// authFor 非空时按 initialize 的结果决定认证方式：返回非空就先 authenticate 再建会话（Grok 用 API key 时）。
	authFor func(initialize json.RawMessage) string
	// sessionMeta 随 session/new 和 session/resume 作为 _meta 发出（Grok 的会话规则和权限模式）。
	sessionMeta map[string]any
	// turnError 把运行器报告的失败整理成用户能处理的说明。
	turnError func(string) error
	// contextWindow 是当前模型的上下文窗口，运行器只在 prompt 结果里报告用量时用它（Grok）。
	contextWindow int
	usageReported bool
	// toolName 把运行器的工具标题和类别对到 Milo 的工具名；为空时用 acpToolName。
	toolName func(title, kind string) string
	// routeOriginal 是自动换路由前 dsh 的默认模型，换过去后用来判断它是否其实能用。
	routeOriginal string
	observe       func(AgentProgress)
	approve       ProviderPermissionHandler
	// askURL 是这一轮 Milo 提问工具 AskUser 的 MCP 地址（见 ask_tool.go），askHTTP 表示运行器支持 HTTP MCP。
	askURL  string
	askHTTP bool
	stop    context.CancelFunc

	send       func(any) error
	response   AgentResponse
	images     bool
	configID   int
	configWait map[string]string
	prompted   bool
	completed  bool
	closing    bool

	// 消息和思考按 messageId 合并成整段（作为本轮结果）；每个片段同时作为增量即时交给界面逐字显示，
	// 换到别的内容时不再整段重发。streamedKind 是上一段已流式发出的内容种类，同类的新一段前补一个空行。
	chunkKind, chunkID string
	chunk              strings.Builder
	streamedKind       string

	mu sync.Mutex
	// active 是 prompt 进行中的会话，activeSend 是向 dsh 写消息的函数；取消时用它们发 session/cancel。
	active     string
	activeSend func(any) error
	toolCalls  map[string]acpToolCall
	pending    map[string]context.CancelFunc
	rejected   map[string]bool
	workers    sync.WaitGroup

	err              error
	sessionMissing   bool
	protocolReported bool
}

func (t *acpTurn) call(id int, method string, params any) error {
	return t.send(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
}

func (t *acpTurn) receive(ctx context.Context, send func(any) error, line []byte) error {
	if line == nil {
		t.send = send
		return t.call(acpInitializeID, "initialize", map[string]any{"protocolVersion": 1, "clientCapabilities": map[string]any{}, "clientInfo": map[string]string{"name": "milo", "version": "1"}})
	}
	var message acpRPC
	if err := json.Unmarshal(line, &message); err != nil {
		// dsh 只在 stdout 上写协议；其他内容说明进程状态不对，不继续执行工具。
		t.protocolReported = true
		return errors.New(t.label + " wrote invalid ACP output")
	}
	if message.Method != "" && len(message.ID) > 0 {
		return t.serverRequest(ctx, message)
	}
	if message.Method == "session/update" {
		t.update(message.Params)
		return nil
	}
	if message.Method != "" || len(message.ID) == 0 {
		return nil
	}
	return t.reply(message)
}

func (t *acpTurn) fail(message string) error {
	t.protocolReported = true
	return errors.New(message)
}

func (t *acpTurn) reply(message acpRPC) error {
	id := string(message.ID)
	if message.Error != nil {
		detail := message.errorDetail()
		t.protocolReported = true
		switch {
		case id == strconv.Itoa(acpSessionID) && t.request.Resume:
			// 恢复会话失败：会话不存在或已被清理时调用方改为新建。
			lower := strings.ToLower(detail)
			t.sessionMissing = strings.Contains(lower, "not found") || strings.Contains(lower, "unknown") || strings.Contains(lower, "no session")
			return fmt.Errorf("resume session: %s", detail)
		case id == strconv.Itoa(acpPromptID):
			t.endPrompt()
			// 这一轮失败也先关闭会话，让 dsh 把已经发生的内容写盘，下一轮恢复时不丢。
			t.flushChunk()
			t.err = t.failure(detail)
			t.closing = true
			t.cancelPending()
			return t.call(acpCloseID, "session/close", map[string]any{"sessionId": t.response.SessionID})
		case id == strconv.Itoa(acpCloseID):
			// 这一轮已经结束，关闭失败不影响结果。
			return errClaudeTurnComplete
		}
		if configID, ok := t.configWait[id]; ok && configID == "model" {
			return fmt.Errorf("choose model %q: %s", t.model, detail)
		}
		return t.failure(detail)
	}
	switch id {
	case strconv.Itoa(acpInitializeID):
		var value struct {
			AgentCapabilities struct {
				PromptCapabilities struct {
					Image bool `json:"image"`
				} `json:"promptCapabilities"`
				SessionCapabilities struct {
					Resume *struct{} `json:"resume"`
				} `json:"sessionCapabilities"`
				MCPCapabilities struct {
					HTTP bool `json:"http"`
				} `json:"mcpCapabilities"`
			} `json:"agentCapabilities"`
		}
		if json.Unmarshal(message.Result, &value) != nil {
			return t.fail(t.label + " returned an invalid initialize response")
		}
		if t.request.Resume && value.AgentCapabilities.SessionCapabilities.Resume == nil {
			return t.fail("this " + t.label + " version cannot resume sessions; upgrade it")
		}
		t.images = value.AgentCapabilities.PromptCapabilities.Image
		t.askHTTP = value.AgentCapabilities.MCPCapabilities.HTTP
		if t.authFor != nil {
			if method := t.authFor(message.Result); method != "" {
				return t.call(acpAuthID, "authenticate", map[string]any{"methodId": method})
			}
		}
		return t.openSession()
	case strconv.Itoa(acpAuthID):
		return t.openSession()
	case strconv.Itoa(acpSessionID):
		sessionID := t.request.SessionID
		if !t.request.Resume {
			var value struct {
				SessionID string `json:"sessionId"`
			}
			if json.Unmarshal(message.Result, &value) != nil || !RuntimeSessionPattern.MatchString(value.SessionID) {
				return t.fail(t.label + " did not identify its session")
			}
			sessionID = value.SessionID
		}
		t.response.SessionID = sessionID
		if t.observe != nil {
			t.observe(AgentProgress{Kind: "session", SessionID: sessionID, Summary: t.name + " session started"})
		}
		options, err := acpOptions(message.Result)
		if err != nil {
			return t.fail(t.label + " returned invalid session options")
		}
		t.contextWindow = acpContextWindow(message.Result, t.model)
		return t.configure(options)
	case strconv.Itoa(acpPromptID):
		t.endPrompt()
		t.flushChunk()
		var value struct {
			StopReason string `json:"stopReason"`
			// Grok 不发 usage_update，在 prompt 结果的 _meta 里报告最后一次模型调用的用量。
			Meta struct {
				InputTokens  int `json:"inputTokens"`
				OutputTokens int `json:"outputTokens"`
			} `json:"_meta"`
		}
		if json.Unmarshal(message.Result, &value) != nil {
			return t.fail(t.label + " returned an invalid prompt result")
		}
		if t.observe != nil && !t.usageReported && value.Meta.InputTokens > 0 {
			t.observe(AgentProgress{Kind: "context", SessionID: t.response.SessionID, ContextUsed: value.Meta.InputTokens + value.Meta.OutputTokens, ContextWindow: t.contextWindow})
		}
		switch value.StopReason {
		case "end_turn":
			t.completed = true
		case "max_tokens", "max_turn_requests":
			t.err = &MaxTurnsError{Reason: t.name + " stopped this turn early (" + value.StopReason + ")"}
		case "cancelled":
			t.err = errors.New("the turn was cancelled")
		default:
			t.err = errors.New(strings.ToLower(t.name) + " turn ended: " + value.StopReason)
		}
		t.closing = true
		t.cancelPending()
		// 关闭会话会等 dsh 把会话写盘，下一轮才能恢复到这一轮的内容。
		return t.call(acpCloseID, "session/close", map[string]any{"sessionId": t.response.SessionID})
	case strconv.Itoa(acpCloseID):
		return errClaudeTurnComplete
	}
	if configID, ok := t.configWait[id]; ok {
		delete(t.configWait, id)
		options, err := acpOptions(message.Result)
		if err != nil {
			return t.fail(t.label + " returned invalid session options")
		}
		if configID == "model" {
			if original := t.routeOriginal; original != "" {
				t.routeOriginal = ""
				if model, ok := options["model"]; ok && model.has(original) {
					return t.setConfig("model", original)
				}
			}
			// 换模型后思考强度的可选档位跟着变，按新模型的选项再设一次。
			return t.configureEffort(options)
		}
		return t.prompt()
	}
	return nil
}

// openSession 新建或恢复会话；sessionMeta 随请求作为 _meta 发出。
func (t *acpTurn) openSession() error {
	params := map[string]any{"cwd": t.workspace, "mcpServers": t.mcpServers()}
	if len(t.sessionMeta) > 0 {
		params["_meta"] = t.sessionMeta
	}
	if t.request.Resume {
		params["sessionId"] = t.request.SessionID
		return t.call(acpSessionID, "session/resume", params)
	}
	return t.call(acpSessionID, "session/new", params)
}

// failure 把运行器报告的失败整理成说明（见 acpTurn.turnError）。
func (t *acpTurn) failure(detail string) error {
	if t.turnError != nil {
		return t.turnError(detail)
	}
	return errors.New(detail)
}

// configure 在会话就绪后选模型：显式选择优先；没有选择、也没有 API key 时避开会失败的默认 API key 路由。
func (t *acpTurn) configure(options map[string]acpConfigOption) error {
	model, ok := options["model"]
	target := t.model
	if target == "" && t.fallbackModel != nil && ok {
		target = t.fallbackModel(model)
		// dsh 把不能用的当前模型也列出来，切走后它还在列表里才说明能用（dsh 自己存了 API key），那时再切回去。
		if target != "" {
			t.routeOriginal = model.CurrentValue
		}
	}
	if target != "" && (!ok || model.CurrentValue != target) {
		if !ok || !model.has(target) {
			return t.fail(t.name + " does not offer the selected model; refresh the model list and choose again")
		}
		return t.setConfig("model", target)
	}
	return t.configureEffort(options)
}

func (t *acpTurn) configureEffort(options map[string]acpConfigOption) error {
	effort, ok := options["reasoning_effort"]
	// 所选模型不提供这个档位时沿用 dsh 的设置，不让整轮失败。
	if t.request.Effort != "" && ok && effort.CurrentValue != t.request.Effort && effort.has(t.request.Effort) {
		return t.setConfig("reasoning_effort", t.request.Effort)
	}
	return t.prompt()
}

func (t *acpTurn) setConfig(configID, value string) error {
	t.configID++
	id := acpConfigBaseID + t.configID
	t.configWait[strconv.Itoa(id)] = configID
	return t.call(id, "session/set_config_option", map[string]any{"sessionId": t.response.SessionID, "configId": configID, "value": value})
}

func (t *acpTurn) prompt() error {
	if t.prompted {
		return nil
	}
	t.prompted = true
	text := t.request.Prompt
	if t.request.OutputSchema != "" {
		text += "\n\nReply with only one JSON object that matches this JSON Schema, with no other text:\n" + t.request.OutputSchema
	}
	blocks := []any{}
	if len(t.request.Images) > 0 && !t.images {
		// 当前路由不接受图片：如实告诉模型，不让整轮失败。
		text += fmt.Sprintf("\n\n[The user attached %d image(s), but the current DeepSeek model cannot view images.]", len(t.request.Images))
	}
	blocks = append(blocks, map[string]any{"type": "text", "text": text})
	if t.images {
		for _, image := range t.request.Images {
			blocks = append(blocks, map[string]any{"type": "image", "mimeType": image.MediaType, "data": image.Data})
		}
	}
	t.mu.Lock()
	t.active, t.activeSend = t.response.SessionID, t.send
	t.mu.Unlock()
	return t.call(acpPromptID, "session/prompt", map[string]any{"sessionId": t.response.SessionID, "prompt": blocks})
}

// endPrompt 标记这一轮的 prompt 已有结果，之后不再需要 session/cancel。
func (t *acpTurn) endPrompt() {
	t.mu.Lock()
	t.active = ""
	t.mu.Unlock()
}

// watchCancel 在调用方取消时结束这一轮：prompt 进行中就发 session/cancel 并撤销等待中的审批，
// dsh 回 stopReason cancelled 后照常关闭会话；还没发出 prompt 或宽限期到了仍未结束，就直接结束进程。
func (t *acpTurn) watchCancel(ctx context.Context, finished <-chan struct{}) {
	select {
	case <-finished:
		return
	case <-ctx.Done():
	}
	t.mu.Lock()
	session, send := t.active, t.activeSend
	t.mu.Unlock()
	if session == "" || send == nil || send(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": session}}) != nil {
		t.stop()
		return
	}
	t.cancelPending()
	timer := time.NewTimer(acpCancelGrace)
	defer timer.Stop()
	select {
	case <-finished:
	case <-timer.C:
		t.stop()
	}
}

func (t *acpTurn) update(raw json.RawMessage) {
	var params struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind      string `json:"sessionUpdate"`
			MessageID string `json:"messageId"`
			Content   json.RawMessage
			ID        string          `json:"toolCallId"`
			Title     string          `json:"title"`
			ToolKind  string          `json:"kind"`
			Status    string          `json:"status"`
			RawInput  json.RawMessage `json:"rawInput"`
			RawOutput json.RawMessage `json:"rawOutput"`
			Used      int             `json:"used"`
			Size      int             `json:"size"`
			Entries   json.RawMessage `json:"entries"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &params) != nil || (t.response.SessionID != "" && params.SessionID != t.response.SessionID) {
		return
	}
	update := params.Update
	switch update.Kind {
	case "agent_message_chunk", "agent_thought_chunk":
		var content struct {
			Type, Text string
		}
		if json.Unmarshal(update.Content, &content) != nil || content.Type != "text" {
			return
		}
		if update.Kind != t.chunkKind || update.MessageID != t.chunkID {
			t.flushChunk()
			t.chunkKind, t.chunkID = update.Kind, update.MessageID
		}
		t.chunk.WriteString(content.Text)
		t.streamChunk(update.Kind, content.Text)
	case "plan":
		// 标准的计划更新（Grok 每次写待办都会发）：整份清单，变成待办进度。
		if progress, ok := acpPlanProgress(t.response.SessionID, update.Entries); ok && t.observe != nil {
			t.observe(progress)
		}
	case "tool_call":
		t.flushChunk()
		t.streamedKind = ""
		if update.ID == "" {
			return
		}
		if isTodoTool(update.Title, update.ToolKind) {
			// 写待办只是记账，不作为执行步骤：整份清单（DeepSeek）直接变成待办进度；
			// 只改状态的局部更新（Grok）由随后的计划更新给出整份清单。不登记这次调用，它的结果也就不再显示。
			if progress, ok := todoWriteProgress(t.response.SessionID, update.RawInput); ok && t.observe != nil {
				t.observe(progress)
			}
			return
		}
		tool := t.tool(update.Title, update.ToolKind)
		t.mu.Lock()
		t.toolCalls[update.ID] = acpToolCall{title: tool, input: append(json.RawMessage(nil), update.RawInput...)}
		t.mu.Unlock()
		if t.observe != nil {
			t.observe(AgentProgress{Kind: "tool_use", SessionID: t.response.SessionID, Tool: tool, ToolUseID: update.ID, Summary: acpToolSummary(tool, update.RawInput), Input: update.RawInput, InputEvidence: toolInputEvidence(update.RawInput)})
		}
		if update.Status == "completed" || update.Status == "failed" {
			t.toolResult(update.ID, update.Status, update.Content, update.RawOutput)
		}
	case "tool_call_update":
		t.flushChunk()
		if update.Status == "completed" || update.Status == "failed" {
			t.toolResult(update.ID, update.Status, update.Content, update.RawOutput)
		}
	case "usage_update":
		if t.observe != nil && update.Used > 0 {
			t.usageReported = true
			t.observe(AgentProgress{Kind: "context", SessionID: t.response.SessionID, ContextUsed: update.Used, ContextWindow: update.Size})
		}
	}
}

func (t *acpTurn) flushChunk() {
	text := t.chunk.String()
	kind := t.chunkKind
	t.chunk.Reset()
	t.chunkKind, t.chunkID = "", ""
	if strings.TrimSpace(text) == "" {
		return
	}
	// 正文和思考已经逐段作为增量发给界面（streamChunk），这里只记下本轮结果，不再整段重发。
	if kind == "agent_message_chunk" {
		t.response.Result = text
	}
}

// streamChunk 把一个片段作为增量交给观察者：正文为 text_delta，思考为 thinking_delta（思考只供界面展示，不是执行证据）。
// 上一段同类内容已经发过时，新一段前补一个空行，界面上仍是分开的段落。
func (t *acpTurn) streamChunk(kind, text string) {
	if t.observe == nil || text == "" {
		return
	}
	progress := "text_delta"
	if kind != "agent_message_chunk" {
		progress = "thinking_delta"
	}
	if t.chunk.Len() == len(text) && t.streamedKind == kind {
		// 这是新一段的第一个片段。
		text = "\n\n" + text
	}
	t.streamedKind = kind
	t.observe(AgentProgress{Kind: progress, SessionID: t.response.SessionID, Summary: text})
}

func (t *acpTurn) toolResult(id, status string, content, rawOutput json.RawMessage) {
	if id == "" || t.observe == nil {
		return
	}
	t.mu.Lock()
	call, known := t.toolCalls[id]
	rejected := t.rejected[id]
	t.mu.Unlock()
	if !known {
		return
	}
	detail := acpToolText(content)
	if detail == "" && len(rawOutput) > 0 && string(rawOutput) != "null" {
		detail = string(rawOutput)
	}
	progress := AgentProgress{Kind: "tool_result", SessionID: t.response.SessionID, Tool: call.title, ToolUseID: id, Detail: truncateToolOutput(detail, 16*1024), IsError: status != "completed"}
	// 只信任 Milo 自己回答过的拒绝，不从工具输出的措辞推测授权结果。
	if rejected {
		progress.Kind, progress.IsError = "denied", true
	}
	t.observe(progress)
}

// acpToolText 拼出 ACP 工具内容里的文字部分。
func acpToolText(raw json.RawMessage) string {
	var items []struct {
		Type    string `json:"type"`
		Content struct {
			Type, Text string
		} `json:"content"`
		Path    string `json:"path"`
		NewText string `json:"newText"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return ""
	}
	var parts []string
	for _, item := range items {
		switch {
		case item.Type == "content" && item.Content.Type == "text":
			parts = append(parts, item.Content.Text)
		case item.Type == "diff" && item.Path != "":
			parts = append(parts, "edited "+item.Path)
		}
	}
	return strings.Join(parts, "\n")
}

// acpToolNames 把 dsh 的工具名对到 Milo 界面和证据用的名字（与 Claude Code 一致）。
var acpToolNames = map[string]string{
	"bash": "Bash", "pwsh": "Bash", "read": "Read", "write": "Write", "edit": "Edit", "multi_edit": "Edit",
	"grep": "Grep", "glob": "Glob", "ls": "Glob", "web_fetch": "WebFetch", "web_search": "WebSearch",
	"skill": "Skill", "task": "Agent", "agent": "Agent", "subagent": "Agent",
}

func (t *acpTurn) tool(title, kind string) string {
	if t.toolName != nil {
		return t.toolName(title, kind)
	}
	return acpToolName(title)
}

func acpToolName(title string) string {
	title = strings.TrimSpace(title)
	if name, ok := acpToolNames[strings.ToLower(title)]; ok {
		return name
	}
	if title == "" {
		return "Tool"
	}
	return title
}

func acpToolSummary(tool string, raw json.RawMessage) string {
	var input map[string]any
	if json.Unmarshal(raw, &input) == nil {
		for _, key := range []string{"command", "file_path", "path", "pattern", "query", "url", "description"} {
			if value, ok := input[key].(string); ok && strings.TrimSpace(value) != "" {
				return truncateProgress(tool+" "+value, 240)
			}
		}
	}
	return tool
}

// serverRequest 处理 dsh 发给 Milo 的请求：只承接权限审批，其余一律明确拒绝，不代用户回答。
func (t *acpTurn) serverRequest(ctx context.Context, message acpRPC) error {
	id := append(json.RawMessage(nil), message.ID...)
	if message.Method != "session/request_permission" {
		return t.send(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32601, "message": "method not supported by Milo: " + message.Method}})
	}
	t.flushChunk()
	var params struct {
		SessionID string `json:"sessionId"`
		ToolCall  struct {
			ID        string          `json:"toolCallId"`
			Title     string          `json:"title"`
			Kind      string          `json:"kind"`
			RawInput  json.RawMessage `json:"rawInput"`
			Locations []struct {
				Path string `json:"path"`
			} `json:"locations"`
		} `json:"toolCall"`
		Options []struct {
			ID   string `json:"optionId"`
			Kind string `json:"kind"`
		} `json:"options"`
	}
	if json.Unmarshal(message.Params, &params) != nil || params.SessionID != t.response.SessionID || params.ToolCall.ID == "" {
		return t.fail("incomplete " + t.label + " permission request")
	}
	allow, reject := "", ""
	for _, option := range params.Options {
		// 只用一次性的选项，不写入会话或长期规则。
		if option.Kind == "allow_once" && allow == "" {
			allow = option.ID
		}
		if option.Kind == "reject_once" && reject == "" {
			reject = option.ID
		}
	}
	t.mu.Lock()
	call := t.toolCalls[params.ToolCall.ID]
	key := string(id)
	if t.pending[key] != nil {
		t.mu.Unlock()
		return t.fail("duplicate " + t.label + " permission request")
	}
	permissionCtx, cancel := context.WithCancel(ctx)
	t.pending[key] = cancel
	t.mu.Unlock()
	if call.title == "" {
		call.title = t.tool(params.ToolCall.Title, params.ToolCall.Kind)
	}
	if len(params.ToolCall.RawInput) > 0 {
		call.input = params.ToolCall.RawInput
	}
	send := t.send
	answer := func(optionID string) {
		outcome := map[string]any{"outcome": "cancelled"}
		if optionID != "" {
			outcome = map[string]any{"outcome": "selected", "optionId": optionID}
		}
		_ = send(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"outcome": outcome}})
	}
	var paths []string
	for _, location := range params.ToolCall.Locations {
		paths = append(paths, location.Path)
	}
	paths = append(paths, rawInputPaths(params.ToolCall.RawInput)...)
	// 只读写任务文件目录（task.json、交付物）的文件操作和工作目录内一样，不用问用户。
	inTaskDirs := params.ToolCall.Kind != "execute" && params.ToolCall.Kind != "fetch" && withinDirs(paths, t.request.TaskDirs)
	// 只在任务文件目录里新建目录、复制、移动的简单命令也不用问（用户 12-04：群聊成员建交付目录一直要授权）。
	// 请求里不一定带类型和参数：用之前 tool_call 里记下的工具名和参数。
	if (params.ToolCall.Kind == "execute" || call.title == "Bash") && taskDirFileCommand(call.input, t.request.TaskDirs, t.request.Workspace) {
		inTaskDirs = true
	}
	if allow != "" && (inTaskDirs || isMiloToolName(call.title+" "+params.ToolCall.Title, t.request.Progress != nil, t.request.MiloTools)) && !t.closing {
		// Milo 自己的工具（进度只改这个任务的清单，记忆只改这个用户自己的记忆），不用问用户。
		cancel()
		t.mu.Lock()
		delete(t.pending, key)
		t.mu.Unlock()
		answer(allow)
		return nil
	}
	if t.approve == nil || t.closing {
		cancel()
		t.mu.Lock()
		delete(t.pending, key)
		t.rejected[params.ToolCall.ID] = true
		t.mu.Unlock()
		answer(reject)
		return nil
	}
	t.workers.Add(1)
	go func() {
		defer t.workers.Done()
		defer cancel()
		decision, err := t.approve(permissionCtx, ProviderPermissionRequest{RequestID: key, SessionID: t.response.SessionID, ToolUseID: params.ToolCall.ID, Tool: call.title, Input: call.input})
		t.mu.Lock()
		delete(t.pending, key)
		allowed := err == nil && decision == PermissionAllowOnce && allow != ""
		if !allowed {
			t.rejected[params.ToolCall.ID] = true
		}
		t.mu.Unlock()
		if permissionCtx.Err() != nil {
			// 审批被撤销（停止、这一轮结束）：按 ACP 回答 cancelled，dsh 不会再等这个请求；进程已结束时发送失败也无妨。
			answer("")
			return
		}
		if allowed {
			answer(allow)
		} else {
			answer(reject)
		}
	}()
	return nil
}

func (t *acpTurn) cancelPending() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, cancel := range t.pending {
		cancel()
	}
}

// rawInputPaths 取文件工具参数里常见的路径字段。
func rawInputPaths(raw json.RawMessage) []string {
	var fields map[string]any
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	var paths []string
	for _, key := range []string{"path", "file_path", "filePath", "abs_path"} {
		if value, ok := fields[key].(string); ok && value != "" {
			paths = append(paths, value)
		}
	}
	return paths
}

// taskDirFileCommands 是只动文件、不删除的命令和它们允许带的选项；别的命令照旧问用户。
var taskDirFileCommands = map[string]map[string]bool{
	"mkdir": {"-p": true, "-v": true},
	"cp":    {"-r": true, "-R": true, "-p": true, "-v": true, "-n": true, "-a": true},
	"mv":    {"-v": true, "-n": true},
}

// taskDirFileCommand 报告一条命令是不是只在任务文件目录里新建目录、复制或移动：一条命令、没有管道、重定向、
// 变量、通配和串联，选项在白名单里，路径都是绝对路径（~/ 按本机家目录展开）：新建的目录和复制、移动的目标在任务文件目录里，
// 复制、移动的来源在任务文件目录或工作目录里（成员常在工作目录写好再放进交付目录，工作目录本来就可写）。
func taskDirFileCommand(raw json.RawMessage, dirs []string, workspace string) bool {
	var fields map[string]any
	if len(dirs) == 0 || json.Unmarshal(raw, &fields) != nil {
		return false
	}
	command, _ := fields["command"].(string)
	command = strings.TrimSpace(command)
	if command == "" || strings.ContainsAny(command, ";&|<>$`()*?[]{}!\n\r\\") {
		return false
	}
	home, _ := os.UserHomeDir()
	var args []string
	for _, field := range strings.Fields(command) {
		if len(field) >= 2 && (field[0] == '"' || field[0] == '\'') && field[len(field)-1] == field[0] {
			field = field[1 : len(field)-1]
		}
		if strings.ContainsAny(field, `"'`) {
			return false
		}
		if strings.HasPrefix(field, "~/") {
			if home == "" {
				return false
			}
			field = filepath.Join(home, field[2:])
		}
		args = append(args, field)
	}
	options, ok := taskDirFileCommands[args[0]]
	if !ok {
		return false
	}
	var paths []string
	for _, arg := range args[1:] {
		if strings.HasPrefix(arg, "-") {
			if !options[arg] {
				return false
			}
			continue
		}
		paths = append(paths, filepath.Clean(arg))
	}
	if args[0] == "mkdir" || len(paths) < 2 {
		return withinDirs(paths, dirs)
	}
	sources := dirs
	if filepath.IsAbs(workspace) {
		sources = append(append([]string{}, dirs...), workspace)
	}
	return withinDirs(paths[len(paths)-1:], dirs) && withinDirs(paths[:len(paths)-1], sources)
}

// withinDirs 报告 paths 非空且每个都是 dirs 之一里的绝对路径。
func withinDirs(paths, dirs []string) bool {
	if len(paths) == 0 || len(dirs) == 0 {
		return false
	}
	for _, path := range paths {
		inside := false
		for _, dir := range dirs {
			if rel, err := filepath.Rel(dir, path); err == nil && filepath.IsAbs(path) && filepath.IsLocal(rel) {
				inside = true
				break
			}
		}
		if !inside {
			return false
		}
	}
	return true
}
