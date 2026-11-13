package task

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/runner"
)

// taskStageObserver 让需求判断和报告与执行共享持久证据和产物规则。
// 写日志失败时立即取消当前调用，绝不自动重试业务操作。权限拒绝只记录、不取消：
// Claude 在终态 result 中报告拒绝，Codex 拒绝后智能体会在本轮内调整，最终答复仍需保存。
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
	denied    bool
	// 一轮可以连续交付多个成果，代码改动按成果切分：baseline 是上一个切分点的 git 状态，
	// attributed 记录已经归属过的成果。gitCtx 不随本轮取消而失效，收尾时仍能完成归属。
	gitCtx     context.Context
	baseline   *gitSnapshot
	attributed map[string]bool
}

// attribute 把上一个切分点以来的代码改动归属给刚刚完成的成果。调用方持锁。
// 成果是否完成以任务文档里的状态为准，不采信 Agent 的自述。
func (o *taskStageObserver) attribute() {
	if o.baseline == nil || o.gitCtx == nil || o.err != nil {
		return
	}
	for _, node := range o.task.Plan {
		if !NodeFinished(node.Status) || o.attributed[node.ID] {
			continue
		}
		o.attributed[node.ID] = true
		after := captureGitSnapshot(o.gitCtx, o.exec, o.workspace, o.task.ID)
		if after == nil {
			continue
		}
		if changes := diffGitSnapshots(o.gitCtx, o.exec, o.baseline, after, filepath.Join(o.workspace, ".milo")); changes != nil {
			o.record(AutonomousEvent{Kind: "changes", NodeID: node.ID, Changes: changes})
		}
		// 下一个成果从这里开始计算改动。
		o.baseline = after
	}
}

// pending 返回尚未归属的切分点，供轮次收尾时记录剩余改动。
func (o *taskStageObserver) pending() *gitSnapshot {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.baseline
}

// 流式正文合并落盘：逐个增量整份重写 task.json 会拖慢 stdout 读取；界面每秒轮询仍能看到流式文字。
const taskDeltaFlushInterval = 300 * time.Millisecond

// record 调用方持有锁；写失败后取消本次调用。
func (o *taskStageObserver) record(event AutonomousEvent) {
	if o.err == nil {
		o.err = o.rt.Store.TaskEvent(o.task, event)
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
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return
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
		return
	}
	if p.Kind == "text_delta" || p.Kind == "thinking_delta" {
		// 正文与思考交替时先落盘另一种，保持界面上的先后顺序。
		if o.deltaKind != p.Kind {
			if o.flushDelta(); o.err != nil {
				return
			}
			o.deltaKind = p.Kind
		}
		o.delta.WriteString(p.Summary)
		if time.Since(o.flushed) >= taskDeltaFlushInterval || o.delta.Len() >= 64<<10 {
			o.flushDelta()
		}
		return
	}
	// 其他事件之前先落盘已缓冲的正文，保持事件顺序。
	if o.flushDelta(); o.err != nil {
		return
	}
	if p.Kind == "retry" || p.Kind == "thinking" {
		// 重试和思考只是界面遥测，不触发文档采纳、决策解析或工具证据更新。
		p.Summary = runner.SafeToolEvidence(p.Summary)
		o.record(AutonomousEvent{Kind: "progress", Progress: &p})
		return
	}
	// 产出只按任务文档 outputs 显式登记归档，不再隐式捕获 Write，避免同一文件生成多份互不相关的产物。
	// 安全检查暂时不可用造成的拦截是临时故障，不是拒绝：Agent 当场看得到报错，可以重试或换办法，
	// 本轮照常结束，不记成 blocked。拦截事件仍记入执行记录，操作本身也没有被放行。
	if p.Kind == "denied" && !strings.HasPrefix(p.DiagnosticHint, "classifier_unavailable") {
		o.denied = true
	}
	p.Input = nil
	p.Summary = runner.SafeToolEvidence(p.Summary)
	p.Detail = runner.SafeToolEvidence(p.Detail)
	// 工具完成等生命周期事件主动读取文件；静默期间仍由独立轮询兜底。
	// 不从工具名称或对话内容猜测节点进度。
	if o.err == nil && o.rt.Store.refreshTaskDocument(o.task) {
		o.record(AutonomousEvent{Kind: "document_updated"})
		o.attribute()
	}
	o.record(AutonomousEvent{Kind: "progress", Progress: &p})
}

// tick 由独立轮询与轮次结束调用：落盘到期的流式正文，采纳静默期间的文档变化。
// 产出只在轮次结束时归档一次，避免把写到一半的文件记成版本；未归档原因记录在任务上由界面展示。
func (o *taskStageObserver) tick(final bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if final || time.Since(o.flushed) >= taskDeltaFlushInterval {
		o.flushDelta()
	}
	if o.err != nil {
		return
	}
	documentChanged := o.rt.Store.refreshTaskDocument(o.task)
	published := final && o.rt.Store.publishTaskOutputs(o.task, o.workspace)
	if documentChanged || published {
		o.record(AutonomousEvent{Kind: "document_updated"})
	}
	if documentChanged {
		o.attribute()
	}
}

var errTaskPermissionDenied = errors.New("本轮有操作未获运行时许可，未被执行；具体原因和操作保留在执行记录中")

// result 返回本轮是否出现权限拒绝，以及写日志等观察错误。
func (o *taskStageObserver) result() (bool, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.denied, o.err
}
