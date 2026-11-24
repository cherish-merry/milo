package task

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/milo-dev/milo/internal/storage"
)

// TaskScheduleEntry 是调度器每 10 秒扫描时需要的那点任务信息。
type TaskScheduleEntry struct {
	ID        string
	Archived  bool
	Schedules []TaskSchedule
}

type scheduleIndexEntry struct {
	info      os.FileInfo
	archived  bool
	schedules []TaskSchedule
}

// scheduleIndex 以 task.json 路径为键缓存调度字段，文件身份（inode、大小、修改时间）不变就不再读。
// 以前每次扫描都完整载入每个任务（含整段事件日志），任务一多，后台每 10 秒要读几百 MB。
var scheduleIndex sync.Map

// ListTaskSchedules 列出所有任务的定时计划，只读 task.json 里的调度字段，并按文件身份缓存。
// 读不了的任务跳过（与 ListTasks 一致）。返回的计划是副本，调用方修改不影响缓存。
func (f *Store) ListTaskSchedules() ([]TaskScheduleEntry, error) {
	dirs, err := os.ReadDir(filepath.Join(f.Root, "tasks"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries := make([]TaskScheduleEntry, 0, len(dirs))
	for _, d := range dirs {
		if !d.IsDir() || !storage.ValidID(d.Name()) {
			continue
		}
		path := filepath.Join(f.Root, "tasks", d.Name(), "task.json")
		info, err := os.Stat(path)
		if err != nil {
			scheduleIndex.Delete(path)
			continue
		}
		cached, ok := scheduleIndex.Load(path)
		if !ok || !sameFile(cached.(*scheduleIndexEntry).info, info) {
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var record struct {
				Archived  bool           `json:"archived,omitempty"`
				Schedules []TaskSchedule `json:"schedules,omitempty"`
			}
			if err = json.Unmarshal(data, &record); err != nil {
				continue
			}
			cached = &scheduleIndexEntry{info: info, archived: record.Archived, schedules: record.Schedules}
			scheduleIndex.Store(path, cached)
		}
		entry := cached.(*scheduleIndexEntry)
		entries = append(entries, TaskScheduleEntry{ID: d.Name(), Archived: entry.archived, Schedules: append([]TaskSchedule(nil), entry.schedules...)})
	}
	return entries, nil
}
