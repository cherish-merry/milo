package task

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// 清单项按「事件」归：一件事从用户提出到他不再提为止，中间的追问、返工、修它带出的问题都算同一件，界面上是同一张卡片。
// 归哪件由 Agent 在 UpdateProgress 里写（event 是这件事的名字，同名就是同一件；event_note 是它现在怎样的一句话）。
// 没写就接在最近那件后面，不会因为用户多说了一句话就多出一件。旧任务没归过的项由 Agent 用 events 一次归好。

// itemEvents 是 UpdateProgress 的 events：一次把几项归到一件事。
type itemEvents struct {
	Name  string   `json:"name"`
	Note  string   `json:"note"`
	Items []string `json:"items"`
}

func entryEvent(item map[string]json.RawMessage) string {
	return strings.TrimSpace(entryString(item, "event"))
}

// latestEvent 是清单里最后一个归过的事件；skip 是正在归的那一项。
func latestEvent(plan []map[string]json.RawMessage, skip int) string {
	for i := len(plan) - 1; i >= 0; i-- {
		if name := entryEvent(plan[i]); i != skip && name != "" {
			return name
		}
	}
	return ""
}

func eventNames(plan []map[string]json.RawMessage) []string {
	var names []string
	seen := map[string]bool{}
	for _, item := range plan {
		if name := entryEvent(item); name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names
}

// setEventNote 记一件事的现状：一件事只留最新一句，写在刚改的那一项上，别的项上的清掉。
func setEventNote(plan []map[string]json.RawMessage, index int, note string) {
	name := entryEvent(plan[index])
	for i, item := range plan {
		if i != index && entryEvent(item) == name {
			delete(item, "event_note")
		}
	}
	setEntryString(plan[index], "event_note", note)
}

// assignEvents 把几项一次归到各自的事件，返回给 Agent 的一句结果。
func assignEvents(plan []map[string]json.RawMessage, events []itemEvents) (string, error) {
	index := map[string]int{}
	for i, item := range plan {
		index[entryString(item, "id")] = i
	}
	for _, event := range events {
		if strings.TrimSpace(event.Name) == "" || len(event.Items) == 0 {
			return "", fmt.Errorf("events 里每件事都要有 name 和 items")
		}
		for _, id := range event.Items {
			if _, ok := index[id]; !ok {
				return "", fmt.Errorf("清单里没有 id 为 %q 的项", id)
			}
		}
	}
	for _, event := range events {
		last := 0
		for _, id := range event.Items {
			item := plan[index[id]]
			setEntryString(item, "event", strings.TrimSpace(event.Name))
			delete(item, "event_note")
			last = max(last, index[id])
		}
		if note := strings.TrimSpace(event.Note); note != "" {
			setEventNote(plan, last, note)
		}
	}
	var left []string
	for _, item := range plan {
		if entryEvent(item) == "" {
			left = append(left, entryString(item, "id"))
		}
	}
	if len(left) > 0 {
		return "已归好；还没归的项：" + strings.Join(left, "、") + "。", nil
	}
	return "清单都归到事件了：" + strings.Join(eventNames(plan), "、") + "。", nil
}

// ActiveRound 是这一项最近一次有进展的轮次。
func (m MilestoneUpdate) ActiveRound() int { return max(m.Round, m.Touched) }

// recordTimes 按状态变化记下开始和停下来的时间；old 是这一项之前的样子（新出现的项是零值）。文档里写的时间不算。
func (m *MilestoneUpdate) recordTimes(old MilestoneUpdate, now time.Time) {
	m.StartedAt, m.FinishedAt = old.StartedAt, old.FinishedAt
	before, after := normalizedStatus(old.Status), normalizedStatus(m.Status)
	if before == after || old.Dismissed != m.Dismissed {
		return
	}
	switch {
	case after == NodeInProgress:
		m.StartedAt, m.FinishedAt = &now, nil
	case NodeFinished(m.Status) || after == NodeBlocked || after == "failed":
		if before != NodeInProgress {
			m.StartedAt = &now
		}
		m.FinishedAt = &now
	}
}

// keepItemRecords 在保存时合并新旧文档之后用：合并会先退回磁盘上的旧文档再读最新的，这一退一进不是真的进展。
// 一项的状态和现状跟磁盘或内存里记过的一样，就沿用当时记的轮次和时间；两边都有取更近的。
func keepItemRecords(plan []MilestoneUpdate, recorded [][]MilestoneUpdate) {
	for i := range plan {
		item := &plan[i]
		var best *MilestoneUpdate
		for _, list := range recorded {
			for k := range list {
				known := &list[k]
				if known.ID != item.ID || normalizedStatus(known.Status) != normalizedStatus(item.Status) || known.Event != item.Event || known.EventNote != item.EventNote || known.Dismissed != item.Dismissed {
					continue
				}
				if best == nil || known.ActiveRound() > best.ActiveRound() || known.StartedAt != nil && (best.StartedAt == nil || known.StartedAt.After(*best.StartedAt)) {
					best = known
				}
			}
		}
		if best != nil {
			item.Round, item.Touched, item.StartedAt, item.FinishedAt = best.Round, best.Touched, best.StartedAt, best.FinishedAt
		}
	}
}
