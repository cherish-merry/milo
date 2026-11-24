package server

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/storage"
	"github.com/milo-dev/milo/internal/task"
)

// 调度 tick 有最多 10 秒漂移；落在结束时刻上的最后一次执行在这段宽限内仍然执行，服务长时间停机后不补跑。
const scheduleEndGrace = time.Minute

var errScheduleNotDue = errors.New("schedule is not due")

func (s *Service) runTaskScheduler() {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		s.reconcileTaskSchedules()
		<-ticker.C
	}
}

// reconcileTaskSchedules is deliberately idempotent so restart recovery and tests
// use the same path. Missed intervals collapse into one due execution. Every
// write happens under the task's execution lease on a freshly loaded record, so
// the scheduler never overwrites a running turn's snapshot.
//
// 扫描只读每个任务 task.json 里的调度字段并按文件身份缓存（ListTaskSchedules），不再完整载入任务和事件；
// 真正启动或修改计划时仍在租约内重新载入完整记录。
func (s *Service) reconcileTaskSchedules() {
	tasks, err := s.Store.ListTaskSchedules()
	if err != nil {
		return
	}
	now := s.Now().UTC()
	for i := range tasks {
		t := &tasks[i]
		if t.Archived || len(t.Schedules) == 0 || s.taskActive(t.ID) {
			continue
		}
		for _, schedule := range t.Schedules {
			if schedule.State != "active" {
				continue
			}
			id := schedule.ID
			if scheduleFinished(schedule, now) {
				s.updateSchedule(t.ID, id, func(*task.Task, *task.TaskSchedule) error { return nil })
				continue
			}
			if now.Before(schedule.NextRunAt) {
				continue
			}
			request, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1/api/tasks/"+t.ID+"/messages", nil)
			request.Host = "127.0.0.1"
			request.RemoteAddr = "127.0.0.1:1"
			request.Header.Set("X-Milo-Workspace", "1")
			err := s.startScheduledTask(request, t.ID, func(t *task.Task) (string, error) {
				current := findSchedule(t, id)
				if current == nil || current.State != "active" || scheduleFinished(*current, now) || now.Before(current.NextRunAt) {
					return "", errScheduleNotDue
				}
				current.RunCount++
				current.NextRunAt = now.Add(time.Duration(current.IntervalMin) * time.Minute)
				return fmt.Sprintf("定时执行节点“%s”（第 %d 次）：只执行该节点本次巡检并记录真实结果，不重复其他已完成节点。", current.NodeTitle, current.RunCount), nil
			})
			// 租约被占说明任务正在执行，下个 tick 再试；其他启动失败要让用户看见，并顺延到下一个周期避免每 10 秒重试。
			if err != nil && !errors.Is(err, storage.ErrBusy) && !errors.Is(err, errScheduleNotDue) {
				s.updateSchedule(t.ID, id, func(t *task.Task, current *task.TaskSchedule) error {
					current.NextRunAt = now.Add(time.Duration(current.IntervalMin) * time.Minute)
					return s.Store.TaskEvent(t, task.AutonomousEvent{Kind: "schedule_failed", Text: fmt.Sprintf("定时执行节点“%s”未能启动：%s", current.NodeTitle, runner.SafeToolEvidence(err.Error()))})
				})
			}
			break
		}
	}
}

// scheduleFinished 在没有剩余执行（下一次已超过结束时间）或结束时间已过宽限时返回 true；恰好落在结束时间上的那一次仍会执行。
func scheduleFinished(schedule task.TaskSchedule, now time.Time) bool {
	return schedule.NextRunAt.After(schedule.EndsAt) || now.After(schedule.EndsAt.Add(scheduleEndGrace))
}

func findSchedule(t *task.Task, id string) *task.TaskSchedule {
	for i := range t.Schedules {
		if t.Schedules[i].ID == id {
			return &t.Schedules[i]
		}
	}
	return nil
}

// updateSchedule 在非阻塞执行租约内重新读取任务后修改一个计划；任务忙时跳过，留给下个 tick。
// 计划已到期时同时标记为 completed。change 自行保存时（例如写事件）返回其错误，否则在这里保存。
func (s *Service) updateSchedule(taskID, scheduleID string, change func(*task.Task, *task.TaskSchedule) error) {
	unlock, err := storage.LockRecord(s.Store.Root, "tasks", taskID, true)
	if err != nil {
		return
	}
	defer unlock()
	t, err := s.Store.LoadTask(taskID)
	if err != nil {
		return
	}
	current := findSchedule(t, scheduleID)
	if current == nil || current.State != "active" {
		return
	}
	events := len(t.Events)
	if err := change(t, current); err != nil {
		return
	}
	finished := scheduleFinished(*current, s.Now().UTC())
	if finished {
		current.State = "completed"
	}
	// change 写事件时已经保存过；只有状态变化或尚未保存时才再写一次。
	if finished || len(t.Events) == events {
		_ = s.Store.SaveTask(t)
	}
}
