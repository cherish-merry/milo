package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"time"

	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

const (
	// 一次执行里为转达用户消息最多再开的轮次：执行中送不进那一轮、或那一轮结束前没读到的消息。
	maxFollowUpTurns = 3
	busyRetryWindow  = 2 * time.Second
	// 一次连续执行的总时长上限；单轮仍受运行器自身限制。
	maxTaskRunDuration = 4 * time.Hour
)

// queuedMessage 是执行中用户发来、但没能送进正在进行的那一轮的消息（运行器不支持或那一轮刚好结束），
// 那一轮结束后作为下一轮的消息发出。
type queuedMessage struct {
	Text   string             `json:"text"`
	Images []runner.ChatImage `json:"images,omitempty"`
	Files  []task.ChatFile    `json:"files,omitempty"`
	Origin *task.EventOrigin  `json:"origin,omitempty"`
	Time   time.Time          `json:"time"`
}

func (s *Service) queueTaskMessage(id, text string, images []runner.ChatImage, files []task.ChatFile, origin *task.EventOrigin) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active["task:"+id] || s.closing[id] {
		return false
	}
	if s.queued == nil {
		s.queued = map[string][]queuedMessage{}
	}
	s.queued[id] = append(s.queued[id], queuedMessage{Text: text, Images: images, Files: files, Origin: origin, Time: s.Now().UTC()})
	s.publishTask(id)
	return true
}

func (s *Service) taskClosing(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closing[id]
}

func (s *Service) queuedMessages(id string) []queuedMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]queuedMessage{}, s.queued[id]...)
}

func (s *Service) takeQueued(id string) []queuedMessage {
	s.mu.Lock()
	defer s.mu.Unlock()
	messages := s.queued[id]
	delete(s.queued, id)
	return messages
}

// finishTaskRun 在没有排队消息时进入收尾，之后的新消息不再排队，而是等租约释放后正常开始；
// 有新消息时保持执行并交给循环处理，保证插话不会落在空档里丢失。
func (s *Service) finishTaskRun(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.queued[id]) > 0 {
		return false
	}
	if s.closing == nil {
		s.closing = map[string]bool{}
	}
	s.closing[id] = true
	return true
}

// steerTask 把用户消息送进正在执行的这一轮；prepare 在记录消息前修改任务记录（例如记下授权）。
// 任务没在执行、运行器不支持或这一轮刚好结束时返回错误，由调用方排队或另开一轮。
func (s *Service) steerTask(id string, event task.AutonomousEvent, prepare func(*task.Task)) error {
	s.mu.Lock()
	inbox := s.inboxes[id]
	s.mu.Unlock()
	return inbox.Deliver(event, prepare)
}

// startTaskRun 取得任务执行租约，记录用户消息（或自动化触发），再在后台执行这一轮。
// prepare 在持有租约后运行，用于记下授权等必须与这一轮原子衔接的修改。
func (s *Service) startTaskRun(r *http.Request, id string, event *task.AutonomousEvent, prepare func(*task.Task) error) error {
	// 运行时发现可能要启动 CLI 探测（缓存失效时近一秒），放在取得租约之前，不让它占着任务租约。
	providers := s.taskProviders(r.Context())
	var unlock func()
	var err error
	deadline := time.Now().Add(busyRetryWindow)
	for {
		unlock, err = flow.LockRecord(s.Store.Root, "tasks", id, true)
		// 上一轮刚结束、尚未释放租约时短暂等待，避免用户看到无意义的“任务忙”。
		if err == nil || !errors.Is(err, flow.ErrBusy) || s.taskActive(id) && !s.taskClosing(id) || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		return err
	}
	t, err := s.Store.LoadTask(id)
	if err != nil {
		unlock()
		return err
	}
	// 群里的任务由角色干活：每轮开始前按角色当前的绑定校正运行时和模型，角色改了绑定下一轮就生效。
	if err = s.syncTeamBinding(t, providers); err != nil {
		unlock()
		return err
	}
	// Milo 自己新建的任务目录与本地模式的任务目录一样，不是用户选择的已有目录，不要求工作空间请求头。
	if t.Workspace != nil && !t.Workspace.Managed && (!localWorkspaceRequest(r) || r.Header.Get("X-Milo-Workspace") != "1") {
		unlock()
		return errWorkspaceRequestNotLocal
	}
	directory, err := s.Store.TaskExecutionDirectory(t)
	if err != nil {
		unlock()
		return err
	}
	// 打开目录锁（MILO_WORKSPACE_LOCK=1）时，同一设备上的同一目录同一时间只让一个任务执行（见 runSlots）；
	// 默认不锁，同目录的任务可以并行。
	workspaceKey := ""
	if workspaceLockEnabled() {
		workspaceKey = t.Device() + "\x00" + directory
	}
	if _, err = providers.Resolve(t.EffectiveRuntime()); err != nil {
		unlock()
		return err
	}
	if t.Session != "" {
		owner := t.SessionRuntime
		if owner == "" {
			owner = task.LegacyTaskRuntime
		}
		if owner != t.EffectiveRuntime() {
			unlock()
			return errors.New("session runtime does not match task runtime")
		}
	}
	if prepare != nil {
		if err = prepare(t); err != nil {
			unlock()
			return err
		}
	}
	t.Status = "running"
	if event != nil {
		err = s.Store.TaskEvent(t, *event)
	} else {
		err = s.Store.SaveTask(t)
	}
	if err != nil {
		unlock()
		return err
	}
	key := filepath.Join(s.DataDir, "task:"+id)
	limit := maxTaskRunDuration
	if t.Parent != nil {
		limit = maxChildDuration
	}
	deadlineCtx, cancel := context.WithTimeout(context.Background(), limit)
	ctx, stop := context.WithCancelCause(deadlineCtx)
	s.turns.mu.Lock()
	// 停止原因由调用方给出：用户停止或服务退出。
	s.turns.jobs[key] = stop
	s.turns.mu.Unlock()
	inbox := &task.TaskInbox{}
	s.mu.Lock()
	s.active["task:"+id] = true
	if s.inboxes == nil {
		s.inboxes = map[string]*task.TaskInbox{}
	}
	s.inboxes[id] = inbox
	s.mu.Unlock()
	s.publishTask(id)
	locale := runner.ResolveLocale(r.Header.Get("Accept-Language"))
	go func() {
		runtime := task.TaskRuntime{Prompts: s.runtimePrompts(), Store: s.Store, Providers: providers, Locale: locale, PermissionHandler: s.permissionHandler(id), QuestionHandler: s.turnQuestionHandler(id, event), ConnectorBrief: s.connectorBrief, Tools: s.taskTools, Inbox: inbox, Live: s.publishLive, TeamBlock: s.teamBlock, TeamNote: s.teamNote, ToolUsed: s.teamToolUsed, ShortMemory: s.teamShortMemory, Memory: s.Memory}
		var executeErr error
		release, slotErr := s.runSlotsState().acquire(ctx, workspaceKey, func(reason slotBusy) {
			s.setTaskRunQueued(id, true)
			s.recordTaskQueued(id, reason, locale)
		})
		s.setTaskRunQueued(id, false)
		if slotErr != nil {
			executeErr = slotErr
		}
		for slotErr == nil {
			executeErr = s.runTask(ctx, runtime, id)
			if executeErr != nil || ctx.Err() != nil {
				break
			}
			// 结束登记前又有插话时继续处理，不让消息落在空档里。
			if s.finishTaskRun(id) {
				break
			}
		}
		if release != nil {
			release()
		}
		cancel()
		s.turns.mu.Lock()
		delete(s.turns.jobs, key)
		s.turns.mu.Unlock()
		// 停止或出错时，排队的消息保留在对话里，随用户下一条消息一起交给 Agent。
		latest, loadErr := s.Store.LoadTask(id)
		if loadErr == nil {
			// 群主说话期间攒下的群聊灰字先写进去，再写排队的消息。
			for _, note := range s.takeNotes(id) {
				_ = s.Store.TaskEvent(latest, note)
			}
			for _, message := range s.takeQueued(id) {
				_ = s.Store.TaskEvent(latest, task.AutonomousEvent{Kind: "user", Text: message.Text, Images: message.Images, Files: message.Files, Origin: message.Origin, Time: message.Time})
			}
			if latest.Status == "queued" {
				// 排队时被停止：这一轮没开始，按取消记录。
				latest.Status = "cancelled"
				_ = s.Store.TaskEvent(latest, task.AutonomousEvent{Kind: "cancelled", Text: "已取消"})
			} else if latest.Status == "running" {
				text := "本轮执行意外中断，未产生新的回复。已有成果和产出物仍保留，可以继续执行。"
				if executeErr != nil {
					text += " 原因：" + runner.SafeToolEvidence(executeErr.Error())
				}
				latest.Status = "interrupted"
				_ = s.Store.TaskEvent(latest, task.AutonomousEvent{Kind: "interrupted", Text: text})
			}
		}
		if loadErr == nil && latest.Watch != nil {
			// Agent 请求了定时检查：这一轮结束时创建成绑定本任务的自动化，结果回复在这个对话里。
			s.createTaskWatch(latest, locale)
		}
		var teamFollowUp func()
		if loadErr == nil {
			// 群：开任务、成员交代、任务做好了告诉群聊（见 team.go）。
			teamFollowUp = s.teamTurnFinished(latest, locale)
		}
		s.mu.Lock()
		delete(s.active, "task:"+id)
		delete(s.queued, id)
		delete(s.closing, id)
		delete(s.inboxes, id)
		s.mu.Unlock()
		unlock()
		// 执行状态只在内存里：结束时单独通知一次，界面不必等兜底轮询才看到“已结束”。
		s.publishTask(id)
		s.afterTaskRun(id)
		if teamFollowUp != nil {
			teamFollowUp()
		}
	}()
	return nil
}

// recordTaskQueued 记下任务在排队：状态改为 queued，对话里留一条说明原因的提示。
func (s *Service) recordTaskQueued(id string, reason slotBusy, locale string) {
	t, err := s.Store.LoadTask(id)
	if err != nil {
		return
	}
	text := fmt.Sprintf("同时执行的任务已达上限（%d 个），排队中，前面的任务结束后自动开始。", s.runSlotsState().limit)
	if reason == slotWorkspaceBusy {
		text = "同一工作目录里有另一个任务正在执行，排队中，它结束后自动开始（避免互相改动文件、混淆代码变更）。"
	}
	if locale == "en" {
		text = fmt.Sprintf("Queued: %d tasks are already running (the parallel limit). It starts automatically when one finishes.", s.runSlotsState().limit)
		if reason == slotWorkspaceBusy {
			text = "Queued: another task is running in the same workspace. It starts automatically when that task finishes, so their file changes do not mix."
		}
	}
	t.Status = "queued"
	_ = s.Store.TaskEvent(t, task.AutonomousEvent{Kind: "queued", Text: text})
}

// runTask 执行这一轮。Milo 不替用户发消息：这一轮结束后，只有用户在执行中发来、没能送进这一轮
// 或这一轮结束前 Agent 没读到的消息，才作为下一轮发出。
func (s *Service) runTask(ctx context.Context, runtime task.TaskRuntime, id string) error {
	for turn := 0; turn <= maxFollowUpTurns; turn++ {
		if err := runtime.Execute(ctx, id); err != nil || ctx.Err() != nil {
			return err
		}
		latest, err := s.Store.LoadTask(id)
		if err != nil {
			return err
		}
		queued := s.takeQueued(id)
		for _, message := range queued {
			latest.Status = "running"
			if err = s.Store.TaskEvent(latest, task.AutonomousEvent{Kind: "user", Text: message.Text, Images: message.Images, Files: message.Files, Origin: message.Origin, Time: message.Time}); err != nil {
				return err
			}
		}
		// 这一轮出错或被拒权时不自动重来：消息已经在对话里，用户下一条消息会一起带上。
		if len(queued) == 0 && (latest.Status != "paused" || !task.HasUnreadSteeredMessages(latest)) {
			return nil
		}
	}
	return nil
}

// relayUserMessage 把用户在界面上的操作（确认计划、继续执行、处理关卡）作为用户消息转达给 Agent：
// 正在执行时送进这一轮，送不进去就排队到这一轮结束；没在执行时开始新的一轮。
// record 记下需要随消息一起保存的修改（例如授权），在执行中的这一轮里或新一轮的租约内进行。
func (s *Service) relayUserMessage(w http.ResponseWriter, r *http.Request, id, text string, record func(*task.Task) error) {
	event := task.AutonomousEvent{Kind: "user", Text: text}
	if s.taskActive(id) {
		var recordErr error
		err := s.steerTask(id, event, func(t *task.Task) {
			if record != nil {
				recordErr = record(t)
			}
		})
		if err == nil && recordErr == nil {
			s.writeTaskSnapshot(w, id, map[string]any{"steered": true})
			return
		}
		// 需要随消息保存修改的操作不排队：执行中的任务记录只能由这一轮保存。
		if record == nil && s.queueTaskMessage(id, text, nil, nil, nil) {
			s.writeTaskSnapshot(w, id, map[string]any{"queued": true})
			return
		}
		writeError(w, http.StatusConflict, errors.New("任务正在执行，请稍后再试"))
		return
	}
	if err := s.startTaskRun(r, id, &event, record); err != nil {
		writeError(w, startErrorStatus(err), err)
		return
	}
	s.writeTaskSnapshot(w, id, nil)
}

func (s *Service) writeTaskSnapshot(w http.ResponseWriter, id string, extra map[string]any) {
	t, err := s.Store.LoadTask(id)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	body := map[string]any{"task": task.TaskProjection(t), "active": s.taskActive(id)}
	for key, value := range extra {
		body[key] = value
	}
	writeJSON(w, http.StatusOK, body)
}

var (
	errNoProposedPlan = errors.New("没有待确认的计划")
	errNothingToDo    = errors.New("没有未完成的成果或交付检查")
)

// confirmPlan 处理「确认并开始」：等于用户说“确认计划，开始执行”，由 Agent 把计划改为待执行并开始做。
func (s *Service) confirmPlan(w http.ResponseWriter, r *http.Request, id string) {
	if !s.planStateIs(w, id, errNoProposedPlan, task.PlanProposed) {
		return
	}
	text := "确认计划，开始执行。"
	if runner.ResolveLocale(r.Header.Get("Accept-Language")) == "en" {
		text = "The plan is confirmed. Start executing it."
	}
	s.relayUserMessage(w, r, id, text, nil)
}

// resumeTask 处理「继续执行」：等于用户说“继续执行”。
func (s *Service) resumeTask(w http.ResponseWriter, r *http.Request, id string) {
	if !s.planStateIs(w, id, errNothingToDo, task.PlanReady, task.PlanBlocked, task.PlanChecking) {
		return
	}
	text := "继续执行。"
	if runner.ResolveLocale(r.Header.Get("Accept-Language")) == "en" {
		text = "Continue."
	}
	s.relayUserMessage(w, r, id, text, nil)
}

// answerTaskGate 处理关卡：授权时记下授权（Agent 改不了），再把用户的决定转达给 Agent，成果状态由 Agent 更新。
func (s *Service) answerTaskGate(w http.ResponseWriter, r *http.Request, id, nodeID, decision string) {
	t, err := s.Store.LoadTask(id)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	zh := runner.ResolveLocale(r.Header.Get("Accept-Language")) != "en"
	text, err := s.Store.AnswerTaskGate(t, nodeID, decision, zh)
	if err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	s.relayUserMessage(w, r, id, text, func(current *task.Task) error {
		_, err := s.Store.AnswerTaskGate(current, nodeID, decision, zh)
		return err
	})
}

func (s *Service) planStateIs(w http.ResponseWriter, id string, mismatch error, states ...string) bool {
	t, err := s.Store.LoadTask(id)
	if err != nil {
		writeLoadError(w, err)
		return false
	}
	for _, state := range states {
		if t.PlanState() == state {
			return true
		}
	}
	writeError(w, http.StatusConflict, mismatch)
	return false
}
