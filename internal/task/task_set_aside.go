package task

import (
	"encoding/json"
	"errors"
)

// 用户没理会的「等你」：清单后来又加了新的一批，说明用户已经往下走了。以前那一批里还在等用户的项留在原来那一批，
// 不再算作任务现在在等用户；用户也可以在界面上直接把它标成不做了，之后还能恢复。

var (
	ErrUnknownItem    = errors.New("unknown plan item")
	ErrItemNotPending = errors.New("this item can no longer be changed")
)

// SetAside 返回翻篇的项：状态是等用户（或失败），属于更早的一批，而且最新一批没做完的项都不依赖它；
// 更早那些批次里排在它后面、还没开始的项也一起留下。界面上的同名规则在 web/src/task/progressRounds.ts，两边要一致。
func (t *Task) SetAside() map[string]bool {
	latest := 0
	for _, node := range t.Plan {
		latest = max(latest, node.ActiveRound())
	}
	needed := map[string]bool{}
	for _, node := range t.Plan {
		if node.ActiveRound() == latest && !NodeFinished(node.Status) {
			for _, dep := range node.DependsOn {
				needed[dep] = true
			}
		}
	}
	aside := map[string]bool{}
	for _, node := range t.Plan {
		status := normalizedStatus(node.Status)
		if node.ActiveRound() < latest && !needed[node.ID] && (status == NodeBlocked || status == "failed") {
			aside[node.ID] = true
		}
	}
	for changed := len(aside) > 0; changed; {
		changed = false
		for _, node := range t.Plan {
			if aside[node.ID] || node.ActiveRound() == latest || needed[node.ID] || normalizedStatus(node.Status) != NodePending {
				continue
			}
			for _, dep := range node.DependsOn {
				if aside[dep] {
					aside[node.ID], changed = true, true
					break
				}
			}
		}
	}
	return aside
}

// WaitingNodes 是现在真正在等用户的项，不含已经翻篇的。
func (t *Task) WaitingNodes() []MilestoneUpdate {
	aside := t.SetAside()
	var nodes []MilestoneUpdate
	for _, node := range t.Plan {
		if status := normalizedStatus(node.Status); (status == NodeBlocked || status == "failed") && !aside[node.ID] {
			nodes = append(nodes, node)
		}
	}
	return nodes
}

// DismissItem 把一项标成用户不要了，并记下原来的状态供恢复。只能关还没开始或在等用户的项。
func (f *Store) DismissItem(t *Task, id string) error {
	return f.editItem(t, id, func(entry map[string]json.RawMessage) bool {
		status := normalizedStatus(entryString(entry, "status"))
		if status == "" {
			status = NodePending
		}
		if status != NodePending && status != NodeBlocked && status != "failed" {
			return false
		}
		setEntryString(entry, "dismissed", status)
		setEntryString(entry, "status", NodeNotApplicable)
		return true
	})
}

// RestoreItem 撤销 DismissItem，回到关掉之前的状态。
func (f *Store) RestoreItem(t *Task, id string) error {
	return f.editItem(t, id, func(entry map[string]json.RawMessage) bool {
		before := entryString(entry, "dismissed")
		if normalizedStatus(entryString(entry, "status")) != NodeNotApplicable || before != NodePending && before != NodeBlocked && before != "failed" {
			return false
		}
		setEntryString(entry, "status", before)
		delete(entry, "dismissed")
		return true
	})
}

func (f *Store) editItem(t *Task, id string, edit func(entry map[string]json.RawMessage) bool) error {
	return f.EditTaskDocument(t, func(fields map[string]json.RawMessage) error {
		found := false
		count, err := editDocumentList(fields, "plan", func(entry map[string]json.RawMessage) bool {
			if entryString(entry, "id") != id {
				return false
			}
			found = true
			return edit(entry)
		})
		if err != nil {
			return err
		}
		if !found {
			return ErrUnknownItem
		}
		if count == 0 {
			return ErrItemNotPending
		}
		return nil
	})
}
