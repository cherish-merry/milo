package task

import (
	"time"

	"github.com/milo-dev/milo/internal/prompt"
)

// 自动化运行在任务里留下的痕迹：任务来自哪个自动化、消息由谁触发，以及给 Agent 的无人值守说明。

// TaskAutomationLink 标记由自动化创建的任务，界面据此显示来源并跳回自动化。
type TaskAutomationLink struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// EventOrigin 标记不是用户亲手发出的消息，例如自动化的定时运行。
type EventOrigin struct {
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Title   string `json:"title"`
	Trigger string `json:"trigger,omitempty"`
	Quiet   bool   `json:"quiet,omitempty"`
	// Topic 是群聊里这条记录属于哪个任务的话题（群下任务的 id）：成员接了 / 做完了、用户的回答、验收都挂在那个任务下。
	Topic string `json:"topic,omitempty"`
}

const (
	AutomationQuietMarker   = "【无更新】"
	AutomationQuietMarkerEN = "[NO UPDATE]"
)

// automationRunNote 是定时运行时附在消息前、只给 Agent 看的事实：哪个自动化、什么时候触发、是否补跑、
// 是否开启了「无更新不提醒」。无人值守的规则在会话级说明里（automation_rules）。界面展示用户写的 Prompt。
// 带上触发时间，「过去 24 小时」这类请求才有明确的时间基准。
func automationRunNote(store *prompt.PromptStore, origin *EventOrigin, at time.Time) string {
	at = at.Local()
	when := at.Format("2006-01-02 15:04") + "（周" + []string{"日", "一", "二", "三", "四", "五", "六"}[at.Weekday()] + "）"
	missed, quiet := "", ""
	if origin.Trigger == "missed" {
		missed = "true"
	}
	if origin.Quiet {
		quiet = "true"
	}
	return prompt.Text(store, "turn_notes", "automation", "true", "title", origin.Title, "time", when, "missed", missed, "quiet", quiet)
}
