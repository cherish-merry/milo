package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/platform"
	"github.com/milo-dev/milo/internal/prompt"
)

type AgentProgress struct {
	// Input 是临时观察元数据；绝不序列化原始工具内容。
	Input     json.RawMessage `json:"-"`
	Kind      string
	SessionID string
	Tool      string
	ToolUseID string
	Summary   string
	Detail    string
	IsError   bool
	// FailureClass 是运行时事实；DiagnosticHint 仅供诊断，不能据此授权或重试。
	FailureClass   string `json:",omitempty"`
	DiagnosticHint string `json:",omitempty"`
	// InputEvidence 仅保存脱敏后的操作字段，不包含原始工具正文。
	InputEvidence string `json:",omitempty"`
	// ParentToolUseID 非空表示这一步由子 Agent 执行，值为派出它的 Agent 调用。
	ParentToolUseID string `json:",omitempty"`
	// Kind 为 context 时：最近一次模型调用的上下文 token 数，以及模型的上下文窗口（未知时为 0）。
	ContextUsed   int `json:",omitempty"`
	ContextWindow int `json:",omitempty"`
	// Kind 为 todos 时：运行时自带待办的变化（见 todos.go）。TodoMerge 为假时 Todos 是整份清单；
	// 为真时按 ID 合并，文字为空的沿用原来的，状态为 deleted 的删掉。
	Todos     []TodoItem `json:",omitempty"`
	TodoMerge bool       `json:",omitempty"`
}

type AgentRequest struct {
	// Model 为空时继承 CLI 的默认选择；请求值优先于适配器配置。
	Model string
	// Effort 是思考强度（low、high、xhigh 等，见模型目录的 efforts）；为空时沿用 CLI 自己的设置。
	Effort  string
	Prompts *prompt.PromptStore
	Images  []ChatImage
	Task    bool
	Locale  string
	// Instructions 是会话级说明（任务规则等），和语言、技能说明一起放进系统提示（Claude Code）或开发者说明（Codex）。
	// CLI 在会话开始时记录一次，续聊沿用，对话压缩后按当时传入的内容重建；中途变化由调用方用消息补发。
	Instructions string
	Prompt       string
	Workspace    string
	// TaskDirs 是工作目录之外 Agent 要读写的任务文件目录（task.json、交付物），运行器按各自的方式放行。
	TaskDirs []string
	// SkillsOff 是这一轮不带的技能名（角色没勾的）：支持的运行时会把它们从技能列表里去掉，见 skills_off.go。
	SkillsOff      []string
	PermissionMode string
	SessionID      string
	Resume         bool
	MaxBudgetUSD   float64
	// Reporting 请求一次有界的证据核验与报告；工具授权与其他任务阶段相同。
	Reporting bool
	// RequirementReadiness 评估需求与授权范围，不因讨论自动授权业务执行。
	RequirementReadiness bool
	OutputSchema         string
	Observe              func(AgentProgress)
	// PermissionHandler 接收提供方真实审批请求；仅本次 task/session 有效。
	PermissionHandler ProviderPermissionHandler
	// QuestionHandler 接收运行器自带的提问（AskUserQuestion、requestUserInput）；为空时保持原行为：
	// Claude 不开放提问工具，Codex 的提问回空答案。只在有 PermissionHandler 的交互通道上生效。
	QuestionHandler ProviderQuestionHandler
	// Progress 非空时这一轮接入 Milo 的 UpdateProgress 工具（见 progress_tool.go），Agent 一次调用就能更新清单项状态。
	Progress ProgressHandler
	// MiloTools 是这一轮额外接入的 Milo 工具（见 MiloTool），和进度工具在同一个服务里，预先放行。
	MiloTools []MiloTool
	// Tools 非空时不用运行器自带的文件和命令工具，改用转发回用户本机执行的工具（推理服务器上使用）。
	Tools *ProxiedTools
	// Gateway 非空时模型调用经推理服务器的模型网关发出（推理服务器上使用）。
	Gateway *ModelGateway
	// Inbox 非空时，支持的运行器在这一轮执行期间接收用户追加的消息（见 TurnInbox）。
	Inbox *TurnInbox
}

// ProxiedTools 描述本轮由 Milo 提供的工具：运行器在推理服务器的会话目录里启动，
// 通过 MCP 调用工具桥，工具在用户本机的任务工作目录里执行。
type ProxiedTools struct {
	// MCPURL 是工具桥地址，只在推理服务器本机回环可访问，带本轮专用令牌。
	MCPURL string
	// HostDir 是运行器在推理服务器上的工作目录：.claude/skills 下是同步来的技能，会话也按它归档；
	// 任务工作目录不在这台机器上。
	HostDir string
	// MemoryDir 是运行器的自动记忆目录：在推理服务器上，按登录用户隔离。
	MemoryDir string
	// Brief 写进系统提示词，说明工具实际作用的机器和目录。
	Brief string
}

// settings 是转发工具模式下额外写进运行器设置的项：技能里的动态命令不在推理服务器上执行，
// 自动记忆用这个用户在推理服务器上的记忆目录。
func (t *ProxiedTools) settings() map[string]any {
	if t == nil {
		return nil
	}
	// 推理服务器上不执行任何来自用户的命令：技能里的动态命令、hooks（技能头部、设置文件里的）一律关闭。
	settings := map[string]any{"disableSkillShellExecution": true, "disableAllHooks": true}
	if t.MemoryDir != "" {
		settings["autoMemoryDirectory"] = t.MemoryDir
	}
	return settings
}

// ProxiedToolServer 是工具桥在运行器 MCP 配置里的名字；工具全名为 mcp__milo__Read 等。
const ProxiedToolServer = "milo"

const proxiedToolPrefix = "mcp__" + ProxiedToolServer + "__"

// ToolDisplayName 去掉工具桥前缀：mcp__milo__Bash 在用户本机执行，对用户来说就是 Bash。
func ToolDisplayName(name string) string {
	return strings.TrimPrefix(name, proxiedToolPrefix)
}

// proxiedReadTools 只读、且工具桥限定在任务工作目录内，预先放行；写入和命令照常走权限判断。
var proxiedReadTools = []string{proxiedToolPrefix + "Read", proxiedToolPrefix + "Glob", proxiedToolPrefix + "Grep"}

// claudeProgressServer 是 Claude 里 Milo 进度工具服务的名字：工具桥已占用 milo，所以另起一个。
const claudeProgressServer = "milo_task"

// claudeProgressTool 是 Claude 里进度工具的全名，预先放行：它只改任务自己的清单。
const claudeProgressTool = "mcp__" + claudeProgressServer + "__" + UpdateProgressToolName

// claudeToolArgs 返回工具相关参数和运行器的工作目录；progressURL 非空时接入这一轮的进度工具服务。
func claudeToolArgs(r AgentRequest, progressURL ...string) ([]string, string, error) {
	servers := map[string]any{}
	allowed := []string{}
	if len(progressURL) > 0 && progressURL[0] != "" {
		servers[claudeProgressServer] = map[string]string{"type": "http", "url": progressURL[0]}
		if r.Progress != nil {
			allowed = append(allowed, claudeProgressTool)
		}
		for _, tool := range r.MiloTools {
			allowed = append(allowed, "mcp__"+claudeProgressServer+"__"+tool.Name())
		}
	}
	// 有清单的任务开放 Claude 自带的任务工具：Agent 用它随做随勾，Milo 把勾选画成清单项的进度（见 todos.go）。
	todo := ""
	if r.Progress != nil {
		todo = ",TaskCreate,TaskUpdate,TaskList,TaskGet"
		allowed = append(allowed, "TaskCreate", "TaskUpdate", "TaskList", "TaskGet")
	}
	if r.Tools == nil {
		args := []string{"--tools", "Read,Glob,Grep,Bash,Write,Edit,Skill,Agent" + todo + claudeQuestionTool(r)}
		// 任务文件目录在 Milo 数据目录里、不在工作目录下：和工作目录一样放行读写。
		for _, dir := range r.TaskDirs {
			args = append(args, "--add-dir", dir)
		}
		if len(servers) > 0 {
			config, err := json.Marshal(map[string]any{"mcpServers": servers})
			if err != nil {
				return nil, "", err
			}
			args = append(args, "--mcp-config", string(config), "--allowedTools", strings.Join(allowed, ","))
		}
		return args, r.Workspace, nil
	}
	if r.Tools.MCPURL == "" || !filepath.IsAbs(r.Tools.HostDir) {
		return nil, "", errors.New("proxied tools require a bridge URL and host directory")
	}
	if err := os.MkdirAll(r.Tools.HostDir, 0o700); err != nil {
		return nil, "", err
	}
	servers[ProxiedToolServer] = map[string]string{"type": "http", "url": r.Tools.MCPURL}
	config, err := json.Marshal(map[string]any{"mcpServers": servers})
	if err != nil {
		return nil, "", err
	}
	allowed = append(append([]string{}, proxiedReadTools...), allowed...)
	return []string{"--tools", "Skill,Agent" + todo + claudeQuestionTool(r), "--mcp-config", string(config), "--allowedTools", strings.Join(allowed, ",")}, r.Tools.HostDir, nil
}

type AgentResponse struct {
	// SessionUnconfirmed 仅由适配器明确报告；兼容不回传会话的注入运行器。
	SessionUnconfirmed bool `json:"-"`
	// SessionMissing 表示提供方明确报告要恢复的会话不存在（从未创建或已被清理）。
	SessionMissing bool `json:"-"`
	// ForkedFrom 是续聊时被占用的原会话：这一轮在从它分出的新会话（SessionID）里进行，历史完整。
	ForkedFrom       string          `json:"-"`
	StructuredOutput json.RawMessage `json:"structured_output,omitempty"`
	SessionID        string          `json:"session_id"`
	Result           string          `json:"result"`
	CostUSD          float64         `json:"total_cost_usd"`
	// Unconsumed 是送进这一轮、但这一轮结束前 Agent 没有读到的追加消息（TurnInput.ID），调用方下一轮再发。
	Unconsumed []string `json:"-"`
}

type MaxTurnsError struct {
	Reason     string
	Diagnostic string
}

func (e *MaxTurnsError) Error() string { return e.Reason }

type Agent interface {
	Invoke(context.Context, AgentRequest) (AgentResponse, error)
}
type ProcessRunner interface {
	Run(context.Context, string, []string, string) ([]byte, []byte, error)
}

type StreamingProcessRunner interface {
	RunStream(context.Context, string, []string, string, func([]byte)) ([]byte, error)
}

type OSProcessRunner struct{}

// 仅取消本次调用创建的进程组，包括持续占用 stdout 的工具子进程。
// 绝不按可执行文件名向其他会话发送信号。
func cancellableCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := platform.CommandContext(ctx, name, args...)
	cmd.Env = modelCommandEnvironment(ctx)
	platform.PrepareCommand(cmd)
	cmd.Cancel = func() error { return platform.KillCommand(cmd) }
	return cmd
}

func (OSProcessRunner) Run(ctx context.Context, name string, args []string, dir string) ([]byte, []byte, error) {
	cmd := cancellableCommand(ctx, name, args...)
	cmd.Dir = dir
	var stderr byteBuffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	return out, stderr.bytes(), err
}

func (p OSProcessRunner) RunStream(ctx context.Context, name string, args []string, dir string, onLine func([]byte)) ([]byte, error) {
	return p.RunStreamInput(ctx, name, args, dir, nil, onLine)
}

// StreamingInputProcessRunner 通过 stdin 而非 argv 发送富用户内容。
type StreamingInputProcessRunner interface {
	RunStreamInput(context.Context, string, []string, string, io.Reader, func([]byte)) ([]byte, error)
}

func (OSProcessRunner) RunStreamInput(ctx context.Context, name string, args []string, dir string, input io.Reader, onLine func([]byte)) ([]byte, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := cancellableCommand(runCtx, name, args...)
	cmd.Dir = dir
	cmd.Stdin = input
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr byteBuffer
	cmd.Stderr = &stderr
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	readErr := readStreamLines(stdout, onLine)
	if readErr != nil {
		// 不再读取输出时结束进程组，避免其阻塞在写 stdout 上使 Wait 永不返回。
		cancel()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return stderr.bytes(), ctx.Err()
	}
	if readErr != nil {
		return stderr.bytes(), readErr
	}
	return stderr.bytes(), waitErr
}

// 单行上限防止异常输出无限占用内存；超限按协议错误结束本次调用。
const maxStreamLineBytes = 32 << 20

func readStreamLines(r io.Reader, onLine func([]byte)) error {
	reader := bufio.NewReaderSize(r, 64*1024)
	var line []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		if len(line)+len(chunk) > maxStreamLineBytes {
			return fmt.Errorf("stream output line exceeds %d MiB", maxStreamLineBytes>>20)
		}
		line = append(line, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			onLine(trimmed)
		}
		line = nil
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

// byteBuffer 只保留最近的 stderr；诊断足够，长时间运行也不无限增长。
const stderrKeepBytes = 64 << 10

type byteBuffer struct{ data []byte }

func (b *byteBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if len(b.data) > 2*stderrKeepBytes {
		b.data = append(b.data[:0], b.data[len(b.data)-stderrKeepBytes:]...)
	}
	return len(p), nil
}

func (b *byteBuffer) bytes() []byte {
	if len(b.data) > stderrKeepBytes {
		return b.data[len(b.data)-stderrKeepBytes:]
	}
	return b.data
}

type claudeStreamDecoder struct {
	observe func(AgentProgress)
	// contextModel、contextUsed 是主 Agent 最近一次模型调用的模型和上下文大小。
	contextModel string
	contextUsed  int
	tools        map[string]string
	emittedTools map[string]bool
	toolErrors   map[string]string
	partialText  strings.Builder
	// partialThinking 记录当前思考块是否已经流式输出过，完整块到达时不再重复记录。
	partialThinking bool
	result          AgentResponse
	got             bool
	err             error
	// subagents 是仍在后台运行的子 Agent；undelivered 表示有子 Agent 结果还没被主 Agent 读到。
	// 两者任一成立时 result 只是中间轮次，CLI 会在子 Agent 完成后自动唤醒主 Agent。
	subagents   map[string]bool
	undelivered bool
	// noop 表示最近的 result 是 CLI 处理排队通知时产生的空轮次（0 轮、无答复），
	// 例如恢复会话时补发“上次的子 Agent 已停止”；真正的用户回合随后才开始。
	noop bool
	// agentTasks 把 CLI 的后台任务 ID 映射到派出子 Agent 的工具调用 ID。
	agentTasks map[string]string
	// todoCalls 是主 Agent 调用的任务工具（TaskCreate 等）：不作为执行步骤显示，结果到了变成待办进度。
	todoCalls map[string]claudeTodoCall
}

type claudeTodoCall struct {
	name  string
	input json.RawMessage
}

// todoCall 认出主 Agent 的任务工具调用并记下参数；子 Agent 的照常当作它自己的步骤。
func (d *claudeStreamDecoder) todoCall(sub bool, id, name string, input json.RawMessage) bool {
	if sub || !claudeTodoTools[name] {
		return false
	}
	if d.todoCalls == nil {
		d.todoCalls = map[string]claudeTodoCall{}
	}
	call := d.todoCalls[id]
	call.name = name
	if len(input) > 0 && string(input) != "{}" && string(input) != "null" {
		call.input = append(json.RawMessage(nil), input...)
	}
	d.todoCalls[id] = call
	return true
}

// abandonSubagents 在进程结束时把仍在运行的子 Agent 记为已停止，界面不再显示为进行中。
func (d *claudeStreamDecoder) abandonSubagents() {
	for task := range d.subagents {
		if tool := d.agentTasks[task]; tool != "" && d.observe != nil {
			d.observe(AgentProgress{Kind: "subagent_finished", Tool: "Agent", ToolUseID: tool, IsError: true, FailureClass: "stopped"})
		}
	}
	d.subagents = map[string]bool{}
	d.undelivered = false
}

// awaitingSubagents 报告当前 result 之后是否还会有主 Agent 的后续轮次。
func (d *claudeStreamDecoder) awaitingSubagents() bool {
	return d.err == nil && (len(d.subagents) > 0 || d.undelivered || d.noop)
}

type claudeStreamEvent struct {
	Type            string `json:"type"`
	Subtype         string `json:"subtype"`
	SessionID       string `json:"session_id"`
	ParentToolUseID string `json:"parent_tool_use_id"`
	TaskID          string `json:"task_id"`
	TaskType        string `json:"task_type"`
	Status          string `json:"status"`
	Description     string `json:"description"`
	Summary         string `json:"summary"`
	Tasks           []struct {
		TaskID   string `json:"task_id"`
		TaskType string `json:"task_type"`
	} `json:"tasks"`
	Message           json.RawMessage `json:"message"`
	Result            string          `json:"result"`
	StructuredOutput  json.RawMessage `json:"structured_output"`
	CostUSD           float64         `json:"total_cost_usd"`
	NumTurns          *int            `json:"num_turns"`
	IsError           bool            `json:"is_error"`
	APIError          *int            `json:"api_error_status"`
	PermissionDenials []struct {
		ToolName  string          `json:"tool_name"`
		ToolUseID string          `json:"tool_use_id"`
		ToolInput json.RawMessage `json:"tool_input"`
	} `json:"permission_denials"`
	Event        claudeInnerEvent  `json:"event"`
	ToolUseID    string            `json:"tool_use_id"`
	ToolName     string            `json:"tool_name"`
	Elapsed      float64           `json:"elapsed_time_seconds"`
	RetryAttempt int               `json:"attempt"`
	RetryDelay   float64           `json:"retry_delay_ms"`
	Error        json.RawMessage   `json:"error"`
	Errors       []json.RawMessage `json:"errors"`
	// ModelUsage 在 result 里按模型给出用量和上下文窗口。
	ModelUsage map[string]struct {
		ContextWindow int `json:"contextWindow"`
	} `json:"modelUsage"`
}

// claudeInnerEvent 是 stream_event 里的 Anthropic 流事件。别的事件也可能带同名的 event 字段但不是对象
// （如 system/ui_invalidate 的 "event":"ui.render"），这时忽略，不让整轮失败。
type claudeInnerEvent struct {
	Type  string `json:"type"`
	Index int    `json:"index"`
	Delta struct {
		Type        string `json:"type"`
		Text        string `json:"text"`
		Thinking    string `json:"thinking"`
		PartialJSON string `json:"partial_json"`
	} `json:"delta"`
	ContentBlock struct {
		Type  string          `json:"type"`
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"content_block"`
}

func (e *claudeInnerEvent) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		*e = claudeInnerEvent{}
		return nil
	}
	type plain claudeInnerEvent
	return json.Unmarshal(trimmed, (*plain)(e))
}

// claudeCallUsage 是一次模型调用的用量：输入（含缓存读写）加输出，就是这次调用之后的上下文大小。
type claudeCallUsage struct {
	Model string `json:"model"`
	Usage struct {
		InputTokens              int `json:"input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		OutputTokens             int `json:"output_tokens"`
	} `json:"usage"`
}

type claudeMessage struct {
	Content []struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		Thinking  string          `json:"thinking"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
		ToolUseID string          `json:"tool_use_id"`
		Content   json.RawMessage `json:"content"`
		IsError   bool            `json:"is_error"`
	} `json:"content"`
}

func (event claudeStreamEvent) messageContent() []struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
} {
	var message claudeMessage
	if len(event.Message) == 0 || json.Unmarshal(event.Message, &message) != nil {
		return nil
	}
	return message.Content
}

// claudeContextWindows 记住各模型最近一次在 result 里报告的上下文窗口（进程内有效）。
var claudeContextWindows sync.Map

func rememberClaudeContextWindow(model string, window int) {
	if model != "" && window > 0 {
		claudeContextWindows.Store(model, window)
	}
}

func knownClaudeContextWindow(model string) int {
	if window, ok := claudeContextWindows.Load(model); ok {
		return window.(int)
	}
	return 0
}

func newClaudeStreamDecoder(observe func(AgentProgress)) *claudeStreamDecoder {
	return &claudeStreamDecoder{observe: observe, tools: make(map[string]string), emittedTools: make(map[string]bool), toolErrors: make(map[string]string), subagents: make(map[string]bool), agentTasks: make(map[string]string)}
}

func (d *claudeStreamDecoder) consume(line []byte) {
	if d.err != nil {
		return
	}
	var event claudeStreamEvent
	if err := json.Unmarshal(line, &event); err != nil {
		d.err = fmt.Errorf("decode claude stream event: %w; stdout: %s", err, truncateProgress(string(line), 2000))
		return
	}
	if event.Type == "" {
		// 兼容调用方和测试使用的缓冲式 --output-format json 运行器。
		var response AgentResponse
		if err := json.Unmarshal(line, &response); err == nil && (response.SessionID != "" || response.Result != "" || len(response.StructuredOutput) > 0) {
			d.result, d.got = response, true
			if event.IsError {
				d.err = errors.New(response.Result)
			}
		}
		return
	}
	emit := func(progress AgentProgress) {
		if d.observe != nil {
			progress.ParentToolUseID = event.ParentToolUseID
			d.observe(progress)
		}
	}
	sub := event.ParentToolUseID != ""
	switch event.Type {
	case "system":
		switch event.Subtype {
		case "background_tasks_changed":
			// CLI 给出的是当前仍在运行的完整清单；只等子 Agent，后台命令（如常驻服务）不阻塞收尾。
			d.subagents = map[string]bool{}
			for _, task := range event.Tasks {
				if task.TaskType == "local_agent" {
					d.subagents[task.TaskID] = true
				}
			}
		case "task_started":
			if event.TaskType == "local_agent" && event.ToolUseID != "" {
				d.agentTasks[event.TaskID] = event.ToolUseID
				emit(AgentProgress{Kind: "subagent_started", Tool: "Agent", ToolUseID: event.ToolUseID, Summary: SafeToolEvidence(event.Description)})
			}
		case "task_notification":
			if tool := d.agentTasks[event.TaskID]; tool != "" {
				delete(d.subagents, event.TaskID)
				d.undelivered = true
				progress := AgentProgress{Kind: "subagent_finished", Tool: "Agent", ToolUseID: tool, Detail: SafeToolEvidence(event.Summary)}
				if event.Status != "completed" {
					progress.IsError, progress.FailureClass = true, event.Status
				}
				emit(progress)
			}
		}
		if event.Subtype == "api_retry" {
			// stream-json 的重试类别不包含原始请求或异常正文；unknown 不能推断为网络故障。
			emit(AgentProgress{Kind: "retry", Summary: "Request retry", FailureClass: "request_retry"})
		} else if event.Subtype == "init" {
			d.result.SessionID = event.SessionID
			emit(AgentProgress{Kind: "session", SessionID: event.SessionID, Summary: "Claude session started"})
		}
	case "assistant":
		if !sub {
			// 主 Agent 在子 Agent 完成后又开口，说明结果已交到它手上。
			d.undelivered = false
			var call claudeCallUsage
			if json.Unmarshal(event.Message, &call) == nil {
				used := call.Usage.InputTokens + call.Usage.CacheCreationInputTokens + call.Usage.CacheReadInputTokens + call.Usage.OutputTokens
				if call.Model != "" {
					d.contextModel = call.Model
				}
				if used > 0 && used != d.contextUsed {
					d.contextUsed = used
					// CLI 只在本轮结束的 result 里报告窗口；之前先用这个模型上次报告过的窗口，让用量从第一次调用起就能显示。
					emit(AgentProgress{Kind: "context", ContextUsed: used, ContextWindow: knownClaudeContextWindow(d.contextModel)})
				}
			}
		}
		for _, block := range event.messageContent() {
			if sub && block.Type != "tool_use" {
				// 子 Agent 的正文和思考由完成通知汇总，不混入主 Agent 的答复。
				continue
			}
			switch block.Type {
			case "text":
				text := strings.TrimSpace(block.Text)
				if text != "" && d.partialText.Len() == 0 {
					emit(AgentProgress{Kind: "text", Summary: block.Text})
				}
				d.partialText.Reset()
			case "thinking":
				if strings.TrimSpace(block.Thinking) != "" && !d.partialThinking {
					emit(AgentProgress{Kind: "thinking", Summary: block.Thinking})
				}
				d.partialThinking = false
			case "tool_use":
				block.Name = ToolDisplayName(block.Name)
				if d.todoCall(sub, block.ID, block.Name, block.Input) {
					continue
				}
				d.tools[block.ID] = block.Name
				summary := summarizeToolUse(block.Name, block.Input)
				if !d.emittedTools[block.ID] {
					d.emittedTools[block.ID] = true
					emit(AgentProgress{Kind: "tool_use", Tool: block.Name, ToolUseID: block.ID, Summary: SafeToolEvidence(summary), Detail: toolInputEvidence(block.Input), Input: block.Input})
				} else if summary != block.Name {
					emit(AgentProgress{Kind: "tool_progress", Tool: block.Name, ToolUseID: block.ID, Summary: SafeToolEvidence(summary), Detail: toolInputEvidence(block.Input), Input: block.Input})
				}
			}
		}
	case "stream_event":
		if sub {
			break
		}
		switch {
		case event.Event.Type == "content_block_delta" && event.Event.Delta.Type == "text_delta" && event.Event.Delta.Text != "":
			d.partialText.WriteString(event.Event.Delta.Text)
			emit(AgentProgress{Kind: "text_delta", Summary: event.Event.Delta.Text})
		case event.Event.Type == "content_block_delta" && event.Event.Delta.Type == "thinking_delta" && event.Event.Delta.Thinking != "":
			// 思考只供界面展示，不进入模型上下文，也不作为执行证据。
			d.partialThinking = true
			emit(AgentProgress{Kind: "thinking_delta", Summary: event.Event.Delta.Thinking})
		case event.Event.Type == "content_block_start" && event.Event.ContentBlock.Type == "tool_use":
			block := event.Event.ContentBlock
			block.Name = ToolDisplayName(block.Name)
			if d.todoCall(sub, block.ID, block.Name, block.Input) {
				break
			}
			d.tools[block.ID] = block.Name
			if !d.emittedTools[block.ID] {
				d.emittedTools[block.ID] = true
				emit(AgentProgress{Kind: "tool_use", Tool: block.Name, ToolUseID: block.ID, Summary: SafeToolEvidence(summarizeToolUse(block.Name, block.Input)), Detail: toolInputEvidence(block.Input), Input: block.Input})
			}
		}
	case "tool_progress":
		toolID := event.ToolUseID
		if index := strings.Index(toolID, "-heartbeat-"); index > 0 {
			toolID = toolID[:index]
		}
		if _, todo := d.todoCalls[toolID]; todo {
			break
		}
		tool := event.ToolName
		if tool == "" {
			tool = d.tools[toolID]
		}
		detail := ""
		if event.Elapsed > 0 {
			detail = fmt.Sprintf("running %.1fs", event.Elapsed)
		}
		// CLI 的命令心跳会把 parent_tool_use_id 填成工具自身 ID，这不是子 Agent 的步骤。
		if event.ParentToolUseID == toolID || event.ParentToolUseID == event.ToolUseID {
			event.ParentToolUseID = ""
		}
		emit(AgentProgress{Kind: "tool_progress", Tool: tool, ToolUseID: toolID, Summary: tool, Detail: detail})
	case "retry":
		summary := "Retrying Claude request"
		if event.RetryAttempt > 0 {
			summary = fmt.Sprintf("Retrying Claude request (attempt %d)", event.RetryAttempt)
		}
		// 兼容旧合成流；不透传自由文本错误，也不把重试标记成工具失败。
		emit(AgentProgress{Kind: "retry", Summary: summary, FailureClass: "request_retry"})
	case "user":
		for _, block := range event.messageContent() {
			if block.Type != "tool_result" {
				continue
			}
			if call, todo := d.todoCalls[block.ToolUseID]; todo {
				delete(d.todoCalls, block.ToolUseID)
				if progress, ok := claudeTodoProgress(call.name, call.input, summarizeToolResult(block.Content)); ok && !block.IsError {
					emit(progress)
				}
				continue
			}
			detail := SafeToolEvidence(summarizeToolResult(block.Content))
			failureClass := ""
			if block.IsError {
				failureClass = "tool_error"
				if block.ToolUseID != "" && d.tools[block.ToolUseID] != "" {
					d.toolErrors[block.ToolUseID] = detail
				}
			}
			emit(AgentProgress{Kind: "tool_result", Tool: d.tools[block.ToolUseID], ToolUseID: block.ToolUseID, Detail: detail, IsError: block.IsError, FailureClass: failureClass})
		}
	case "result":
		session := event.SessionID
		if session == "" {
			session = d.result.SessionID
		}
		d.noop = event.NumTurns != nil && *event.NumTurns == 0 && !event.IsError && strings.TrimSpace(event.Result) == "" && len(event.StructuredOutput) == 0
		d.result = AgentResponse{SessionID: session, Result: event.Result, CostUSD: event.CostUSD, StructuredOutput: event.StructuredOutput}
		d.got = true
		// 上下文窗口按主 Agent 的模型取；对不上时取最大的那个（辅助模型的窗口通常更小）。
		window := event.ModelUsage[d.contextModel].ContextWindow
		if window == 0 {
			for _, usage := range event.ModelUsage {
				window = max(window, usage.ContextWindow)
			}
		}
		if window > 0 {
			rememberClaudeContextWindow(d.contextModel, window)
		}
		if window > 0 && d.contextUsed > 0 {
			emit(AgentProgress{Kind: "context", ContextUsed: d.contextUsed, ContextWindow: window})
		}
		for _, denial := range event.PermissionDenials {
			denial.ToolName = ToolDisplayName(denial.ToolName)
			// CLI 最终拒绝没有可靠的原因码。关联原始错误便于诊断，
			// 但即使文字提及分类器超时，也不将未授权变成可执行。
			detail := ""
			if d.tools[denial.ToolUseID] == denial.ToolName {
				detail = d.toolErrors[denial.ToolUseID]
			}
			hint := ""
			lower := strings.ToLower(detail)
			classifierUnavailable := strings.Contains(lower, "auto mode cannot determine") && (strings.Contains(lower, "safety of ") || strings.Contains(lower, "safety for "))
			if classifierUnavailable && (strings.Contains(lower, "timed out") || strings.Contains(lower, "timeout")) {
				hint = "classifier_unavailable_timeout_reported"
			} else if classifierUnavailable && (strings.Contains(lower, "503") || strings.Contains(lower, "temporarily unavailable") || strings.Contains(lower, "service unavailable")) {
				hint = "classifier_unavailable_reported"
			}
			emit(AgentProgress{Kind: "denied", Tool: denial.ToolName, ToolUseID: denial.ToolUseID, Summary: SafeToolEvidence(summarizeToolUse(denial.ToolName, denial.ToolInput)), Detail: detail, InputEvidence: toolInputEvidence(denial.ToolInput), IsError: true, FailureClass: "permission_denied_unknown", DiagnosticHint: hint})
		}
		if event.IsError {
			message := strings.TrimSpace(event.Result)
			if message == "" && len(event.Error) > 0 {
				_ = json.Unmarshal(event.Error, &message)
			}
			if message == "" && len(event.Errors) > 0 {
				parts := make([]string, 0, len(event.Errors))
				for _, item := range event.Errors {
					if message := claudeErrorMessage(item); message != "" {
						parts = append(parts, message)
					}
				}
				message = strings.Join(parts, "; ")
			}
			if message == "" && event.APIError != nil {
				message = fmt.Sprintf("API error status %d", *event.APIError)
			}
			if message == "" {
				message = event.Subtype
			}
			if strings.Contains(strings.ToLower(event.Subtype+" "+message), "max_turn") {
				d.err = &MaxTurnsError{Reason: message}
			} else {
				d.err = errors.New(message)
			}
		}
	}
}

func (d *claudeStreamDecoder) response() (AgentResponse, error) {
	if d.err != nil {
		return d.result, d.err
	}
	if !d.got {
		return d.result, errors.New("claude stream ended without a result event")
	}
	return d.result, nil
}

func summarizeToolUse(name string, input json.RawMessage) string {
	var values map[string]any
	_ = json.Unmarshal(input, &values)
	first := func(keys ...string) string {
		for _, key := range keys {
			if value, ok := values[key].(string); ok && strings.TrimSpace(value) != "" {
				return strings.TrimSpace(strings.Split(value, "\n")[0])
			}
		}
		return ""
	}
	var detail string
	switch name {
	case "Read", "Write", "Edit":
		detail = first("file_path", "target_file")
	case "Bash":
		detail = first("command", "description")
	case "Glob", "Grep":
		detail = first("pattern")
	default:
		detail = first("description", "file_path", "command", "pattern")
	}
	if detail == "" {
		return name
	}
	return name + " " + truncateProgress(detail, 160)
}

func summarizeToolResult(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return truncateToolOutput(SafeToolEvidence(strings.TrimSpace(text)), 16*1024)
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, block := range blocks {
			if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
				parts = append(parts, strings.TrimSpace(block.Text))
			}
		}
		return truncateToolOutput(SafeToolEvidence(strings.Join(parts, "\n")), 16*1024)
	}
	return ""
}

func truncateToolOutput(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return strings.ToValidUTF8(value[:limit], "") + "\n… (output truncated)"
}

func truncateProgress(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit-1]) + "…"
}

var UUIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-5][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$`)

// taskGuidance 是会话级说明：任务运行时按任务情况拼好的会话规则（见 AgentRequest.Instructions），
// Claude Code 放进系统提示，Codex 作为开发者说明。使用 CLI 原有配置发现已安装技能，不另建目录扫描器或覆盖设置来源。
func taskGuidance(r AgentRequest) string {
	if instructions := strings.TrimSpace(r.Instructions); instructions != "" {
		return "\n" + instructions + "\n"
	}
	return ""
}

// claudeThinkingDisplay 记录各 CLI 是否支持 --thinking-display。CLI 默认只回传思考的 token 估计，
// 要显示思考过程得请求摘要；这个参数不在 --help 里，不支持的版本传了会直接报错，所以先探测：
// 非法取值时支持的版本会列出可选值，不认识的版本照常打印版本号。
var claudeThinkingDisplay sync.Map

func claudeSupportsThinkingDisplay(ctx context.Context, binary string) bool {
	if value, ok := claudeThinkingDisplay.Load(binary); ok {
		return value.(bool)
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	output, _ := platform.CommandContext(probe, binary, "--thinking-display", "milo-probe", "--version").CombinedOutput()
	supported := bytes.Contains(output, []byte("--thinking-display")) && bytes.Contains(output, []byte("summarized"))
	if probe.Err() == nil {
		claudeThinkingDisplay.Store(binary, supported)
	}
	return supported
}

type ClaudeCodeAgent struct {
	Settings *ModelSettingsStore
	// Model 为空时继承 CLI 的默认选择；请求值优先于适配器配置。
	Model   string
	Prompts *prompt.PromptStore
	Binary  string
	Runner  ProcessRunner
}

// 提供方恢复会话失败的固定诊断；只在本次未确认任何会话时采用，不从模型文字推断。
var missingSessionPattern = regexp.MustCompile(`(?i)no conversation found with session id|no rollout found for (?:thread|conversation) id|thread not found:|no thread with id`)

// sessionMissing 判断续聊失败是不是因为会话已不存在。新版 Claude Code 找不到会话时仍会输出一条带原会话 ID 的
// 错误结果，所以回显的是请求的会话 ID 也算没有建立新会话。
func sessionMissing(r AgentRequest, response AgentResponse, err error, stderr []byte) bool {
	return r.Resume && err != nil && (response.SessionID == "" || response.SessionID == r.SessionID) && (missingSessionPattern.MatchString(err.Error()) || missingSessionPattern.Match(stderr))
}

func (a ClaudeCodeAgent) Invoke(ctx context.Context, r AgentRequest) (result AgentResponse, invokeErr error) {
	// 与 Codex 一致：没有 CLI 确认的会话时，请求 UUID 不是可恢复的会话（含启动前失败）。
	defer func() {
		if invokeErr != nil && result.SessionID == "" {
			result.SessionUnconfirmed = true
		}
	}()
	if r.Prompts != nil {
		a.Prompts = r.Prompts
	}
	if r.Workspace == "" || !UUIDPattern.MatchString(r.SessionID) {
		return AgentResponse{}, errors.New("workspace and valid UUID session are required")
	}
	ctx = withProcessEnvironment(ctx, claudeCacheEnvironment())
	if r.Gateway == nil {
		// Milo 任务用 Milo 自己的共享记忆，Claude Code 自带的自动记忆关掉（推理服务器上仍用按用户托管的记忆目录）。
		ctx = withProcessEnvironment(ctx, modelProcessEnvironment{"CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1"})
	}
	binary := a.Binary
	if binary == "" {
		binary = "claude"
	}
	runner := a.Runner
	if runner == nil {
		runner = OSProcessRunner{}
	}
	var progressURL string
	if r.Progress != nil || len(r.MiloTools) > 0 {
		// 这一轮接入 Milo 的进度工具和共享记忆等工具：Agent 开始或做完一项时调一次，不用读写整份 task.json。
		server, serverErr := startMiloToolServer(ctx, r.SessionID, nil, r.Progress, r.MiloTools...)
		if serverErr != nil {
			return AgentResponse{}, serverErr
		}
		defer server.Close()
		progressURL = server.URL
	}
	toolArgs, cwd, err := claudeToolArgs(r, progressURL)
	if err != nil {
		return AgentResponse{}, err
	}
	args := append([]string{"-p", "--output-format", "stream-json", "--include-partial-messages", "--verbose", "--permission-mode", "auto", "--permission-prompts", "none", "--strict-mcp-config"}, toolArgs...)
	args = append(args, claudeSkillsOffArgs(r.SkillsOff)...)
	// Claude Code 在会话第一次请求时记录系统提示，续聊沿用这份记录；对话压缩后按这次传入的内容重建，
	// 所以每次都传当前完整的说明。会话中途变化的部分由调用方用消息补发。
	guidance := taskGuidance(r)
	if r.Tools != nil {
		guidance += r.Tools.Brief
	}
	if guidance != "" {
		args = append(args, "--append-system-prompt", guidance)
	}
	if claudeSupportsThinkingDisplay(ctx, binary) {
		args = append(args, "--thinking-display", "summarized")
	}
	if r.OutputSchema != "" {
		args = append(args, "--json-schema", r.OutputSchema)
	}
	if (r.Reporting || r.RequirementReadiness) && r.OutputSchema == "" {
		return AgentResponse{}, errors.New("task stage requires an output schema")
	}
	if r.Gateway != nil {
		// 推理服务器上：模型调用经统一的模型网关发出，用推理服务器自己的网关令牌。
		gatewayRunner, cleanup, err := gatewayModelRunner(*r.Gateway, r.Model, r.Tools.settings(), runner)
		if err != nil {
			return AgentResponse{}, err
		}
		defer cleanup()
		runner = gatewayRunner
		args = append(args, "--model", r.Model)
	} else {
		connection, settingsErr := a.connection(r.Model, runner)
		if settingsErr != nil {
			return AgentResponse{}, settingsErr
		}
		runner = connection.runner
		args = appendModel(args, "", connection.model)
	}
	if r.Effort != "" {
		if !ValidEffort(r.Effort) {
			return AgentResponse{}, errors.New("invalid effort level")
		}
		args = append(args, "--effort", r.Effort)
	}
	if r.MaxBudgetUSD > 0 {
		args = append(args, "--max-budget-usd", fmt.Sprintf("%.2f", r.MaxBudgetUSD))
	}
	if r.Resume {
		args = append(args, "--resume", r.SessionID)
	} else {
		args = append(args, "--session-id", r.SessionID)
	}
	if err := validateReplayImages(r.Images); err != nil {
		return AgentResponse{}, err
	}
	if r.PermissionHandler != nil {
		if duplex, ok := runner.(DuplexProcessRunner); ok {
			response, stderr, err := invokeClaudePermission(ctx, duplex, binary, args, cwd, r.SessionID, r.Prompt, r.PermissionMode, r.Images, r.Observe, r.PermissionHandler, r.Inbox, r.QuestionHandler)
			if response.SessionID != "" && response.SessionID != r.SessionID {
				return AgentResponse{}, errors.New("claude returned unexpected session")
			}
			if err != nil {
				response.SessionUnconfirmed = response.SessionID == ""
				response.SessionMissing = sessionMissing(r, response, err, stderr)
				if strings.TrimSpace(string(stderr)) != "" {
					return response, fmt.Errorf("claude code: %w: %s", err, processError(nil, stderr))
				}
				return response, fmt.Errorf("claude code: %w", err)
			}
			response.SessionID = r.SessionID
			return response, nil
		}
		return AgentResponse{}, errors.New("provider does not support interactive permissions")
	}
	response, stderr, err := invokeClaudeInput(ctx, runner, binary, args, cwd, r.SessionID, r.Prompt, r.Images, r.Observe)
	if response.SessionID != "" && response.SessionID != r.SessionID {
		return AgentResponse{}, errors.New("claude returned unexpected session")
	}
	if err != nil {
		// 保留 CLI 已确认的会话和本次错误；没有 stderr 不代表没有诊断。
		response.SessionUnconfirmed = response.SessionID == ""
		response.SessionMissing = sessionMissing(r, response, err, stderr)
		if strings.TrimSpace(string(stderr)) != "" {
			return response, fmt.Errorf("claude code: %w: %s", err, processError(nil, stderr))
		}
		return response, fmt.Errorf("claude code: %w", err)
	}
	response.SessionID = r.SessionID
	return response, nil
}

// streamClaude 在收到终态 result 后限制退出时间，与双向通道一致；
// 结果已完整解码时，退出码或宽限期到点被结束都不改变本轮结果，避免已完成的回合被记为失败并重发。
func streamClaude(ctx context.Context, decoder *claudeStreamDecoder, run func(context.Context, func([]byte)) ([]byte, error)) (AgentResponse, []byte, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var exitTimer, waitTimer *time.Timer
	stderr, runErr := run(ctx, func(line []byte) {
		decoder.consume(line)
		if !decoder.got || exitTimer != nil {
			return
		}
		if decoder.awaitingSubagents() {
			// 子 Agent 还在跑：等 CLI 唤醒主 Agent 给出后续 result，最长 subagentWaitLimit。
			if waitTimer == nil {
				waitTimer = time.AfterFunc(subagentWaitLimit, cancel)
			}
			return
		}
		exitTimer = time.AfterFunc(claudeExitGrace, cancel)
	})
	if waitTimer != nil {
		waitTimer.Stop()
	}
	if exitTimer != nil {
		exitTimer.Stop()
	}
	response, decodeErr := decoder.response()
	if decoder.got && decodeErr == nil {
		return response, stderr, nil
	}
	return response, stderr, errors.Join(runErr, decodeErr)
}

func invokeClaude(ctx context.Context, runner ProcessRunner, binary string, args []string, workspace string, observe func(AgentProgress)) (AgentResponse, []byte, error) {
	decoder := newClaudeStreamDecoder(observe)
	if streaming, ok := runner.(StreamingProcessRunner); ok {
		return streamClaude(ctx, decoder, func(ctx context.Context, onLine func([]byte)) ([]byte, error) {
			return streaming.RunStream(ctx, binary, args, workspace, onLine)
		})
	}
	out, stderr, runErr := runner.Run(ctx, binary, args, workspace)
	reader := bufio.NewReader(bytes.NewReader(out))
	if readErr := readStreamLines(reader, decoder.consume); readErr != nil {
		return AgentResponse{}, stderr, readErr
	}
	response, decodeErr := decoder.response()
	if decoder.got && decodeErr == nil {
		return response, stderr, nil
	}
	return response, stderr, errors.Join(runErr, decodeErr)
}

// 在进程边界验证，先于任何付费调用。
// 将模式保留为单个 argv 值；绝不对其 JSON 做 shell 引用、插值或拆分。
func validateClaudeSchemas(args []string) error {
	for i, arg := range args {
		if arg == "--" {
			break
		}
		if arg != "--json-schema" {
			continue
		}
		if i+1 >= len(args) {
			return errors.New("missing Claude JSON schema")
		}
		var schema map[string]json.RawMessage
		if err := json.Unmarshal([]byte(args[i+1]), &schema); err != nil {
			return fmt.Errorf("invalid Claude JSON schema: %w", err)
		}
		if schema == nil {
			return errors.New("Claude JSON schema must be an object")
		}
	}
	return nil
}

func claudeErrorMessage(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return strings.TrimSpace(text)
	}
	var item struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &item) == nil {
		return strings.TrimSpace(item.Message)
	}
	return ""
}

func processError(out, stderr []byte) string {
	var response struct {
		Result         string            `json:"result"`
		Error          string            `json:"error"`
		Errors         []json.RawMessage `json:"errors"`
		APIErrorStatus int               `json:"api_error_status"`
	}
	if json.Unmarshal(out, &response) == nil {
		if response.Result != "" {
			return truncateProgress(response.Result, 2000)
		}
		if response.Error != "" {
			return truncateProgress(response.Error, 2000)
		}
		if len(response.Errors) > 0 {
			for _, item := range response.Errors {
				if message := claudeErrorMessage(item); message != "" {
					return truncateProgress(message, 2000)
				}
			}
		}
		if response.APIErrorStatus != 0 {
			return fmt.Sprintf("API error status %d", response.APIErrorStatus)
		}
	}
	if text := diagnosticText(stderr); text != "" {
		return truncateProgress(text, 2000)
	}
	if text := diagnosticText(out); text != "" {
		return truncateProgress(text, 2000)
	}
	return "no diagnostic output"
}

// ansiEscape 匹配终端控制序列：CLI 的日志写进管道时也可能带颜色，原样显示是一串 [2m…[0m。
var ansiEscape = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[@-Z\\-_])`)

// logTimestamp 是日志行开头的时间戳（例如 2026-11-10T06:18:26.060034Z），诊断里用不上，还会让重复的行看起来不同。
var logTimestamp = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2})?\s+`)

// diagnosticText 把进程输出整理成可读的诊断：去掉控制序列和行首时间戳，重复的行只保留第一次。
func diagnosticText(data []byte) string {
	seen := map[string]bool{}
	var lines []string
	for _, line := range strings.Split(ansiEscape.ReplaceAllString(string(data), ""), "\n") {
		line = strings.TrimSpace(logTimestamp.ReplaceAllString(strings.TrimSpace(line), ""))
		if line == "" || seen[line] {
			continue
		}
		seen[line] = true
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

func invokeClaudeInput(ctx context.Context, runner ProcessRunner, binary string, args []string, workspace, session, prompt string, images []ChatImage, observe func(AgentProgress)) (AgentResponse, []byte, error) {
	if err := validateClaudeSchemas(args); err != nil {
		return AgentResponse{}, nil, err
	}
	var response AgentResponse
	var stderr []byte
	var err error
	if len(images) == 0 {
		args = append(args, "--", prompt)
		response, stderr, err = invokeClaude(ctx, runner, binary, args, workspace, observe)
	} else {
		if err = validateReplayImages(images); err != nil {
			return AgentResponse{}, nil, err
		}
		streaming, ok := runner.(StreamingInputProcessRunner)
		if !ok {
			return AgentResponse{}, nil, errors.New("conversation runner does not support image stdin")
		}
		blocks := make([]any, 0, len(images)+1)
		for _, image := range images {
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]string{"type": "base64", "media_type": image.MediaType, "data": image.Data}})
		}
		if strings.TrimSpace(prompt) != "" {
			blocks = append(blocks, map[string]string{"type": "text", "text": prompt})
		}
		input, marshalErr := json.Marshal(map[string]any{"type": "user", "session_id": session, "parent_tool_use_id": nil, "message": map[string]any{"role": "user", "content": blocks}})
		if marshalErr != nil {
			return AgentResponse{}, nil, marshalErr
		}
		if len(input) > MaxChatRequestBytes {
			return AgentResponse{}, nil, errors.New("image conversation input exceeds 9 MiB")
		}
		args = append(args, "--input-format", "stream-json")
		response, stderr, err = streamClaude(ctx, newClaudeStreamDecoder(observe), func(ctx context.Context, onLine func([]byte)) ([]byte, error) {
			return streaming.RunStreamInput(ctx, binary, args, workspace, bytes.NewReader(append(input, '\n')), onLine)
		})
	}
	return response, stderr, err
}

// 不自行解析 CLI 的环境变量、配置或恢复会话，也不增加备用模型。
// 只有调用方明确指定模型时才覆盖 CLI；空值保留其原生优先级。
func appendModel(args []string, request, configured string) []string {
	model := strings.TrimSpace(request)
	if model == "" {
		model = strings.TrimSpace(configured)
	}
	if model != "" {
		return append(args, "--model", model)
	}
	return args
}
