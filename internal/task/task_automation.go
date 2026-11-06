package task

import (
	"fmt"
	"time"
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
}

const (
	AutomationQuietMarker   = "【无更新】"
	AutomationQuietMarkerEN = "[NO UPDATE]"
)

// automationRunNote 是定时运行时附在消息前、只给 Agent 看的说明；界面展示用户写的 Prompt。
// 带上触发时间，「过去 24 小时」这类请求才有明确的时间基准。
func automationRunNote(origin *EventOrigin, at time.Time, locale string) string {
	at = at.Local()
	if locale == "en" {
		note := fmt.Sprintf("(Unattended run of Milo automation “%s”, triggered at %s. Nobody is watching this turn: do not propose a plan or ask questions and wait for answers. Finish the request directly; if something needs the user's approval or cannot be done, say so plainly in the reply.)", origin.Title, at.Format("2006-01-02 15:04 Mon"))
		if origin.Trigger == "missed" {
			note += "\nThis is a catch-up run: the scheduled time passed while Milo was not running."
		}
		if origin.Quiet {
			note += "\nIf nothing new is worth reporting this time, start the reply with `" + AutomationQuietMarkerEN + "` followed by one sentence on what was checked. When there is something to report, reply normally without the marker."
		}
		return note
	}
	weekday := []string{"日", "一", "二", "三", "四", "五", "六"}[at.Weekday()]
	note := fmt.Sprintf("（这是 Milo 自动化「%s」的无人值守运行，触发时间 %s（周%s）。没有人实时查看这一轮，不要提出计划等待确认，也不要提问后等待回答。直接完成本次请求；需要用户授权或无法完成的事项在回复中说清楚。）", origin.Title, at.Format("2006-01-02 15:04"), weekday)
	if origin.Trigger == "missed" {
		note += "\n本次是补跑：计划时间到达时 Milo 没有运行。"
	}
	if origin.Quiet {
		note += "\n如果本次检查没有值得告知的新情况，回复以「" + AutomationQuietMarker + "」开头，再用一句话说明检查了什么；有新情况时正常汇报，不要使用这个标记。"
	}
	return note
}
