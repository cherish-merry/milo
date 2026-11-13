package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/flow"
	"github.com/milo-dev/milo/internal/prompt"
)

// 沉淀为 Flow 的起草状态：Agent 正在写草稿（或先向用户确认范围）、已存成 Flow、草稿没通过校验。
const (
	FlowDraftDrafting = "drafting"
	FlowDraftSaved    = "saved"
	FlowDraftInvalid  = "invalid"
)

const (
	flowDraftFile = "flow-draft.json"
	flowBaseFile  = "flow-base.json"
	// flowDraftLimit 限制草稿大小：Flow 的说明是给人读的文档，不应接近这个量级。
	flowDraftLimit = 1 << 20
)

// TaskFlowDraft 记录用户点「沉淀为 Flow」之后的进度。Agent 按「沉淀为 Flow」的 Prompt 把草稿写进任务目录，
// 每轮结束时 Milo 读取草稿、校验并存成 Flow；草稿内容没变就不重复处理。
type TaskFlowDraft struct {
	// FlowID 非空时更新这个 Flow（任务挂的参考 Flow），否则另存为新 Flow。
	FlowID      string    `json:"flow_id,omitempty"`
	FlowName    string    `json:"flow_name,omitempty"`
	Status      string    `json:"status"`
	Error       string    `json:"error,omitempty"`
	RequestedAt time.Time `json:"requested_at"`
	// Digest 是最近处理过的草稿内容摘要；发起时已有的旧草稿也记在这里，不会被当成新草稿。
	Digest string     `json:"digest,omitempty"`
	Saved  *SavedFlow `json:"saved,omitempty"`
}

// SavedFlow 是沉淀出来的 Flow 及其修订，界面据此打开编辑器。
type SavedFlow struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Revision int    `json:"revision"`
}

// flowDraft 是 Agent 写的草稿格式：只有说明和环节，标识、版本、画布由 Milo 决定。
type flowDraft struct {
	Name      string          `json:"name"`
	Summary   string          `json:"summary"`
	Objective string          `json:"objective"`
	Readme    string          `json:"readme"`
	Steps     []flowDraftStep `json:"steps"`
}

type flowDraftStep struct {
	ID                    string   `json:"id"`
	Title                 string   `json:"title"`
	Objective             string   `json:"objective"`
	DependsOn             []string `json:"depends_on"`
	Owner                 string   `json:"owner,omitempty"`
	RequiresHumanApproval bool     `json:"requires_human_approval,omitempty"`
}

var ErrNoPlanToDraft = errors.New("任务还没有成果计划，无法沉淀为 Flow")

// taskDirectory 是任务文件相对工作目录的位置：独立工作目录在 .milo/，共享工作目录在本任务自己的子目录。
func taskDirectory(t *Task) string {
	if t.Workspace != nil {
		return ".milo/tasks/" + t.ID + "/"
	}
	return ".milo/"
}

// RequestFlowDraft 开始一次沉淀：记下起草状态，更新已有 Flow 时把它的最新版本写进任务目录供 Agent 修改，
// 返回发给 Agent 的说明（「沉淀为 Flow」Prompt，prompts 为 Debug 覆盖，空时用内置）。调用方持有任务执行租约，并随这条消息保存任务。
func (f *Store) RequestFlowDraft(t *Task, update bool, prompts *prompt.PromptStore) (string, error) {
	if len(t.Plan) == 0 {
		return "", ErrNoPlanToDraft
	}
	doc, err := f.openTaskDocument(t)
	if err != nil {
		return "", err
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	dir := filepath.Dir(doc.path)
	draft := &TaskFlowDraft{Status: FlowDraftDrafting, RequestedAt: f.Now().UTC()}
	if existing, readErr := doc.ex.ReadFile(ctx, filepath.Join(dir, flowDraftFile), flowDraftLimit); readErr == nil {
		draft.Digest = contextHash(string(existing))
	}
	taskDir := taskDirectory(t)
	name, base := "", ""
	if update {
		if t.FlowReference == nil {
			return "", errors.New("任务没有挂参考 Flow，只能另存为新 Flow")
		}
		revisions, err := f.ListFlowRevisions(t.FlowReference.FlowID)
		if err != nil {
			return "", fmt.Errorf("参考 Flow 已不存在，只能另存为新 Flow：%w", err)
		}
		spec, err := f.LoadFlow(t.FlowReference.FlowID, revisions[0].Revision)
		if err != nil {
			return "", err
		}
		data, err := json.MarshalIndent(draftOf(spec), "", "  ")
		if err != nil {
			return "", err
		}
		if err = doc.ex.WriteFile(ctx, filepath.Join(dir, flowBaseFile), data, 0o600); err != nil {
			return "", err
		}
		draft.FlowID, draft.FlowName = spec.ID, spec.Name
		name, base = spec.Name, taskDir+flowBaseFile
	}
	t.FlowDraft = draft
	return prompt.Text(prompts, "flow_authoring", "update", name, "base", base, "task_dir", taskDir, "draft", taskDir+flowDraftFile), nil
}

// draftOf 把已有 Flow 写成草稿格式，Agent 在它的基础上修改。
func draftOf(spec flow.FlowSpec) flowDraft {
	draft := flowDraft{Name: spec.Name, Summary: spec.Summary, Objective: spec.Objective, Readme: spec.Readme}
	for _, step := range spec.Steps {
		draft.Steps = append(draft.Steps, flowDraftStep{step.ID, step.Title, step.Objective, step.DependsOn, step.Owner, step.RequiresHumanApproval})
	}
	return draft
}

// CollectFlowDraft 在每轮结束时检查草稿：还在起草或上次没通过校验、且草稿有新内容时，校验并存成 Flow。
// 草稿不存在说明 Agent 还在向用户确认范围，保持起草状态。返回是否改了起草状态，调用方随本轮保存任务。
func (f *Store) CollectFlowDraft(t *Task) bool {
	draft := t.FlowDraft
	if draft == nil || draft.Status == FlowDraftSaved {
		return false
	}
	doc, err := f.openTaskDocument(t)
	if err != nil {
		return false
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	data, err := doc.ex.ReadFile(ctx, filepath.Join(filepath.Dir(doc.path), flowDraftFile), flowDraftLimit)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		draft.Status, draft.Error = FlowDraftInvalid, "读取 Flow 草稿失败："+err.Error()
		return true
	}
	digest := contextHash(string(data))
	if digest == draft.Digest {
		return false
	}
	draft.Digest = digest
	saved, err := f.saveFlowDraft(data, draft)
	if err != nil {
		draft.Status, draft.Error = FlowDraftInvalid, err.Error()
		return true
	}
	draft.Status, draft.Error, draft.Saved = FlowDraftSaved, "", saved
	return true
}

func (f *Store) saveFlowDraft(data []byte, target *TaskFlowDraft) (*SavedFlow, error) {
	var draft flowDraft
	if err := json.Unmarshal(data, &draft); err != nil {
		return nil, fmt.Errorf("Flow 草稿不是有效的 JSON：%v", err)
	}
	spec := flow.FlowSpec{APIVersion: flow.APIVersion, Revision: 1, Name: strings.TrimSpace(draft.Name), Summary: strings.TrimSpace(draft.Summary), Objective: strings.TrimSpace(draft.Objective), Readme: strings.TrimSpace(draft.Readme)}
	if spec.Objective == "" {
		spec.Objective = spec.Summary
	}
	if len(draft.Steps) == 0 {
		return nil, errors.New("Flow 草稿没有环节（steps 为空）")
	}
	ids := map[string]bool{}
	for _, step := range draft.Steps {
		ids[strings.TrimSpace(step.ID)] = true
	}
	for i, step := range draft.Steps {
		id := strings.TrimSpace(step.ID)
		if !flow.ValidID(id) {
			return nil, fmt.Errorf("第 %d 个环节的 id %q 不能用作标识", i+1, step.ID)
		}
		if strings.TrimSpace(step.Title) == "" || strings.TrimSpace(step.Objective) == "" {
			return nil, fmt.Errorf("环节 %q 的 title 和 objective 不能为空", id)
		}
		owner := strings.TrimSpace(step.Owner)
		if owner != "" && owner != flow.StepOwnerAgent && owner != flow.StepOwnerUser {
			return nil, fmt.Errorf("环节 %q 的 owner 只能是 user 或 agent", id)
		}
		if owner == flow.StepOwnerAgent {
			owner = ""
		}
		for _, dep := range step.DependsOn {
			if !ids[dep] {
				return nil, fmt.Errorf("环节 %q 依赖的 %q 不存在", id, dep)
			}
		}
		spec.Steps = append(spec.Steps, flow.Step{ID: id, Title: strings.TrimSpace(step.Title), Objective: strings.TrimSpace(step.Objective), DependsOn: step.DependsOn, Owner: owner, RequiresHumanApproval: owner == "" && step.RequiresHumanApproval})
	}
	if spec.Name == "" || spec.Summary == "" {
		return nil, errors.New("Flow 草稿的 name 和 summary 不能为空")
	}
	if target.FlowID != "" {
		revisions, err := f.ListFlowRevisions(target.FlowID)
		if err != nil {
			return nil, fmt.Errorf("要更新的 Flow 已不存在：%v", err)
		}
		spec.ID = target.FlowID
		saved, err := f.ReviseFlow(spec, revisions[0].Revision)
		if err != nil {
			return nil, fmt.Errorf("Flow 草稿没通过校验：%v", err)
		}
		return &SavedFlow{ID: saved.ID, Name: saved.Name, Revision: saved.Revision}, nil
	}
	flows, err := f.ListFlows()
	if err != nil {
		return nil, err
	}
	spec.ID, spec.Name = flow.UnusedIdentity(flows, "", spec.Name)
	if err = f.SaveFlow(spec); err != nil {
		return nil, fmt.Errorf("Flow 草稿没通过校验：%v", err)
	}
	return &SavedFlow{ID: spec.ID, Name: spec.Name, Revision: spec.Revision}, nil
}
