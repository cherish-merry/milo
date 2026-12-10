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
	if got != "# 本轮任务状态\n\n计划状态：成果「导出报表」在等待用户。\n\n当前计划：\n- `a` 导出报表：blocked（没归到事件）" {
		t.Fatalf("changed plan:\n%s", got)
	}
	task.ContextDelivery = &TaskContextDelivery{Session: "s1", Sent: map[string]string{"plan": taskPlanKey(task)}}
	if got := taskResumeBrief(nil, task); got != "" {
		t.Fatalf("unchanged plan should send nothing:\n%s", got)
	}
	// 没归到事件的项每轮都提醒，归好就不提了。
	if got := unfiledNote(task); !strings.Contains(got, "`events`") || !strings.Contains(got, "`a` 导出报表") {
		t.Fatalf("unfiled note:\n%s", got)
	}
	task.Plan[0].Event = "出报表"
	if got := unfiledNote(task); got != "" {
		t.Fatalf("filed plan should not be reminded:\n%s", got)
	}
	if got := taskResumeBrief(nil, &Task{Session: "s1"}); got != "" {
		t.Fatalf("no plan should send nothing:\n%s", got)
	}
}

func TestInstructionBlocks(t *testing.T) {
	task := &Task{ID: "11111111-1111-4111-8111-111111111111", Workspace: &TaskWorkspace{Path: "/repo"}}
	namespace := "/data/tasks/" + task.ID + "/work/"
	blocks := taskInstructionBlocks(nil, task, "/repo", namespace, "# 已连接的平台\n\n- 飞书", "zh-CN")
	names := []string{}
	for _, block := range blocks {
		names = append(names, block.name)
	}
	if strings.Join(names, ",") != "contract,connectors" {
		t.Fatalf("blocks = %v", names)
	}
	rules := blocks[0].text
	for _, want := range []string{"# Milo 会话规则", "工作目录：/repo。", "应用语言是 简体中文", "`" + namespace + "task.json`", "## 回复", "## 清单", "「【无更新】」", "## 执行", "## task.json", namespace + "deliverables/", "## 运行环境"} {
		if !strings.Contains(rules, want) {
			t.Fatalf("session rules are missing %q", want)
		}
	}
	// 子 Agent 不碰任务文件目录；Codex 那一节只给 Codex。
	if !strings.Contains(rules, "子 Agent 不碰任务文件目录 `"+namespace+"`") || strings.Contains(rules, "{{") || strings.Contains(rules, "codex-file-citation") {
		t.Fatal("session rules left placeholders or carry the Codex section")
	}
	plain := taskInstructionBlocks(nil, &Task{ID: task.ID}, "/w", ".milo/", "", "en")
	if len(plain) != 1 || !strings.Contains(plain[0].text, "`.milo/task.json`") || !strings.Contains(plain[0].text, "「[NO UPDATE]」") {
		t.Fatalf("plain task blocks = %+v", plain)
	}
	codex := taskInstructionBlocks(nil, &Task{ID: task.ID, Runtime: "codex"}, "/w", ".milo/", "", "")
	if len(codex) != 1 || !strings.Contains(codex[0].text, ":codex-file-citation") || !strings.Contains(codex[0].text, "交付目录") || strings.Contains(codex[0].text, "应用语言是") {
		t.Fatalf("codex rules = %s", codex[0].text)
	}
}

func TestChatModeInstructionBlocks(t *testing.T) {
	task := &Task{ID: "11111111-1111-4111-8111-111111111111", Mode: TaskModeChat}
	blocks := taskInstructionBlocks(nil, task, "/repo", ".milo/", "", "zh-CN")
	if len(blocks) != 1 {
		t.Fatalf("chat task should only receive the rules, got %d blocks", len(blocks))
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
	if err = store.SaveTask(chat); err != nil {
		t.Fatal(err)
	}
	if loaded, _ := store.LoadTask(chat.ID); !loaded.ChatOnly() {
		t.Fatalf("chat task lost its mode: %+v", loaded)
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
