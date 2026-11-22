package task

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/runner"
)

// deniedOperation 是一项没获运行时许可的操作。order 是它最初那个工具调用在事件流里的位置，
// 用来判断之后 Agent 有没有把这件事交给用户决定。
type deniedOperation struct {
	summary string
	order   int
}

// taskStageObserver 让需求判断和报告与执行共享持久证据和产物规则。
// 写日志失败时立即取消当前调用，绝不自动重试业务操作。权限拒绝只记录、不取消：
// Claude 在终态 result 中报告拒绝，Codex 拒绝后智能体会在本轮内调整，最终答复仍需保存；
// 拒绝之后 Agent 已经问过用户的，算把决定交给了用户，不再把整轮标 blocked。
type taskStageObserver struct {
	mu        sync.Mutex
	rt        TaskRuntime
	task      *Task
	exec      executor.Executor
	workspace string
	cancel    context.CancelFunc
	delta     strings.Builder // 尚未落盘的流式正文或思考
	deltaKind string          // delta 的事件类型：text_delta 或 thinking_delta
	flushed   time.Time
	err       error
	denials   []deniedOperation // 本轮没获许可的操作，按工具调用去重
	deniedBy  map[string]bool   // 已记过的工具调用 ID
	order     int               // 已处理的事件数，用来比较操作和提问的先后
	toolAt    map[string]int    // 每个工具调用最后一次出现在事件流里的位置
	askedAt   int               // 最近一次提问（AskUser）在事件流里的位置
	// docReads/docAdopted 给锁外的文档读取编号：轮询和生命周期事件可能同时读，
	// 较早开始的读取晚于较新的读取返回时丢弃，不把旧文档覆盖回去。
	docReads, docAdopted uint64
	// toolUses 是这一轮到目前为止的工具调用次数（给 rt.ToolUsed）。
	toolUses int
	// published 是上一次运行中归档产出的时间：文档没变时最多每隔 midRunPublishInterval 补归档一次还没有版本的产出。
	published time.Time
}

// midRunPublishInterval 是运行中补归档的最小间隔：登记了但文件还没写好的产出，过几秒再试一次。
const midRunPublishInterval = 3 * time.Second

// beginDocumentRead 在持锁时给一次文档读取编号。
func (o *taskStageObserver) beginDocumentRead() uint64 {
	o.docReads++
	return o.docReads
}

// adoptDocument 在持锁时采纳编号为 read 的读取结果；已有更新的读取被采纳过时忽略。
func (o *taskStageObserver) adoptDocument(read uint64, data []byte, ok bool) bool {
	if !ok || read < o.docAdopted {
		return false
	}
	o.docAdopted = read
	return adoptTaskDocument(o.task, data)
}

// 流式正文合并落盘：逐个增量整份重写 task.json 会拖慢 stdout 读取；界面每秒轮询仍能看到流式文字。
const taskDeltaFlushInterval = 300 * time.Millisecond

// record 调用方持有锁；写失败后取消本次调用。
func (o *taskStageObserver) record(event AutonomousEvent) {
	if o.err == nil {
		o.err = o.rt.Store.taskEventObserved(o.task, event)
	}
	if o.err != nil {
		o.cancel()
	}
}

func (o *taskStageObserver) flushDelta() {
	if o.delta.Len() == 0 {
		return
	}
	text := o.delta.String()
	o.delta.Reset()
	o.flushed = time.Now()
	kind := o.deltaKind
	if kind == "" {
		kind = "text_delta"
	}
	o.record(AutonomousEvent{Kind: "progress", Progress: &runner.AgentProgress{Kind: kind, Summary: runner.SafeToolEvidence(text)}})
}

func (o *taskStageObserver) observe(p runner.AgentProgress) {
	read, lifecycle := o.observeLocked(&p)
	if !lifecycle {
		return
	}
	// 工具完成等生命周期事件主动读取文件；静默期间仍由独立轮询兜底。
	// 不从工具名称或对话内容猜测节点进度。读取在锁外进行，不挡住轮询和追加消息。
	data, ok := o.rt.Store.readTaskDocument(o.task)
	o.mu.Lock()
	if o.err == nil && o.adoptDocument(read, data, ok) {
		o.record(AutonomousEvent{Kind: "document_updated"})
	}
	o.record(AutonomousEvent{Kind: "progress", Progress: &p})
	count := o.toolUses
	if p.Kind == "tool_use" {
		o.toolUses++
		count = o.toolUses
	}
	o.mu.Unlock()
	if p.Kind == "tool_use" && o.rt.ToolUsed != nil {
		o.rt.ToolUsed(o.task, count)
	}
}

// observeLocked 处理不需要读文件的事件；第二个返回值为真表示 p 是生命周期事件，还要读取任务文档后再记录，
// 第一个返回值是这次读取的编号。
func (o *taskStageObserver) observeLocked(p *runner.AgentProgress) (uint64, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return 0, false
	}
	// 记下事件顺序：终态 result 里报告的拒绝要回溯到它最初那次工具调用，
	// 再和其后有没有提问比先后，判断 Agent 有没有把决定交给用户。
	o.order++
	order := o.order
	if p.ToolUseID != "" && p.Kind != "denied" {
		if o.toolAt == nil {
			o.toolAt = map[string]int{}
		}
		o.toolAt[p.ToolUseID] = order
	}
	if p.Kind == "tool_use" && p.Tool == runner.QuestionToolName {
		o.askedAt = order
	}
	if p.Kind == "context" {
		// 上下文用量只更新任务上的记录，随下一次事件或本轮结束落盘，不写成过程事件。
		if p.ContextUsed > 0 {
			usage := TaskContextUsage{Used: p.ContextUsed, Window: p.ContextWindow}
			if usage.Window == 0 && o.task.Context != nil {
				usage.Window = o.task.Context.Window
			}
			o.task.Context = &usage
		}
		return 0, false
	}
	if p.Kind == "text_delta" || p.Kind == "thinking_delta" {
		// 正文与思考交替时先落盘另一种，保持界面上的先后顺序。
		if o.deltaKind != p.Kind {
			if o.flushDelta(); o.err != nil {
				return 0, false
			}
			o.deltaKind = p.Kind
		}
		o.delta.WriteString(p.Summary)
		// 先把整段缓冲实时推给界面（逐字显示），再按 300ms 合并落盘；落盘的事件序号就是 Base+1，界面据此接替。
		// 这里不脱敏（每段都对整段缓冲脱敏会拖慢运行器线程），由推送方在发出前脱敏，见 LiveText。
		if o.rt.Live != nil {
			o.rt.Live(o.task.ID, LiveText{Base: len(o.task.Events), Kind: p.Kind, Text: o.delta.String()})
		}
		if time.Since(o.flushed) >= taskDeltaFlushInterval || o.delta.Len() >= 64<<10 {
			o.flushDelta()
		}
		return 0, false
	}
	// 其他事件之前先落盘已缓冲的正文，保持事件顺序。
	if o.flushDelta(); o.err != nil {
		return 0, false
	}
	if p.Kind == "retry" || p.Kind == "thinking" {
		// 重试和思考只是界面遥测，不触发文档采纳、决策解析或工具证据更新。
		p.Summary = runner.SafeToolEvidence(p.Summary)
		o.record(AutonomousEvent{Kind: "progress", Progress: p})
		return 0, false
	}
	// 产出只按任务文档 outputs 显式登记归档，不再隐式捕获 Write，避免同一文件生成多份互不相关的产物。
	// 安全检查暂时不可用造成的拦截是临时故障，不是拒绝：Agent 当场看得到报错，可以重试或换办法，
	// 本轮照常结束，不记成 blocked。拦截事件仍记入执行记录，操作本身也没有被放行。
	if p.Kind == "denied" && !strings.HasPrefix(p.DiagnosticHint, "classifier_unavailable") {
		o.noteDenied(p, order)
	}
	p.Input = nil
	p.Summary = runner.SafeToolEvidence(p.Summary)
	p.Detail = runner.SafeToolEvidence(p.Detail)
	return o.beginDocumentRead(), true
}

// noteDenied 记下一项没获许可的操作；同一工具调用只记一次，摘要为空时用工具名。调用方持有锁。
func (o *taskStageObserver) noteDenied(p *runner.AgentProgress, order int) {
	if p.ToolUseID != "" {
		if o.deniedBy == nil {
			o.deniedBy = map[string]bool{}
		}
		if o.deniedBy[p.ToolUseID] {
			return
		}
		o.deniedBy[p.ToolUseID] = true
	}
	// Claude 在终态 result 里才报告拒绝，改用这个工具调用最初出现的位置，
	// 才能和中间的提问比先后。
	if original, ok := o.toolAt[p.ToolUseID]; ok {
		order = original
	}
	summary := strings.TrimSpace(runner.SafeToolEvidence(p.Summary))
	if summary == "" {
		summary = p.Tool
	}
	if summary == "" {
		summary = "未知操作"
	}
	o.denials = append(o.denials, deniedOperation{summary: summary, order: order})
}

// tick 由独立轮询与轮次结束调用：落盘到期的流式正文，采纳静默期间的文档变化。
// 产出在运行中就归档（用户 11-21：阶段性结果不用等本轮结束，先归档、能点进去看）：task.json 一变就归档一次，
// 还有没版本的产出时每隔几秒再试；轮次结束再归档一次收尾。正在被改写的文件由 publishTaskOutputs 跳过、下次再试，
// 不会把半截文件记成版本；未归档原因记录在任务上由界面展示。
// 读取任务文档和归属代码改动都在锁外进行，流式事件不必等这些 I/O。
func (o *taskStageObserver) tick(final bool) {
	o.mu.Lock()
	if final || time.Since(o.flushed) >= taskDeltaFlushInterval {
		o.flushDelta()
	}
	failed := o.err != nil
	read := o.beginDocumentRead()
	o.mu.Unlock()
	if failed {
		return
	}
	data, ok := o.rt.Store.readTaskDocument(o.task)
	o.mu.Lock()
	if o.err != nil {
		o.mu.Unlock()
		return
	}
	documentChanged := o.adoptDocument(read, data, ok)
	published := false
	if final || documentChanged || (time.Since(o.published) >= midRunPublishInterval && unarchivedFileOutputs(o.task)) {
		published = o.rt.Store.publishTaskOutputs(o.task, o.workspace)
		o.published = time.Now()
	}
	if documentChanged || published {
		o.record(AutonomousEvent{Kind: "document_updated"})
	}
	o.mu.Unlock()
}

// permissionDeniedError 告诉用户哪些操作没获许可、下一步可以怎么做；具体原因留在执行记录里。
func permissionDeniedError(denials []string) error {
	if len(denials) == 0 {
		return errors.New("本轮有操作未获运行时许可，未被执行；需要你授权或换种方式后重试，原因见执行记录")
	}
	shown := denials
	if len(shown) > 3 {
		shown = shown[:3]
	}
	text := strings.Join(shown, "、")
	if len(denials) > len(shown) {
		text = fmt.Sprintf("%s 等 %d 项", text, len(denials))
	}
	return fmt.Errorf("本轮有操作未获运行时许可，未被执行：%s。需要你授权或换种方式后重试，原因见执行记录", text)
}

// result 返回本轮还有哪些没交给用户决定的拒绝操作，以及写日志等观察错误。
// Agent 在拒绝之后问过用户的，算已经把决定交给用户：用户可能已经授权重试，
// 不能因为终态结果里仍列着第一次拒绝就把整轮标成 blocked。
func (o *taskStageObserver) result() (bool, []string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	var pending []string
	for _, denial := range o.denials {
		if o.askedAt <= denial.order {
			pending = append(pending, denial.summary)
		}
	}
	return len(pending) > 0, pending, o.err
}
