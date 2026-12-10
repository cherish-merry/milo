package task

import (
	"context"
	"errors"
	"strings"

	"github.com/milo-dev/milo/internal/memory"
	"github.com/milo-dev/milo/internal/prompt"
	"github.com/milo-dev/milo/internal/runner"
)

// TaskRuntime 负责生命周期和日志归约；
// Agent 仅提出计划更新。验收和验证有意不属于模型可写状态。
type TaskRuntime struct {
	Prompts   *prompt.PromptStore
	Providers TaskProviders
	Store     *Store
	Agent     runner.Agent
	// PermissionHandler 限定本次 task/session 的真实 provider 请求。
	PermissionHandler runner.ProviderPermissionHandler
	// QuestionHandler 接收运行器在这一轮里向用户的提问（见 runner.ProviderQuestionHandler）；为空时不开放提问。
	QuestionHandler runner.ProviderQuestionHandler
	// ConnectorBrief 每轮返回已连接平台的说明；未连接时返回空串。
	ConnectorBrief func(context.Context) string
	// Tools 决定本轮 Agent 的文件和命令工具从哪里来：返回 nil 时用运行器自带的工具，
	// 否则用 Milo 转发到工作目录所在设备的工具。release 在本轮结束时调用。
	Tools  func(ctx context.Context, t *Task, workspace string) (tools *runner.ProxiedTools, release func(), err error)
	Locale string
	// Inbox 非空时，执行中用户发来的消息经它送进正在进行的这一轮（见 TaskInbox）。
	Inbox *TaskInbox
	// Live 非空时，流式正文/思考在落盘之前就实时交给界面（见 LiveText）。不得阻塞。
	Live func(taskID string, live LiveText)
	// TeamBlock 返回群相关的会话级说明（群聊的群主、群下任务的群主、成员子任务各一种）；
	// ok 为假表示这个任务和群无关。name 标识种类，key 标识内容版本，变化时随下一条消息补发。
	TeamBlock func(t *Task, taskDir string) (name, key, text string, ok bool)
	// TeamNote 返回这一轮开始前只给 Agent 看的事实（群聊的群主：上次它说话之后群下任务的变化和现状）；
	// 非空时附在这一轮消息的前面，不进对话记录。
	TeamNote func(t *Task) string
	// ToolUsed 非空时，每记录一次工具调用（tool_use）或它的参数（tool_progress）就调用，tools 是这一轮到目前为止的
	// 这两类事件（副本）；在锁外调用，不得阻塞。
	ToolUsed func(t *Task, tools []runner.AgentProgress)
	// ShortMemory 非空且返回策略时，这个任务的会话按短记忆处理（见 ShortMemoryPolicy）：群聊的群主像人在群里一样，
	// 只记最近几轮，更早的记录落在 history.md 里按需翻。
	ShortMemory func(t *Task) *ShortMemoryPolicy
	// SkillsOff 返回这个任务不带的技能名（成员所属的角色没勾的）；为空就全带。
	SkillsOff func(t *Task) []string
	// Memory 是 Milo 自己的长期记忆（见 internal/memory）：非空时每个会话带上记忆索引，
	// 并接入 Remember / Recall / Forget 工具；四个运行时共用同一份。
	Memory *memory.Store
}

// LiveText 是还没落盘的流式正文或思考：落盘按 300ms 合并成一条事件（避免事件日志膨胀），
// 界面要逐字显示，就由服务端把这段缓冲直接推给界面。Base 是缓冲之前最后一条已落盘事件的序号，
// 缓冲落盘后会成为序号 Base+1 的事件；Text 是整段缓冲（不是增量），推送丢了也能自我修正。
// Text 未脱敏：交给界面之前必须先经 runner.SafeToolEvidence（与落盘时一致）。
type LiveText struct {
	Base int    `json:"base"`
	Kind string `json:"kind"`
	Text string `json:"text"`
}

var TaskSchema = strings.Replace(strings.Replace(taskProposalBaseSchema, `"reported","blocked","not_applicable"`, `"pending","in_progress","reported","blocked","not_applicable"`, 1), `"evidence":{"type":"array","items":{"type":"string"}}`, `"evidence":{"description":"Exact tool_use IDs observed in this task, including saved prior invocations, never descriptions, paths or invented IDs. Use [] when IDs are unavailable. reported requires successful results; blocked may reference failed results. Describe blockers in summary/text.","type":"array","items":{"type":"string"}}`, 1)

func init() {
	TaskSchema = strings.Replace(TaskSchema, `"summary":{"type":"string"}`, `"result":{"description":"节点实际产出的正文或结构化结果；仅记录已有结果，不以执行步骤、工具日志或预期产出代替。没有结果可省略或为 null。"},"summary":{"type":"string"}`, 1)
	TaskSchema = strings.Replace(TaskSchema, `"summary":{"type":"string"}`, `"name":{"type":"string","maxLength":40,"description":"简短节点名称，建议 4–12 字；沿用参考命名粒度，不使用进度段落。"},"workflow":{"type":"string","maxLength":40,"description":"该节点所属执行流程的名称，概括这条流程的交付目标；同一流程内所有节点保持一致，新目标使用新名称。不要复制首个节点名。"},"depends_on":{"type":"array","items":{"type":"string"},"description":"实际前置节点的稳定 milestone ID；独立节点用 []。按任务增删合并参考步骤，不要求覆盖模板。"},"summary":{"type":"string"}`, 1)
	TaskSchema = strings.Replace(TaskSchema, `,"text":`, `,"completion_claim":{"type":"boolean","description":"True only when claiming the task goal is delivered; actual plan items require observed evidence or explained inapplicability. Reference nodes are optional guidance, not required work. Not independent acceptance."},"text":`, 1)
	TaskSchema = strings.Replace(TaskSchema, `"summary":{"type":"string"},"evidence":`, `"artifact_ids":{"type":"array","items":{"type":"string"},"description":"Optional captured artifact IDs from this task context"},"artifact_evidence_ids":{"type":"array","items":{"type":"string"},"description":"Optional exact successful Write tool_use IDs whose captured deliverables belong to this milestone"},"summary":{"type":"string"},"evidence":`, 1)
}

// acceptTaskSession 在任何后续调用前持久化提供方拥有的 ID，包括已启动轮次失败的情况。
// 恢复时绝不能切换对话，除非运行时说明新会话是从当前会话分出来的（forkedFrom）。
func (rt TaskRuntime) acceptTaskSession(t *Task, session, forkedFrom string, resume bool) error {
	if session == "" {
		return nil
	} // 旧版或注入的适配器可以省略回传值。
	if !runner.RuntimeSessionPattern.MatchString(session) || (resume && session != t.Session && forkedFrom != t.Session) {
		return errors.New("runtime returned unexpected task session")
	}
	if session == t.Session {
		return nil
	}
	// 分出的会话带着原会话的全部历史，已送达的内容不用重发。
	if resume && t.ContextDelivery != nil && t.ContextDelivery.Session == t.Session {
		delivery := *t.ContextDelivery
		delivery.Session = session
		t.ContextDelivery = &delivery
	}
	t.Session = session
	t.SessionRuntime = t.EffectiveRuntime()
	return rt.Store.TaskEvent(t, AutonomousEvent{Kind: "session_bound", Session: session})
}
