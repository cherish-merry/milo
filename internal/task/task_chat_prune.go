package task

import "github.com/milo-dev/milo/internal/storage"

// task_chat_prune.go：群下的一件任务被彻底删除时，把它在群聊记录里留下的内容一起删掉
// （用户 12-08：删完群聊里还留着当时那句话、群主的回复和一行「已删除」，没删干净）。
// 事件日志平时只追加；这里是唯一整份改写它的地方，改完序号重排，会话续接的位置跟着改。

// topicEvent 判断一条记录是不是挂在这件任务的话题下：开任务的卡片、成员接了/做完了、转达、用户在话题里说的话。
func topicEvent(e AutonomousEvent, topicID string) bool {
	return e.Origin != nil && (e.Origin.ID == topicID || e.Origin.Topic == topicID)
}

// roundStart 是一轮对话的开头：用户或自动化发来的一条消息。
func roundStart(e AutonomousEvent) bool { return e.Kind == "user" || e.Kind == "scheduled" }

// pruneTopicEvents 返回删掉这件任务相关内容之后的记录（序号已重排），以及每条旧记录是否保留。删三样：
// 挂在这个话题下的记录；开出这件任务的那一轮（用户那句话、群主的回复、过程）；用户在话题里说话引出的群主那一轮。
// 那一轮里如果还开了别的任务，这一轮留着，只删话题下的记录。
func pruneTopicEvents(events []AutonomousEvent, topicID string) ([]AutonomousEvent, []bool) {
	opener := map[int]bool{}
	for g, e := range events {
		if e.Kind != "group_task" || e.Origin == nil || e.Origin.ID != topicID {
			continue
		}
		for u := g - 1; u >= 0; u-- {
			if other := events[u]; other.Kind == "group_task" && other.Origin != nil && other.Origin.ID != topicID {
				break
			}
			if roundStart(events[u]) {
				// 这一轮后面还开了别的任务时，这一轮不能删。
				alone := events[u].Origin == nil
				for n := u + 1; n < len(events) && !roundStart(events[n]); n++ {
					if other := events[n]; other.Kind == "group_task" && other.Origin != nil && other.Origin.ID != topicID {
						alone = false
					}
				}
				if alone {
					opener[u] = true
				}
				break
			}
		}
	}
	keep := make([]bool, len(events))
	dropping := false
	renumber := map[int]int{}
	var kept []AutonomousEvent
	for i, e := range events {
		switch {
		case roundStart(e):
			dropping = opener[i] || topicEvent(e, topicID)
			keep[i] = !dropping
		case e.Origin != nil:
			// 带来源的记录（卡片、灰字、转达）不属于哪一轮，只看是不是这个话题的。
			keep[i] = !topicEvent(e, topicID)
		default:
			keep[i] = !dropping
		}
		if keep[i] {
			next := e
			next.Seq = len(kept) + 1
			renumber[e.Seq] = next.Seq
			kept = append(kept, next)
		}
	}
	// 引用别的记录序号的（已读回执）跟着改；指向已删记录的引用清掉。
	for i := range kept {
		if kept[i].Ref != 0 {
			kept[i].Ref = renumber[kept[i].Ref]
		}
	}
	return kept, keep
}

// PruneChatTopic 从群聊任务的记录里删掉一件任务留下的内容，返回删了几条。调用方要先拿到群聊任务的锁（群聊这时不能在跑）。
func (f *Store) PruneChatTopic(chatID, topicID string) (int, error) {
	return f.pruneChat(chatID, func([]AutonomousEvent) []string { return []string{topicID} })
}

// PruneChatOrphans 删掉群聊里已经不存在的任务留下的内容（exists 报告任务还在不在）：
// 早先只删了任务、没清群聊的，和这次删除时群聊正忙没清成的，都靠它补上。调用方同样要先拿到群聊任务的锁。
func (f *Store) PruneChatOrphans(chatID string, exists func(taskID string) bool) (int, error) {
	return f.pruneChat(chatID, func(events []AutonomousEvent) []string {
		var gone []string
		seen := map[string]bool{}
		for _, e := range events {
			if e.Kind == "group_task" && e.Origin != nil && e.Origin.ID != "" && !seen[e.Origin.ID] {
				seen[e.Origin.ID] = true
				if !exists(e.Origin.ID) {
					gone = append(gone, e.Origin.ID)
				}
			}
		}
		return gone
	})
}

// pruneChat 按 topics 挑出的任务逐个清理群聊记录，一次写回；有删掉的内容时让群主忘掉它们（见 forgetPruned）。
func (f *Store) pruneChat(chatID string, topics func([]AutonomousEvent) []string) (int, error) {
	t, err := f.LoadTask(chatID)
	if err != nil {
		return 0, err
	}
	original := len(t.Events)
	// 会话续接靠「已经发给模型的是前多少条」和这一段的摘要判断哪些消息答过了：当前会话的和暂存的旧会话的都要跟着重算，
	// 否则对不上，剩下的旧消息会被当成没答过的重发一遍。
	var deliveries []*TaskContextDelivery
	if t.ContextDelivery != nil {
		next := *t.ContextDelivery
		t.ContextDelivery = &next
		deliveries = append(deliveries, t.ContextDelivery)
	}
	for key, parked := range t.RuntimeSessions {
		if parked.Delivery != nil {
			next := *parked.Delivery
			parked.Delivery = &next
			t.RuntimeSessions[key] = parked
			deliveries = append(deliveries, parked.Delivery)
		}
	}
	valid := make([]bool, len(deliveries))
	for i, d := range deliveries {
		valid[i] = d.Events >= 0 && d.Events <= original
	}
	kept := t.Events
	for _, topicID := range topics(t.Events) {
		next, keep := pruneTopicEvents(kept, topicID)
		for i, d := range deliveries {
			if !valid[i] {
				continue
			}
			still := 0
			for _, ok := range keep[:d.Events] {
				if ok {
					still++
				}
			}
			d.Events = still
		}
		kept = next
	}
	removed := original - len(kept)
	if removed == 0 {
		return 0, nil
	}
	for i, d := range deliveries {
		if valid[i] {
			d.Prefix = contextHash(kept[:d.Events])
		}
	}
	unlock, err := storage.LockTaskStorage(f.Root, chatID)
	if err != nil {
		return 0, err
	}
	err = f.writeTaskEvents(chatID, kept)
	unlock()
	if err != nil {
		return 0, err
	}
	t.Events = kept
	return removed, f.forgetPruned(t)
}

// forgetPruned 让群主忘掉刚从记录里删掉的内容：模型会话里的旧对话改不了，所以丢掉这个会话，下一轮换新的，
// 开场只带（已经清过的）记录里最近几轮；history.md 也照清过的记录重写，群主去翻也翻不到。
// 用户删掉一件任务就是不再关心它，群主之后不该再提起（用户 12-08）。
func (f *Store) forgetPruned(t *Task) error {
	if err := f.writeChatHistory(t); err != nil {
		return err
	}
	if t.Session == "" {
		return f.SaveTask(t)
	}
	parkSession(t)
	return f.TaskEvent(t, AutonomousEvent{Kind: "session_rotated"})
}
