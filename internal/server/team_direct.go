package server

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// 群主指挥成员（用户 2026-11-20 深夜定：主 Agent 功能强，应该由它指挥子 Agent、汇总信息给用户）：
// 成员的问题先到群主，群主知道就替它答，不知道再问用户；群主随时能给正在做的成员下一句指令；
// 用户中途对成员说的话会写进成员的交代里，群主验收时看得到。

// askOwner 成员提了问题：把问题作为事实发给派它的群主。群主答不了时会问用户；群主一轮结束还没答，界面才把问题交给用户。
func (s *Service) askOwner(childID string, request runner.ProviderQuestion) {
	child, err := s.Store.LoadTaskSummary(childID)
	if err != nil || child.Parent == nil || groupOf(child) == "" {
		return
	}
	record := s.readDelegations(child.Parent.TaskID)[child.Parent.NodeID]
	name := record.Name
	if name == "" {
		name = child.Parent.Role
	}
	var b strings.Builder
	fmt.Fprintf(&b, "【成员提问】%s（做「%s」）问：\n", name, child.Name)
	for _, item := range request.Questions {
		b.WriteString("- " + strings.TrimSpace(item.Question))
		if len(item.Options) > 0 {
			labels := make([]string, 0, len(item.Options))
			for _, option := range item.Options {
				labels = append(labels, option.Label)
			}
			b.WriteString("（选项：" + strings.Join(labels, " / ") + "）")
		}
		if item.AllowOther {
			b.WriteString("，也可以自填")
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "你知道答案就替它答：在 task.json 顶层写 `\"messages\": [{\"node\": %q, \"text\": \"答案，选项题写选项原文\"}]`，Milo 送到后会清掉这条。不知道就用提问工具问用户，用户答了再这样转给它。它在等答案，先处理这件，不要替它猜。", child.Parent.NodeID)
	go s.deliverTeamMessage(child.Parent.TaskID, b.String(), &task.EventOrigin{Kind: "member", ID: child.Parent.Role, Title: name})
}

// ownerMessage 是群主在 task.json 顶层 messages 里写给成员的一句：node 是派出去的那一项。
type ownerMessage struct {
	Node string `json:"node"`
	Text string `json:"text"`
}

// deliverOwnerMessages 把群主写在文档里的 messages 送给对应的成员：成员在等提问的答案就当答案（对不上选项就跳过提问再插话），
// 在跑就插话，已经交回就记一笔送不到。送过的按内容记住不重发；送完把 messages 从文档里清掉。
func (s *Service) deliverOwnerMessages(t *task.Task, items map[string]task.TaskDelegation) {
	var doc struct {
		Messages []ownerMessage `json:"messages"`
	}
	if len(t.Document) == 0 || json.Unmarshal(t.Document, &doc) != nil || len(doc.Messages) == 0 {
		return
	}
	s.mu.Lock()
	if s.ownerSent == nil {
		s.ownerSent = map[string]bool{}
	}
	s.mu.Unlock()
	for _, message := range doc.Messages {
		text := strings.TrimSpace(message.Text)
		if text == "" {
			continue
		}
		key := t.ID + "/" + message.Node + "\x00" + text
		s.mu.Lock()
		sent := s.ownerSent[key]
		s.ownerSent[key] = true
		s.mu.Unlock()
		if sent {
			continue
		}
		record, ok := items[message.Node]
		note := ""
		switch {
		case !ok || record.TaskID == "":
			note = "（这一项没派出去，没送到）"
		case s.answerMemberQuestion(record.TaskID, text, t):
		case s.taskActive(record.TaskID):
			go s.deliverTeamMessage(record.TaskID, text, &task.EventOrigin{Kind: "owner", ID: t.ID, Title: taskTitle(t)})
		default:
			// 成员停了（被打断、出错、额度用完）或已经交回：它的会话还在，群主的话把它唤醒接着做；交回过的改完会再交一次。
			if _, err := s.Store.LoadTask(record.TaskID); err != nil {
				note = "（它的子任务已经不在了，没送到）"
				break
			}
			s.markDelegationResumed(t.ID, message.Node)
			go s.deliverTeamMessage(record.TaskID, text, &task.EventOrigin{Kind: "owner", ID: t.ID, Title: taskTitle(t)})
		}
		role, name := record.Role, record.Name
		if name == "" {
			role, name = message.Node, message.Node
		}
		go s.noteTopic(t.GroupID, task.AutonomousEvent{Kind: "owner_relay", Text: text + note, Origin: &task.EventOrigin{Kind: "member", ID: role, Title: name, Topic: t.ID}})
		s.noteCoordination(t.ID, "message", role, name, record.TaskID, text+note)
	}
	_ = s.Store.EditTaskDocument(t, func(fields map[string]json.RawMessage) error {
		delete(fields, "messages")
		return nil
	})
}

// ownerReview 是群主验收一项后写在 task.json 顶层 reviews 里的意见：pass 为真只是记一笔给成员看，为假就让它接着改。
// Sent 由 Milo 送到后写上：条目留在文档里让群主看得见“已送到”，不像 messages 那样整个清掉
// （实机 Grok 发现 reviews 消失后以为没写成功，去源码和 ~/.milo 里 grep 了二十多次）。
type ownerReview struct {
	Node string `json:"node"`
	Pass bool   `json:"pass"`
	Text string `json:"text"`
	Sent bool   `json:"sent,omitempty"`
}

// deliverOwnerReviews 把群主的验收意见送到成员那里（用户 11-21：G 没对 D 的结果验收和提建议）：
// 通过的写进成员子任务的对话（origin review，在它的页面上显示，不叫醒它，也不进群里的话题）；
// 没通过的和 messages 一样送进它的会话，它接着改、改完再交一次。送过的按内容记住不重发；送完把 reviews 从文档里清掉。
func (s *Service) deliverOwnerReviews(t *task.Task, items map[string]task.TaskDelegation) {
	var doc struct {
		Reviews []ownerReview `json:"reviews"`
	}
	if len(t.Document) == 0 || json.Unmarshal(t.Document, &doc) != nil || len(doc.Reviews) == 0 {
		return
	}
	s.mu.Lock()
	if s.ownerSent == nil {
		s.ownerSent = map[string]bool{}
	}
	s.mu.Unlock()
	origin := &task.EventOrigin{Kind: "review", ID: t.ID, Title: taskTitle(t)}
	delivered := 0
	for _, review := range doc.Reviews {
		text := strings.TrimSpace(review.Text)
		if text == "" || review.Sent {
			continue
		}
		key := t.ID + "/review/" + review.Node + "\x00" + text
		s.mu.Lock()
		sent := s.ownerSent[key]
		s.ownerSent[key] = true
		s.mu.Unlock()
		if sent {
			continue
		}
		delivered++
		record, ok := items[review.Node]
		if !ok || record.TaskID == "" {
			continue
		}
		child, err := s.Store.LoadTask(record.TaskID)
		if err != nil {
			continue
		}
		if review.Pass {
			line := "【验收】通过。" + text
			if s.taskActive(child.ID) {
				go s.deliverTeamMessage(child.ID, line, origin)
			} else {
				_ = s.Store.TaskEvent(child, task.AutonomousEvent{Kind: "user", Text: line, Origin: origin})
				s.publishTask(child.ID)
			}
			s.noteCoordination(t.ID, "review", record.Role, record.Name, child.ID, "通过。"+text)
			continue
		}
		s.markDelegationResumed(t.ID, review.Node)
		s.noteCoordination(t.ID, "review", record.Role, record.Name, child.ID, "没通过，接着改："+text)
		go s.deliverTeamMessage(child.ID, "【验收】没通过，接着改："+text+"\n改完按原来的方式交回。", &task.EventOrigin{Kind: "owner", ID: t.ID, Title: taskTitle(t)})
	}
	if delivered == 0 {
		return
	}
	// 送到的条目标 sent，留在文档里；群主看到 sent 就知道送到了，不用再找。
	_ = s.Store.EditTaskDocument(t, func(fields map[string]json.RawMessage) error {
		var reviews []map[string]any
		if json.Unmarshal(fields["reviews"], &reviews) != nil {
			return nil
		}
		for _, review := range reviews {
			if text, _ := review["text"].(string); strings.TrimSpace(text) != "" {
				review["sent"] = true
			}
		}
		data, err := json.Marshal(reviews)
		if err != nil {
			return err
		}
		fields["reviews"] = data
		return nil
	})
}

// answerMemberQuestion 用群主的话回答成员正在等的提问：单题且对得上选项（或可自填）就直接作答；
// 对不上或不止一题就跳过提问、把话作为插话送进去。提出它的那一轮已经结束时，答案作为用户消息开始它的新一轮。
func (s *Service) answerMemberQuestion(childID, text string, parent *task.Task) bool {
	registry := s.questionState()
	origin := &task.EventOrigin{Kind: "owner", ID: parent.ID, Title: taskTitle(parent)}
	for _, question := range registry.list(childID) {
		if question.Stale {
			continue
		}
		if len(question.Questions) == 1 {
			answers := map[string][]string{question.Questions[0].ID: {text}}
			if offline, err := registry.answer(childID, question.ID, answers, false); err == nil {
				if offline != nil {
					go s.deliverTeamMessage(childID, offlineAnswerMessage(offline.Questions, true), origin)
				}
				return true
			}
		}
		if _, err := registry.answer(childID, question.ID, nil, true); err == nil {
			go s.deliverTeamMessage(childID, text, origin)
			return true
		}
	}
	return false
}

// childSideNotes 是成员这一轮里中途收到的话：用户在话题里 @ 它说的、群主用 messages 给它的。写进交代，群主验收时有上下文。
func childSideNotes(child *task.Task) string {
	var b strings.Builder
	for _, event := range child.Events {
		if event.Kind != "user" || event.Origin == nil {
			continue
		}
		switch event.Origin.Kind {
		case "group":
			b.WriteString("用户中途对它说：" + clipRunes(strings.TrimSpace(event.Text), 300) + "\n")
		case "owner":
			if !strings.HasPrefix(event.Text, "群主交给你的说明") {
				b.WriteString("你中途对它说：" + clipRunes(strings.TrimSpace(event.Text), 300) + "\n")
			}
		}
	}
	return b.String()
}
