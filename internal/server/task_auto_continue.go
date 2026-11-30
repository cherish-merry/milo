package server

import (
	"fmt"
	"strings"

	"github.com/milo-dev/milo/internal/task"
)

// autoContinueTrigger 标记 Milo 在清单没做完、Agent 却结束了这一轮时自动发出的续跑提醒。
const autoContinueTrigger = "auto_continue"

// autoContinueEvent 判断这一轮结束后要不要替用户续一轮：Agent 正常结束（paused），清单已确认且还有没做完的项，
// 没在等用户（授权卡片、反问）、没挂定时检查。每条用户消息之后最多续一次：上一条用户消息就是续跑提醒时不再续，
// 照旧停下让用户点「继续」，不会循环。群聊和成员任务由群主调度，不在这里续。
func autoContinueEvent(t *task.Task, locale string) (task.AutonomousEvent, bool) {
	if t == nil || t.Status != "paused" || t.ChatOnly() || t.Parent != nil || t.Watch != nil || t.AuthRequired != nil {
		return task.AutonomousEvent{}, false
	}
	if t.PlanState() != task.PlanReady {
		return task.AutonomousEvent{}, false
	}
	var lastUser *task.AutonomousEvent
	reply := ""
	for i := len(t.Events) - 1; i >= 0; i-- {
		event := &t.Events[i]
		if event.Kind == "proposal" && reply == "" && lastUser == nil {
			reply = strings.TrimSpace(event.Text)
		}
		if event.Kind == "user" {
			lastUser = event
			break
		}
	}
	if lastUser == nil || isAutoContinue(lastUser) {
		return task.AutonomousEvent{}, false
	}
	// 回复以问句结尾是在等用户回答，不替用户往下推。
	if strings.HasSuffix(reply, "？") || strings.HasSuffix(reply, "?") {
		return task.AutonomousEvent{}, false
	}
	remaining := 0
	for _, node := range t.Plan {
		if !task.NodeFinished(node.Status) {
			remaining++
		}
	}
	title, text := "Milo 提醒", fmt.Sprintf("清单还有 %d 项没完成，这一轮却结束了。请接着做完；如果在等编译、下载等外部结果，几分钟内能完成的就当场等完，要等很久的先写 watch 再结束这一轮。", remaining)
	if locale == "en" {
		title, text = "Milo reminder", fmt.Sprintf("%d checklist items are still unfinished, but this turn ended. Please continue; if you are waiting on a build, download or other external result, wait for it if it finishes within minutes, otherwise write a watch before ending the turn.", remaining)
	}
	return task.AutonomousEvent{Kind: "user", Text: text, Origin: &task.EventOrigin{Kind: "system", Title: title, Trigger: autoContinueTrigger}}, true
}

func isAutoContinue(event *task.AutonomousEvent) bool {
	return event.Origin != nil && event.Origin.Kind == "system" && event.Origin.Trigger == autoContinueTrigger
}

// waitingOnMembers：群下任务没做完的项都已派给成员时，群主收工是在等成员交回，不该再被续跑提醒叫醒
// （用户 11-30：群里一遍遍刷“还在 gpt 手里”）。成员交回、提问时 Milo 自然会叫醒群主。
func (s *Service) waitingOnMembers(t *task.Task) bool {
	if t == nil || t.GroupID == "" || t.ChatOnly() || t.Parent != nil {
		return false
	}
	records := s.readDelegations(t.ID)
	open := 0
	for _, node := range t.Plan {
		if task.NodeFinished(node.Status) {
			continue
		}
		open++
		if record, ok := records[node.ID]; !ok || record.TaskID == "" {
			return false
		}
	}
	return open > 0
}
