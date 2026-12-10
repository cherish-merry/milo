package server

import (
	"errors"
	"os"
	"time"

	"github.com/milo-dev/milo/internal/storage"
	"github.com/milo-dev/milo/internal/task"
)

// task_delete.go：彻底删除一件任务时连带处理它派给成员的子任务（用户 12-08：群里的任务越积越多，要能直接删，不进回收区）。
// 群下的任务正在跑也能删：先停下它和子任务，等收尾，再删目录。任务改过的项目文件不属于任务，不动。

// childTaskIDs 返回这件任务派出去的子任务（含子任务再派出的）。
func (s *Service) childTaskIDs(id string) []string {
	all, err := s.Store.ListTaskSummaries()
	if err != nil {
		return nil
	}
	seen := map[string]bool{id: true}
	var children []string
	for changed := true; changed; {
		changed = false
		for i := range all {
			t := &all[i]
			if t.Parent != nil && seen[t.Parent.TaskID] && !seen[t.ID] {
				seen[t.ID] = true
				children = append(children, t.ID)
				changed = true
			}
		}
	}
	return children
}

// stopTaskTree 停下任务和它的子任务，并等它们这一轮收尾（最多 5 秒），之后才拿得到任务的锁。
func (s *Service) stopTaskTree(id string) {
	ids := append([]string{id}, s.childTaskIDs(id)...)
	for _, taskID := range ids {
		s.cancelTask(taskID)
	}
	for _, taskID := range ids {
		for i := 0; i < 50 && s.taskActive(taskID); i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
}

// removeTaskRecords 删掉这些任务的目录。刚结束的那一轮可能还有收尾的写入，删目录会撞上“directory not empty”，隔一会儿再试几次。
func (s *Service) removeTaskRecords(ids []string) error {
	for _, taskID := range ids {
		var err error
		for attempt := 0; attempt < 10; attempt++ {
			err = storage.RemoveOwnedRecord(s.Store.Root, "tasks", taskID)
			if err == nil || errors.Is(err, os.ErrNotExist) {
				err = nil
				break
			}
			time.Sleep(200 * time.Millisecond)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// pruneGroupTopic 在群下的任务删掉之后，把群聊里它留下的内容一起删掉：当时那句话、群主的回复、话题下的记录。
func (s *Service) pruneGroupTopic(t *task.Task) {
	if t == nil || t.GroupID == "" || t.ChatOnly() || t.Parent != nil {
		return
	}
	if group, err := s.team().LoadGroup(t.GroupID); err == nil {
		s.pruneGroupChat(group.ChatTask, 15)
	}
}

// pruneGroupChat 清掉一个群聊里已经不存在的任务留下的内容。群聊正在跑时拿不到锁，按 attempts 每 200ms 再试；
// 还是拿不到就不动记录（界面上这些话题照样不显示，下次删除或下次启动时再清），不为了清记录去打断群聊。
func (s *Service) pruneGroupChat(chatID string, attempts int) int {
	if chatID == "" {
		return 0
	}
	exists := func(id string) bool {
		dir, err := s.Store.TaskDir(id)
		if err != nil {
			return false
		}
		_, err = os.Stat(dir)
		return err == nil
	}
	for attempt := 0; attempt < attempts; attempt++ {
		unlock, lockErr := storage.LockRecord(s.Store.Root, "tasks", chatID, true)
		if lockErr == nil {
			removed, _ := s.Store.PruneChatOrphans(chatID, exists)
			unlock()
			return removed
		}
		if !errors.Is(lockErr, storage.ErrBusy) {
			return 0
		}
		time.Sleep(200 * time.Millisecond)
	}
	return 0
}

// PruneDeletedGroupTopics 在启动时把各个群聊里已删任务留下的内容清一遍，返回清了几条记录：
// 补上早先只删任务没清群聊的那些（用户 12-08：删完群聊里还留着当时那句话和群主的回复）。
func (s *Service) PruneDeletedGroupTopics() int {
	groups, err := s.team().ListGroups()
	if err != nil {
		return 0
	}
	removed := 0
	for _, group := range groups {
		removed += s.pruneGroupChat(group.ChatTask, 1)
	}
	return removed
}
