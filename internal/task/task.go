package task

// 任务是独立持久化的对话，不依赖目录流程或旧版运行；
// 唯一复用的边界是智能体运行器。
import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/runner"
)

type TaskReferenceNode struct {
	ID                 string   `json:"id"`
	Title              string   `json:"title"`
	Objective          string   `json:"objective"`
	Deliverable        string   `json:"deliverable"`
	ReferenceMaterials string   `json:"reference_materials,omitempty"`
	Criteria           string   `json:"criteria"`
	DependsOn          []string `json:"depends_on,omitempty"`
	// Owner 为 user 时由用户完成；RequiresApproval 表示执行前要用户授权。两者由 Milo 调度时强制执行。
	Owner            string `json:"owner,omitempty"`
	RequiresApproval bool   `json:"requires_approval,omitempty"`
	// Skipped 只出现在写给 Agent 的参考文件里：用户已确认跳过这个环节，不要再安排或询问。
	Skipped bool `json:"skipped,omitempty"`
}

type UncoveredStep struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}
type TaskReferenceEdge struct {
	From string `json:"from"`
	To   string `json:"to"`
	On   string `json:"on"`
}
type TaskFlowReference struct {
	// 只保留环节（Nodes）；旧快照里的交付物、检查和经验读取时直接忽略。
	Readme                 string                       `json:"readme,omitempty"`
	Dependencies           flow.FlowDependencies        `json:"dependencies,omitempty"`
	DeliverableDescription string                       `json:"deliverable_description,omitempty"`
	Summary                string                       `json:"summary,omitempty"`
	Objective              string                       `json:"objective,omitempty"`
	NodePositions          map[string]flow.NodePosition `json:"node_positions,omitempty"`
	Nodes                  []TaskReferenceNode          `json:"nodes,omitempty"`
	Edges                  []TaskReferenceEdge          `json:"edges,omitempty"`
	FlowID                 string                       `json:"flow_id"`
	Name                   string                       `json:"name"`
	Version                string                       `json:"version"`
	Guidance               string                       `json:"guidance,omitempty"` // 仅旧快照：新快照的环节在 Nodes 中
}

type TaskSchedule struct {
	ID          string    `json:"id"`
	NodeID      string    `json:"node_id"`
	NodeTitle   string    `json:"node_title"`
	IntervalMin int       `json:"interval_minutes"`
	DurationMin int       `json:"duration_minutes"`
	StartedAt   time.Time `json:"started_at"`
	NextRunAt   time.Time `json:"next_run_at"`
	EndsAt      time.Time `json:"ends_at"`
	State       string    `json:"state"`
	RunCount    int       `json:"run_count"`
}

type Task struct {
	// Mode 是任务创建时定下的模式：chat 只做对话；空值是成果模式（拆解计划、展示成果、参考 Flow），
	// 也是开关出现之前所有旧任务的模式。创建后不再随设置变化，避免同一会话中途换规则。
	Mode       string              `json:"mode,omitempty"`
	Schedules  []TaskSchedule      `json:"schedules,omitempty"`
	Automation *TaskAutomationLink `json:"automation,omitempty"`
	Outputs    []TaskOutput        `json:"outputs,omitempty"`
	Checks     []TaskCheck         `json:"checks,omitempty"`
	NewTask    *TaskSuggestion     `json:"new_task,omitempty"`
	// AuthRequired 来自任务文档，界面据此显示登录/授权卡片。
	AuthRequired *TaskAuthRequest `json:"auth_required,omitempty"`
	// FlowDraft 是用户点「沉淀为 Flow」后的起草进度（见 TaskFlowDraft），由 Milo 记录，不来自任务文档。
	FlowDraft *TaskFlowDraft `json:"flow_draft,omitempty"`
	// OutputIssues 记录最近一次发布时每个产出未能归档的原因，界面据此提示而不是静默丢弃。
	OutputIssues map[string]string `json:"output_issues,omitempty"`
	// PlanState 只在 API 投影中计算，不持久化。
	Phase           string               `json:"plan_state,omitempty"`
	Document        json.RawMessage      `json:"document,omitempty"`
	ContextDelivery *TaskContextDelivery `json:"context_delivery,omitempty"`
	// Context 是会话当前占用的上下文和模型窗口，界面据此显示用量；运行时每次模型调用后更新。
	Context   *TaskContextUsage `json:"context,omitempty"`
	Workspace *TaskWorkspace    `json:"workspace,omitempty"`
	Runtime   string            `json:"runtime,omitempty"`
	Model     string            `json:"model,omitempty"`
	// Effort 是思考强度（low、high、xhigh 等）；为空时沿用 CLI 自己的设置。
	Effort         string             `json:"effort,omitempty"`
	PermissionMode string             `json:"permission_mode,omitempty"`
	SessionRuntime string             `json:"session_runtime,omitempty"`
	Name           string             `json:"name,omitempty"`
	Pinned         bool               `json:"pinned,omitempty"`
	Archived       bool               `json:"archived,omitempty"`
	FlowReference  *TaskFlowReference `json:"flow_reference,omitempty"`
	// NodeApprovals 记录用户在界面上授权过的成果；存在任务记录里而不是任务文档，Agent 改不了。
	NodeApprovals map[string]bool `json:"node_approvals,omitempty"`
	// RuntimeSessions 是任务切换运行时后暂存的其他运行时的原生会话（见 SwitchTaskRuntime），不含当前会话。
	RuntimeSessions map[string]TaskRuntimeSession `json:"runtime_sessions,omitempty"`
	// runtimeSwitch 只在 SwitchTaskRuntime 保存切换的那一次为真，放行运行时的变更。
	runtimeSwitch bool
	// SkippedSteps 是用户确认跳过的参考环节；UncoveredSteps 只在投影里计算，列出还没安排成果也没确认跳过的环节。
	SkippedSteps   []string          `json:"skipped_steps,omitempty"`
	UncoveredSteps []UncoveredStep   `json:"uncovered_steps,omitempty"`
	Artifacts      []TaskArtifact    `json:"artifacts,omitempty"`
	ID             string            `json:"id"`
	Goal           string            `json:"goal"`
	Status         string            `json:"status"`
	Session        string            `json:"session"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	Events         []AutonomousEvent `json:"events"`
	Plan           []MilestoneUpdate `json:"plan"`
}

const DefaultTaskPermissionMode = "auto"

// TaskModeChat 是基础对话模式：不要求 Agent 维护计划和成果，不挂参考 Flow。
const TaskModeChat = "chat"

// ChatOnly 判断任务是否是基础对话模式。
func (t *Task) ChatOnly() bool { return t.Mode == TaskModeChat }

// SupportsFullAccess 判断运行时能否不设沙箱运行（权限模式 full）：Codex、DeepSeek（dsh）和 Grok 有这一档，Claude Code 没有。
func SupportsFullAccess(runtime string) bool {
	return runtime == "codex" || runtime == runner.DeepSeekRuntime || runtime == runner.GrokRuntime
}

func ValidTaskPermissionMode(mode string) bool {
	return mode == "ask" || mode == "auto" || mode == "full"
}

func (t *Task) EffectivePermissionMode() string {
	if ValidTaskPermissionMode(t.PermissionMode) {
		return t.PermissionMode
	}
	return DefaultTaskPermissionMode
}

func (f *Store) TaskDir(id string) (string, error) {
	if !flow.ValidID(id) {
		return "", errors.New("invalid task ID")
	}
	return filepath.Join(f.Root, "tasks", id), nil
}
func (f *Store) CreateTaskInWorkspace(goal, runtime string, workspace *TaskWorkspace) (*Task, error) {
	if strings.TrimSpace(runtime) == "" {
		return nil, errors.New("runtime is required")
	}
	goal = strings.TrimSpace(goal)
	if goal == "" {
		return nil, errors.New("task goal is required")
	}
	t := &Task{Workspace: workspace, Runtime: runtime, ID: f.NewID(), Goal: goal, Status: "idle", CreatedAt: f.Now().UTC(), UpdatedAt: f.Now().UTC(), Events: []AutonomousEvent{}, Plan: []MilestoneUpdate{}}
	if !f.OutcomesEnabled() {
		t.Mode = TaskModeChat
	}
	dir, err := f.TaskDir(t.ID)
	if err != nil {
		return nil, err
	}
	// 在设备上执行、没选工作目录的任务（包括复制这样的任务），每个任务在设备上新建自己的目录。
	if t.Workspace != nil && t.Workspace.Managed {
		if t.Workspace, err = f.newManagedWorkspace(t.Workspace.Device, t.ID); err != nil {
			return nil, err
		}
	}
	if err = os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return nil, err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return nil, err
	}
	if err = f.SaveTask(t); err != nil {
		return nil, err
	}
	if err = f.PrepareTaskFiles(t); err != nil {
		return nil, err
	}
	if err = f.SaveTask(t); err != nil {
		return nil, err
	}
	return t, nil
}

// taskRecord 把事件排除在任务元数据之外；事件保存在 events.jsonl，task.json 因此不随对话增长。
type taskRecord struct {
	*Task
	Events []AutonomousEvent `json:"events,omitempty"`
}

func marshalTaskMetadata(t *Task) ([]byte, error) {
	return json.Marshal(taskRecord{Task: t})
}

// loadTaskMetadata 只读任务元数据，不还原事件：保存前的不可变校验和文档合并都不需要历史对话。
func (f *Store) loadTaskMetadata(id string) (*Task, []byte, error) {
	dir, err := f.TaskDir(id)
	if err != nil {
		return nil, nil, err
	}
	data, err := os.ReadFile(filepath.Join(dir, "task.json"))
	if err != nil {
		return nil, nil, err
	}
	var t Task
	if err = json.Unmarshal(data, &t); err != nil {
		return nil, nil, err
	}
	return &t, data, nil
}

// prepareTaskSave 在已持锁的前提下合并磁盘上的任务文档并校验不可变字段，返回磁盘上的元数据原文。
func (f *Store) prepareTaskSave(t *Task) ([]byte, error) {
	return f.prepareTaskSaveWith(t, true)
}

// prepareTaskSaveWith 的 refresh 为假时不重读工作目录里的任务文档：执行中的观察者自己每 100ms
// 和每个生命周期事件都会读，写流式事件时再读一遍是重复的（文档在远程设备上时每次都是一次往返）。
// 磁盘记录里的文档与内存不同时仍会重读，合并顺序与以前一致。
func (f *Store) prepareTaskSaveWith(t *Task, refresh bool) ([]byte, error) {
	previous, loadErr := f.diskMetadata(t.ID)
	var raw []byte
	if loadErr == nil {
		raw = previous.raw
		if len(previous.document) > 0 && string(previous.document) != string(t.Document) {
			applyTaskDocument(t, previous.document)
			// 磁盘上的记录与内存不一致（例如观察者刚采纳了工作目录里的新文档）：照旧以工作目录为准重读一次。
			refresh = true
		}
		if (previous.workspace == nil) != (t.Workspace == nil) || previous.workspace != nil && *previous.workspace != *t.Workspace {
			return nil, errors.New("task workspace is immutable")
		}
		// 运行时只能经 SwitchTaskRuntime 在两轮之间切换；其他保存（例如切换前载入的旧副本）不能改动它。
		if !t.runtimeSwitch && (previous.runtime != t.Runtime || previous.sessionRuntime != "" && previous.sessionRuntime != t.SessionRuntime) {
			return nil, errors.New("task runtime changed; reload the task")
		}
	} else if !os.IsNotExist(loadErr) {
		return nil, loadErr
	}
	if t.SessionRuntime != "" && t.SessionRuntime != t.EffectiveRuntime() {
		return nil, errors.New("session runtime does not match task runtime")
	}
	if refresh {
		f.refreshTaskDocument(t)
	}
	return raw, nil
}

func (f *Store) writeTaskMetadata(t *Task) error {
	dir, err := f.TaskDir(t.ID)
	if err != nil {
		return err
	}
	// 产出副本存成单独的文件，task.json 只留摘要（见 task_artifact_store.go）。
	if err = f.externalizeArtifacts(t); err != nil {
		return err
	}
	data, err := marshalTaskMetadata(t)
	if err != nil {
		return err
	}
	if err = flow.SyncWrite(filepath.Join(dir, "task.json"), data, 0600); err != nil {
		return err
	}
	f.rememberMetadata(t.ID, t, data)
	f.changed(t.ID)
	return nil
}

func (f *Store) SaveTask(t *Task) error {
	// 对话模式的任务不挂参考 Flow：调用方无论从哪里带来参考（复制、自动化、新建时选的 Flow），这里统一去掉。
	if t.ChatOnly() {
		t.FlowReference = nil
	}
	unlock, err := flow.LockTaskStorage(f.Root, t.ID)
	if err != nil {
		return err
	}
	defer unlock()
	if _, err = f.prepareTaskSave(t); err != nil {
		return err
	}
	if err = f.syncTaskEvents(t); err != nil {
		return err
	}
	t.UpdatedAt = f.Now().UTC()
	return f.writeTaskMetadata(t)
}
func (f *Store) LoadTask(id string) (*Task, error) {
	t, _, err := f.LoadTaskFrom(id, 0)
	return t, err
}

// LoadTaskFrom 只还原第 skip 条之后的事件，并返回日志中的事件总数。
// 界面刷新据此只取新增记录，不必每次搬运整段对话。
func (f *Store) LoadTaskFrom(id string, skip int) (*Task, int, error) {
	t, err := f.loadTaskShell(id)
	if err != nil {
		return nil, 0, err
	}
	// 事件日志是现行来源；尚未迁移的旧任务沿用 task.json 里内嵌的事件。
	events, total, loggedAt, logged, err := f.readTaskEventsFrom(id, skip)
	if err != nil {
		return nil, 0, err
	}
	if logged {
		t.Events = events
		// 追加事件不再重写 task.json，最后活动时间以事件日志为准。
		if loggedAt.After(t.UpdatedAt) {
			t.UpdatedAt = loggedAt
		}
	} else {
		total = len(t.Events)
		if skip >= total {
			t.Events = nil
		} else if skip > 0 {
			t.Events = t.Events[skip:]
		}
	}
	if t.Events == nil {
		t.Events = []AutonomousEvent{}
	}
	if err = f.applyTaskName(t); err != nil {
		return nil, 0, err
	}
	f.refreshTaskDocument(t)
	return t, total, nil
}

// LoadTaskSummary 只读侧栏需要的内容：任务元数据和最后一条带正文的消息。
// 列表每秒刷新，不能为了一行预览还原每个任务的整段对话。
func (f *Store) LoadTaskSummary(id string) (*Task, error) {
	t, err := f.loadTaskShell(id)
	if err != nil {
		return nil, err
	}
	last, loggedAt, logged, err := f.lastTaskEventWithText(id)
	if err != nil {
		return nil, err
	}
	if logged {
		t.Events = []AutonomousEvent{}
		if last != nil {
			t.Events = append(t.Events, *last)
		}
		if loggedAt.After(t.UpdatedAt) {
			t.UpdatedAt = loggedAt
		}
	}
	if t.Events == nil {
		t.Events = []AutonomousEvent{}
	}
	if err = f.applyTaskName(t); err != nil {
		return nil, err
	}
	return t, nil
}

// loadTaskShell 读取任务元数据，事件由调用方按需补齐。
func (f *Store) loadTaskShell(id string) (*Task, error) {
	t, _, err := f.loadTaskMetadata(id)
	return t, err
}

// 名称有独立所有权，执行器保存旧快照不能覆盖用户刚改的名称。
func (f *Store) applyTaskName(t *Task) error {
	dir, err := f.TaskDir(t.ID)
	if err != nil {
		return err
	}
	metadata, err := os.ReadFile(filepath.Join(dir, "task-name.json"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var name taskNameMetadata
	if err = json.Unmarshal(metadata, &name); err != nil {
		return err
	}
	t.Name = name.Name
	if name.UpdatedAt.After(t.UpdatedAt) {
		t.UpdatedAt = name.UpdatedAt
	}
	return nil
}

// TaskPlanRevision 概括计划与成果归属。界面增量刷新时据此判断旧记录的归属是否需要重算。
func TaskPlanRevision(t *Task) string {
	return contextHash(struct {
		Plan   []MilestoneUpdate
		Checks []TaskCheck
	}{t.Plan, t.Checks})
}

const MaxTaskNameLength = 200

var ErrTaskName = errors.New("name is required and must not exceed 200 characters")

type taskNameMetadata struct {
	Name      string    `json:"name"`
	UpdatedAt time.Time `json:"updated_at"`
}

// RenameTask 只更新展示元数据，不获取或释放执行租约，也不保存任务快照。
func (f *Store) RenameTask(id, name string) (*Task, error) {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxTaskNameLength {
		return nil, ErrTaskName
	}
	unlock, err := flow.LockTaskStorage(f.Root, id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	task, err := f.LoadTask(id)
	if err != nil {
		return nil, err
	}
	updated := f.Now().UTC()
	data, err := json.Marshal(taskNameMetadata{Name: name, UpdatedAt: updated})
	if err != nil {
		return nil, err
	}
	dir, err := f.TaskDir(id)
	if err != nil {
		return nil, err
	}
	if err = flow.SyncWrite(filepath.Join(dir, "task-name.json"), data, 0600); err != nil {
		return nil, err
	}
	task.Name = name
	if updated.After(task.UpdatedAt) {
		task.UpdatedAt = updated
	}
	return task, nil
}

var unreadableTasks sync.Map

func (f *Store) ListTasks() ([]Task, error) {
	return f.listTasks(f.LoadTask)
}

// ListTaskSummaries 为侧栏列出任务，每个任务只读元数据和最后一条带正文的消息。
func (f *Store) ListTaskSummaries() ([]Task, error) {
	return f.listTasks(f.LoadTaskSummary)
}

func (f *Store) listTasks(load func(string) (*Task, error)) ([]Task, error) {
	tasks := []Task{}
	dirs, err := os.ReadDir(filepath.Join(f.Root, "tasks"))
	if os.IsNotExist(err) {
		return tasks, nil
	}
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		t, e := load(d.Name())
		if e != nil {
			// 单个损坏的任务目录不能拖垮整个列表和调度；同一条目同一错误只记录一次。
			if _, logged := unreadableTasks.LoadOrStore(d.Name()+"\x00"+e.Error(), true); !logged {
				fmt.Fprintf(os.Stderr, "milo: skip unreadable task %s: %v\n", d.Name(), e)
			}
			continue
		}
		tasks = append(tasks, *t)
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].UpdatedAt.After(tasks[j].UpdatedAt) })
	return tasks, nil
}

// TaskEvent 追加一条事件：事件写入日志，任务元数据只在确实变化时重写。
// 流式输出每秒产生多条事件，整份重写任务文件会反压运行器的输出，所以这条路径必须与对话长度无关。
func (f *Store) TaskEvent(t *Task, e AutonomousEvent) error {
	return f.taskEvent(t, e, true)
}

// taskEventObserved 供执行中的观察者写事件：观察者自己负责采纳任务文档的变化，这里不再重读文档。
func (f *Store) taskEventObserved(t *Task, e AutonomousEvent) error {
	return f.taskEvent(t, e, false)
}

func (f *Store) taskEvent(t *Task, e AutonomousEvent, refreshDocument bool) error {
	e.Seq = len(t.Events) + 1
	e.Time = f.Now().UTC()
	unlock, err := flow.LockTaskStorage(f.Root, t.ID)
	if err != nil {
		return err
	}
	defer unlock()
	previous, err := f.prepareTaskSaveWith(t, refreshDocument)
	if err != nil {
		return err
	}
	if err = f.syncTaskEvents(t); err != nil {
		return err
	}
	if err = f.appendTaskEvent(t.ID, e, durableEventKind(e.Kind)); err != nil {
		return err
	}
	t.Events = append(t.Events, e)
	// 元数据不含事件，也不在这里更新活动时间：遥测事件通常不改元数据，比对后就无需写盘。
	data, err := marshalTaskMetadata(t)
	if err != nil {
		return err
	}
	if previous != nil && bytes.Equal(previous, data) {
		return nil
	}
	return f.writeTaskMetadata(t)
}
