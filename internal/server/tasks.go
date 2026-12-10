package server

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/storage"
	"github.com/milo-dev/milo/internal/task"
)

func (s *Service) registerTasks(mux *http.ServeMux) {
	s.registerWorkspaces(mux)
	mux.HandleFunc("GET /api/runtimes", s.listRuntimes)
	mux.HandleFunc("GET /api/tasks/{id}/artifacts/{artifactID}", s.taskArtifact)
	mux.HandleFunc("POST /api/tasks/{id}/artifacts/{artifactID}/open", s.openTaskArtifact)
	mux.HandleFunc("POST /api/tasks/{id}/open", s.openTaskPath)
	mux.HandleFunc("POST /api/open-url", s.openExternalURL)
	mux.HandleFunc("GET /api/tasks/{id}/files", s.taskFile)
	mux.HandleFunc("POST /api/tasks/{id}/manage", s.manageTask)
	mux.HandleFunc("GET /api/tasks", s.listTasks)
	mux.HandleFunc("POST /api/tasks", s.createTask)
	mux.HandleFunc("POST /api/uploads", s.uploadChatFile)
	mux.HandleFunc("PUT /api/tasks/{id}/document", s.saveTaskDocument)
	mux.HandleFunc("GET /api/tasks/{id}", s.getTask)
	mux.HandleFunc("POST /api/tasks/{id}/messages", s.taskMessage)
	mux.HandleFunc("POST /api/tasks/{id}/stop", s.stopTask)
}
func (s *Service) taskActive(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.active["task:"+id]
}

func interruptedTaskProjection(t *task.Task, active bool) *task.Task {
	// 排队中（queued）的任务在服务重启后同样没有执行者，按中断显示。
	if t == nil || t.Status != "running" && t.Status != "queued" || active {
		return t
	}
	t.Status = "interrupted"
	text := "本轮执行意外中断，未产生新的回复。已有节点结果和产出物仍保留，可以继续重试。"
	t.Events = append(t.Events, task.AutonomousEvent{
		Seq:  len(t.Events) + 1,
		Time: t.UpdatedAt,
		Kind: "interrupted",
		Text: text,
	})
	return t
}
func (s *Service) listTasks(w http.ResponseWriter, r *http.Request) {
	summary := r.URL.Query().Get("view") == "summary"
	// 侧栏只要一行预览，按摘要读取就不必还原每个任务的整段对话。
	load := s.Store.ListTasks
	if summary {
		load = s.Store.ListTaskSummaries
	}
	tasks, err := load()
	if err != nil {
		writeLoadError(w, err)
		return
	}
	// 侧栏据此提示「等你批准」并发通知；待批准请求只在内存里，不写入任务文件。
	type taskListItem struct {
		task.Task
		PendingPermissions int `json:"pending_permissions,omitempty"`
		// PendingQuestions 是等用户回答的提问数（这一轮正在等的和没过时的离线提问，见 questions.go）。
		PendingQuestions int `json:"pending_questions,omitempty"`
		// WaitingMembers 是群下任务里正在等用户的成员名字（它们的子任务有提问或待批准），左栏和群页头据此写“谁在等你”。
		WaitingMembers []string `json:"waiting_members,omitempty"`
		// Members 是群下任务里每个派出去的项此刻的样子（谁、到第几步、在做哪一步）；AcceptedNow 表示这一版清单用户已验收；
		// Note 是补充的那一句：谁在问什么、停下的原因、做好时的最后一句。
		Members     []memberState `json:"members,omitempty"`
		AcceptedNow bool          `json:"accepted_now,omitempty"`
		Note        string        `json:"note,omitempty"`
	}
	items := make([]taskListItem, len(tasks))
	if summary {
		// 群下任务的成员状态和补充那一句要看完整摘要（最后一条记录、清单、产出）：在压成侧栏摘要之前算，
		// 子任务的摘要这次列表里已经有，按 id 索引，不再逐个读盘。
		byID := map[string]*task.Task{}
		for i := range tasks {
			byID[tasks[i].ID] = &tasks[i]
		}
		owners := map[string]speaker{}
		for i := range tasks {
			if tasks[i].GroupID == "" || tasks[i].Mode == task.TaskModeChat || tasks[i].Parent != nil {
				continue
			}
			items[i].WaitingMembers = s.waitingMembers(tasks[i].ID)
			items[i].Members = s.memberStates(&tasks[i], byID)
			items[i].AcceptedNow = taskAccepted(&tasks[i])
			owner, ok := owners[tasks[i].GroupID]
			if !ok {
				owner = speaker{Name: "主助手", Glyph: "主", Color: "c1"}
				if g, err := s.team().LoadGroup(tasks[i].GroupID); err == nil {
					owner = s.ownerSpeaker(g)
				}
				owners[tasks[i].GroupID] = owner
			}
			if !items[i].AcceptedNow {
				items[i].Note = s.groupTaskNote(&tasks[i], owner)
			}
		}
	}
	for i := range tasks {
		interrupted := interruptedTaskProjection(&tasks[i], s.taskActive(tasks[i].ID))
		if summary {
			tasks[i] = taskSummary(*interrupted)
			continue
		}
		tasks[i] = task.TaskProjection(interrupted)
	}
	if !summary {
		writeJSON(w, 200, tasks)
		return
	}
	for i := range tasks {
		items[i].Task = tasks[i]
		if s.permissions != nil {
			items[i].PendingPermissions = len(s.permissions.list(tasks[i].ID))
		}
		items[i].PendingQuestions = s.userQuestions(&tasks[i])
	}
	writeJSON(w, 200, items)
}

// taskSummary 只保留侧栏需要的字段：标题、状态、置顶/归档、目录、时间和最后一条消息预览。
// 完整任务含全部事件、图片和文档，列表每秒轮询时不能整份下发。
func taskSummary(t task.Task) task.Task {
	summary := task.Task{ID: t.ID, Name: t.Name, Goal: clipRunes(t.Goal, 2000), Status: t.Status, Pinned: t.Pinned, Archived: t.Archived, Workspace: t.Workspace, Runtime: t.Runtime, Automation: t.Automation, Mode: t.Mode, GroupID: t.GroupID, Parent: t.Parent, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, Events: []task.AutonomousEvent{}, Plan: []task.MilestoneUpdate{}}
	if t.GroupID != "" && t.Mode != task.TaskModeChat {
		// 群下任务：左栏写“在做 · 2/3”、任务卡写“5 项 · 谁参与”，只带每项的名字、状态和派给谁。
		for _, node := range t.Plan {
			item := task.MilestoneUpdate{ID: node.ID, Name: node.Name, Title: node.Title, Status: node.Status}
			if node.Delegate != nil {
				item.Delegate = &task.DelegateRequest{Role: node.Delegate.Role}
			}
			summary.Plan = append(summary.Plan, item)
		}
		summary.Phase = t.PlanState()
		// 产出要投影过才有状态（文件在不在、链接有没有），任务卡上的“结果 N”按投影后的数。
		// 群页卡片上的「结果」直接打开文件，要带上归档记录才能预览。
		projected := task.TaskProjection(&t)
		summary.Outputs, summary.Artifacts = projected.Outputs, projected.Artifacts
	}
	for i := len(t.Events) - 1; i >= 0; i-- {
		if event := t.Events[i]; event.Text != "" {
			summary.Events = append(summary.Events, task.AutonomousEvent{Seq: event.Seq, Time: event.Time, Kind: event.Kind, Text: clipRunes(event.Text, 400), Origin: event.Origin})
			break
		}
	}
	return summary
}

func clipRunes(value string, limit int) string {
	if utf8.RuneCountInString(value) <= limit {
		return value
	}
	return string([]rune(value)[:limit])
}

// getTask 支持增量刷新：界面带上已有记录条数 since_seq 和计划版本 plan_revision，
// 只取新增记录。计划变化会改变旧记录的成果归属，此时退回整份下发。
// events_total 为 0 表示本次结果不能用于续取，界面下次应重新整份拉取。
func (s *Service) getTask(w http.ResponseWriter, r *http.Request) {
	skip := 0
	if value, err := strconv.Atoi(r.URL.Query().Get("since_seq")); err == nil && value > 0 {
		skip = value
	}
	t, total, err := s.Store.LoadTaskFrom(r.PathValue("id"), skip)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	// 界面手里的记录比日志还多：日志被改短过（群下任务删除时清掉了群聊里它的那段），这次整份重发。
	if skip > total {
		if t, total, err = s.Store.LoadTaskFrom(t.ID, 0); err != nil {
			writeLoadError(w, err)
			return
		}
		skip = 0
	}
	active := s.taskActive(t.ID)
	revision := task.TaskPlanRevision(t)
	// 中断提示是投影时合成的记录，序号依赖完整对话，不能与增量混用。
	synthetic := (t.Status == "running" || t.Status == "queued") && !active
	if skip > 0 && (synthetic || r.URL.Query().Get("plan_revision") != revision) {
		if t, total, err = s.Store.LoadTaskFrom(t.ID, 0); err != nil {
			writeLoadError(w, err)
			return
		}
		skip, revision = 0, task.TaskPlanRevision(t)
	}
	if synthetic {
		total = 0
	}
	t = interruptedTaskProjection(t, active)
	w.Header().Set("ETag", task.TaskDocumentRevision(t.Document))
	projected := s.projectDelegations(task.TaskProjection(t))
	from := skip
	if skip == 0 && trustedMobileRequest(r) {
		projected.Events, from = mobileTail(projected.Events)
	}
	writeJSON(w, 200, map[string]any{"task": projected, "active": active, "queued": s.queuedMessages(t.ID), "questions": s.questionList(t.ID), "inbox": s.inbox(t), "topics": s.topics(t), "events_from": from, "events_total": total, "plan_revision": revision})
}
func (s *Service) saveTaskDocument(w http.ResponseWriter, r *http.Request) {
	t, err := s.Store.LoadTask(r.PathValue("id"))
	if err != nil {
		writeLoadError(w, err)
		return
	}
	if t.Workspace != nil && !workspaceAllowed(w, r) {
		return
	}
	var document json.RawMessage
	if err = decodeChatJSON(r, &document); err != nil {
		writeError(w, 400, err)
		return
	}
	if s.taskActive(t.ID) {
		writeError(w, http.StatusConflict, errors.New("task is running; document writes belong to the agent"))
		return
	}
	if r.Header.Get("If-Match") == "" {
		writeError(w, http.StatusPreconditionRequired, errors.New("If-Match document revision is required"))
		return
	}
	// 与执行入口共享跨实例租约，避免检查 active 后模型开始写入文档。
	unlock, err := storage.LockRecord(s.Store.Root, "tasks", t.ID, true)
	if err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	defer unlock()
	t, err = s.Store.SaveTaskDocumentVersion(t.ID, document, r.Header.Get("If-Match"))
	if errors.Is(err, task.ErrTaskDocumentConflict) {
		writeError(w, http.StatusPreconditionFailed, err)
		return
	}
	if err != nil {
		writeError(w, 400, err)
		return
	}
	w.Header().Set("ETag", task.TaskDocumentRevision(t.Document))
	writeJSON(w, 200, map[string]any{"task": task.TaskProjection(t), "active": s.taskActive(t.ID)})
}

func (s *Service) createTask(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Runtime        *string `json:"runtime,omitempty"`
		Model          string  `json:"model,omitempty"`
		Effort         string  `json:"effort,omitempty"`
		PermissionMode string  `json:"permission_mode,omitempty"`
		WorkspaceID    string  `json:"workspace_id,omitempty"`
		// Device 是执行位置：空值在 Milo 服务所在的机器上执行，否则在该设备上执行（推理仍在服务端）。
		Device string             `json:"device,omitempty"`
		Goal   string             `json:"goal"`
		Images []runner.ChatImage `json:"images,omitempty"`
		Files  []task.ChatFile    `json:"files,omitempty"`
		Refs   messageRefs        `json:"refs,omitempty"`
	}
	if err := decodeChatJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	if strings.TrimSpace(input.Goal) == "" && len(input.Files) > 0 {
		names := make([]string, 0, len(input.Files))
		for _, file := range input.Files {
			names = append(names, file.Name)
		}
		input.Goal = "查看上传的附件：" + strings.Join(names, "、")
	}
	if strings.TrimSpace(input.Goal) == "" {
		writeError(w, 400, errors.New("task goal is required"))
		return
	}
	if !runner.ValidEffort(input.Effort) {
		writeError(w, 400, errors.New("invalid effort level"))
		return
	}
	if input.PermissionMode == "" {
		input.PermissionMode = task.DefaultTaskPermissionMode
	}
	if !task.ValidTaskPermissionMode(input.PermissionMode) {
		writeError(w, 400, errors.New("invalid task permission mode"))
		return
	}
	if !runner.ValidTaskModel(strings.TrimSpace(input.Model)) {
		writeError(w, 400, errors.New("invalid task model"))
		return
	}
	if err := runner.ValidateChatImages(input.Images); err != nil {
		writeError(w, 400, err)
		return
	}
	if err := s.Store.ValidateChatFiles(input.Files); err != nil {
		writeError(w, 400, err)
		return
	}
	runtimeID := task.LegacyTaskRuntime
	if input.Runtime != nil {
		runtimeID = *input.Runtime
	}
	// 推理服务的模型不区分运行时，由客户端决定用哪个本地引擎驱动。
	runtimeID = runner.TaskRuntimeFor(runtimeID, strings.TrimSpace(input.Model))
	if err := runner.CheckRuntimeModel(runtimeID, strings.TrimSpace(input.Model)); err != nil {
		writeError(w, 400, err)
		return
	}
	if _, err := s.taskProviders(r.Context()).Resolve(runtimeID); err != nil {
		writeError(w, 400, task.LocalizeError(err, runner.ResolveLocale(r.Header.Get("Accept-Language"))))
		return
	}
	if input.PermissionMode == "full" && !task.SupportsFullAccess(runtimeID) {
		writeError(w, 400, errors.New("full access is only supported by the Codex, DeepSeek and Grok runtimes"))
		return
	}
	if err := s.validateLocation(input.Device, runtimeID); err != nil {
		writeError(w, 400, err)
		return
	}
	if input.WorkspaceID != "" && !workspaceAllowed(w, r) {
		return
	}
	workspace, err := s.Store.ResolveTaskWorkspace(input.WorkspaceID)
	if err != nil {
		writeError(w, 400, err)
		return
	}
	if workspace != nil {
		if workspace.Device != input.Device {
			writeError(w, 400, errors.New("所选工作空间不在这个执行位置上，请重新选择工作空间"))
			return
		}
		workspace, err = s.Store.RegisterTaskWorkspace(workspace.Device, workspace.Name, workspace.Path, false)
		if err != nil {
			writeError(w, 400, err)
			return
		}
	} else if input.Device != "" {
		// 在设备上执行又没选目录：在设备上为任务新建独立目录。
		workspace = &task.TaskWorkspace{Device: input.Device, Managed: true}
	}
	refSkills, err := resolveMessageRefs(input.Refs)
	if err != nil {
		writeError(w, 400, err)
		return
	}
	t, err := s.Store.CreateTaskInWorkspace(input.Goal, runtimeID, workspace)
	if err != nil {
		writeError(w, 500, err)
		return
	}
	t.PermissionMode = input.PermissionMode
	t.Model = strings.TrimSpace(input.Model)
	t.Effort = input.Effort
	if err = s.Store.InitializeTaskChecks(t); err != nil {
		writeError(w, 500, err)
		return
	}
	if err = s.Store.SaveTask(t); err != nil {
		writeError(w, 500, err)
		return
	}
	if err = s.startTaskWithEvent(r, t.ID, input.Goal+refsNote(refSkills), input.Images, input.Files, "user", nil); err != nil {
		// 首轮没能启动就撤销刚建的任务，避免用户重试时留下一串重复的空任务。
		if unlock, lockErr := storage.LockRecord(s.Store.Root, "tasks", t.ID, true); lockErr == nil {
			_ = storage.RemoveOwnedRecord(s.Store.Root, "tasks", t.ID)
			unlock()
		}
		writeError(w, startErrorStatus(err), err)
		return
	}
	// 兜底：第一个任务起来了也记引导完成；界面通常在运行时就绪时已经写过（见 onboarding_settings.go）。
	s.completeOnboarding(runtimeID)
	// 返回独立副本，而不是工作进程的可变状态。
	t, err = s.Store.LoadTask(t.ID)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"task": task.TaskProjection(t), "active": s.taskActive(t.ID)})
}

func (s *Service) taskMessage(w http.ResponseWriter, r *http.Request) {
	var input struct {
		WorkspaceID *string            `json:"workspace_id,omitempty"`
		Runtime     *string            `json:"runtime,omitempty"`
		Message     string             `json:"message"`
		Images      []runner.ChatImage `json:"images,omitempty"`
		Files       []task.ChatFile    `json:"files,omitempty"`
		// Origin 标记 Milo 代用户发出的续跑指令（例如授权完成后继续），界面显示成系统提示而不是用户消息。
		Origin *task.EventOrigin `json:"origin,omitempty"`
		Refs   messageRefs       `json:"refs,omitempty"`
	}
	if err := decodeChatJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	if input.Origin != nil {
		title := strings.TrimSpace(input.Origin.Title)
		if input.Origin.Kind != "system" || title == "" || utf8.RuneCountInString(title) > 80 {
			writeError(w, 400, errors.New("invalid message origin"))
			return
		}
		input.Origin = &task.EventOrigin{Kind: "system", Title: title}
	}
	if input.WorkspaceID != nil {
		writeError(w, 409, errors.New("任务工作空间在创建后固定；请新建任务以切换目录"))
		return
	}
	if strings.TrimSpace(input.Message) == "" && len(input.Images) == 0 && len(input.Files) == 0 {
		writeError(w, 400, errors.New("message is required"))
		return
	}
	if err := runner.ValidateChatImages(input.Images); err != nil {
		writeError(w, 400, err)
		return
	}
	if err := s.Store.ValidateChatFiles(input.Files); err != nil {
		writeError(w, 400, err)
		return
	}
	if input.Runtime != nil {
		t, err := s.Store.LoadTask(r.PathValue("id"))
		if err != nil {
			writeLoadError(w, err)
			return
		}
		if *input.Runtime != t.EffectiveRuntime() {
			writeError(w, 409, errors.New("消息里的运行时和任务当前的运行时不一致，请刷新后重试；切换运行时请在模型菜单里选择"))
			return
		}
	}
	if len(input.Refs.Skills) > 0 {
		skills, err := resolveMessageRefs(input.Refs)
		if err != nil {
			writeError(w, 400, err)
			return
		}
		input.Message += refsNote(skills)
	}
	// 执行中插话直接送进正在进行的这一轮；送不进去（运行器不支持、这一轮刚好结束）就排队到这一轮结束。
	// 附件在送出前就移入任务目录；任务恰好结束时沿用已移入的附件开新一轮。
	var attached []task.ChatFile
	if len(input.Files) > 0 && s.taskActive(r.PathValue("id")) {
		t, err := s.Store.LoadTask(r.PathValue("id"))
		if err != nil {
			writeLoadError(w, err)
			return
		}
		if t.Workspace != nil && !workspaceAllowed(w, r) {
			return
		}
		if attached, err = s.Store.AttachChatFiles(t, input.Files); err != nil {
			writeError(w, 400, err)
			return
		}
		input.Files = nil
	}
	if s.taskActive(r.PathValue("id")) && s.steerTask(r.PathValue("id"), task.AutonomousEvent{Kind: "user", Text: input.Message, Images: input.Images, Files: attached, Origin: input.Origin}, nil) == nil {
		writeJSON(w, 202, map[string]bool{"started": false, "steered": true})
		return
	}
	if s.queueTaskMessage(r.PathValue("id"), input.Message, input.Images, attached, input.Origin) {
		writeJSON(w, 202, map[string]bool{"started": false, "queued": true})
		return
	}
	// 新的用户轮次可以恢复会话。
	// 历史拒绝保留为审计证据，而不是永久封禁；实际授权仍由运行时决定。
	event := &task.AutonomousEvent{Kind: "user", Text: input.Message, Images: input.Images, Files: attached, Origin: input.Origin}
	if err := s.startTaskRun(r, r.PathValue("id"), event, s.attachFiles(event, input.Files, nil)); err != nil {
		writeError(w, startErrorStatus(err), err)
		return
	}
	writeJSON(w, 202, map[string]bool{"started": true})
}

var errWorkspaceRequestNotLocal = errors.New("工作空间任务仅允许本机同源请求执行")

// startErrorStatus 区分“任务忙”与其他启动失败，避免把任务不存在、来源不合法都报成 409。
func startErrorStatus(err error) int {
	switch {
	case errors.Is(err, storage.ErrBusy):
		return http.StatusConflict
	case errors.Is(err, os.ErrNotExist):
		return http.StatusNotFound
	case errors.Is(err, errWorkspaceRequestNotLocal):
		return http.StatusForbidden
	}
	return http.StatusConflict
}

// attachFiles 在执行租约内把暂存附件移入任务目录并记到事件上，再执行后续准备。
func (s *Service) attachFiles(event *task.AutonomousEvent, files []task.ChatFile, next func(*task.Task) error) func(*task.Task) error {
	if len(files) == 0 {
		return next
	}
	return func(t *task.Task) error {
		attached, err := s.Store.AttachChatFiles(t, files)
		event.Files = append(event.Files, attached...)
		if err != nil {
			return err
		}
		if next != nil {
			return next(t)
		}
		return nil
	}
}

// startScheduledTask 在执行租约内调用 prepare 更新定时计划并生成本次消息，与回合开始一起落盘，不覆盖并发写入。
func (s *Service) startScheduledTask(r *http.Request, id string, prepare func(*task.Task) (string, error)) error {
	return s.startTaskWithEvent(r, id, "", nil, nil, "scheduled", prepare)
}

// startTaskWithEvent 记录用户或定时消息并开始一轮执行。
// prepare 在执行租约内生成定时消息，与回合开始一起落盘。
func (s *Service) startTaskWithEvent(r *http.Request, id, message string, images []runner.ChatImage, files []task.ChatFile, eventKind string, prepare func(*task.Task) (string, error)) error {
	event := &task.AutonomousEvent{Kind: eventKind, Text: message, Images: images}
	return s.startTaskRun(r, id, event, s.attachFiles(event, files, func(t *task.Task) error {
		if prepare == nil {
			return nil
		}
		text, err := prepare(t)
		event.Text = text
		return err
	}))
}

func (s *Service) startTask(r *http.Request, id, message string, images []runner.ChatImage) error {
	return s.startTaskWithEvent(r, id, message, images, nil, "user", nil)
}

func (s *Service) taskArtifact(w http.ResponseWriter, r *http.Request) {
	artifact, content, size, err := s.Store.OpenTaskArtifact(r.PathValue("id"), r.PathValue("artifactID"))
	if errors.Is(err, task.ErrArtifactChanged) {
		writeError(w, http.StatusGone, err)
		return
	}
	if err != nil {
		writeLoadError(w, err)
		return
	}
	defer content.Close()
	// 只有不含脚本能力的位图按真实类型返回，供 <img> 预览；其余（含 SVG、HTML）一律当纯文本，不在本站执行。
	contentType := imageContentType(artifact.Name)
	if contentType == "" {
		contentType = "text/plain; charset=utf-8"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Cache-Control", "no-store")
	disposition := "inline"
	if r.URL.Query().Get("download") == "1" || artifact.Linked {
		disposition = "attachment"
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": filepath.Base(artifact.Name)}))
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, content)
}

// imageContentType 返回能在 <img> 里直接预览的位图类型；其他扩展名（含 SVG）返回空。
func imageContentType(name string) string {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return ""
}

// webAssetFile 判断是不是网页会引用的样式、脚本、矢量图、图标和字体：网页预览要把它们嵌进隔离框。
func webAssetFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".css", ".js", ".mjs", ".svg", ".avif", ".ico", ".woff", ".woff2", ".ttf", ".otf":
		return true
	}
	return false
}

// taskFilePreviewLimit 是过程里图片预览的大小上限；更大的图让用户用本机应用打开。
const taskFilePreviewLimit = 16 << 20

// taskFile 把任务工作目录内的图片（过程里读过的、文档引用的）和网页引用的样式、脚本、字体交给界面预览。
// 路径相对工作目录或是工作目录内的绝对路径（?path=）；其他类型、跳出工作目录、太大或不存在都不返回内容。
// 位图按真实类型返回；其余一律当纯文本，不在本站执行，由界面嵌进隔离的预览框。
func (s *Service) taskFile(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("path")
	contentType := imageContentType(name)
	if contentType == "" && webAssetFile(name) {
		contentType = "text/plain; charset=utf-8"
	}
	if contentType == "" {
		writeError(w, http.StatusUnsupportedMediaType, errors.New("only images and web page assets can be previewed"))
		return
	}
	content, size, err := s.Store.OpenTaskFile(r.PathValue("id"), name, taskFilePreviewLimit)
	switch {
	case errors.Is(err, task.ErrFileOutsideWorkspace):
		writeError(w, http.StatusForbidden, err)
		return
	case errors.Is(err, task.ErrFileTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, err)
		return
	case errors.Is(err, os.ErrNotExist):
		writeError(w, http.StatusNotFound, err)
		return
	case err != nil:
		writeLoadError(w, err)
		return
	}
	defer content.Close()
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("inline", map[string]string{"filename": filepath.Base(name)}))
	w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, content)
}

func (s *Service) stopTask(w http.ResponseWriter, r *http.Request) {
	if _, err := s.Store.LoadTask(r.PathValue("id")); err != nil {
		writeLoadError(w, err)
		return
	}
	s.stopChildren(r.PathValue("id"))
	r.SetPathValue("id", "task:"+r.PathValue("id"))
	s.stopConversation(w, r)
}

// 除仅更新名称元数据外，管理操作共享执行租约，保护活跃轮次。
// 复制任务会启动新会话。
func (s *Service) manageTask(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Action         string   `json:"action"`
		Name           string   `json:"name"`
		NodeIDs        []string `json:"node_ids,omitempty"`
		PermissionMode string   `json:"permission_mode,omitempty"`
		Model          *string  `json:"model,omitempty"`
		// Runtime 随 set_model：和任务当前运行时不同时，在两轮之间切换运行时（见 task.Store.SwitchTaskRuntime）。
		Runtime *string `json:"runtime,omitempty"`
		// Effort 随 set_effort 设置思考强度，也可以随 set_model 一起改（新模型不支持原来的强度时清空）。
		Effort  *string `json:"effort,omitempty"`
		CheckID string  `json:"check_id,omitempty"`
		// ItemID 随 dismiss_item / restore_item：要关掉或恢复的清单项。
		ItemID string `json:"item_id,omitempty"`
		Status string `json:"status,omitempty"`
		Note   string `json:"note,omitempty"`
		// ArtifactID 随 delete_version：要删的交付物旧版本。
		ArtifactID string `json:"artifact_id,omitempty"`
	}
	if err := decodeChatJSON(r, &input); err != nil {
		writeError(w, 400, err)
		return
	}
	id := r.PathValue("id")
	if chatOnlyActions[input.Action] {
		if t, err := s.Store.LoadTask(id); err == nil && t.ChatOnly() {
			writeError(w, http.StatusConflict, errChatOnlyTask)
			return
		}
	}
	// 确认计划与继续执行需要和执行登记原子衔接，由执行入口自己取得租约。
	if input.Action == "approve_plan" {
		s.confirmPlan(w, r, id)
		return
	}
	if input.Action == "resume" {
		s.resumeTask(w, r, id)
		return
	}
	if input.Action == "rename" {
		t, err := s.Store.RenameTask(id, input.Name)
		if err != nil {
			if errors.Is(err, task.ErrTaskName) {
				writeError(w, http.StatusBadRequest, err)
			} else if errors.Is(err, os.ErrNotExist) {
				writeError(w, http.StatusNotFound, err)
			} else {
				writeError(w, http.StatusInternalServerError, err)
			}
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task.TaskProjection(t), "active": s.taskActive(id)})
		return
	}
	// 群下的任务正在跑也能删：先停下它和派给成员的子任务，再往下取锁。
	stopped := false
	if input.Action == "delete" {
		if t, loadErr := s.Store.LoadTask(id); loadErr == nil && t.GroupID != "" && !t.ChatOnly() && t.Parent == nil {
			s.stopTaskTree(id)
			stopped = true
		}
	}
	unlock, err := storage.LockRecord(s.Store.Root, "tasks", id, true)
	// 刚停下的那一轮还在收尾（交代、灰字）时锁还没放：等它几秒，不把「正在更新」抛给用户。
	for attempt := 0; stopped && errors.Is(err, storage.ErrBusy) && attempt < 25; attempt++ {
		time.Sleep(200 * time.Millisecond)
		s.stopTaskTree(id)
		unlock, err = storage.LockRecord(s.Store.Root, "tasks", id, true)
	}
	if errors.Is(err, storage.ErrBusy) && (input.Action == "dismiss_item" || input.Action == "restore_item") && s.taskActive(id) {
		// 执行中也能关：只改工作区里的 task.json，由运行中的轮询采纳，和 Agent 自己更新进度走同一条路。
		t, loadErr := s.Store.LoadTask(id)
		if loadErr != nil {
			writeLoadError(w, loadErr)
			return
		}
		if loadErr = s.changeItem(t, input.Action, input.ItemID); loadErr != nil {
			writeItemError(w, loadErr)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"task": task.TaskProjection(t), "active": true})
		return
	}
	if err != nil {
		code, status := "task_unavailable", http.StatusInternalServerError
		message := "Task is unavailable. Refresh and try again."
		zh := runner.ResolveLocale(r.Header.Get("Accept-Language")) == "zh-CN"
		if zh {
			message = "任务暂不可用，请刷新后重试。"
		}
		if errors.Is(err, storage.ErrBusy) {
			code, status = "task_busy", http.StatusConflict
			message = "Task is running or being updated. Wait for it to finish, or stop execution before trying again."
			if zh {
				message = "任务正在执行或更新，暂时无法修改。请等待完成，或停止执行后重试。"
			}
		} else if errors.Is(err, os.ErrNotExist) {
			code, status = "task_not_found", http.StatusNotFound
			message = "Task no longer exists. Refresh the task list."
			if zh {
				message = "任务已不存在，请刷新任务列表。"
			}
		}
		writeJSON(w, status, map[string]string{"error": message, "code": code})
		return
	}
	defer unlock()
	t, err := s.Store.LoadTask(id)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			message := "Task no longer exists. Refresh the task list."
			if runner.ResolveLocale(r.Header.Get("Accept-Language")) == "zh-CN" {
				message = "任务已不存在，请刷新任务列表。"
			}
			writeJSON(w, http.StatusNotFound, map[string]string{"error": message, "code": "task_not_found"})
		} else {
			writeLoadError(w, err)
		}
		return
	}
	switch input.Action {
	case "pin":
		t.Pinned = !t.Pinned
	case "archive":
		t.Archived = true
	case "restore":
		t.Archived = false
	case "set_check":
		if err = s.Store.SetTaskCheck(t, input.CheckID, input.Status, input.Note); err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, task.ErrUnknownCheck) {
				status = http.StatusNotFound
			}
			writeError(w, status, err)
			return
		}
	case "dismiss_item", "restore_item":
		if err = s.changeItem(t, input.Action, input.ItemID); err != nil {
			writeItemError(w, err)
			return
		}
	case "accept":
		// 群里验收通过：这一版清单记为已验收，任务从任务板和话题预览里消失；话题里记一条“通过”。
		if err = s.acceptGroupTask(t); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		go s.noteTopic(t.GroupID, task.AutonomousEvent{Kind: "accept", Text: "通过", Origin: &task.EventOrigin{Kind: "task", ID: t.ID, Title: taskTitle(t), Topic: t.ID}})
	case "dismiss_new_task":
		if err = s.Store.DismissNewTask(t); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	case "start_new_task":
		s.startSuggestedTask(w, r, t)
		return
	case "delete_workflow":
		if err = s.Store.RemoveTaskWorkflow(t, input.NodeIDs); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				writeError(w, http.StatusNotFound, errors.New("workflow nodes no longer exist"))
			} else {
				writeError(w, http.StatusBadRequest, err)
			}
			return
		}
	case "set_model":
		if input.Model == nil || !runner.ValidTaskModel(*input.Model) {
			writeError(w, http.StatusBadRequest, errors.New("invalid task model"))
			return
		}
		if input.Effort != nil && !runner.ValidEffort(*input.Effort) {
			writeError(w, http.StatusBadRequest, errors.New("invalid effort level"))
			return
		}
		model := strings.TrimSpace(*input.Model)
		// 换到另一个运行时（包括本机运行时和推理服务之间）：原生会话属于各自的运行时，
		// 所以切换时暂存当前会话，新运行时从自己的会话开始（或续接它之前的会话），由 Milo 补上它没参与的对话。
		// 执行中拿不到任务锁，走不到这里，所以不会在一轮进行时切换。
		target := t.EffectiveRuntime()
		if input.Runtime != nil && strings.TrimSpace(*input.Runtime) != "" {
			target = strings.TrimSpace(*input.Runtime)
		}
		target = runner.TaskRuntimeFor(target, model)
		if err := runner.CheckRuntimeModel(target, model); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if target != t.EffectiveRuntime() {
			if _, err := s.taskProviders(r.Context()).Resolve(target); err != nil {
				writeError(w, http.StatusBadRequest, task.LocalizeError(err, runner.ResolveLocale(r.Header.Get("Accept-Language"))))
				return
			}
			device := ""
			if t.Workspace != nil {
				device = t.Workspace.Device
			}
			if err := s.validateLocation(device, target); err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
			effort := ""
			if input.Effort != nil {
				effort = *input.Effort
			}
			if err := s.Store.SwitchTaskRuntime(t, target, model, effort); err != nil {
				writeError(w, http.StatusInternalServerError, err)
				return
			}
			break
		}
		t.Model = model
		if input.Effort != nil {
			t.Effort = *input.Effort
		}
	case "set_effort":
		if input.Effort == nil || !runner.ValidEffort(*input.Effort) {
			writeError(w, http.StatusBadRequest, errors.New("invalid effort level"))
			return
		}
		t.Effort = *input.Effort
	case "set_permission_mode":
		if !task.ValidTaskPermissionMode(input.PermissionMode) {
			writeError(w, http.StatusBadRequest, errors.New("invalid task permission mode"))
			return
		}
		if input.PermissionMode == "full" && !task.SupportsFullAccess(t.EffectiveRuntime()) {
			writeError(w, http.StatusBadRequest, errors.New("full access is only supported by the Codex, DeepSeek and Grok runtimes"))
			return
		}
		t.PermissionMode = input.PermissionMode
	case "delete":
		name := t.Name
		if name == "" {
			name = t.Goal
		}
		if input.Name != name {
			writeError(w, 400, errors.New("confirmation name does not match task"))
			return
		}
		// 派给成员的子任务一起删，不留没有归属的任务。
		children := s.childTaskIDs(id)
		if err = s.removeTaskRecords(children); err != nil {
			writeError(w, 500, err)
			return
		}
		// 刚收尾的那一轮可能还在往目录里写，和子任务一样隔一会儿重试。
		if err = s.removeTaskRecords([]string{id}); err != nil {
			writeError(w, 500, err)
			return
		}
		s.pruneGroupTopic(t)
		writeJSON(w, 200, map[string]any{"deleted": true, "children": len(children)})
		return
	case "delete_version":
		removed, err := t.DeleteOutputVersion(input.ArtifactID)
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, task.ErrVersionNotFound) {
				status = http.StatusNotFound
			}
			writeError(w, status, err)
			return
		}
		if err = s.Store.SaveTask(t); err != nil {
			writeError(w, 500, err)
			return
		}
		s.Store.PruneArtifactFiles(t, removed)
		writeJSON(w, 200, map[string]any{"task": task.TaskProjection(t), "active": false})
		return
	case "duplicate":
		copy, e := s.Store.CreateTaskInWorkspace(t.Goal, t.EffectiveRuntime(), t.Workspace)
		if e != nil {
			writeError(w, 500, e)
			return
		}
		copy.PermissionMode = t.EffectivePermissionMode()
		copy.Model = t.Model
		// 仅复制参考和对话，不复制运行时会话、待处理批准、工具证据或原任务拥有的产物路径。
		//
		copy.Name = t.Name
		if err = s.Store.InitializeTaskChecks(copy); err != nil {
			writeError(w, 500, err)
			return
		}
		for _, event := range t.Events {
			if event.Kind == "user" || event.Kind == "proposal" && event.Text != "" {
				copy.Events = append(copy.Events, task.AutonomousEvent{Seq: len(copy.Events) + 1, Time: event.Time, Kind: event.Kind, Text: event.Text, Images: event.Images, Files: event.Files})
			}
		}
		t = copy
	default:
		writeError(w, 400, errors.New("unknown task action"))
		return
	}
	if err = s.Store.SaveTask(t); err != nil {
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"task": task.TaskProjection(t), "active": false})
}

// changeItem 关掉或恢复一个清单项。
func (s *Service) changeItem(t *task.Task, action, itemID string) error {
	if action == "restore_item" {
		return s.Store.RestoreItem(t, itemID)
	}
	return s.Store.DismissItem(t, itemID)
}

func writeItemError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	if errors.Is(err, task.ErrUnknownItem) {
		status = http.StatusNotFound
	} else if errors.Is(err, task.ErrItemNotPending) {
		status = http.StatusConflict
	}
	writeError(w, status, err)
}

// uploadChatFile 暂存对话附件（multipart 字段 file），返回供下一条消息引用的 ID。
func (s *Service) uploadChatFile(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, task.MaxChatFileBytes+1<<20)
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, 400, err)
		return
	}
	for {
		part, err := reader.NextPart()
		if err != nil {
			writeError(w, 400, errors.New("缺少上传文件"))
			return
		}
		if part.FormName() != "file" || part.FileName() == "" {
			part.Close()
			continue
		}
		file, err := s.Store.StageChatUpload(part.FileName(), part.Header.Get("Content-Type"), part)
		part.Close()
		if err != nil {
			writeError(w, 400, err)
			return
		}
		writeJSON(w, 201, file)
		return
	}
}
