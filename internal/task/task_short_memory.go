package task

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ShortMemoryPolicy 是路由型角色（群聊的群主）的短记忆：像人在群里一样，只记最近几轮，更早的事需要时再翻。
// 会话用了 MaxTurns 轮、或上下文用量超过窗口的 MaxShare，下一轮就换新会话，开场只转述最近 KeepTurns 轮；
// 换会话前把全部记录写进任务目录的 history.md，规则里告诉它用户提到以前的事再去翻。
type ShortMemoryPolicy struct {
	KeepTurns int
	MaxTurns  int
	MaxShare  float64
}

// shouldRotateSession 判断当前会话该不该换：数这个会话（上次 session_rotated 之后）里的用户消息，含这一轮待答的那条。
func shouldRotateSession(t *Task, policy *ShortMemoryPolicy) bool {
	if policy == nil {
		return false
	}
	// 成员提问叫醒的这一轮沿用原会话：答它正需要刚才的上下文，换新会话要重读一遍背景（实测占那一轮花费一半以上）。
	// 上下文已经到平常上限的两倍才换。
	if last := lastUserEvent(t.Events); last != nil && last.Origin != nil && last.Origin.Trigger == MemberQuestionTrigger {
		return policy.MaxShare > 0 && t.Context != nil && t.Context.Window > 0 && float64(t.Context.Used) >= 2*policy.MaxShare*float64(t.Context.Window)
	}
	turns := 0
	for i := len(t.Events) - 1; i >= 0; i-- {
		event := t.Events[i]
		if event.Kind == "session_rotated" {
			break
		}
		if event.Kind == "user" || event.Kind == "scheduled" {
			turns++
		}
	}
	if policy.MaxTurns > 0 && turns > policy.MaxTurns {
		return true
	}
	if policy.MaxShare > 0 && t.Context != nil && t.Context.Window > 0 && float64(t.Context.Used) >= policy.MaxShare*float64(t.Context.Window) {
		return true
	}
	return false
}

// MemberQuestionTrigger 标记成员提问叫醒群主的那条消息（EventOrigin.Trigger）。
const MemberQuestionTrigger = "member_question"

func lastUserEvent(events []AutonomousEvent) *AutonomousEvent {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Kind == "user" {
			return &events[i]
		}
	}
	return nil
}

// recentTurnsStart 返回 events[from:] 里最近 keep 轮用户消息开始的位置；不足 keep 轮就从 from 开始。
func recentTurnsStart(events []AutonomousEvent, from, keep int) int {
	if keep <= 0 {
		return len(events)
	}
	count := 0
	for i := len(events) - 1; i >= from; i-- {
		if events[i].Kind == "user" || events[i].Kind == "scheduled" {
			count++
			if count == keep {
				return i
			}
		}
	}
	return from
}

// rotateSession 换一个新会话：旧会话连同送达游标暂存（只用来判断哪些消息已经答过，不再续接），上下文用量清零，
// 记一条 session_rotated；换之前把全部记录写进 history.md。
func (f *Store) rotateSession(t *Task) error {
	if err := f.writeChatHistory(t); err != nil {
		return err
	}
	parkSession(t)
	return f.TaskEvent(t, AutonomousEvent{Kind: "session_rotated"})
}

// parkSession 丢掉当前会话、下一轮新建：旧会话连同送达游标暂存在 rotated:<运行时> 下，只用来判断哪些消息已经答过，不再续接。
func parkSession(t *Task) {
	sessions := map[string]TaskRuntimeSession{}
	for key, value := range t.RuntimeSessions {
		sessions[key] = value
	}
	if t.Session != "" {
		owner := t.SessionRuntime
		if owner == "" {
			owner = LegacyTaskRuntime
		}
		sessions["rotated:"+owner] = TaskRuntimeSession{Session: t.Session, Delivery: t.ContextDelivery}
	}
	t.RuntimeSessions = sessions
	// SessionRuntime 留着：保存时的保护只允许 SwitchTaskRuntime 改它；下一轮新建会话会重新赋值。
	t.Session, t.ContextDelivery, t.Context = "", nil, nil
}

// chatHistoryPath 是 history.md 的位置，在会话规则里的 {{task_dir}} 下。
func chatHistoryPath(taskDir string) string { return taskDir + "history.md" }

// writeChatHistory 把这个任务（群聊）的全部记录整理成 Markdown：时间、谁说的、说了什么；开任务、转进任务、成员接了做完了也记一行。
func (f *Store) writeChatHistory(t *Task) error {
	path, err := f.taskDocumentPath(t)
	if err != nil {
		return err
	}
	target := filepath.Join(filepath.Dir(path), "history.md")
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		return err
	}
	return os.WriteFile(target, []byte(chatHistoryMarkdown(t.Events)), 0600)
}

func chatHistoryMarkdown(events []AutonomousEvent) string {
	var b strings.Builder
	b.WriteString("# 群聊记录（Milo 整理，最新在最后；只在用户提到以前的事时翻）\n")
	day := ""
	for _, event := range events {
		var who, text string
		switch event.Kind {
		case "user":
			text = event.Text
			switch {
			case event.Origin == nil:
				who = "用户"
			case event.Origin.Kind == "system":
				who = event.Origin.Title
			case event.Origin.Kind == "group":
				who = "用户（群里）"
			default:
				who = "Milo 转达 " + event.Origin.Title
			}
			if n := len(event.Images); n > 0 {
				text += fmt.Sprintf("（附图 %d 张）", n)
			}
		case "proposal":
			who, text = "群主", event.Text
		case "group_task":
			if event.Origin != nil {
				who, text = "Milo", "开了任务「"+event.Origin.Title+"」："+event.Text
			}
		case "relay":
			if event.Origin != nil {
				who, text = "用户 → "+event.Origin.Title, event.Text
			}
		case "owner_relay":
			if event.Origin != nil {
				who, text = "群主 → "+event.Origin.Title, event.Text
			}
		case "group_note":
			if event.Origin != nil {
				who, text = event.Origin.Title, event.Text
			}
		case "session_rotated":
			who, text = "Milo", "（群主换了新会话，之前的内容只在这份记录里）"
		}
		text = strings.TrimSpace(text)
		if who == "" || text == "" {
			continue
		}
		if d := event.Time.Local().Format("2006-01-02"); d != day {
			day = d
			b.WriteString("\n## " + day + "\n")
		}
		b.WriteString("\n**" + event.Time.Local().Format("15:04") + " " + who + "**\n" + clip(text, 2000) + "\n")
	}
	return b.String()
}

// shortMemorySeed 是短记忆新会话的开场：只有最近几轮，并告诉它更早的在哪、什么时候才去翻。
func shortMemorySeed(events []AutonomousEvent, current, locale, historyRel string, chat bool) string {
	body := seedBody(events, current, current, locale)
	if locale == "en" {
		head := "# Recent conversation (relayed by Milo)\n\nThis is a fresh session in the group. Your memory is short on purpose: only the last few turns are here. The full record is in `" + historyRel + "`; read it only when the user refers to something earlier.\n\n"
		if !chat {
			head = "# Recent conversation (relayed by Milo)\n\nThis is a fresh session for the same task. Only the last few turns are here; the list, each item's result and who is doing what are in task.json and delegations, which are the source of truth. The full record is in `" + historyRel + "`; read it only when something earlier matters.\n\n"
		}
		if body == "" {
			return strings.TrimSpace(head)
		}
		return head + body
	}
	head := "# 最近的对话（Milo 转述）\n\n这是你在群里的新会话。你的记性是故意短的：这里只有最近几轮。全部记录在 `" + historyRel + "`，用户提到以前的事、或者要接着之前某个决定做时再去翻，平时不用。\n\n"
	if !chat {
		head = "# 最近的对话（Milo 转述）\n\n这是同一个任务里的新会话，只带最近几轮：清单、各项结果、派给了谁都以 task.json 为准，先读它再动手。全部记录在 `" + historyRel + "`，只有要核对以前的某个决定时再翻。\n\n"
	}
	if body == "" {
		return strings.TrimSpace(head)
	}
	return head + body
}
