package task

import (
	"fmt"
	"strings"

	"github.com/milo-dev/milo/internal/prompt"
	"github.com/milo-dev/milo/internal/runner"
)

// sentInSession 返回本会话已下发过的内容的标识（见 TaskContextDelivery.Sent）；会话换了就当作都没发过。
func sentInSession(t *Task, name string) string {
	if d := t.ContextDelivery; d != nil && t.Session != "" && d.Session == t.Session {
		return d.Sent[name]
	}
	return ""
}

// taskPlanDigest 把计划写成几行摘要：每个成果的 ID、名称和状态，以及交付检查的状态。
// 计划有变化时附上它，代替让 Agent 每轮重读整个 task.json；要修改时 Agent 仍先读最新内容。
func taskPlanDigest(t *Task) string {
	var b strings.Builder
	for _, node := range t.Plan {
		b.WriteString("- `" + node.ID + "` " + milestoneName(node) + "：" + normalizedStatus(node.Status))
		if node.Event != "" {
			b.WriteString("（" + singleLine(node.Event) + "）")
		} else if t.Parent == nil {
			b.WriteString("（没归到事件）")
		}
		b.WriteString("\n")
	}
	if len(t.Plan) > 0 {
		for _, check := range t.Checks {
			b.WriteString("- 检查 `" + check.ID + "` " + singleLine(check.Title) + "：" + normalizedStatus(check.Status) + "\n")
		}
	}
	return strings.TrimSpace(b.String())
}

// taskPlanKey 标识一份计划摘要，判断 Agent 上一轮结束后计划有没有变。
func taskPlanKey(t *Task) string {
	if digest := taskPlanDigest(t); digest != "" {
		return contextHash(digest)[:12]
	}
	return ""
}

// taskPlanStateLabel 用一句话说明计划处于哪个阶段；怎么处理用户的回复见「任务流程」。
func taskPlanStateLabel(t *Task) string {
	switch t.PlanState() {
	case PlanProposed:
		return "待用户确认"
	case PlanBlocked:
		var names []string
		for _, node := range t.WaitingNodes() {
			names = append(names, milestoneName(node))
		}
		return "成果「" + strings.Join(names, "、") + "」在等待用户"
	case PlanReady:
		return "已确认，还有未完成的成果，当前没在执行"
	case PlanChecking:
		return "成果已全部完成，还有交付检查未完成"
	}
	return ""
}

// taskResumeBrief 是附在请求前的「本轮任务状态」：只在计划比 Agent 上一轮结束时看到的有变化时附上
// （例如用户在界面上改了检查结果）；没有变化时返回空，这一轮只发用户的原话。
func taskResumeBrief(store *prompt.PromptStore, t *Task) string {
	key := taskPlanKey(t)
	if key == "" || sentInSession(t, "plan") == key {
		return ""
	}
	return prompt.Text(store, "turn_notes", "plan", taskPlanDigest(t), "state", taskPlanStateLabel(t))
}

// unfiledNote 附在用户的话后面：旧任务的清单没归过事件，进度条要靠它分卡片，没归完每轮都提醒。
// 还在等确认的清单、成员的子任务不用归。
func unfiledNote(t *Task) string {
	if t.Parent != nil || t.ChatOnly() {
		return ""
	}
	var ids []string
	for _, node := range t.Plan {
		if node.Event == "" && normalizedStatus(node.Status) != NodeProposed {
			ids = append(ids, "`"+node.ID+"` "+milestoneName(node))
		}
	}
	if len(ids) == 0 {
		return ""
	}
	return fmt.Sprintf("（Milo：这个任务有 %d 项旧清单没归到事件，用户的进度条现在是乱的。除了上面的请求，这一轮必须先调一次 `%sUpdateProgress`，只给 `events`，把它们全部归好，再答用户；这一步不算查资料，回复里不用提。同一个目标下的追问、返工、修问题、出新版归成一件，按先后列，每件带一句 note。要归的项，按先后：%s）", len(ids), miloToolPrefix(t), strings.Join(ids, "、"))
}

const codexRuntime = "codex"

// miloToolPrefix 是这个任务的运行时里 Milo 自带工具（UpdateProgress、Recall 等）名字的前缀：规则里写全名，
// 模型不用自己去找。只写短名时 Codex 用小写关键字搜工具没搜到，改成手写 task.json、去磁盘翻记忆（12-07 实测多花约 55 秒）。
func miloToolPrefix(t *Task) string {
	if t.EffectiveRuntime() == LegacyTaskRuntime {
		return "mcp__milo_task__"
	}
	return "mcp__milo__"
}

// instructionBlock 是会话级说明的一部分：name 标识内容种类，key 标识内容版本，变化时补发。
type instructionBlock struct {
	name, key, text string
}

// taskInstructionBlocks 返回这一轮适用的会话级说明：会话规则总是有（Codex 任务带上 Codex 一节），
// 已连接平台按任务情况附带。运行器把它们放进系统提示（Claude Code）或开发者说明（Codex），CLI 在会话开始时
// 记录一次，之后续聊沿用，对话压缩后按当时传入的内容重建。
func taskInstructionBlocks(store *prompt.PromptStore, t *Task, workspace, taskDir string, connectors, locale string) []instructionBlock {
	marker := AutomationQuietMarker
	if locale == "en" {
		marker = AutomationQuietMarkerEN
	}
	// Codex 的技能说明是为 Codex 桌面版写的（专用引用指令、成品位置、成品旁的检查日志），只对 Codex 加那一节。
	codex := ""
	if t.EffectiveRuntime() == codexRuntime {
		codex = "true"
	}
	// 对话模式用精简的规则：不要求维护计划和成果。
	rulesKey := "session_rules"
	if t.ChatOnly() {
		rulesKey = "chat_rules"
	}
	// 群聊的群主不收「直接把事做完」「回复里写路径」这类单聊条目：实机 Haiku 群主读到它们，
	// 把后面的群规则当成“消息里看得出是群聊才生效”，自己写了代码没派给成员。
	solo, group := "true", ""
	if t.GroupID != "" && t.ChatOnly() {
		solo, group = "", "true"
	}
	// 成员子任务只做群主说明里的一件事：按事件分卡片、成果怎么放这两节不给（成员规则里另有交代），开场更小。
	lead := "true"
	if t.Parent != nil {
		lead = ""
	}
	rules := prompt.Text(store, rulesKey, "workspace", workspace, "task_dir", taskDir, "language", runner.LocaleName(locale), "codex", codex, "marker", marker, "solo", solo, "group", group, "tools", miloToolPrefix(t), "lead", lead)
	blocks := []instructionBlock{{name: "contract", key: contextHash(rules)[:12], text: rules}}
	if connectors != "" {
		blocks = append(blocks, instructionBlock{name: "connectors", key: contextHash(connectors)[:12], text: connectors})
	}
	return blocks
}

func singleLine(value string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(value, "\n", " ")), " ")
}

// excerpt 把节点文档压成一行摘要：去掉 Markdown 标题符号，超长截断。
func excerpt(value string, limit int) string {
	var parts []string
	for _, line := range strings.Split(value, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#"))
		if line != "" {
			parts = append(parts, line)
		}
	}
	text := []rune(strings.Join(parts, " "))
	if len(text) > limit {
		return string(text[:limit]) + "…"
	}
	return string(text)
}

// TaskJSONGuide 是「task.json 怎么写」的细则：不常用，不放进每个会话的规则里，写成任务文件目录里的 task-json.md，要用时再读。
func TaskJSONGuide(store *prompt.PromptStore, t *Task, taskDir string) string {
	return prompt.Text(store, "task_json_guide", "task_dir", taskDir, "tools", miloToolPrefix(t)) + "\n"
}
