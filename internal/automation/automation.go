package automation

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/task"
)

// Automation 是按计划或手动触发的 Prompt / 脚本。AI 运行复用普通任务：
// 每次新建任务、持续使用同一任务或绑定用户已有的任务，执行与权限都走任务的同一条路径。
type Automation struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Mode：agent 交给运行器执行 Prompt；script 只在本机执行脚本，不调用模型。
	Mode   string `json:"mode"`
	Prompt string `json:"prompt,omitempty"`
	Script string `json:"script,omitempty"`
	// Trigger：schedule 按 Cron 自动运行；manual 只在点「立即运行」时运行。
	Trigger string `json:"trigger"`
	Cron    string `json:"cron,omitempty"`
	Once    bool   `json:"once,omitempty"`
	// Session：new 每次新建任务；continue 持续使用同一个任务（首次运行时创建）；bind 绑定已有任务。
	Session string `json:"session"`
	TaskID  string `json:"task_id,omitempty"`
	// Quiet 为 true 时，Agent 判断没有新情况就以「无更新」标记回复，本次不通知、自动归档新建的任务。
	Quiet bool `json:"quiet,omitempty"`
	// Precheck 是运行 AI 前的脚本：退出码为 0 才继续，输出随 Prompt 一起交给 Agent。
	Precheck       string              `json:"precheck,omitempty"`
	Notify         AutomationNotify    `json:"notify"`
	Workspace      *task.TaskWorkspace `json:"workspace,omitempty"`
	Runtime        string              `json:"runtime,omitempty"`
	Model          string              `json:"model,omitempty"`
	PermissionMode string              `json:"permission_mode,omitempty"`
	FlowID         string              `json:"flow_id,omitempty"`
	// Locale 是创建或编辑时的界面语言，定时运行时按它回复。
	Locale string `json:"locale,omitempty"`
	// StopAfterReport 为 true 时，前置检查通过、真正交给 AI 汇报一次后自动停用（Agent 请求的定时检查用）。
	StopAfterReport bool `json:"stop_after_report,omitempty"`
	// ExpiresAt 之后不再触发并自动停用。
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// CreatedByTask 记录由哪个任务里的 Agent 请求创建。
	CreatedByTask string          `json:"created_by_task,omitempty"`
	Enabled       bool            `json:"enabled"`
	NextRunAt     *time.Time      `json:"next_run_at,omitempty"`
	RunCount      int             `json:"run_count"`
	CreatedAt     time.Time       `json:"created_at"`
	UpdatedAt     time.Time       `json:"updated_at"`
	Runs          []AutomationRun `json:"runs"`
}

type AutomationNotify struct {
	FeishuWebhook string `json:"feishu_webhook,omitempty"`
	FeishuSecret  string `json:"feishu_secret,omitempty"`
	WecomWebhook  string `json:"wecom_webhook,omitempty"`
	// OnlyIssues 为 true 时只在失败或需要处理时通知。
	OnlyIssues bool `json:"only_issues,omitempty"`
}

// AutomationRun 是一次运行的记录。Status：running、succeeded、quiet（无更新）、
// action（等你处理）、failed、skipped、cancelled。
type AutomationRun struct {
	ID          string     `json:"id"`
	Trigger     string     `json:"trigger"`
	Status      string     `json:"status"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at,omitempty"`
	TaskID      string     `json:"task_id,omitempty"`
	EventSeq    int        `json:"event_seq,omitempty"`
	CostUSD     float64    `json:"cost_usd,omitempty"`
	Summary     string     `json:"summary,omitempty"`
	Output      string     `json:"output,omitempty"`
	ExitCode    *int       `json:"exit_code,omitempty"`
	Notified    []string   `json:"notified,omitempty"`
	NotifyError string     `json:"notify_error,omitempty"`
}

const (
	MaxAutomationRuns  = 50
	MaxAutomationTitle = 80
)

var ErrAutomationNotFound = errors.New("自动化不存在或已删除")

func (f *Store) automationPath(id string) (string, error) {
	if !flow.ValidID(id) {
		return "", errors.New("invalid automation ID")
	}
	return filepath.Join(f.Root, "automations", id+".json"), nil
}

func (f *Store) LoadAutomation(id string) (*Automation, error) {
	path, err := f.automationPath(id)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, ErrAutomationNotFound
	}
	if err != nil {
		return nil, err
	}
	var a Automation
	if err = json.Unmarshal(data, &a); err != nil {
		return nil, err
	}
	if a.Runs == nil {
		a.Runs = []AutomationRun{}
	}
	return &a, nil
}

func (f *Store) SaveAutomation(a *Automation) error {
	path, err := f.automationPath(a.ID)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	if len(a.Runs) > MaxAutomationRuns {
		a.Runs = a.Runs[len(a.Runs)-MaxAutomationRuns:]
	}
	data, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return err
	}
	return flow.SyncWrite(path, data, 0600)
}

func (f *Store) DeleteAutomation(id string) error {
	path, err := f.automationPath(id)
	if err != nil {
		return err
	}
	if err = os.Remove(path); os.IsNotExist(err) {
		return ErrAutomationNotFound
	}
	return err
}

// ListAutomations 按创建时间倒序返回；单个文件损坏时跳过，不影响其他自动化调度。
func (f *Store) ListAutomations() ([]Automation, error) {
	items := []Automation{}
	entries, err := os.ReadDir(filepath.Join(f.Root, "automations"))
	if os.IsNotExist(err) {
		return items, nil
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || entry.IsDir() {
			continue
		}
		a, err := f.LoadAutomation(id)
		if err != nil {
			fmt.Fprintf(os.Stderr, "milo: skip unreadable automation %s: %v\n", id, err)
			continue
		}
		items = append(items, *a)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	return items, nil
}

// AutomationQuiet 判断回复是否以「无更新」标记开头。
func AutomationQuiet(reply string) bool {
	reply = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(reply), "*_> "))
	return strings.HasPrefix(reply, task.AutomationQuietMarker) || strings.HasPrefix(strings.ToUpper(reply), task.AutomationQuietMarkerEN)
}
