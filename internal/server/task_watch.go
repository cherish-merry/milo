package server

import (
	"fmt"
	"time"

	"github.com/milo-dev/milo/internal/automation"
	"github.com/milo-dev/milo/internal/task"
)

const (
	// taskWatchLifetime 是 Agent 请求的定时检查最长存在多久，到期自动停用。
	taskWatchLifetime     = 24 * time.Hour
	taskWatchDefaultEvery = 5
)

// taskWatchPrompt 是检查有输出时发给 Agent 的说明；Agent 没写提示词时使用。
const taskWatchPrompt = "你之前请求的定时检查「%s」有了结果。根据下面的检查输出，在这个对话里向用户汇报结论和需要用户做的事。"

// createTaskWatch 把 Agent 在任务文档里写的定时检查请求创建成自动化：绑定本任务、按 Agent 给的命令做前置检查
// （没有输出不调用模型），有输出时唤醒 Agent 在这个对话里汇报；汇报一次后自动停用，最长保留 24 小时。
// 创建后清掉请求并在对话里记一条说明，用户可以从那里打开或停用这条自动化。
func (s *Service) createTaskWatch(t *task.Task, locale string) {
	request := *t.Watch
	if err := s.Store.ClearTaskWatchRequest(t); err != nil {
		return
	}
	every := request.EveryMinutes
	if every <= 0 {
		every = taskWatchDefaultEvery
	}
	if every > 60 {
		every = 60
	}
	cron := fmt.Sprintf("*/%d * * * *", every)
	if every == 60 {
		cron = "0 * * * *"
	}
	prompt := request.Prompt
	if prompt == "" {
		prompt = fmt.Sprintf(taskWatchPrompt, request.Title)
	}
	title := []rune(request.Title)
	if len(title) > automation.MaxAutomationTitle {
		title = title[:automation.MaxAutomationTitle]
	}
	now := s.Now()
	expires := now.Add(taskWatchLifetime).UTC()
	a := &automation.Automation{
		ID: s.NewID(), Title: string(title), Mode: "agent", Prompt: prompt, Trigger: "schedule", Cron: cron,
		Session: "bind", TaskID: t.ID, Precheck: request.Check, Workspace: t.Workspace,
		Runtime: t.EffectiveRuntime(), Model: t.Model, PermissionMode: t.EffectivePermissionMode(), Locale: locale,
		StopAfterReport: true, ExpiresAt: &expires, CreatedByTask: t.ID,
		Enabled: true, CreatedAt: now.UTC(), UpdatedAt: now.UTC(), Runs: []automation.AutomationRun{},
	}
	s.scheduleNextAutomation(a, now)
	s.automationMu.Lock()
	err := s.automations().SaveAutomation(a)
	s.automationMu.Unlock()
	text := fmt.Sprintf("已创建定时检查「%s」：每 %d 分钟检查一次，有结果时在这里汇报，汇报一次后自动停用，24 小时后过期。", a.Title, every)
	if locale == "en" {
		text = fmt.Sprintf("Created the scheduled check “%s”: runs every %d min, reports here once there is a result, then turns itself off; expires in 24 hours.", a.Title, every)
	}
	if err != nil {
		text = "没能创建定时检查「" + a.Title + "」：" + err.Error()
		if locale == "en" {
			text = "Could not create the scheduled check “" + a.Title + "”: " + err.Error()
		}
		_ = s.Store.TaskEvent(t, task.AutonomousEvent{Kind: "watch_created", Text: text})
		return
	}
	_ = s.Store.TaskEvent(t, task.AutonomousEvent{Kind: "watch_created", Text: text, Origin: &task.EventOrigin{Kind: "automation", ID: a.ID, Title: a.Title}})
}
