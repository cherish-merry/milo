package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// 一次执行最多调度的轮次；每个成果节点通常一轮，未完成时最多再续两轮。
const (
	maxScheduledTurns = 64
	maxStalledTurns   = 2
	maxNodeTurns      = 4
	busyRetryWindow   = 2 * time.Second
	// 一次连续执行的总时长上限；单轮仍受运行器自身限制。
	maxTaskRunDuration = 4 * time.Hour
)

// queuedMessage 是执行中用户插入的消息：当前轮结束后、调度下一个成果前处理。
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

// taskRunMode 决定执行从哪里开始：用户消息先跑对话轮，确认计划或继续执行直接调度成果。
type taskRunMode int

const (
	runConversation taskRunMode = iota
	runSchedule
)

// startTaskRun 取得任务执行租约，可选地记录触发事件，再在后台执行对话轮与成果调度。
// prepare 在持有租约后运行，用于确认计划等必须与执行原子衔接的文档修改。
func (s *Service) startTaskRun(r *http.Request, id string, event *task.AutonomousEvent, mode taskRunMode, prepare func(*task.Task) error) error {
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
	// Milo 自己新建的任务目录与本地模式的任务目录一样，不是用户选择的已有目录，不要求工作空间请求头。
	if t.Workspace != nil && !t.Workspace.Managed && (!localWorkspaceRequest(r) || r.Header.Get("X-Milo-Workspace") != "1") {
		unlock()
		return errWorkspaceRequestNotLocal
	}
	if _, err = s.Store.TaskExecutionDirectory(t); err != nil {
		unlock()
		return err
	}
	providers := s.taskProviders(r.Context())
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
	deadlineCtx, cancel := context.WithTimeout(context.Background(), maxTaskRunDuration)
	ctx, stop := context.WithCancelCause(deadlineCtx)
	s.turns.mu.Lock()
	// 停止原因由调用方给出：用户停止或服务退出。
	s.turns.jobs[key] = stop
	s.turns.mu.Unlock()
	s.mu.Lock()
	s.active["task:"+id] = true
	s.mu.Unlock()
	locale := runner.ResolveLocale(r.Header.Get("Accept-Language"))
	go func() {
		runtime := task.TaskRuntime{Prompts: s.runtimePrompts(), Store: s.Store, Providers: providers, Locale: locale, PermissionHandler: s.permissionHandler(id), ConnectorBrief: s.connectorBrief, Tools: s.taskTools}
		var executeErr error
		for {
			executeErr = s.runTask(ctx, runtime, id, mode)
			if executeErr != nil || ctx.Err() != nil {
				break
			}
			// 结束登记前又有插话时继续处理，不让消息落在空档里。
			if s.finishTaskRun(id) {
				break
			}
			mode = runSchedule
		}
		cancel()
		s.turns.mu.Lock()
		delete(s.turns.jobs, key)
		s.turns.mu.Unlock()
		// 停止或出错时，排队的消息保留在对话里，随用户下一条消息一起交给 Agent。
		latest, loadErr := s.Store.LoadTask(id)
		if loadErr == nil {
			for _, message := range s.takeQueued(id) {
				_ = s.Store.TaskEvent(latest, task.AutonomousEvent{Kind: "user", Text: message.Text, Images: message.Images, Files: message.Files, Origin: message.Origin, Time: message.Time})
			}
			if latest.Status == "running" {
				text := "本轮执行意外中断，未产生新的回复。已有成果和产出物仍保留，可以继续执行。"
				if executeErr != nil {
					text += " 原因：" + runner.SafeToolEvidence(executeErr.Error())
				}
				latest.Status = "interrupted"
				_ = s.Store.TaskEvent(latest, task.AutonomousEvent{Kind: "interrupted", Text: text})
			}
		}
		s.mu.Lock()
		delete(s.active, "task:"+id)
		delete(s.queued, id)
		delete(s.closing, id)
		s.mu.Unlock()
		unlock()
		s.afterTaskRun(id)
	}()
	return nil
}

// runTask 先执行对话轮（如有），再按计划逐个成果调度，直到计划待确认、成果等待用户、
// 全部完成、连续没有进展或出错。执行中插入的消息优先处理，Agent 写 execute 信号才继续调度。
func (s *Service) runTask(ctx context.Context, runtime task.TaskRuntime, id string, mode taskRunMode) error {
	if mode == runConversation {
		if err := runtime.Execute(ctx, id); err != nil || ctx.Err() != nil {
			return err
		}
		latest, err := s.Store.LoadTask(id)
		if err != nil {
			return err
		}
		execute, err := s.Store.ConsumeExecuteSignal(latest)
		if err != nil || !execute || latest.Status != "paused" {
			return err
		}
	}
	lastNode, nodeTurns, stalled, checked := "", 0, 0, false
	for turn := 0; turn < maxScheduledTurns; turn++ {
		if queued := s.takeQueued(id); len(queued) > 0 {
			latest, err := s.Store.LoadTask(id)
			if err != nil {
				return err
			}
			for _, message := range queued {
				latest.Status = "running"
				if err = s.Store.TaskEvent(latest, task.AutonomousEvent{Kind: "user", Text: message.Text, Images: message.Images, Files: message.Files, Origin: message.Origin}); err != nil {
					return err
				}
			}
			if err = runtime.Execute(ctx, id); err != nil || ctx.Err() != nil {
				return err
			}
			if latest, err = s.Store.LoadTask(id); err != nil {
				return err
			}
			execute, err := s.Store.ConsumeExecuteSignal(latest)
			if err != nil || !execute || latest.Status != "paused" {
				return err
			}
			lastNode, nodeTurns, stalled = "", 0, 0
			continue
		}
		latest, err := s.Store.LoadTask(id)
		if err != nil {
			return err
		}
		// 由用户完成或需要授权的环节不派给 Agent：先停下等用户在成果上处理。
		if gated, err := s.Store.GateReadyNodes(latest); err != nil {
			return err
		} else if len(gated) > 0 {
			return s.pauseSchedule(latest, task.GateNames(gated)+"需要你先处理：在成果上授权、选择不执行或确认已完成后，任务会继续。")
		}
		step := task.NextTaskStep(runtime.Prompts, latest)
		// 交付检查每次执行只跑一轮：剩下的通常在等用户授权或依赖未完成的检查，重复调度没有进展。
		// 检查把某个成果改回待执行时，下一步是那个成果，照常继续。
		if step == nil || step.Kind == task.TaskChecksStep && checked {
			return nil
		}
		if step.Kind == task.TaskChecksStep {
			checked = true
		}
		// 一轮可以调度一批彼此无依赖的成果；批次有变化就重新计数。
		nodes := step.NodeIDs
		if len(nodes) == 0 {
			nodes = []string{step.NodeID}
		}
		signature := strings.Join(nodes, "\x00")
		if signature == lastNode {
			nodeTurns++
		} else {
			lastNode, nodeTurns, stalled = signature, 1, 0
		}
		if nodeTurns > maxNodeTurns {
			return s.pauseSchedule(latest, "成果「"+step.Name+"」连续多轮仍未完成，已暂停执行。请查看进展后告诉 Agent 如何继续，或点击继续执行。")
		}
		if step.Kind == "node" {
			for _, node := range nodes {
				if err = s.Store.StartTaskNode(latest, node); err != nil {
					return err
				}
			}
		}
		prompt := step.Prompt
		if nodeTurns > 1 {
			prompt = "「" + step.Name + "」上一轮没有完成。继续完成剩余工作，不要只说明下一步；完成、受阻或不适用时更新节点状态。\n\n" + prompt
		}
		before := stepSignature(latest)
		latest.Status = "running"
		if err = s.Store.TaskEvent(latest, task.AutonomousEvent{Kind: "step", NodeID: step.NodeID, Text: prompt}); err != nil {
			return err
		}
		if err = runtime.Execute(ctx, id); err != nil || ctx.Err() != nil {
			return err
		}
		if latest, err = s.Store.LoadTask(id); err != nil {
			return err
		}
		// 调度中 Agent 写的继续信号没有额外含义，清除以免影响下一次对话。
		if _, err = s.Store.ConsumeExecuteSignal(latest); err != nil {
			return err
		}
		if latest.Status != "paused" {
			return nil
		}
		if stepSignature(latest) == before {
			stalled++
			if stalled >= maxStalledTurns {
				return s.pauseSchedule(latest, "「"+step.Name+"」没有更新状态，已暂停执行。请查看 Agent 的回复，需要时告诉它如何继续。")
			}
		} else {
			stalled = 0
		}
	}
	latest, err := s.Store.LoadTask(id)
	if err != nil {
		return err
	}
	return s.pauseSchedule(latest, "本次已连续执行多个成果，先暂停一下。需要时点击继续执行。")
}

func (s *Service) pauseSchedule(t *task.Task, text string) error {
	t.Status = "paused"
	return s.Store.TaskEvent(t, task.AutonomousEvent{Kind: "paused", Text: text})
}

// stepSignature 概括计划与检查的状态和结果，用于判断一轮是否有真实进展。
func stepSignature(t *task.Task) string {
	type node struct {
		ID, Status string
		Result     json.RawMessage
	}
	var state struct {
		Plan   []node
		Checks []task.TaskCheck
	}
	for _, m := range t.Plan {
		state.Plan = append(state.Plan, node{m.ID, m.Status, m.Result})
	}
	state.Checks = t.Checks
	data, _ := json.Marshal(state)
	return string(data)
}

// executeTask 处理“确认计划并开始”和“继续执行”。
func (s *Service) executeTask(w http.ResponseWriter, r *http.Request, id string, approve bool) {
	s.executeTaskWith(w, r, id, func(t *task.Task) error {
		if approve {
			return s.Store.ApproveTaskPlan(t)
		}
		return nil
	}, false)
}

// answerTaskGate 处理成果关卡：授权并执行、不执行、我已完成。处理完有可执行的成果就继续调度；
// 没有（例如其他成果还在等你、或已全部完成）时只保存处理结果。
func (s *Service) answerTaskGate(w http.ResponseWriter, r *http.Request, id, nodeID, decision string) {
	s.executeTaskWith(w, r, id, func(t *task.Task) error {
		if err := s.Store.AnswerTaskGate(t, nodeID, decision); err != nil {
			return err
		}
		if task.NextTaskStep(s.runtimePrompts(), t) == nil {
			if err := s.Store.SaveTask(t); err != nil {
				return err
			}
		}
		return nil
	}, true)
}

func (s *Service) executeTaskWith(w http.ResponseWriter, r *http.Request, id string, prepare func(*task.Task) error, settleWithoutRun bool) {
	err := s.startTaskRun(r, id, nil, runSchedule, func(t *task.Task) error {
		if err := prepare(t); err != nil {
			return err
		}
		if task.NextTaskStep(s.runtimePrompts(), t) == nil {
			return errNothingToExecute
		}
		return nil
	})
	if settleWithoutRun && errors.Is(err, errNothingToExecute) {
		err = nil
	}
	switch {
	case err == nil:
	case errors.Is(err, task.ErrNoProposedPlan), errors.Is(err, errNothingToExecute), errors.Is(err, task.ErrNoGate):
		writeError(w, http.StatusConflict, err)
		return
	case errors.Is(err, flow.ErrBusy):
		writeError(w, http.StatusConflict, errors.New("任务正在执行或更新，请稍后再试"))
		return
	default:
		writeError(w, startErrorStatus(err), err)
		return
	}
	t, err := s.Store.LoadTask(id)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": task.TaskProjection(t), "active": s.taskActive(id)})
}

var errNothingToExecute = errors.New("没有可以执行的成果：计划可能还待确认、正在等待你的回复，或已经全部完成")
