package task

import (
	"strings"
	"testing"
	"time"
)

func TestAutomationRunNote(t *testing.T) {
	at := time.Date(2026, 11, 10, 9, 30, 0, 0, time.Local)
	origin := &EventOrigin{Title: "日报", Trigger: "missed", Quiet: true}
	if got := automationRunNote(nil, origin, at); got != "（自动化运行：「日报」，触发时间 2026-11-10 09:30（周二）；这是补跑，计划时间到达时 Milo 没有运行；开启了「无更新不提醒」。）" {
		t.Fatalf("missed and quiet:\n%s", got)
	}
	if got := automationRunNote(nil, &EventOrigin{Title: "日报"}, at); got != "（自动化运行：「日报」，触发时间 2026-11-10 09:30（周二）。）" {
		t.Fatalf("plain run:\n%s", got)
	}
}

func TestChatFilesNote(t *testing.T) {
	files := []ChatFile{{Path: "a.txt", Size: 12}, {Path: "b.png", Size: 2048}}
	if got := chatFilesNote(nil, files); got != "（用户随消息上传了附件，已保存在工作目录中，需要时直接读取：\n- `a.txt` (12 B)\n- `b.png` (2.0 KiB)）" {
		t.Fatalf("files:\n%s", got)
	}
}

func TestResumeBriefOnlyWhenPlanChanged(t *testing.T) {
	task := &Task{Session: "s1", Plan: []MilestoneUpdate{{ID: "a", Name: "导出报表", Status: NodeBlocked}}}
	got := taskResumeBrief(nil, task)
	if got != "# 本轮任务状态\n\n计划状态：成果「导出报表」在等待用户。\n\n当前计划：\n- `a` 导出报表：blocked" {
		t.Fatalf("changed plan:\n%s", got)
	}
	task.ContextDelivery = &TaskContextDelivery{Session: "s1", Sent: map[string]string{"plan": taskPlanKey(task)}}
	if got := taskResumeBrief(nil, task); got != "" {
		t.Fatalf("unchanged plan should send nothing:\n%s", got)
	}
	task.NodeApprovals = map[string]bool{"a": true}
	if got := taskResumeBrief(nil, task); !strings.HasSuffix(got, "- `a` 导出报表：blocked（用户已授权执行）") {
		t.Fatalf("an approval changes the plan the agent should know about:\n%s", got)
	}
	if got := taskResumeBrief(nil, &Task{Session: "s1"}); got != "" {
		t.Fatalf("no plan should send nothing:\n%s", got)
	}
}

func TestGatesAreObservedNotEnforced(t *testing.T) {
	store := NewStore(t.TempDir())
	task := &Task{
		FlowReference: &TaskFlowReference{FlowID: "f", Version: "1", Nodes: []TaskReferenceNode{{ID: "write", Title: "写稿"}, {ID: "send", Title: "群发", RequiresApproval: true}, {ID: "sign", Title: "签字", Owner: "user"}}},
		Plan: []MilestoneUpdate{
			{ID: "write", ReferenceNodeID: "write", Name: "稿子写好", Status: NodeCompleted},
			{ID: "send", ReferenceNodeID: "send", Name: "群发出去", Status: NodeBlocked, Gate: "stale"},
			{ID: "sign", ReferenceNodeID: "sign", Name: "领导签字", Status: NodeBlocked},
		},
	}
	gates := func() map[string]MilestoneUpdate {
		nodes := map[string]MilestoneUpdate{}
		for _, node := range TaskProjection(task).Plan {
			nodes[node.ID] = node
		}
		return nodes
	}
	// Agent 停在关卡前：界面按参考 Flow 给出处理按钮，不采信文档里写的 gate。
	if got := gates(); got["write"].Gate != "" || got["send"].Gate != GateApproval || got["sign"].Gate != GateUser {
		t.Fatalf("gates = %+v", got)
	}
	if _, err := store.AnswerTaskGate(task, "send", GateDone, true); err != ErrNoGate {
		t.Fatalf("an approval gate is not completed by the user: %v", err)
	}
	if _, err := store.AnswerTaskGate(task, "write", GateApprove, true); err != ErrNoGate {
		t.Fatalf("finished outcomes have no gate: %v", err)
	}
	// 用户的决定只记下授权并转达给 Agent，成果状态由 Agent 自己改。
	text, err := store.AnswerTaskGate(task, "send", GateApprove, true)
	if err != nil || text != "我授权执行「群发出去」。" || !task.NodeApprovals["send"] || task.Plan[1].Status != NodeBlocked {
		t.Fatalf("approve = %q, %v, %+v", text, err, task.Plan[1])
	}
	if text, _ = store.AnswerTaskGate(task, "sign", GateDone, false); text != "I have completed \u201c领导签字\u201d myself." {
		t.Fatalf("done = %q", text)
	}
	// 没等授权就开始的成果只标出来，不拦。
	task.NodeApprovals = nil
	task.Plan[1].Status = NodeInProgress
	if got := gates(); !got["send"].Unapproved || got["send"].Gate != "" || got["write"].Unapproved {
		t.Fatalf("unapproved = %+v", got)
	}
}

func TestInstructionBlocks(t *testing.T) {
	task := &Task{ID: "11111111-1111-4111-8111-111111111111", Workspace: &TaskWorkspace{Path: "/repo"}}
	reference := &TaskFlowReference{FlowID: "f", Version: "1", Name: "需求", Nodes: []TaskReferenceNode{{ID: "a", Title: "评审"}}}
	blocks := taskInstructionBlocks(nil, task, "/repo", reference, "# 已连接的平台\n\n- 飞书", "zh-CN")
	names := []string{}
	for _, block := range blocks {
		names = append(names, block.name)
	}
	if strings.Join(names, ",") != "contract,reference,connectors" {
		t.Fatalf("blocks = %v", names)
	}
	rules := blocks[0].text
	namespace := ".milo/tasks/" + task.ID + "/"
	for _, want := range []string{"# Milo 会话规则", "任务工作目录：/repo。", "应用语言是 简体中文", "`" + namespace + "task.json`", "## 回复", "## 计划与执行", "「【无更新】」", "## 成果", "## task.json", namespace + "deliverables/", "## 运行环境"} {
		if !strings.Contains(rules, want) {
			t.Fatalf("session rules are missing %q", want)
		}
	}
	// 子 Agent 不能碰的是整个 .milo 目录，不只是本任务的目录；Codex 那一节只给 Codex。
	if !strings.Contains(rules, "子 Agent 不碰 `.milo` 目录") || strings.Contains(rules, "{{") || strings.Contains(rules, "codex-file-citation") {
		t.Fatal("session rules left placeholders or carry the Codex section")
	}
	if !strings.Contains(blocks[1].text, "`"+namespace+"reference-flow.json`") {
		t.Fatal("reference block should point at this task's directory")
	}
	plain := taskInstructionBlocks(nil, &Task{ID: task.ID}, "/w", nil, "", "en")
	if len(plain) != 1 || !strings.Contains(plain[0].text, "`.milo/task.json`") || !strings.Contains(plain[0].text, "「[NO UPDATE]」") {
		t.Fatalf("plain task blocks = %+v", plain)
	}
	codex := taskInstructionBlocks(nil, &Task{ID: task.ID, Runtime: "codex"}, "/w", nil, "", "")
	if len(codex) != 1 || !strings.Contains(codex[0].text, ":codex-file-citation") || !strings.Contains(codex[0].text, "交付目录") || strings.Contains(codex[0].text, "应用语言是") {
		t.Fatalf("codex rules = %s", codex[0].text)
	}
}

func TestTaskReferenceBrief(t *testing.T) {
	reference := &TaskFlowReference{FlowID: "f", Version: "1", Name: "需求", Summary: "交付需求", Nodes: []TaskReferenceNode{{ID: "a", Title: "评审"}, {ID: "b", Title: "编码", DependsOn: []string{"a"}}}}
	brief := TaskReferenceBrief(nil, reference, ".milo/")
	if !strings.HasPrefix(brief, "## 参考 Flow\n\n名称：需求\n流程目标：交付需求\n\n环节（") || !strings.Contains(brief, "- `b` 编码；建议在「评审」之后") || !strings.Contains(brief, "不合并环节") {
		t.Fatalf("reference:\n%s", brief)
	}
	changed := *reference
	changed.Nodes = append(append([]TaskReferenceNode(nil), reference.Nodes...), TaskReferenceNode{ID: "c", Title: "部署"})
	if taskReferenceKey(reference) == taskReferenceKey(&changed) {
		t.Fatal("a changed reference needs a new key")
	}
}

func TestChatModeInstructionBlocks(t *testing.T) {
	task := &Task{ID: "11111111-1111-4111-8111-111111111111", Mode: TaskModeChat}
	reference := &TaskFlowReference{FlowID: "f", Version: "1", Name: "需求", Nodes: []TaskReferenceNode{{ID: "a", Title: "评审"}}}
	blocks := taskInstructionBlocks(nil, task, "/repo", reference, "", "zh-CN")
	if len(blocks) != 1 {
		t.Fatalf("chat task should not receive the reference Flow, got %d blocks", len(blocks))
	}
	rules := blocks[0].text
	for _, want := range []string{"## 回复", "## 工作方式", "「【无更新】」", "auth_required", "## 运行环境"} {
		if !strings.Contains(rules, want) {
			t.Fatalf("chat rules are missing %q", want)
		}
	}
	for _, unwanted := range []string{"## 成果", "proposed", "plan[]"} {
		if strings.Contains(rules, unwanted) {
			t.Fatalf("chat rules should not mention %q", unwanted)
		}
	}
}

func TestCreateTaskModeFollowsOutcomesSwitch(t *testing.T) {
	store := NewStore(t.TempDir())
	outcomes := false
	store.Outcomes = func() bool { return outcomes }
	chat, err := store.CreateTaskInWorkspace("你好", "claude-code", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !chat.ChatOnly() {
		t.Fatalf("mode = %q, want chat while the switch is off", chat.Mode)
	}
	chat.FlowReference = &TaskFlowReference{FlowID: "f", Version: "1", Name: "需求"}
	if err = store.SaveTask(chat); err != nil {
		t.Fatal(err)
	}
	if loaded, _ := store.LoadTask(chat.ID); loaded.FlowReference != nil || !loaded.ChatOnly() {
		t.Fatalf("chat task kept a Flow reference or lost its mode: %+v", loaded)
	}
	outcomes = true
	full, err := store.CreateTaskInWorkspace("拆一下", "claude-code", nil)
	if err != nil {
		t.Fatal(err)
	}
	if full.ChatOnly() {
		t.Fatal("task created with the switch on should use outcomes mode")
	}
}
