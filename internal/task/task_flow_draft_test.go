package task

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/milo-dev/milo/internal/flow"
)

func writeDraft(t *testing.T, store *Store, task *Task, content string) {
	t.Helper()
	path, err := store.taskDocumentPath(task)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(filepath.Dir(path), flowDraftFile), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

const goodDraft = `{"name":"周报整理并发群","summary":"每周五整理各区域数据并发到群里","objective":"群里的人看到本周周报","readme":"## 每次需要提供\n\n- 本周数据表链接",
"steps":[{"id":"report","title":"生成周报","objective":"## 目标\n\n生成周报","depends_on":[]},
{"id":"send","title":"把周报发到群里","objective":"## 目标\n\n发群","depends_on":["report"],"requires_human_approval":true},
{"id":"confirm","title":"确认周报","objective":"## 目标\n\n确认","depends_on":["send"],"owner":"user","requires_human_approval":true}]}`

func TestFlowDraftIsSavedAsNewFlow(t *testing.T) {
	store := NewStore(t.TempDir())
	task, err := store.CreateTaskInWorkspace("整理周报", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.RequestFlowDraft(task, false, nil); err != ErrNoPlanToDraft {
		t.Fatalf("a task without a plan cannot be drafted, got %v", err)
	}
	// 发起前已有的旧草稿不能被当成这次的结果。
	writeDraft(t, store, task, goodDraft)
	task.Plan = []MilestoneUpdate{{ID: "report", Name: "生成 11 月 8 日周报", Status: "completed"}}
	text, err := store.RequestFlowDraft(task, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# 沉淀为 Flow", ".milo/flow-draft.json", "## 怎么想"} {
		if !strings.Contains(text, want) {
			t.Fatalf("draft instructions are missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "{{") || strings.Contains(text, "更新已有的 Flow") {
		t.Fatalf("new-flow instructions should not mention updating:\n%s", text)
	}
	if store.CollectFlowDraft(task) || task.FlowDraft.Status != FlowDraftDrafting {
		t.Fatal("a draft that existed before the request must be ignored")
	}

	writeDraft(t, store, task, `{"name":"x","summary":"y","steps":[{"id":"a","title":"A","objective":"do","depends_on":["missing"]}]}`)
	if !store.CollectFlowDraft(task) || task.FlowDraft.Status != FlowDraftInvalid || !strings.Contains(task.FlowDraft.Error, "missing") {
		t.Fatalf("invalid draft should be reported, got %+v", task.FlowDraft)
	}
	if store.CollectFlowDraft(task) {
		t.Fatal("the same invalid draft should not be processed twice")
	}

	writeDraft(t, store, task, strings.Replace(goodDraft, "周报整理并发群", "周报整理并发群 ", 1))
	if !store.CollectFlowDraft(task) || task.FlowDraft.Status != FlowDraftSaved || task.FlowDraft.Saved == nil {
		t.Fatalf("fixed draft should be saved, got %+v", task.FlowDraft)
	}
	spec, err := store.LoadFlow(task.FlowDraft.Saved.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Name != "周报整理并发群" || len(spec.Steps) != 3 || !spec.Steps[1].RequiresHumanApproval || spec.Steps[2].Owner != flow.StepOwnerUser || spec.Steps[2].RequiresHumanApproval {
		t.Fatalf("unexpected flow: %+v", spec)
	}
	if store.CollectFlowDraft(task) {
		t.Fatal("a saved draft should not be saved again")
	}
}

func TestFlowDraftUpdatesReferenceFlow(t *testing.T) {
	store := NewStore(t.TempDir())
	base := flow.FlowSpec{APIVersion: flow.APIVersion, ID: "weekly", Revision: 1, Name: "周报", Summary: "周报", Objective: "周报",
		Steps:        []flow.Step{{ID: "report", Title: "生成周报", Objective: "生成"}, {ID: "old", Title: "旧环节", Objective: "旧"}},
		Presentation: &flow.Presentation{NodePositions: map[string]flow.NodePosition{"report": {X: 10, Y: 20}, "old": {X: 30, Y: 40}}}}
	if err := store.SaveFlow(base); err != nil {
		t.Fatal(err)
	}
	task, err := store.CreateTaskInWorkspace("整理周报", LegacyTaskRuntime, nil)
	if err != nil {
		t.Fatal(err)
	}
	if task.FlowReference, err = store.TaskFlowReference("weekly"); err != nil {
		t.Fatal(err)
	}
	task.Plan = []MilestoneUpdate{{ID: "report", Status: "completed"}}
	text, err := store.RequestFlowDraft(task, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "更新已有的 Flow「周报」") || !strings.Contains(text, ".milo/flow-base.json") {
		t.Fatalf("update instructions should point at the base flow:\n%s", text)
	}
	path, _ := store.taskDocumentPath(task)
	if data, err := os.ReadFile(filepath.Join(filepath.Dir(path), flowBaseFile)); err != nil || !strings.Contains(string(data), "旧环节") {
		t.Fatalf("base flow should be written for the agent: %v %s", err, data)
	}
	writeDraft(t, store, task, goodDraft)
	if !store.CollectFlowDraft(task) || task.FlowDraft.Status != FlowDraftSaved {
		t.Fatalf("draft should update the flow, got %+v", task.FlowDraft)
	}
	if saved := task.FlowDraft.Saved; saved.ID != "weekly" || saved.Revision != 2 {
		t.Fatalf("update should create revision 2 of the same flow, got %+v", saved)
	}
	spec, err := store.LoadFlow("weekly", 2)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Presentation == nil || spec.Presentation.NodePositions["report"] != (flow.NodePosition{X: 10, Y: 20}) || len(spec.Presentation.NodePositions) != 1 {
		t.Fatalf("layout of kept steps should survive, dropped steps should not: %+v", spec.Presentation)
	}
	if _, err = store.LoadFlow("weekly", 1); err != nil {
		t.Fatal("the previous revision must stay restorable")
	}
}

// 点「沉淀为 Flow」的那一轮：说明随消息发给 Agent，Agent 写下的草稿在这一轮结束时存成 Flow。
func TestFlowDraftTurnSavesFlow(t *testing.T) {
	brief := ""
	h := newTurnHarness(t, &brief)
	current, err := h.store.LoadTask(h.id)
	if err != nil {
		t.Fatal(err)
	}
	current.Plan = []MilestoneUpdate{{ID: "report", Status: "completed"}}
	text, err := h.store.RequestFlowDraft(current, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.store.SaveTask(current); err != nil {
		t.Fatal(err)
	}
	h.agent.files = map[string]string{".milo/flow-draft.json": goodDraft}
	sent := h.send(AutonomousEvent{Kind: "user", Text: text, Origin: &EventOrigin{Kind: "system", Title: "沉淀为 Flow"}})
	if !strings.Contains(sent, "# 沉淀为 Flow") {
		t.Fatalf("the agent should receive the drafting instructions:\n%s", sent)
	}
	done, err := h.store.LoadTask(h.id)
	if err != nil {
		t.Fatal(err)
	}
	if done.FlowDraft == nil || done.FlowDraft.Status != FlowDraftSaved || done.FlowDraft.Saved == nil {
		t.Fatalf("draft should be saved when the turn ends, got %+v", done.FlowDraft)
	}
	if _, err = h.store.LoadFlow(done.FlowDraft.Saved.ID, 1); err != nil {
		t.Fatal(err)
	}
}
