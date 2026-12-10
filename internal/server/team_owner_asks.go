package server

import (
	"fmt"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

// 成员的提问只由群主问用户一次（用户 2026-12-07：同一件事成员原话问一遍、群主又问一遍，群主只是转述）：
// 问题交给群主后记在 ownerAsks 里，群主处理期间（包括它正在等用户回答）界面不把成员原话给用户；
// 群主一轮结束还没答，先再叫它一次，仍没答才把原话交给用户。只在内存里：服务重启后按原话显示，不会丢问题。

// ownerAsk 是一个成员正在等群主处理的提问；一个成员同时只等一个。
type ownerAsk struct {
	parentID, nodeID, name, text string
	since                        time.Time
	tries                        int
	// released 表示群主没答，已经把原话交给用户。
	released bool
}

const ownerAskTries = 2

func (s *Service) holdOwnerAsk(childID string, ask *ownerAsk) {
	s.mu.Lock()
	if s.ownerAsks == nil {
		s.ownerAsks = map[string]*ownerAsk{}
	}
	s.ownerAsks[childID] = ask
	s.mu.Unlock()
}

func (s *Service) dropOwnerAsk(childID string) *ownerAsk {
	s.mu.Lock()
	defer s.mu.Unlock()
	ask := s.ownerAsks[childID]
	delete(s.ownerAsks, childID)
	return ask
}

// releaseOwnerAsk 把原话交给用户；ask 已经不是当前那个提问时不动。
func (s *Service) releaseOwnerAsk(childID string, ask *ownerAsk) {
	s.mu.Lock()
	current := s.ownerAsks[childID] == ask
	if current {
		ask.released = true
	}
	s.mu.Unlock()
	if current {
		s.questionState().notify(childID)
		s.publishTask(ask.parentID)
	}
}

// ownerHolds 报告成员的提问是不是在群主手上；没有记录（服务重启过）时看群主是不是正在执行。
func (s *Service) ownerHolds(childID, parentID string) bool {
	s.mu.Lock()
	ask := s.ownerAsks[childID]
	held := ask != nil && !ask.released
	s.mu.Unlock()
	if ask != nil {
		return held
	}
	return s.taskActive(parentID)
}

// userQuestions 是一个任务里真正等用户回答的提问数：成员的提问在群主手上时不算。
func (s *Service) userQuestions(t *task.Task) int {
	if t.Parent != nil && groupOf(t) != "" && s.ownerHolds(t.ID, t.Parent.TaskID) {
		return 0
	}
	return s.questionState().attention(t.ID)
}

// sendOwnerAsk 把提问送给群主；送不到（群主起不来）就直接交给用户，不让成员一直等。
func (s *Service) sendOwnerAsk(childID string, ask *ownerAsk, role, text string) {
	if !s.deliverTeamMessage(ask.parentID, text, &task.EventOrigin{Kind: "member", ID: role, Title: ask.name, Trigger: task.MemberQuestionTrigger}) {
		s.releaseOwnerAsk(childID, ask)
	}
}

// settleOwnerAsks 在群主一轮结束后核对它手上的成员提问：答了的清掉；群主自己正在等用户（提问还开着，或把那一项停在等用户）就继续等；
// 漏答的再叫它一次，还没答或这一轮出错、被停，才把原话交给用户。
func (s *Service) settleOwnerAsks(parentID string) {
	asks := map[string]*ownerAsk{}
	s.mu.Lock()
	for childID, ask := range s.ownerAsks {
		if ask.parentID == parentID && !ask.released {
			asks[childID] = ask
		}
	}
	s.mu.Unlock()
	if len(asks) == 0 {
		return
	}
	parent, err := s.Store.LoadTask(parentID)
	if err != nil {
		for childID, ask := range asks {
			s.releaseOwnerAsk(childID, ask)
		}
		return
	}
	// 群主刚写进 task.json 的答案先送出去，再看还有没有没答的。
	s.reconcileDelegations(parent)
	if s.taskActive(parentID) {
		return
	}
	ended := parent.Status == "failed" || parent.Status == "interrupted" || parent.Status == "cancelled" || parent.Status == "stopped"
	asking := s.questionState().attention(parentID) > 0
	for childID, ask := range asks {
		if s.questionState().attention(childID) == 0 {
			s.mu.Lock()
			if s.ownerAsks[childID] == ask {
				delete(s.ownerAsks, childID)
			}
			s.mu.Unlock()
			continue
		}
		if ended {
			s.releaseOwnerAsk(childID, ask)
			continue
		}
		if asking || nodeBlocked(parent, ask.nodeID) {
			continue
		}
		s.mu.Lock()
		current := s.ownerAsks[childID] == ask
		again := current && ask.tries < ownerAskTries
		if again {
			ask.tries++
		}
		s.mu.Unlock()
		if !current {
			continue
		}
		if !again {
			s.releaseOwnerAsk(childID, ask)
			continue
		}
		role := ""
		if record, ok := s.readDelegations(parentID)[ask.nodeID]; ok {
			role = record.Role
		}
		go s.sendOwnerAsk(childID, ask, role, ask.text+"\n（上一轮没有答它，它还在等：这次要么写 `messages` 答它，要么用提问工具问用户。）")
	}
}

func nodeBlocked(t *task.Task, nodeID string) bool {
	for _, node := range t.Plan {
		if node.ID == nodeID {
			return node.Status == task.NodeBlocked
		}
	}
	return false
}

// memberAnswered 用户直接答了成员的提问（在成员的页面，或原话已经交给用户）：告诉正在处理它的群主，不再问第二遍。
// 群主正开着的提问就是为它问的，用这个回答结束掉；群主手上还有别的成员的提问时分不清是为谁问的，只告诉它一声。
func (s *Service) memberAnswered(child *task.Task, record string) {
	ask := s.dropOwnerAsk(child.ID)
	if ask == nil || !s.taskActive(ask.parentID) {
		return
	}
	text := fmt.Sprintf("【成员提问已答】用户已经直接回答了 %s，答案它收到了，不用再问用户，也不用再转给它：\n%s", ask.name, record)
	s.mu.Lock()
	others := false
	for _, other := range s.ownerAsks {
		others = others || other.parentID == ask.parentID && !other.released
	}
	s.mu.Unlock()
	if !others {
		registry := s.questionState()
		for _, question := range registry.list(ask.parentID) {
			if question.Offline || question.CreatedAt.Before(ask.since) {
				continue
			}
			answers := map[string][]string{}
			for _, item := range question.Questions {
				answers[item.ID] = []string{text}
			}
			if _, err := registry.answer(ask.parentID, question.ID, answers, false); err == nil {
				return
			}
			_, _ = registry.answer(ask.parentID, question.ID, nil, true)
		}
	}
	go s.deliverTeamMessage(ask.parentID, text, &task.EventOrigin{Kind: "system", Title: "Milo"})
}

// memberQuestionText 把成员的提问写成给群主的一条消息：问题、每个选项和它的说明。怎么处理写在群主的规则里（成员提问），这里只提一句。
func memberQuestionText(name, node, nodeID string, items []runner.QuestionItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "【成员提问】%s（做「%s」）问：\n", name, node)
	for _, item := range items {
		b.WriteString("- " + strings.TrimSpace(item.Question))
		if item.AllowOther && len(item.Options) > 0 {
			b.WriteString("（也可以自填）")
		}
		b.WriteString("\n")
		for _, option := range item.Options {
			b.WriteString("  - 选项「" + option.Label + "」")
			if description := strings.TrimSpace(option.Description); description != "" {
				b.WriteString("：" + description)
			}
			b.WriteString("\n")
		}
	}
	fmt.Fprintf(&b, "它在等答案，先处理这件。用户看不到这段原话，按规则里「成员提问」办：能定的你定，必须用户定的换成用户看得懂的话问一次。答它：在 task.json 顶层写 `\"messages\": [{\"node\": %q, \"text\": \"答案，选项题写选项原文\"}]`，Milo 送到后会清掉。", nodeID)
	return b.String()
}
