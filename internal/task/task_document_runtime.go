package task

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/prompt"
	"github.com/milo-dev/milo/internal/runner"
)

// ErrTaskStoppedByUser 仅由用户停止入口传入，不把超时或上游取消误判为主动取消。
var ErrTaskStoppedByUser = errors.New("task stopped by user")

// Execute 每个用户轮次只调用一次运行器。状态文件的观察与模型流式输出相互独立。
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
	if !resume {
		t.Session = flow.NewUUID()
		t.SessionRuntime = t.EffectiveRuntime()
	}
	start := 0
	if previous := t.ContextDelivery; previous != nil && previous.Session == t.Session && previous.Events <= len(t.Events) && previous.Events >= 0 && previous.Prefix == contextHash(t.Events[:previous.Events]) {
		start = previous.Events
	}
	var messages []string
	var images []runner.ChatImage
	// step 是 Milo 调度的成果节点轮次；本轮最后一个调度请求决定代码变更的归属。
	stepNode, conversation := "", false
	for _, event := range t.Events[start:] {
		if event.Kind == "user" || event.Kind == "scheduled" || event.Kind == "auto_continue" || event.Kind == "step" {
			if event.Origin != nil && event.Origin.Kind == "automation" {
				messages = append(messages, automationRunNote(event.Origin, event.Time, rt.Locale))
			}
			messages = append(messages, event.Text)
			if note := chatFilesNote(event.Files, rt.Locale); note != "" {
				messages = append(messages, note)
			}
			images = append(images, event.Images...)
			if event.Kind == "step" {
				stepNode = event.NodeID
			} else {
				stepNode, conversation = "", true
			}
		}
	}
	// 未确认消息的图片可能累积超出单轮上限；只带最近能放下的部分，并如实告知模型，避免每轮都失败。
	images, omitted := runner.SelectReplayImages(images)
	if omitted > 0 {
		messages = append(messages, fmt.Sprintf("（系统说明：待发送的图片超出单轮输入上限，较早的 %d 张未随本轮发送；需要时请用户重新上传。）", omitted))
	}
	message := strings.Join(messages, "\n\n")
	if !resume {
		if message == "" {
			message = t.Goal
		}
		reference := t.FlowReference
		if resolved := rt.Store.ResolveTaskReference(t.FlowReference); resolved != nil {
			reference = resolved
		}
		message = TaskInitialPromptWithReference(rt.Prompts, workspace, message, reference)
		if t.Workspace != nil {
			// 只替换说明中的文件引用，用户原文保持不变。
			prefix := TaskInitialPromptWithReference(rt.Prompts, workspace, "", reference)
			namespace := ".milo/tasks/" + t.ID + "/"
			message = strings.ReplaceAll(prefix, ".milo/", namespace) + strings.Join(messages, "\n\n")
			if len(messages) == 0 {
				message += t.Goal
			}
		}
	}
	if resume {
		refresh := "# 本轮任务状态\n\n重新读取 `.milo/task.json` 和 `.milo/reference-flow.json`，以当前任务及参考为准。沿用本会话已有执行与交付规则，不重复读取 `tools.json`；若历史上下文缺失，再读取它恢复规则。"
		if conversation {
			if state := TaskPlanStateBrief(t); state != "" {
				refresh += "\n\n" + state
			}
		}
		if t.Workspace != nil {
			refresh = strings.ReplaceAll(refresh, ".milo/", ".milo/tasks/"+t.ID+"/")
		}
		message = refresh + "\n\n## 当前请求\n\n" + message
	}
	if rt.ConnectorBrief != nil {
		if brief := rt.ConnectorBrief(ctx); brief != "" {
			message = brief + "\n\n" + message
		}
	}
	if t.ContextDelivery == nil || t.ContextDelivery.Session != t.Session || t.ContextDelivery.ContractVersion != taskDeliveryContractVersion {
		contract := prompt.ResolvePrompt(rt.Prompts, "task_outputs", prompt.TaskOutputs)
		if t.Workspace != nil {
			contract = strings.ReplaceAll(contract, ".milo/deliverables/", ".milo/tasks/"+t.ID+"/deliverables/")
		}
		message = contract + "\n\n" + message
	}
	delivery := taskModelContext{Delivery: TaskContextDelivery{ContractVersion: taskDeliveryContractVersion, Session: t.Session, Runtime: t.EffectiveRuntime(), Events: len(t.Events), Prefix: contextHash(t.Events)}}
	t.Status = "running"
	if err = rt.Store.TaskEvent(t, AutonomousEvent{Kind: "started", Session: t.Session}); err != nil {
		return err
	}
	invokeCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// 代码改动以执行前后的 git 状态为准，不采信 Agent 的自述。
	// 一轮可以连续交付多个成果，每个成果完成时切分一次，改动分别归属。
	gitCtx := context.WithoutCancel(ctx)
	attributed := map[string]bool{}
	for _, node := range t.Plan {
		if NodeFinished(node.Status) {
			attributed[node.ID] = true
		}
	}
	observer := &taskStageObserver{rt: rt, task: t, exec: ex, workspace: workspace, cancel: cancel,
		gitCtx: gitCtx, baseline: captureGitSnapshot(gitCtx, ex, workspace), attributed: attributed}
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
	response, invokeErr := rt.Agent.Invoke(invokeCtx, runner.AgentRequest{Model: t.Model, Prompts: rt.Prompts, Task: true, Locale: rt.Locale, Prompt: message, Workspace: workspace, PermissionMode: t.EffectivePermissionMode(), SessionID: t.Session, Resume: resume, Images: images, Observe: observer.observe, PermissionHandler: rt.PermissionHandler, Tools: proxied})
	close(done)
	<-stopped
	cancel()
	cost = response.CostUSD
	// 轮次结束：落盘剩余流式正文，再采纳最终文档与发布。
	observer.tick(true)
	denied, observedErr := observer.result()
	if observedErr != nil {
		invokeErr = observedErr
	}
	// 已完成的成果在收尾前就各自归属过了；这里只记录尚未归属的剩余改动。
	if changes := diffGitSnapshots(gitCtx, ex, observer.pending(), captureGitSnapshot(gitCtx, ex, workspace), filepath.Join(workspace, ".milo")); changes != nil {
		if err = rt.Store.TaskEvent(t, AutonomousEvent{Kind: "changes", NodeID: stepNode, Changes: changes}); err != nil {
			return err
		}
	}
	if err = rt.acceptTaskSession(t, response.SessionID, resume); err != nil {
		return finish("failed", err)
	}
	if ctx.Err() != nil {
		return finish("stopped", ctx.Err())
	}
	// 拒权不丢弃本轮最终答复：照常确认已送达的上下文、保存答复，最后标记 blocked。
	if invokeErr == nil && !response.SessionUnconfirmed {
		delivery.Delivery.Session = t.Session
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
		return finish("blocked", errTaskPermissionDenied)
	}
	return finish("paused", nil)
}
