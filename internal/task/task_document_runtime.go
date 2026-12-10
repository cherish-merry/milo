package task

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/prompt"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/storage"
)

// ErrTaskStoppedByUser 仅由用户停止入口传入，不把超时或上游取消误判为主动取消。
var ErrTaskStoppedByUser = errors.New("task stopped by user")

// Execute 每个用户轮次只调用一次运行器。状态文件的观察与模型流式输出相互独立。
// 这一轮执行期间用户发来的消息经 rt.Inbox 直接送进这一轮，不另开新的一轮。
func (rt TaskRuntime) Execute(ctx context.Context, id string) error {
	t, err := rt.Store.LoadTask(id)
	if err != nil {
		return err
	}
	cost := 0.0
	finish := func(status string, cause error) error {
		t.Status = status
		text := ""
		if cause != nil {
			text = runner.SafeToolEvidence(cause.Error())
		}
		event := AutonomousEvent{Kind: status, Text: text, CostUSD: cost}
		var paused *runner.MaxTurnsError
		if errors.As(cause, &paused) && paused.Diagnostic != "" {
			event.Diagnostic = runner.SafeToolEvidence(paused.Diagnostic)
		}
		if status == "stopped" && errors.Is(context.Cause(ctx), ErrTaskStoppedByUser) {
			t.Status = "cancelled"
			event.Kind, event.Text, event.Diagnostic = "cancelled", "已取消", text
		} else if cancelCause := context.Cause(ctx); status == "stopped" && cancelCause != nil && !errors.Is(cancelCause, context.Canceled) && !errors.Is(cancelCause, context.DeadlineExceeded) {
			// 服务退出等带原因的取消，向用户说明原因，而不是只显示 “context canceled”。
			event.Text, event.Diagnostic = runner.SafeToolEvidence(cancelCause.Error()), text
		}
		return rt.Store.TaskEvent(t, event)
	}
	if rt.Providers != nil {
		rt.Agent, err = rt.Providers.Resolve(t.EffectiveRuntime())
		err = LocalizeError(err, rt.Locale)
	} else if t.EffectiveRuntime() != LegacyTaskRuntime {
		err = errors.New("task runtime has no registered adapter")
	}
	if err != nil {
		return finish("failed", err)
	}
	if rt.Agent == nil {
		return finish("failed", errors.New("task runtime adapter is unavailable"))
	}
	if t.Session != "" {
		owner := t.SessionRuntime
		if owner == "" {
			owner = LegacyTaskRuntime
		}
		if owner != t.EffectiveRuntime() {
			return errors.New("session runtime does not match task runtime")
		}
	}
	if ctx.Err() != nil {
		return finish("stopped", ctx.Err())
	}
	workspace, err := rt.Store.TaskExecutionDirectory(t)
	if err != nil {
		return finish("failed", err)
	}
	ex, err := rt.Store.ExecutorFor(t)
	if err != nil {
		return finish("failed", err)
	}
	if err = rt.Store.PrepareTaskFiles(t); err != nil {
		return finish("failed", err)
	}
	taskDir := rt.Store.taskDirectory(t)
	// 「task.json 怎么写」的细则放成任务文件目录里的一个文件，规则里只留一句什么时候去读；写不成不影响这一轮。
	if !t.ChatOnly() {
		rt.Store.writeTaskGuide(t, TaskJSONGuide(rt.Prompts, t, taskDir))
	}
	var proxied *runner.ProxiedTools
	if rt.Tools != nil {
		tools, release, toolsErr := rt.Tools(ctx, t, workspace)
		if toolsErr != nil {
			return finish("failed", toolsErr)
		}
		if release != nil {
			defer release()
		}
		proxied = tools
	}
	if t.AuthRequired != nil {
		if err = rt.Store.ClearTaskAuthRequest(t); err != nil {
			return finish("failed", err)
		}
	}
	resume := t.Session != ""
	// 短记忆的任务（群聊的群主）：会话用了太多轮或上下文太大就换新会话，开场只带最近几轮；全部记录写进 history.md 按需翻。
	var short *ShortMemoryPolicy
	if rt.ShortMemory != nil {
		short = rt.ShortMemory(t)
	}
	if short != nil && resume && shouldRotateSession(t, short) {
		if err = rt.Store.rotateSession(t); err != nil {
			return finish("failed", err)
		}
		resume = false
	}
	if !resume {
		t.Session = storage.NewUUID()
		t.SessionRuntime = t.EffectiveRuntime()
	}
	start := 0
	if previous := t.ContextDelivery; previous != nil && previous.Session == t.Session && previous.Events <= len(t.Events) && previous.Events >= 0 && previous.Prefix == contextHash(t.Events[:previous.Events]) {
		start = previous.Events
	}
	// 切换过运行时的任务：这个会话没参与的那段对话（新会话是之前的全部，续接的会话是它切走期间的部分）
	// 由 Milo 转述给它，消息本身只带还没有任何运行时答复过的用户消息。短记忆的新会话只转述最近几轮。
	history := ""
	start = nextUserMessage(t.Events, start)
	if answered := answeredBoundary(t); answered > start {
		if short != nil && !resume {
			start = recentTurnsStart(t.Events[:answered], start, short.KeepTurns)
			history = shortMemorySeed(t.Events[start:answered], t.EffectiveRuntime(), rt.Locale, chatHistoryPath(taskDir), t.ChatOnly())
		} else {
			history = conversationSeed(t.Events[start:answered], runtimeAt(t, start), t.EffectiveRuntime(), !resume, rt.Locale)
		}
		start = answered
	}
	var messages []string
	var images []runner.ChatImage
	for _, event := range t.Events[start:] {
		if event.Kind == "user" || event.Kind == "scheduled" {
			if event.Origin != nil && event.Origin.Kind == "automation" {
				messages = append(messages, automationRunNote(rt.Prompts, event.Origin, event.Time))
			}
			messages = append(messages, groupChatMarker(t, event)+event.Text)
			if note := chatFilesNote(rt.Prompts, event.Files); note != "" {
				messages = append(messages, note)
			}
			images = append(images, event.Images...)
		}
	}
	// 未确认消息的图片可能累积超出单轮上限；只带最近能放下的部分，并如实告知模型，避免每轮都失败。
	images, omitted := runner.SelectReplayImages(images)
	if omitted > 0 {
		messages = append(messages, prompt.Text(rt.Prompts, "turn_notes", "count", strconv.Itoa(omitted)))
	}
	// 群聊的群主开口前先看这期间群下任务的变化：只是事实，不记进对话。
	if rt.TeamNote != nil {
		if note := strings.TrimSpace(rt.TeamNote(t)); note != "" {
			messages = append([]string{note}, messages...)
		}
	}
	message := strings.Join(messages, "\n\n")
	if message == "" && history != "" {
		message = "请从上次停下的地方继续。"
		if rt.Locale == "en" {
			message = "Continue from where the conversation left off."
		}
	} else if message == "" && !resume {
		message = t.Goal
	}
	// 会话级说明：会话规则，以及按任务情况附带的已连接平台。新会话时它们随系统提示
	// （Claude Code）或开发者说明（Codex）给出，CLI 记录后整个会话沿用；续聊时只补发会话开始之后才出现或变化的部分。
	connectors := ""
	if rt.ConnectorBrief != nil {
		connectors = rt.ConnectorBrief(ctx)
	}
	blocks := taskInstructionBlocks(rt.Prompts, t, workspace, taskDir, connectors, rt.Locale)
	if rt.TeamBlock != nil {
		if name, key, text, ok := rt.TeamBlock(t, taskDir); ok && strings.TrimSpace(text) != "" {
			blocks = append(blocks, instructionBlock{name: name, key: key, text: text})
		}
	}
	var memoryTools []runner.MiloTool
	if rt.Memory != nil && usesMiloMemory(t) {
		// 共享记忆：索引作为会话级说明（变了就随下一条消息补发），正文和读写走 Milo 的记忆工具。
		if block, ok := memoryInstructionBlock(rt.Prompts, rt.Memory, t); ok {
			blocks = append(blocks, block)
		}
		memoryTools = rt.Memory.Tools(memoryVisible(t), memorySource(t))
	}
	texts := make([]string, len(blocks))
	for i, block := range blocks {
		texts[i] = block.text
	}
	sent := map[string]string{}
	if previous := t.ContextDelivery; resume && previous != nil && previous.Session == t.Session {
		for name, value := range previous.Sent {
			sent[name] = value
		}
	}
	var notes []string
	if resume {
		if sent["contract"] != blocks[0].key {
			// 任务规则变了（例如 Milo 升级、Debug 里改了 Prompt）：整份说明补发一次，替代会话之前收到的版本。
			notes = append(notes, "# Milo 任务规则（已更新）\n\n以下规则替代本会话之前收到的版本。\n\n"+strings.Join(texts, "\n\n"))
		} else {
			for _, block := range blocks[1:] {
				if sent[block.name] != block.key {
					notes = append(notes, block.text)
				}
			}
		}
	}
	if history != "" {
		notes = append(notes, history)
	}
	if resume || history != "" {
		if brief := taskResumeBrief(rt.Prompts, t); brief != "" {
			notes = append(notes, brief)
		}
	}
	for _, block := range blocks {
		sent[block.name] = block.key
	}
	// 连接断开后清掉标识，重新连接时再补发。
	if connectors == "" {
		delete(sent, "connectors")
	}
	if len(notes) > 0 {
		message = strings.Join(notes, "\n\n") + "\n\n## 当前请求\n\n" + message
	}
	if note := unfiledNote(t); note != "" {
		message += "\n\n" + note
	}
	instructions := strings.Join(texts, "\n\n")
	delivery := taskModelContext{Delivery: TaskContextDelivery{Sent: sent, Session: t.Session, Runtime: t.EffectiveRuntime()}}
	t.Status = "running"
	if err = rt.Store.TaskEvent(t, AutonomousEvent{Kind: "started", Session: t.Session}); err != nil {
		return err
	}
	invokeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	observer := &taskStageObserver{rt: rt, task: t, exec: ex, workspace: workspace, cancel: cancel}
	// 执行中用户追加的消息：送进这一轮后记进对话；steered 记下每条消息对应的事件，这一轮没读到的下一轮重发。
	// deliverMu 让轮次收尾等正在送的消息记完，收尾之后的消息由调用方留到下一轮。
	// Agent 读到追加消息时记一条 steer_read，界面据此把消息标成已读到。运行器可能在消息记进对话之前就报告读到
	// （回显先于 Send 返回），这时先记在 readEarly，记进对话后补上；readMu 不与 observer.mu 嵌套持有。
	var readMu sync.Mutex
	readEarly := map[string]bool{}
	markRead := func(index int) {
		observer.mu.Lock()
		defer observer.mu.Unlock()
		if index >= 0 && index < len(t.Events) {
			observer.record(AutonomousEvent{Kind: "steer_read", Ref: t.Events[index].Seq})
		}
	}
	steered := map[string]int{}
	turnInbox := &runner.TurnInbox{OnRead: func(id string) {
		readMu.Lock()
		index, ok := steered[id]
		if !ok {
			readEarly[id] = true
		}
		readMu.Unlock()
		if ok {
			markRead(index)
		}
	}}
	var deliverMu sync.Mutex
	turnOver := false
	rt.Inbox.attach(func(event AutonomousEvent, prepare func(*Task)) error {
		deliverMu.Lock()
		defer deliverMu.Unlock()
		if turnOver {
			return runner.ErrTurnNotSteerable
		}
		text := event.Text
		if note := chatFilesNote(rt.Prompts, event.Files); note != "" {
			text = strings.TrimSpace(text + "\n\n" + note)
		}
		id := storage.NewUUID()
		if err := turnInbox.Send(runner.TurnInput{ID: id, Text: text, Images: event.Images}); err != nil {
			return err
		}
		observer.mu.Lock()
		if prepare != nil {
			prepare(t)
		}
		event.Kind, event.Steered = "user", true
		observer.record(event)
		index, err := len(t.Events)-1, observer.err
		observer.mu.Unlock()
		readMu.Lock()
		steered[id] = index
		early := readEarly[id]
		delete(readEarly, id)
		readMu.Unlock()
		if early {
			markRead(index)
		}
		return err
	})
	endDelivery := func() {
		rt.Inbox.attach(nil)
		deliverMu.Lock()
		turnOver = true
		deliverMu.Unlock()
	}
	defer endDelivery()
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				observer.tick(false)
			}
		}
	}()
	// 提问记成执行步骤：等待回答时进行中，回答后完成（见 runner.ObserveQuestions）。
	questionHandler, observe := runner.ObserveQuestions(rt.QuestionHandler, observer.observe, runner.ResolveLocale(rt.Locale) != "en")
	rt.Store.ensureDeliverables(t)
	var skillsOff []string
	if rt.SkillsOff != nil {
		skillsOff = rt.SkillsOff(t)
	}
	response, invokeErr := rt.Agent.Invoke(invokeCtx, runner.AgentRequest{Model: t.Model, Effort: t.Effort, Prompts: rt.Prompts, Task: true, Locale: rt.Locale, Instructions: instructions, Prompt: message, Workspace: workspace, TaskDirs: rt.Store.TaskFileRoots(t), PermissionMode: t.EffectivePermissionMode(), SessionID: t.Session, Resume: resume, Images: images, Observe: observe, PermissionHandler: rt.PermissionHandler, QuestionHandler: questionHandler, Progress: rt.Store.taskProgressHandler(t), MiloTools: memoryTools, Tools: proxied, Inbox: turnInbox, SkillsOff: skillsOff})
	endDelivery()
	close(done)
	<-stopped
	cancel()
	cost = response.CostUSD
	// 轮次结束：落盘剩余流式正文，再采纳最终文档与发布。
	observer.tick(true)
	denied, denials, observedErr := observer.result()
	if observedErr != nil {
		invokeErr = observedErr
	}
	if err = rt.acceptTaskSession(t, response.SessionID, response.ForkedFrom, resume); err != nil {
		return finish("failed", err)
	}
	if ctx.Err() != nil {
		return finish("stopped", ctx.Err())
	}
	// 拒权不丢弃本轮最终答复：照常确认已送达的上下文、保存答复，最后标记 blocked。
	if invokeErr == nil && !response.SessionUnconfirmed {
		delivery.Delivery.Session = t.Session
		// 送达游标停在这一轮结束时：执行中追加并已读到的消息不再重发；没读到的从第一条起留给下一轮。
		events := len(t.Events)
		readMu.Lock()
		for _, id := range response.Unconsumed {
			if index, ok := steered[id]; ok && index < events {
				events = index
			}
		}
		readMu.Unlock()
		delivery.Delivery.Events, delivery.Delivery.Prefix = events, contextHash(t.Events[:events])
		// 计划摘要以本轮结束时为准：Agent 自己刚写进去的变化不必下一轮再告诉它。
		delivery.Delivery.Sent["plan"] = taskPlanKey(t)
		if err = rt.acknowledgeContext(t, delivery); err != nil {
			return err
		}
	}
	if response.Result != "" {
		if err = rt.Store.TaskEvent(t, AutonomousEvent{Kind: "proposal", Text: response.Result}); err != nil {
			return err
		}
	}
	if invokeErr != nil {
		if response.SessionMissing {
			// 提供方确认会话已不存在（如被清理）：丢弃会话与交付游标，下一轮新建会话并从头补发上下文。
			t.Session, t.ContextDelivery = "", nil
			invokeErr = fmt.Errorf("%w（原会话已不存在，下一轮将新建会话并重新发送任务上下文）", invokeErr)
		} else if !resume && response.SessionUnconfirmed {
			t.Session = ""
		}
		var maxTurns *runner.MaxTurnsError
		if errors.As(invokeErr, &maxTurns) {
			return finish("paused", invokeErr)
		}
		return finish("failed", invokeErr)
	}
	if denied {
		return finish("blocked", permissionDeniedError(denials))
	}
	return finish("paused", nil)
}

// groupChatMarker 给群聊里送到群主的用户原话加上「【群「X」】」：只靠系统提示，实机 Haiku 群主会因为
// 消息里看不出是群聊而把它当单聊、自己动手。已带「【…】」前缀的（话题、Milo 的提醒）不重复加。
func groupChatMarker(t *Task, event AutonomousEvent) string {
	if t.GroupID == "" || !t.ChatOnly() || event.Kind != "user" || strings.HasPrefix(event.Text, "【") {
		return ""
	}
	name := strings.TrimSpace(t.Name)
	if name == "" {
		return "【群聊】"
	}
	return "【群「" + name + "」】"
}
