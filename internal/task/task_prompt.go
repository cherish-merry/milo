package task

import (
	"strconv"
	"strings"

	"github.com/milo-dev/milo/internal/prompt"
)

// 契约版本变化时，续聊会重新下发交付规则。
const taskDeliveryContractVersion = "task-outcomes-v3"

var (
	taskPlanContract          = markdownSection(prompt.TaskContract, "## 判断这一轮做什么", "## 交付检查")
	taskChecksContract        = markdownSection(prompt.TaskContract, "## 交付检查", "## 沟通")
	taskCommunicationContract = markdownSection(prompt.TaskContract, "## 沟通", "## 执行边界")
)

// TaskReferenceBrief 把任务固定的参考 Flow 写进提示：流程做什么，以及推荐的环节和顺序。
// 环节是拆成果的推荐，不是执行授权。
func TaskReferenceBrief(reference *TaskFlowReference) string {
	if reference == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("## 参考 Flow（推荐的拆解方式）\n\n")
	b.WriteString("名称：" + reference.Name + "\n")
	if value := strings.TrimSpace(reference.Summary); value != "" {
		b.WriteString("流程目标：" + singleLine(value) + "\n")
	}
	titles := map[string]string{}
	for _, node := range reference.Nodes {
		titles[node.ID] = singleLine(node.Title)
	}
	if len(reference.Nodes) > 0 {
		b.WriteString("\n节点（一般一个节点对应一个成果；无关的跳过，过细的合并；每个节点的完整文档见 reference-flow.json 的 nodes[].objective）：\n")
		for _, node := range reference.Nodes {
			b.WriteString("- `" + node.ID + "` " + singleLine(node.Title))
			if value := strings.TrimSpace(node.Objective); value != "" {
				b.WriteString("；文档摘要：" + excerpt(value, 120))
			}
			if value := strings.TrimSpace(node.Deliverable); value != "" {
				b.WriteString("；交付：" + singleLine(value))
			}
			var after []string
			for _, id := range node.DependsOn {
				if title := titles[id]; title != "" {
					after = append(after, title)
				}
			}
			if len(after) > 0 {
				b.WriteString("；建议在「" + strings.Join(after, "」「") + "」之后")
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\n连线只是推荐顺序，没有实际依赖的可以并行；合并、部署、发布等环节执行前先征得用户授权。\n")
	return b.String()
}

// writeNodeBrief 写出单个成果的预期与验收，供单成果和多成果两种调度请求复用。
func writeNodeBrief(b *strings.Builder, node MilestoneUpdate, prefix string) {
	b.WriteString(prefix + "`" + node.ID + "` " + milestoneName(node) + "\n")
	if value := strings.TrimSpace(node.Outcome); value != "" {
		b.WriteString("预期成果：" + singleLine(value) + "\n")
	}
	if len(node.Acceptance) > 0 {
		b.WriteString("验收标准：\n")
		for _, item := range node.Acceptance {
			b.WriteString("- " + singleLine(item) + "\n")
		}
	}
	if normalizedStatus(node.Status) == NodeInProgress {
		if previous := ParseNodeResult(node.Result); previous.Delivered != "" || previous.Limits != "" {
			b.WriteString("上一轮记录：" + singleLine(strings.TrimSpace(previous.Delivered+" "+previous.Limits)) + "\n")
		}
	}
}

// writeFinishedNodes 列出已经交付的成果，帮助判断当前成果的边界。
func writeFinishedNodes(b *strings.Builder, t *Task, current map[string]bool) {
	var done []string
	for _, other := range t.Plan {
		if !current[other.ID] && NodeFinished(other.Status) {
			done = append(done, milestoneName(other))
		}
	}
	if len(done) > 0 {
		b.WriteString("已完成的成果：" + strings.Join(done, "、") + "\n")
	}
}

// TaskNodePrompt 生成一轮成果节点调度请求，内容来自任务文档中该节点的预期成果与验收标准。
func TaskNodePrompt(store *prompt.PromptStore, t *Task, node MilestoneUpdate) string {
	var b strings.Builder
	writeNodeBrief(&b, node, "当前成果：")
	writeFinishedNodes(&b, t, map[string]bool{node.ID: true})
	template := prompt.ResolvePrompt(store, "task_step_node", prompt.StepNode)
	return strings.TrimSpace(strings.ReplaceAll(template, "{{node}}", strings.TrimSpace(b.String())))
}

// TaskNodesPrompt 把一批彼此无依赖的成果放进同一轮调度请求，让它们在同一个会话里连续交付。
func TaskNodesPrompt(store *prompt.PromptStore, t *Task, nodes []MilestoneUpdate) string {
	if len(nodes) == 1 {
		return TaskNodePrompt(store, t, nodes[0])
	}
	current := map[string]bool{}
	var b strings.Builder
	for i, node := range nodes {
		if i > 0 {
			b.WriteString("\n")
		}
		current[node.ID] = true
		writeNodeBrief(&b, node, strconv.Itoa(i+1)+". ")
	}
	b.WriteString("\n")
	writeFinishedNodes(&b, t, current)
	template := prompt.ResolvePrompt(store, "task_step_nodes", prompt.StepNodes)
	return strings.TrimSpace(strings.ReplaceAll(template, "{{nodes}}", strings.TrimSpace(b.String())))
}

// TaskChecksPrompt 在全部成果完成后调度 Agent 负责的交付检查。
func TaskChecksPrompt(store *prompt.PromptStore, checks []TaskCheck) string {
	var b strings.Builder
	for _, check := range checks {
		b.WriteString("- `" + check.ID + "` " + singleLine(check.Title))
		if value := strings.TrimSpace(check.Criteria); value != "" {
			b.WriteString("：" + singleLine(value))
		}
		if check.RequiresApproval {
			b.WriteString("（执行前需用户授权）")
		}
		b.WriteString("\n")
	}
	template := prompt.ResolvePrompt(store, "task_step_checks", prompt.StepChecks)
	return strings.TrimSpace(strings.ReplaceAll(template, "{{checks}}", strings.TrimSpace(b.String())))
}

// TaskPlanStateBrief 告诉续聊轮次当前计划处于哪个阶段，以及用户回复后应如何更新计划。
func TaskPlanStateBrief(t *Task) string {
	switch t.PlanState() {
	case PlanProposed:
		return "计划待用户确认：用户确认时把 proposed 节点改为 pending 并写 `\"execute\": true`，不要在本轮做节点工作；用户提出修改时更新计划并保持 proposed；用户只是提问时只回答。"
	case PlanBlocked:
		var names []string
		for _, node := range t.Plan {
			if normalizedStatus(node.Status) == NodeBlocked || normalizedStatus(node.Status) == "failed" {
				names = append(names, milestoneName(node))
			}
		}
		return "成果「" + strings.Join(names, "、") + "」在等待用户：用户的回复解决了阻塞时，把节点改回 pending 并写 `\"execute\": true`；用户决定不做时标为 not_applicable 并说明原因。"
	case PlanReady:
		return "计划已确认但还有未完成的成果，当前未在执行：用户要求继续时写 `\"execute\": true` 并结束本轮，由 Milo 逐个节点执行；用户只是提问或要求修改时，回答或更新计划即可。"
	case PlanChecking:
		return "成果已全部完成，还有交付检查未完成：按用户的回复更新 checks；用户要求继续时写 `\"execute\": true`。"
	}
	return ""
}

func singleLine(value string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(value, "\n", " ")), " ")
}

func markdownSection(document, start, end string) string {
	from := strings.Index(document, start)
	if from < 0 {
		return ""
	}
	to := strings.Index(document[from+len(start):], end)
	if to < 0 {
		return strings.TrimSpace(document[from:])
	}
	return strings.TrimSpace(document[from : from+len(start)+to])
}

// TaskInitialPromptWithReference 在首次说明里直接给出参考 Flow，模板没有占位符时追加在请求之前。
func TaskInitialPromptWithReference(store *prompt.PromptStore, workspace, message string, reference *TaskFlowReference) string {
	template := prompt.ResolvePrompt(store, "task_contract", prompt.TaskContract)
	brief := TaskReferenceBrief(reference)
	if brief != "" && !strings.Contains(template, "{{reference}}") {
		if index := strings.LastIndex(template, "## 当前请求"); index >= 0 {
			template = template[:index] + brief + "\n" + template[index:]
		} else {
			template += "\n\n" + brief
		}
		brief = ""
	}
	prompt := strings.NewReplacer(
		"{{workspace}}", workspace,
		"{{reference}}", brief,
		"{{message}}", message,
	).Replace(template)
	return strings.TrimSuffix(prompt, "\n")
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
