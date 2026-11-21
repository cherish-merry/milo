package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/automation"
	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/platform"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// 自动化调度：每 15 秒检查一次到期的自动化。应用关闭或休眠期间错过的多次运行合并成一次补跑，
// 只补 12 小时内错过的，更早的直接顺延到下一次。同一自动化上一次还没结束时，本次记为跳过而不是排队堆积。
const (
	automationTick            = 15 * time.Second
	automationMissedAfter     = 5 * time.Minute
	automationCatchUpWindow   = 12 * time.Hour
	automationScriptTimeout   = 30 * time.Minute
	automationPrecheckTimeout = 2 * time.Minute
	automationOutputLimit     = 16 << 10
	automationSummaryLimit    = 4000
)

var (
	errAutomationNotDue = errors.New("automation is not due")
	errAutomationBusy   = errors.New("上一次运行还没结束，请稍后再试")
)

type automationInput struct {
	Title          string                      `json:"title"`
	Mode           string                      `json:"mode"`
	Prompt         string                      `json:"prompt"`
	Script         string                      `json:"script"`
	Trigger        string                      `json:"trigger"`
	Cron           string                      `json:"cron"`
	Once           bool                        `json:"once"`
	Session        string                      `json:"session"`
	TaskID         string                      `json:"task_id"`
	Quiet          bool                        `json:"quiet"`
	Precheck       string                      `json:"precheck"`
	Notify         automation.AutomationNotify `json:"notify"`
	WorkspaceID    string                      `json:"workspace_id"`
	Runtime        string                      `json:"runtime"`
	Model          string                      `json:"model"`
	PermissionMode string                      `json:"permission_mode"`
	FlowID         string                      `json:"flow_id"`
	Enabled        *bool                       `json:"enabled"`
}

func (s *Service) registerAutomations(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/automations", s.listAutomations)
	mux.HandleFunc("POST /api/automations", s.createAutomation)
	mux.HandleFunc("POST /api/automations/preview", s.previewAutomationSchedule)
	mux.HandleFunc("POST /api/automations/notify-test", s.testAutomationNotify)
	mux.HandleFunc("PUT /api/automations/{id}", s.updateAutomation)
	mux.HandleFunc("DELETE /api/automations/{id}", s.deleteAutomation)
	mux.HandleFunc("POST /api/automations/{id}/run", s.runAutomationNow)
	mux.HandleFunc("POST /api/automations/{id}/enabled", s.setAutomationEnabled)
}

func (s *Service) listAutomations(w http.ResponseWriter, _ *http.Request) {
	items, err := s.automations().ListAutomations()
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"automations": items})
}

func (s *Service) createAutomation(w http.ResponseWriter, r *http.Request) {
	var input automationInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	now := s.Now()
	a := &automation.Automation{ID: s.NewID(), Enabled: true, CreatedAt: now.UTC(), Runs: []automation.AutomationRun{}}
	if err := s.applyAutomationInput(r, a, input); err != nil {
		writeError(w, automationInputStatus(err), err)
		return
	}
	s.automationMu.Lock()
	err := s.automations().SaveAutomation(a)
	s.automationMu.Unlock()
	if err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 201, map[string]any{"automation": a})
}

func (s *Service) updateAutomation(w http.ResponseWriter, r *http.Request) {
	var input automationInput
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	s.automationMu.Lock()
	defer s.automationMu.Unlock()
	a, err := s.automations().LoadAutomation(r.PathValue("id"))
	if err != nil {
		writeAutomationLoadError(w, err)
		return
	}
	if err = s.applyAutomationInput(r, a, input); err != nil {
		writeError(w, automationInputStatus(err), err)
		return
	}
	if err = s.automations().SaveAutomation(a); err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"automation": a})
}

func (s *Service) deleteAutomation(w http.ResponseWriter, r *http.Request) {
	s.automationMu.Lock()
	err := s.automations().DeleteAutomation(r.PathValue("id"))
	s.automationMu.Unlock()
	if err != nil {
		writeAutomationLoadError(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}

func (s *Service) setAutomationEnabled(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Enabled bool `json:"enabled"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	s.automationMu.Lock()
	defer s.automationMu.Unlock()
	a, err := s.automations().LoadAutomation(r.PathValue("id"))
	if err != nil {
		writeAutomationLoadError(w, err)
		return
	}
	a.Enabled = input.Enabled
	a.UpdatedAt = s.Now().UTC()
	s.scheduleNextAutomation(a, s.Now())
	if err = s.automations().SaveAutomation(a); err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"automation": a})
}

func (s *Service) runAutomationNow(w http.ResponseWriter, r *http.Request) {
	run, err := s.fireAutomation(r.PathValue("id"), "manual")
	if errors.Is(err, errAutomationBusy) {
		writeError(w, http.StatusConflict, err)
		return
	}
	if err != nil {
		writeAutomationLoadError(w, err)
		return
	}
	a, err := s.automations().LoadAutomation(r.PathValue("id"))
	if err != nil {
		writeAutomationLoadError(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"automation": a, "run": run})
}

// previewAutomationSchedule 校验 Cron 并返回接下来几次运行时间，界面据此即时预览。
func (s *Service) previewAutomationSchedule(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Cron string `json:"cron"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	schedule, err := automation.ParseCron(input.Cron)
	if err != nil {
		writeError(w, 400, err)
		return
	}
	next := []time.Time{}
	for at := s.Now(); len(next) < 5; {
		if at = schedule.Next(at); at.IsZero() {
			break
		}
		next = append(next, at)
	}
	if len(next) == 0 {
		writeError(w, 400, errors.New("这个 Cron 表达式在未来五年内不会触发"))
		return
	}
	writeJSON(w, 200, map[string]any{"next": next})
}

func (s *Service) testAutomationNotify(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title  string                      `json:"title"`
		Notify automation.AutomationNotify `json:"notify"`
	}
	if err := decodeJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	if err := validateAutomationNotify(input.Notify); err != nil {
		writeError(w, 400, err)
		return
	}
	if input.Notify.FeishuWebhook == "" && input.Notify.WecomWebhook == "" {
		writeError(w, 400, errors.New("请先填写 Webhook 地址"))
		return
	}
	title := strings.TrimSpace(input.Title)
	if title == "" {
		title = "未命名自动化"
	}
	message := automationMessage{Title: title, Status: "test", Meta: "这是一条测试消息，自动化运行完成后会按这个格式通知。", Body: "收到这条消息说明 Webhook 配置正确。"}
	sent, failures := sendAutomationMessage(r.Context(), input.Notify, message)
	if len(failures) > 0 {
		writeError(w, 502, errors.New(strings.Join(failures, "；")))
		return
	}
	writeJSON(w, 200, map[string]any{"sent": sent})
}

func writeAutomationLoadError(w http.ResponseWriter, err error) {
	if errors.Is(err, automation.ErrAutomationNotFound) {
		writeError(w, 404, err)
		return
	}
	writeError(w, 400, err)
}

func automationInputStatus(err error) int {
	if errors.Is(err, errWorkspaceRequestNotLocal) {
		return http.StatusForbidden
	}
	return http.StatusBadRequest
}

// applyAutomationInput 校验并写入表单。绑定已有任务时，目录、运行器和模型都以那个任务为准。
func (s *Service) applyAutomationInput(r *http.Request, a *automation.Automation, in automationInput) error {
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || utf8.RuneCountInString(in.Title) > automation.MaxAutomationTitle || strings.ContainsAny(in.Title, "\r\n") {
		return fmt.Errorf("标题必填，最多 %d 字且不能换行", automation.MaxAutomationTitle)
	}
	in.Prompt, in.Script, in.Precheck = strings.TrimSpace(in.Prompt), strings.TrimSpace(in.Script), strings.TrimSpace(in.Precheck)
	if len(in.Prompt) > 64<<10 || len(in.Script) > 64<<10 || len(in.Precheck) > 16<<10 {
		return errors.New("提示词或脚本过长")
	}
	switch in.Mode {
	case "", "agent":
		in.Mode = "agent"
		if in.Prompt == "" {
			return errors.New("请填写提示词")
		}
	case "script":
		if in.Script == "" {
			return errors.New("请填写要运行的脚本")
		}
	default:
		return errors.New("未知的执行方式")
	}
	switch in.Trigger {
	case "", "schedule":
		in.Trigger = "schedule"
		schedule, err := automation.ParseCron(in.Cron)
		if err != nil {
			return err
		}
		if schedule.Next(s.Now()).IsZero() {
			return errors.New("这个 Cron 表达式在未来五年内不会触发")
		}
	case "manual":
		in.Once = false
		if _, err := automation.ParseCron(in.Cron); err != nil {
			in.Cron = ""
		}
	default:
		return errors.New("未知的计划类型")
	}
	in.Cron = strings.Join(strings.Fields(in.Cron), " ")
	if err := validateAutomationNotify(in.Notify); err != nil {
		return err
	}
	in.Notify.FeishuWebhook, in.Notify.FeishuSecret, in.Notify.WecomWebhook = strings.TrimSpace(in.Notify.FeishuWebhook), strings.TrimSpace(in.Notify.FeishuSecret), strings.TrimSpace(in.Notify.WecomWebhook)
	switch in.Session {
	case "", "new":
		in.Session = "new"
	case "continue", "bind":
	default:
		return errors.New("未知的运行任务方式")
	}
	workspace := a.Workspace
	if in.WorkspaceID == "" {
		workspace = nil
	} else if workspace == nil || workspace.ID != in.WorkspaceID {
		if !localWorkspaceRequest(r) || r.Header.Get("X-Milo-Workspace") != "1" {
			return errWorkspaceRequestNotLocal
		}
		resolved, err := s.Store.ResolveTaskWorkspace(in.WorkspaceID)
		if err != nil {
			return err
		}
		workspace = resolved
	}
	runtime, model, permission := strings.TrimSpace(in.Runtime), strings.TrimSpace(in.Model), in.PermissionMode
	if in.Mode == "agent" && in.Session == "bind" {
		t, err := s.Store.LoadTask(in.TaskID)
		if err != nil {
			return errors.New("请选择要绑定的任务")
		}
		workspace, runtime, model, permission, in.FlowID = t.Workspace, t.EffectiveRuntime(), t.Model, t.EffectivePermissionMode(), ""
	}
	if in.Mode == "agent" {
		if runtime == "" {
			runtime = "claude-code"
		}
		runtime = runner.TaskRuntimeFor(runtime, model)
		if err := runner.CheckRuntimeModel(runtime, model); err != nil {
			return err
		}
		if _, err := s.taskProviders(r.Context()).Resolve(runtime); err != nil {
			return err
		}
		if permission == "" {
			permission = task.DefaultTaskPermissionMode
		}
		if !task.ValidTaskPermissionMode(permission) {
			return errors.New("invalid task permission mode")
		}
		if permission == "full" && !task.SupportsFullAccess(runtime) {
			return errors.New("full access is only supported by the Codex, DeepSeek and Grok runtimes")
		}
		if !runner.ValidTaskModel(model) {
			return errors.New("invalid task model")
		}
		if in.FlowID != "" {
			if _, err := s.Store.TaskFlowReference(in.FlowID); err != nil {
				return errors.New("参考 Flow 不存在或已删除")
			}
		}
	}
	// 持续任务换了目录或运行器后，原任务无法沿用（任务的目录和运行器创建后固定），下次运行时新建。
	switch {
	case in.Session == "bind":
		a.TaskID = in.TaskID
	case in.Session == "continue" && a.Session == "continue" && sameWorkspace(a.Workspace, workspace) && a.Runtime == runtime:
	default:
		a.TaskID = ""
	}
	a.Title, a.Mode, a.Prompt, a.Script = in.Title, in.Mode, in.Prompt, in.Script
	a.Trigger, a.Cron, a.Once, a.Session = in.Trigger, in.Cron, in.Once, in.Session
	a.Quiet, a.Precheck, a.Notify, a.Workspace = in.Quiet, in.Precheck, in.Notify, workspace
	a.Runtime, a.Model, a.PermissionMode, a.FlowID = runtime, model, permission, in.FlowID
	a.Locale = runner.ResolveLocale(r.Header.Get("Accept-Language"))
	if in.Enabled != nil {
		a.Enabled = *in.Enabled
	}
	a.UpdatedAt = s.Now().UTC()
	s.scheduleNextAutomation(a, s.Now())
	return nil
}

func sameWorkspace(a, b *task.TaskWorkspace) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Path == b.Path
}

// Webhook 只接受飞书和企业微信的 HTTPS 地址，避免把运行结果发到任意内网地址。
func validateAutomationNotify(n automation.AutomationNotify) error {
	check := func(raw string, hosts []string, name string) error {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return nil
		}
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" {
			return fmt.Errorf("%s Webhook 需要以 https:// 开头", name)
		}
		for _, host := range hosts {
			if u.Hostname() == host || strings.HasSuffix(u.Hostname(), "."+host) {
				return nil
			}
		}
		return fmt.Errorf("%s Webhook 地址不是 %s", name, strings.Join(hosts, " / "))
	}
	if err := check(n.FeishuWebhook, []string{"feishu.cn", "larksuite.com"}, "飞书"); err != nil {
		return err
	}
	return check(n.WecomWebhook, []string{"qyapi.weixin.qq.com"}, "企业微信")
}

func (s *Service) scheduleNextAutomation(a *automation.Automation, now time.Time) {
	a.NextRunAt = nil
	if !a.Enabled || a.Trigger != "schedule" {
		return
	}
	schedule, err := automation.ParseCron(a.Cron)
	if err != nil {
		return
	}
	if next := schedule.Next(now.Local()); !next.IsZero() {
		next = next.UTC()
		a.NextRunAt = &next
	}
}

func (s *Service) runAutomationScheduler() {
	ticker := time.NewTicker(automationTick)
	defer ticker.Stop()
	for {
		s.reconcileAutomations()
		<-ticker.C
	}
}

func (s *Service) reconcileAutomations() {
	items, err := s.automations().ListAutomations()
	if err != nil {
		return
	}
	now := s.Now()
	for _, a := range items {
		// 只有还有进行中运行的自动化才需要结算；其余不必在锁内再读一遍文件。
		if automationHasRunningRun(a) {
			s.settleAutomation(a.ID)
		}
		if a.Enabled && a.ExpiresAt != nil && !now.Before(*a.ExpiresAt) {
			s.changeAutomation(a.ID, func(current *automation.Automation) {
				current.Enabled, current.NextRunAt = false, nil
			})
			continue
		}
		if !a.Enabled || a.Trigger != "schedule" || a.NextRunAt == nil || now.Before(*a.NextRunAt) {
			continue
		}
		late := now.Sub(*a.NextRunAt)
		if late > automationCatchUpWindow {
			s.changeAutomation(a.ID, func(current *automation.Automation) {
				if current.NextRunAt != nil && now.Sub(*current.NextRunAt) > automationCatchUpWindow {
					s.scheduleNextAutomation(current, now)
				}
			})
			continue
		}
		trigger := "schedule"
		if late > automationMissedAfter {
			trigger = "missed"
		}
		_, _ = s.fireAutomation(a.ID, trigger)
	}
}

// fireAutomation 登记一次运行并在后台执行。定时触发会先推进下一次时间，再判断上一次是否还在运行。
func (s *Service) fireAutomation(id, trigger string) (*automation.AutomationRun, error) {
	s.automationMu.Lock()
	a, err := s.automations().LoadAutomation(id)
	if err != nil {
		s.automationMu.Unlock()
		return nil, err
	}
	now := s.Now()
	if trigger != "manual" {
		if !a.Enabled || a.NextRunAt == nil || now.Before(*a.NextRunAt) {
			s.automationMu.Unlock()
			return nil, errAutomationNotDue
		}
		if a.Once {
			a.Enabled = false
		}
		s.scheduleNextAutomation(a, now)
	}
	run := automation.AutomationRun{ID: s.NewID(), Trigger: trigger, Status: "running", StartedAt: now.UTC()}
	for _, previous := range a.Runs {
		if previous.Status != "running" {
			continue
		}
		if trigger == "manual" {
			s.automationMu.Unlock()
			return nil, errAutomationBusy
		}
		finished := now.UTC()
		run.Status, run.FinishedAt, run.Summary = "skipped", &finished, "上一次运行还没结束，本次跳过。"
		break
	}
	if run.Status == "running" {
		a.RunCount++
		s.markAutomationJob(run.ID, true)
	}
	a.Runs = append(a.Runs, run)
	err = s.automations().SaveAutomation(a)
	s.automationMu.Unlock()
	if err != nil {
		s.markAutomationJob(run.ID, false)
		return nil, err
	}
	if run.Status == "running" {
		go s.executeAutomation(*a, run)
	}
	return &run, nil
}

func (s *Service) markAutomationJob(runID string, running bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.automationJobs == nil {
		s.automationJobs = map[string]bool{}
	}
	if running {
		s.automationJobs[runID] = true
	} else {
		delete(s.automationJobs, runID)
	}
}

func (s *Service) automationJobRunning(runID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.automationJobs[runID]
}

// executeAutomation 在后台跑一次：脚本直接执行；AI 任务先跑前置检查，再把 Prompt 发给对应任务。
// AI 回合的结果在任务结束后由 settleAutomation 归档。
func (s *Service) executeAutomation(a automation.Automation, run automation.AutomationRun) {
	defer s.markAutomationJob(run.ID, false)
	ctx := context.Background()
	if a.Mode == "script" {
		output, code, err := runAutomationShell(ctx, a.Script, automationDirectory(a), automationScriptTimeout)
		s.finishAutomationRun(a, run.ID, func(r *automation.AutomationRun) {
			r.Output, r.ExitCode = clipTail(output, automationOutputLimit), &code
			switch {
			case err != nil:
				r.Status, r.Summary = "failed", err.Error()
			case code != 0:
				r.Status, r.Summary = "failed", fmt.Sprintf("脚本退出码 %d", code)
			case a.Quiet && strings.TrimSpace(output) == "":
				r.Status, r.Summary = "quiet", "脚本没有输出"
			default:
				r.Status, r.Summary = "succeeded", clipTail(strings.TrimSpace(output), automationSummaryLimit)
			}
		})
		return
	}
	// 前置检查按输出决定：有输出才运行 AI 并把输出交给它；没有输出说明无事可做，跳过且不消耗模型；
	// 退出码非 0 是检查本身出错，记为失败并通知。
	text := a.Prompt
	if a.Precheck != "" {
		output, code, err := runAutomationShell(ctx, a.Precheck, automationDirectory(a), automationPrecheckTimeout)
		output = strings.TrimSpace(output)
		if err != nil || code != 0 || output == "" {
			s.finishAutomationRun(a, run.ID, func(r *automation.AutomationRun) {
				r.Output, r.ExitCode = clipTail(output, automationOutputLimit), &code
				switch {
				case err != nil:
					r.Status, r.Summary = "failed", "前置检查没有完成："+err.Error()
				case code != 0:
					r.Status, r.Summary = "failed", fmt.Sprintf("前置检查出错（退出码 %d），本次没有运行 AI。", code)
				default:
					r.Status, r.Summary = "skipped", "前置检查没有输出，无事可做，本次没有运行 AI。"
				}
			})
			return
		}
		text += "\n\n前置检查输出：\n```\n" + clipTail(output, 8000) + "\n```"
	}
	taskID, created, err := s.automationTask(a)
	if err != nil {
		s.finishAutomationRun(a, run.ID, func(r *automation.AutomationRun) { r.Status, r.Summary = "failed", err.Error() })
		return
	}
	event := &task.AutonomousEvent{Kind: "scheduled", Text: text, Origin: &task.EventOrigin{Kind: "automation", ID: a.ID, Title: a.Title, Trigger: run.Trigger, Quiet: a.Quiet}}
	seq := 0
	err = s.startTaskRun(automationRequest(taskID, a.Locale), taskID, event, func(t *task.Task) error { seq = len(t.Events) + 1; return nil })
	if err != nil {
		if created {
			if unlock, lockErr := flow.LockRecord(s.Store.Root, "tasks", taskID, true); lockErr == nil {
				_ = flow.RemoveOwnedRecord(s.Store.Root, "tasks", taskID)
				unlock()
			}
		}
		s.finishAutomationRun(a, run.ID, func(r *automation.AutomationRun) {
			r.Status, r.Summary = "failed", "任务没能启动："+runner.SafeToolEvidence(err.Error())
			if errors.Is(err, flow.ErrBusy) {
				r.Status, r.Summary = "skipped", "绑定的任务正在执行，本次跳过。"
			}
		})
		return
	}
	s.updateAutomationRun(a.ID, run.ID, func(r *automation.AutomationRun) { r.TaskID, r.EventSeq = taskID, seq })
	if a.StopAfterReport {
		// 已经交给 AI 汇报：只汇报一次的定时检查到此停用。
		s.changeAutomation(a.ID, func(current *automation.Automation) { current.Enabled, current.NextRunAt = false, nil })
	}
	// 回合可能在登记任务前就已结束，这里补一次归档。
	s.settleAutomation(a.ID)
}

func automationRequest(taskID, locale string) *http.Request {
	request, _ := http.NewRequest(http.MethodPost, "http://127.0.0.1/api/tasks/"+taskID+"/messages", nil)
	request.Host = "127.0.0.1"
	request.RemoteAddr = "127.0.0.1:1"
	request.Header.Set("X-Milo-Workspace", "1")
	if locale != "" {
		request.Header.Set("Accept-Language", locale)
	}
	return request
}

func automationDirectory(a automation.Automation) string {
	if a.Workspace != nil && a.Workspace.Path != "" {
		return a.Workspace.Path
	}
	if home, err := os.UserHomeDir(); err == nil {
		return home
	}
	return os.TempDir()
}

// automationTask 返回本次运行使用的任务；created 表示是本次新建的，启动失败时要撤销。
func (s *Service) automationTask(a automation.Automation) (string, bool, error) {
	if a.Session == "bind" {
		if _, err := s.Store.LoadTask(a.TaskID); err != nil {
			return "", false, errors.New("绑定的任务已不存在，请编辑自动化重新选择")
		}
		return a.TaskID, false, nil
	}
	if a.Session == "continue" && a.TaskID != "" {
		if _, err := s.Store.LoadTask(a.TaskID); err == nil {
			return a.TaskID, false, nil
		}
	}
	workspace := a.Workspace
	if workspace != nil {
		registered, err := s.Store.RegisterTaskWorkspace(workspace.Device, workspace.Name, workspace.Path, false)
		if err != nil {
			return "", false, fmt.Errorf("工作目录不可用：%w", err)
		}
		workspace = registered
	}
	reference, err := s.Store.TaskFlowReference(a.FlowID)
	if err != nil {
		return "", false, errors.New("参考 Flow 不存在或已删除，请编辑自动化重新选择")
	}
	runtime := a.Runtime
	if runtime == "" {
		runtime = "claude-code"
	}
	t, err := s.Store.CreateTaskInWorkspace(a.Prompt, runtime, workspace)
	if err != nil {
		return "", false, err
	}
	t.PermissionMode, t.Model, t.FlowReference = a.PermissionMode, a.Model, reference
	if !task.ValidTaskPermissionMode(t.PermissionMode) {
		t.PermissionMode = task.DefaultTaskPermissionMode
	}
	t.Name = a.Title
	if a.Session == "new" {
		t.Name = a.Title + " · " + s.Now().Local().Format("01-02 15:04")
	}
	t.Automation = &task.TaskAutomationLink{ID: a.ID, Title: a.Title}
	if err = s.Store.InitializeTaskChecks(t); err == nil {
		err = s.Store.SaveTask(t)
	}
	if err != nil {
		_ = flow.RemoveOwnedRecord(s.Store.Root, "tasks", t.ID)
		return "", false, err
	}
	if a.Session == "continue" {
		s.changeAutomation(a.ID, func(current *automation.Automation) { current.TaskID = t.ID })
	}
	return t.ID, true, nil
}

func (s *Service) changeAutomation(id string, change func(*automation.Automation)) {
	s.automationMu.Lock()
	defer s.automationMu.Unlock()
	a, err := s.automations().LoadAutomation(id)
	if err != nil {
		return
	}
	change(a)
	_ = s.automations().SaveAutomation(a)
}

func (s *Service) updateAutomationRun(id, runID string, change func(*automation.AutomationRun)) {
	s.changeAutomation(id, func(a *automation.Automation) {
		for i := range a.Runs {
			if a.Runs[i].ID == runID {
				change(&a.Runs[i])
			}
		}
	})
}

// finishAutomationRun 写入结果并发通知。a 是触发时的快照，只用于通知内容和设置。
func (s *Service) finishAutomationRun(a automation.Automation, runID string, change func(*automation.AutomationRun)) {
	var done *automation.AutomationRun
	s.updateAutomationRun(a.ID, runID, func(r *automation.AutomationRun) {
		change(r)
		finished := s.Now().UTC()
		r.FinishedAt = &finished
		copy := *r
		done = &copy
	})
	if done != nil {
		s.notifyAutomation(a, *done)
	}
}

// afterTaskRun 在任务一次执行结束、释放租约后调用，及时归档引用它的自动化运行。
func (s *Service) afterTaskRun(taskID string) {
	items, err := s.automations().ListAutomations()
	if err != nil {
		return
	}
	for _, a := range items {
		for _, run := range a.Runs {
			if run.Status == "running" && run.TaskID == taskID {
				s.settleAutomation(a.ID)
				break
			}
		}
	}
}

// settleAutomation 归档已经结束的运行：AI 运行按任务事件判断结果，进程内已不存在的运行（服务重启）记为中断。
func automationHasRunningRun(a automation.Automation) bool {
	for _, run := range a.Runs {
		if run.Status == "running" {
			return true
		}
	}
	return false
}

func (s *Service) settleAutomation(id string) {
	s.automationMu.Lock()
	a, err := s.automations().LoadAutomation(id)
	if err != nil {
		s.automationMu.Unlock()
		return
	}
	var done []automation.AutomationRun
	for i := range a.Runs {
		run := &a.Runs[i]
		if run.Status != "running" {
			continue
		}
		if run.TaskID == "" {
			if s.automationJobRunning(run.ID) {
				continue
			}
			run.Status, run.Summary = "failed", "Milo 重启，运行被中断。"
		} else {
			if s.taskActive(run.TaskID) {
				continue
			}
			t, loadErr := s.Store.LoadTask(run.TaskID)
			if loadErr != nil {
				run.Status, run.Summary = "failed", "任务已被删除，无法读取运行结果。"
			} else {
				settleAutomationRunFromTask(run, t, a.Quiet)
			}
		}
		if run.FinishedAt == nil {
			finished := s.Now().UTC()
			run.FinishedAt = &finished
		}
		done = append(done, *run)
	}
	if len(done) > 0 {
		_ = s.automations().SaveAutomation(a)
	}
	s.automationMu.Unlock()
	for _, run := range done {
		// 每次新建的任务没有新情况时归档，侧栏只留下值得看的结果。
		if run.Status == "quiet" && a.Session == "new" && run.TaskID != "" {
			s.archiveTask(run.TaskID)
		}
		s.notifyAutomation(*a, run)
	}
}

// settleAutomationRunFromTask 只看本次消息之后的事件；之后用户又发的消息属于另一轮，不计入。
func settleAutomationRunFromTask(run *automation.AutomationRun, t *task.Task, quiet bool) {
	terminal, reply, reason := "", "", ""
	cost := 0.0
	var end time.Time
	for _, event := range t.Events {
		if event.Seq <= run.EventSeq {
			continue
		}
		if terminal != "" && (event.Kind == "user" || event.Kind == "scheduled") {
			break
		}
		cost += event.CostUSD
		switch event.Kind {
		case "proposal":
			if strings.TrimSpace(event.Text) != "" {
				reply = event.Text
			}
		case "paused", "completed", "failed", "blocked", "cancelled", "stopped", "interrupted":
			terminal, end, reason = event.Kind, event.Time, event.Text
		}
	}
	run.CostUSD = cost
	if !end.IsZero() {
		finished := end
		run.FinishedAt = &finished
	}
	switch terminal {
	case "paused", "completed":
		run.Status = "succeeded"
		if t.PlanState() == "proposed" {
			run.Status = "action"
		} else if quiet && automation.AutomationQuiet(reply) {
			run.Status = "quiet"
		}
	case "blocked":
		run.Status = "action"
	case "cancelled":
		run.Status = "cancelled"
	case "":
		run.Status, reason = "failed", "运行被中断，没有产生结果。"
	default:
		run.Status = "failed"
	}
	run.Summary = clipRunes(strings.TrimSpace(reply), automationSummaryLimit)
	if run.Summary == "" {
		run.Summary = clipRunes(strings.TrimSpace(reason), automationSummaryLimit)
	}
}

func (s *Service) archiveTask(id string) {
	unlock, err := flow.LockRecord(s.Store.Root, "tasks", id, true)
	if err != nil {
		return
	}
	defer unlock()
	if t, err := s.Store.LoadTask(id); err == nil && !t.Archived {
		t.Archived = true
		_ = s.Store.SaveTask(t)
	}
}

// runAutomationShell 用用户的登录 shell 执行，PATH 与终端里一致；超时后杀掉整个进程组。
func runAutomationShell(ctx context.Context, script, dir string, timeout time.Duration) (string, int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	shell, args := platform.ShellCommand(script, true)
	cmd := exec.CommandContext(ctx, shell, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "MILO_AUTOMATION=1")
	platform.PrepareCommand(cmd)
	cmd.Cancel = func() error { return platform.KillCommand(cmd) }
	cmd.WaitDelay = 5 * time.Second
	output := &tailBuffer{limit: automationOutputLimit}
	cmd.Stdout, cmd.Stderr = output, output
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return output.String(), -1, fmt.Errorf("运行超过 %s，已终止", timeout)
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return output.String(), exit.ExitCode(), nil
	}
	if err != nil {
		return output.String(), -1, err
	}
	return output.String(), 0, nil
}

// tailBuffer 只保留最后 limit 字节输出，长时间运行的脚本不会占满内存。
type tailBuffer struct {
	limit int
	data  []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if extra := len(b.data) - b.limit; extra > 0 {
		b.data = append(b.data[:0], b.data[extra:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) String() string { return strings.ToValidUTF8(string(b.data), "") }

func clipTail(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return strings.ToValidUTF8("…"+value[len(value)-limit:], "")
}

type automationMessage struct {
	Title, Status, Meta, Body string
}

var automationStatusText = map[string]string{"succeeded": "✅ 运行成功", "failed": "❌ 运行失败", "action": "⚠️ 需要你处理", "test": "🔔 测试消息"}

func (s *Service) notifyAutomation(a automation.Automation, run automation.AutomationRun) {
	n := a.Notify
	if n.FeishuWebhook == "" && n.WecomWebhook == "" {
		return
	}
	if run.Status != "succeeded" && run.Status != "failed" && run.Status != "action" || n.OnlyIssues && run.Status == "succeeded" {
		return
	}
	meta := []string{run.StartedAt.Local().Format("01-02 15:04")}
	if run.FinishedAt != nil {
		meta = append(meta, "用时 "+formatAutomationDuration(run.FinishedAt.Sub(run.StartedAt)))
	}
	if run.CostUSD > 0 {
		meta = append(meta, fmt.Sprintf("开销 $%.2f", run.CostUSD))
	}
	if run.Trigger == "missed" {
		meta = append(meta, "补跑")
	}
	body := run.Summary
	if body == "" {
		body = "（没有输出）"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	sent, failures := sendAutomationMessage(ctx, n, automationMessage{Title: a.Title, Status: run.Status, Meta: strings.Join(meta, " · "), Body: body})
	s.updateAutomationRun(a.ID, run.ID, func(r *automation.AutomationRun) { r.Notified, r.NotifyError = sent, strings.Join(failures, "；") })
}

func formatAutomationDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%.1f 秒", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%d 分 %d 秒", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%d 小时 %d 分", int(d.Hours()), int(d.Minutes())%60)
}

func sendAutomationMessage(ctx context.Context, n automation.AutomationNotify, m automationMessage) ([]string, []string) {
	var sent, failures []string
	if n.FeishuWebhook != "" {
		if err := sendFeishuBot(ctx, n.FeishuWebhook, n.FeishuSecret, m); err != nil {
			failures = append(failures, "飞书："+err.Error())
		} else {
			sent = append(sent, "feishu")
		}
	}
	if n.WecomWebhook != "" {
		if err := sendWecomBot(ctx, n.WecomWebhook, m); err != nil {
			failures = append(failures, "企业微信："+err.Error())
		} else {
			sent = append(sent, "wecom")
		}
	}
	return sent, failures
}

// sendFeishuBot 发飞书自定义机器人卡片；配置了签名密钥时按飞书规则签名。
func sendFeishuBot(ctx context.Context, webhook, secret string, m automationMessage) error {
	template := map[string]string{"succeeded": "green", "failed": "red", "action": "orange"}[m.Status]
	if template == "" {
		template = "indigo"
	}
	payload := map[string]any{
		"msg_type": "interactive",
		"card": map[string]any{
			"config": map[string]bool{"wide_screen_mode": true},
			"header": map[string]any{"template": template, "title": map[string]string{"tag": "plain_text", "content": automationStatusText[m.Status] + " · " + m.Title}},
			"elements": []any{
				map[string]any{"tag": "markdown", "content": m.Meta},
				map[string]any{"tag": "hr"},
				map[string]any{"tag": "markdown", "content": clipRunes(m.Body, 3000)},
				map[string]any{"tag": "note", "elements": []any{map[string]string{"tag": "plain_text", "content": "来自 Milo 自动化"}}},
			},
		},
	}
	if secret != "" {
		timestamp := strconv.FormatInt(time.Now().Unix(), 10)
		mac := hmac.New(sha256.New, []byte(timestamp+"\n"+secret))
		payload["timestamp"], payload["sign"] = timestamp, base64.StdEncoding.EncodeToString(mac.Sum(nil))
	}
	var result struct {
		Code          *int   `json:"code"`
		Msg           string `json:"msg"`
		StatusCode    *int   `json:"StatusCode"`
		StatusMessage string `json:"StatusMessage"`
	}
	if err := postAutomationWebhook(ctx, webhook, payload, &result); err != nil {
		return err
	}
	if result.Code != nil && *result.Code != 0 {
		return fmt.Errorf("%s（%d）", result.Msg, *result.Code)
	}
	if result.StatusCode != nil && *result.StatusCode != 0 {
		return fmt.Errorf("%s（%d）", result.StatusMessage, *result.StatusCode)
	}
	return nil
}

func sendWecomBot(ctx context.Context, webhook string, m automationMessage) error {
	content := fmt.Sprintf("**%s · %s**\n> %s\n\n%s\n\n<font color=\"comment\">来自 Milo 自动化</font>", automationStatusText[m.Status], m.Title, m.Meta, m.Body)
	// 企业微信 markdown 正文上限 4096 字节。
	for len(content) > 4000 {
		m.Body = clipRunes(m.Body, utf8.RuneCountInString(m.Body)*3/4) + "…"
		content = fmt.Sprintf("**%s · %s**\n> %s\n\n%s\n\n<font color=\"comment\">来自 Milo 自动化</font>", automationStatusText[m.Status], m.Title, m.Meta, m.Body)
	}
	var result struct {
		ErrCode int    `json:"errcode"`
		ErrMsg  string `json:"errmsg"`
	}
	if err := postAutomationWebhook(ctx, webhook, map[string]any{"msgtype": "markdown", "markdown": map[string]string{"content": content}}, &result); err != nil {
		return err
	}
	if result.ErrCode != 0 {
		return fmt.Errorf("%s（%d）", result.ErrMsg, result.ErrCode)
	}
	return nil
}

func postAutomationWebhook(ctx context.Context, webhook string, payload any, result any) error {
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, webhook, bytes.NewReader(data))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 15 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return errors.New("请求失败，请检查网络和 Webhook 地址")
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if response.StatusCode/100 != 2 {
		return fmt.Errorf("HTTP %d", response.StatusCode)
	}
	if err = json.Unmarshal(body, result); err != nil {
		return errors.New("返回内容无法识别")
	}
	return nil
}

// automations 返回保存自动化定义与运行记录的存储，和任务共用同一个数据目录。
func (s *Service) automations() *automation.Store { return automation.NewStore(s.Store) }
