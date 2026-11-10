package task

import (
	"strings"
	"testing"
	"time"

	"github.com/milo-dev/milo/internal/prompt"
)

// 这些 Prompt 从代码移到 Prompt 目录后，默认渲染结果应与原先硬编码的文本一致。
func TestBuiltinPromptsKeepText(t *testing.T) {
	at := time.Date(2026, 11, 10, 9, 30, 0, 0, time.Local)
	origin := &EventOrigin{Title: "日报", Trigger: "missed", Quiet: true}
	want := "（这是 Milo 自动化「日报」的无人值守运行，触发时间 2026-11-10 09:30（周二）。没有人实时查看这一轮，不要提出计划等待确认，也不要提问后等待回答。直接完成本次请求；需要用户授权或无法完成的事项在回复中说清楚。）\n本次是补跑：计划时间到达时 Milo 没有运行。\n如果本次检查没有值得告知的新情况，回复以「【无更新】」开头，再用一句话说明检查了什么；有新情况时正常汇报，不要使用这个标记。"
	if got := automationRunNote(nil, origin, at, "zh-CN"); got != want {
		t.Fatalf("automation zh:\n%s", got)
	}
	if got := automationRunNote(nil, origin, at, "en"); !strings.HasPrefix(got, "(Unattended run of Milo automation “日报”, triggered at 2026-11-10 09:30 Tue.") || !strings.Contains(got, "`[NO UPDATE]`") {
		t.Fatalf("automation en:\n%s", got)
	}
	files := []ChatFile{{Path: "a.txt", Size: 12}, {Path: "b.png", Size: 2048}}
	if got := chatFilesNote(nil, files, "zh-CN"); got != "（用户随消息上传了附件，已保存在工作目录中，需要时直接读取：\n- `a.txt` (12 B)\n- `b.png` (2.0 KiB)）" {
		t.Fatalf("files:\n%s", got)
	}
	blocked := &Task{Plan: []MilestoneUpdate{{ID: "a", Name: "导出报表", Status: NodeBlocked}}}
	if got := TaskPlanStateBrief(nil, blocked); got != "成果「导出报表」在等待用户：用户的回复解决了阻塞时，把节点改回 pending 并写 `\"execute\": true`；用户决定不做时标为 not_applicable 并说明原因。" {
		t.Fatalf("blocked:\n%s", got)
	}
	reference := &TaskFlowReference{Name: "需求", Summary: "交付需求", Nodes: []TaskReferenceNode{{ID: "a", Title: "评审"}, {ID: "b", Title: "编码", DependsOn: []string{"a"}}}}
	want = "## 参考 Flow（推荐的拆解方式）\n\n名称：需求\n流程目标：交付需求\n\n节点（一般一个节点对应一个成果；无关的跳过，过细的合并；每个节点的完整文档见 reference-flow.json 的 nodes[].objective）：\n- `a` 评审\n- `b` 编码；建议在「评审」之后\n\n连线只是推荐顺序，没有实际依赖的可以并行；合并、部署、发布等环节执行前先征得用户授权。\n"
	if got := TaskReferenceBrief(nil, reference); got != want {
		t.Fatalf("reference:\n%s", got)
	}
	contract := taskToolsContract(nil)
	if !strings.HasPrefix(contract["task_plan"], "## 判断这一轮做什么") || contract["task_outputs"] != prompt.TaskOutputs {
		t.Fatalf("tools contract: %v", contract)
	}
}
