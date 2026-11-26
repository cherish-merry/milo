package task

import (
	"errors"
	"fmt"
	"strings"

	"github.com/milo-dev/milo/internal/runner"
)

// TaskRuntimeSession 是任务在某个运行时上暂存的原生会话：切走时连同送达游标一起留下，切回来时接着用。
// 每个运行时的会话只有它自己能续接（Claude Code、Codex、dsh、grok 各存各的会话记录），所以按运行时分开保存。
type TaskRuntimeSession struct {
	Session  string               `json:"session"`
	Delivery *TaskContextDelivery `json:"delivery,omitempty"`
}

// ErrSameRuntime 表示要切换到的运行时就是任务当前的运行时。
var ErrSameRuntime = errors.New("task already uses this runtime")

// RuntimeDisplayName 是对话里提示运行时切换时用的名称。
func RuntimeDisplayName(id string) string {
	switch id {
	case LegacyTaskRuntime:
		return "Claude Code"
	case codexRuntime:
		return "Codex"
	case runner.DeepSeekRuntime:
		return "DeepSeek"
	case runner.GrokRuntime:
		return "Grok"
	case runner.ServiceRuntime:
		return "Milo Cloud"
	}
	return id
}

// SwitchTaskRuntime 在两轮之间把任务换到另一个运行时（调用方负责确认没有在执行、运行时可用）。
// 当前运行时的原生会话连同送达游标暂存起来；目标运行时以前用过就取回它的会话，下一轮续接并补上它错过的对话；
// 没用过就从新会话开始，下一轮由 Milo 把之前的对话转述给它（见 conversationSeed）。对话里记一条 runtime_switched。
func (f *Store) SwitchTaskRuntime(t *Task, runtime, model, effort string) error {
	from := t.EffectiveRuntime()
	if runtime == "" {
		return errors.New("runtime is required")
	}
	if runtime == from {
		return ErrSameRuntime
	}
	sessions := map[string]TaskRuntimeSession{}
	for key, value := range t.RuntimeSessions {
		sessions[key] = value
	}
	if t.Session != "" {
		owner := t.SessionRuntime
		if owner == "" {
			owner = LegacyTaskRuntime
		}
		sessions[owner] = TaskRuntimeSession{Session: t.Session, Delivery: t.ContextDelivery}
	}
	session, sessionRuntime, delivery := "", "", (*TaskContextDelivery)(nil)
	if parked, ok := sessions[runtime]; ok && parked.Session != "" {
		session, sessionRuntime, delivery = parked.Session, runtime, parked.Delivery
		delete(sessions, runtime)
	}
	if len(sessions) == 0 {
		sessions = nil
	}
	previous := *t
	t.RuntimeSessions = sessions
	t.Session, t.SessionRuntime, t.ContextDelivery = session, sessionRuntime, delivery
	t.Runtime, t.Model, t.Effort = runtime, strings.TrimSpace(model), effort
	// 上下文用量属于原来的会话；新运行时第一次调用后再更新。
	t.Context = nil
	if !SupportsFullAccess(runtime) && t.PermissionMode == "full" {
		t.PermissionMode = DefaultTaskPermissionMode
	}
	t.runtimeSwitch = true
	err := f.TaskEvent(t, AutonomousEvent{Kind: "runtime_switched", Runtime: runtime, PreviousRuntime: from, Model: t.Model, Resumed: session != ""})
	t.runtimeSwitch = false
	if err != nil {
		events := t.Events
		*t = previous
		t.Events = events
		return fmt.Errorf("switch runtime: %w", err)
	}
	return nil
}

// answeredBoundary 返回任务对话里已经有运行时完整答复过的位置：取当前会话和暂存会话中最远的、
// 与现有事件前缀一致的送达游标。这之后的用户消息还没有任何运行时答复过。
func answeredBoundary(t *Task) int {
	boundary := 0
	consider := func(delivery *TaskContextDelivery) {
		if delivery == nil || delivery.Events <= boundary || delivery.Events > len(t.Events) {
			return
		}
		if delivery.Prefix == contextHash(t.Events[:delivery.Events]) {
			boundary = delivery.Events
		}
	}
	consider(t.ContextDelivery)
	for _, parked := range t.RuntimeSessions {
		consider(parked.Delivery)
	}
	return nextUserMessage(t.Events, boundary)
}

// nextUserMessage 从 index 往后跳过不是用户消息的事件：送达游标停在一轮结束时，
// 那一轮的最终答复、状态和随后的运行时切换记在游标之后，但都属于已经答复过的部分。
func nextUserMessage(events []AutonomousEvent, index int) int {
	for index < len(events) && events[index].Kind != "user" && events[index].Kind != "scheduled" {
		index++
	}
	return index
}

// 转述之前的对话时的篇幅上限（按字符计）：单条消息、单条工具摘要和整段转述。超出时保留最近的部分。
const (
	seedMessageLimit = 4000
	seedToolLimit    = 200
	seedTotalLimit   = 24000
)

func clip(value string, limit int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…（已截断）"
}

// conversationSeed 把 Milo 记录的一段对话转述成文字，交给没参与这段对话的会话：
// 用户消息和最终答复原样（过长截断），工具调用只列摘要，失败的工具结果附一句错误。
// first 为 true 时是新会话的开场（之前的全部对话），否则是续接的会话错过的那部分。
// initial 是这段对话开始时执行任务的运行时，用来标注每段答复出自哪个运行时。
func conversationSeed(events []AutonomousEvent, initial, current string, first bool, locale string) string {
	body := seedBody(events, initial, current, locale)
	if body == "" {
		return ""
	}
	en := locale == "en"
	name := RuntimeDisplayName(current)
	if en {
		if first {
			return "# Earlier conversation (relayed by Milo)\n\nThis task was started before you joined; it now runs on " + name + ". Below is Milo's record of the conversation so far so you can continue it. Tool calls are summarized only; re-read files in the workspace when you need details. Do not repeat work that is already done.\n\n" + body
		}
		return "# Conversation you missed (relayed by Milo)\n\nWhile this task ran on another runtime, the following happened. Tool calls are summarized only; re-read files when you need details.\n\n" + body
	}
	if first {
		return "# 之前的对话（Milo 转述）\n\n这个任务在你接手之前已经开始，现在改由 " + name + " 继续。以下是 Milo 记录的到目前为止的对话，供你接着做；工具调用只列出摘要，需要细节请重新查看工作目录里的文件，已经完成的工作不要重做。\n\n" + body
	}
	return "# 你错过的对话（Milo 转述）\n\n这个任务切换到其他运行时期间进行了以下对话；工具调用只列出摘要，需要细节请重新查看文件。\n\n" + body
}

// seedBody 是转述的正文（不带标题）：用户消息、最终答复、工具摘要按顺序排，超出篇幅时保留最近的部分。
func seedBody(events []AutonomousEvent, initial, current, locale string) string {
	en := locale == "en"
	var entries []string
	runtime := initial
	var tools []string
	flushTools := func() {
		if len(tools) > 0 {
			entries = append(entries, strings.Join(tools, "\n"))
			tools = nil
		}
	}
	for _, event := range events {
		switch event.Kind {
		case "user", "scheduled":
			flushTools()
			text := clip(event.Text, seedMessageLimit)
			if count := len(event.Images); count > 0 {
				if en {
					text += fmt.Sprintf("\n(%d image(s) attached, not included here)", count)
				} else {
					text += fmt.Sprintf("\n（附图 %d 张，未随转述附上）", count)
				}
			}
			for _, file := range event.Files {
				if en {
					text += "\n(attached file: " + file.Name + ")"
				} else {
					text += "\n（附件：" + file.Name + "）"
				}
			}
			label := "**用户**"
			if en {
				label = "**User**"
			}
			entries = append(entries, label+"：\n"+text)
		case "proposal":
			flushTools()
			if strings.TrimSpace(event.Text) == "" {
				continue
			}
			label := "**助手（" + RuntimeDisplayName(runtime) + "）**"
			if en {
				label = "**Assistant (" + RuntimeDisplayName(runtime) + ")**"
			}
			entries = append(entries, label+"：\n"+clip(event.Text, seedMessageLimit))
		case "progress":
			p := event.Progress
			if p == nil {
				continue
			}
			if p.Kind == "tool_use" && strings.TrimSpace(p.Summary) != "" {
				tools = append(tools, "- 🔧 "+clip(singleLine(p.Summary), seedToolLimit))
			} else if p.Kind == "tool_result" && p.IsError && strings.TrimSpace(p.Summary) != "" {
				tools = append(tools, "  - ✗ "+clip(singleLine(p.Summary), seedToolLimit))
			}
		case "runtime_switched":
			flushTools()
			runtime = event.Runtime
			if en {
				entries = append(entries, "_(Switched from "+RuntimeDisplayName(event.PreviousRuntime)+" to "+RuntimeDisplayName(event.Runtime)+")_")
			} else {
				entries = append(entries, "_（从 "+RuntimeDisplayName(event.PreviousRuntime)+" 切换到 "+RuntimeDisplayName(event.Runtime)+"）_")
			}
		case "failed", "cancelled", "stopped":
			flushTools()
			if en {
				entries = append(entries, "_(That turn ended: "+event.Kind+")_")
			} else {
				entries = append(entries, "_（这一轮未正常完成："+map[string]string{"failed": "失败", "cancelled": "已取消", "stopped": "已停止"}[event.Kind]+"）_")
			}
		}
	}
	flushTools()
	if len(entries) == 0 {
		return ""
	}
	// 保留最近的部分：从后往前累计，超出总篇幅时丢掉更早的记录。
	total, keep := 0, len(entries)
	for i := len(entries) - 1; i >= 0; i-- {
		size := len([]rune(entries[i])) + 2
		if total+size > seedTotalLimit && i < len(entries)-1 {
			break
		}
		total += size
		keep = i
	}
	body := strings.Join(entries[keep:], "\n\n")
	if keep > 0 {
		if en {
			body = fmt.Sprintf("_(%d earlier entries omitted)_\n\n", keep) + body
		} else {
			body = fmt.Sprintf("_（更早的 %d 条记录已省略）_\n\n", keep) + body
		}
	}
	return body
}

// initialRuntime 返回任务对话开始时的运行时：第一条运行时切换记录之前的那个；没有切换过就是当前运行时。
func initialRuntime(t *Task) string {
	for _, event := range t.Events {
		if event.Kind == "runtime_switched" && event.PreviousRuntime != "" {
			return event.PreviousRuntime
		}
	}
	return t.EffectiveRuntime()
}

// runtimeAt 返回执行到 events[:index] 结束时任务所在的运行时。
func runtimeAt(t *Task, index int) string {
	runtime := initialRuntime(t)
	for _, event := range t.Events[:index] {
		if event.Kind == "runtime_switched" && event.Runtime != "" {
			runtime = event.Runtime
		}
	}
	return runtime
}
