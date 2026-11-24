package task

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/milo-dev/milo/internal/storage"
)

// 事件只追加：task.json 保存任务元数据，事件逐行写入 events.jsonl。
// 整份重写任务文件的代价随对话长度增长，长任务会把流式输出拖慢；追加写与长度无关。
const taskEventsFile = "events.jsonl"

// 流式遥测不必每条都等磁盘确认：写入已交给内核，进程崩溃不丢，
// 只有断电会丢最后几条界面文字。状态事件仍逐条落盘。
func durableEventKind(kind string) bool { return kind != "progress" }

func (f *Store) taskEventsPath(id string) (string, error) {
	dir, err := f.TaskDir(id)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, taskEventsFile), nil
}

// writeTaskEvents 一次性写出整个事件日志：旧任务首次写入时迁移内嵌事件，复制任务时写入初始对话。
func (f *Store) writeTaskEvents(id string, events []AutonomousEvent) error {
	path, err := f.taskEventsPath(id)
	if err != nil {
		return err
	}
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	for _, event := range events {
		if err = encoder.Encode(event); err != nil {
			return err
		}
	}
	return storage.SyncWrite(path, buffer.Bytes(), 0600)
}

// syncTaskEvents 保证日志已经存在：日志尚未建立而内存里有事件时先整体写出，之后才允许追加。
// 日志已存在时不比对长度，避免每条事件重新扫描整份日志；真实写入方始终先追加日志再更新元数据。
func (f *Store) syncTaskEvents(t *Task) error {
	path, err := f.taskEventsPath(t.ID)
	if err != nil {
		return err
	}
	if _, err = os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if len(t.Events) == 0 {
		return nil
	}
	return f.writeTaskEvents(t.ID, t.Events)
}

// appendTaskEvent 追加一条事件。durable 为真时等待磁盘确认。
func (f *Store) appendTaskEvent(id string, event AutonomousEvent, durable bool) error {
	path, err := f.taskEventsPath(id)
	if err != nil {
		return err
	}
	line, err := json.Marshal(event)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err = file.Write(line); err != nil {
		return err
	}
	if durable {
		if err = file.Sync(); err != nil {
			return err
		}
	}
	if err = file.Close(); err != nil {
		return err
	}
	f.changed(id)
	return nil
}

// readTaskEventsFrom 只解析序号靠后的事件：skip 是调用方已经持有的事件条数，
// 前面的行只扫描换行、不做解析。返回本次解析出的事件、日志中的总条数，
// 以及本次解析到的最后一条事件时间（用于补齐最后活动时间，不采用文件修改时间，
// 否则格式迁移会把所有任务的时间改成迁移时刻并打乱列表顺序）。
func (f *Store) readTaskEventsFrom(id string, skip int) ([]AutonomousEvent, int, time.Time, bool, error) {
	path, err := f.taskEventsPath(id)
	if err != nil {
		return nil, 0, time.Time{}, false, err
	}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, 0, time.Time{}, false, nil
	}
	if err != nil {
		return nil, 0, time.Time{}, false, err
	}
	defer file.Close()
	events, total, last := []AutonomousEvent{}, 0, time.Time{}
	reader := bufio.NewReaderSize(file, 64<<10)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			total++
			if total > skip {
				var event AutonomousEvent
				if json.Unmarshal(line, &event) == nil {
					events = append(events, event)
					if event.Time.After(last) {
						last = event.Time
					}
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return nil, 0, time.Time{}, false, readErr
		}
	}
	return events, total, last, true, nil
}

// 侧栏只显示最后一条有正文的消息，从日志末尾回溯即可，不必解析整段对话。
const taskEventTailWindow = 32 << 10

// lastTaskEventWithText 返回日志中最后一条带正文的事件，以及最后一条事件的时间。
func (f *Store) lastTaskEventWithText(id string) (*AutonomousEvent, time.Time, bool, error) {
	path, err := f.taskEventsPath(id)
	if err != nil {
		return nil, time.Time{}, false, err
	}
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, time.Time{}, false, nil
	}
	if err != nil {
		return nil, time.Time{}, false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, time.Time{}, false, err
	}
	var modified time.Time
	// 先看末尾窗口；窗口里没有带正文的事件时再回退到整份日志。
	for _, window := range []int64{taskEventTailWindow, info.Size()} {
		offset := info.Size() - window
		if offset < 0 {
			offset = 0
		}
		if _, err = file.Seek(offset, io.SeekStart); err != nil {
			return nil, modified, false, err
		}
		reader := bufio.NewReaderSize(file, 64<<10)
		if offset > 0 {
			// 窗口起点通常落在行中间，丢弃这半行。
			if _, err = reader.ReadBytes('\n'); err != nil && err != io.EOF {
				return nil, modified, false, err
			}
		}
		var found *AutonomousEvent
		for {
			line, readErr := reader.ReadBytes('\n')
			if len(bytes.TrimSpace(line)) > 0 {
				var event AutonomousEvent
				if json.Unmarshal(line, &event) == nil {
					if event.Time.After(modified) {
						modified = event.Time
					}
					if event.Text != "" {
						copy := event
						found = &copy
					}
				}
			}
			if readErr != nil {
				if readErr == io.EOF {
					break
				}
				return nil, modified, false, readErr
			}
		}
		if found != nil {
			return found, modified, true, nil
		}
		if offset == 0 {
			break
		}
	}
	return nil, modified, true, nil
}

// MigrateTaskEvents 把仍内嵌在 task.json 里的事件搬进事件日志，升级后启动时执行一次。
// 只读的历史任务不会再被写入，不迁移就一直按整份解析，列表刷新也就快不起来。
// 迁移保留原有的最后活动时间，不改变任务在列表中的顺序。
func (f *Store) MigrateTaskEvents() (int, error) {
	dirs, err := os.ReadDir(filepath.Join(f.Root, "tasks"))
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	migrated := 0
	for _, entry := range dirs {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		path, pathErr := f.taskEventsPath(id)
		if pathErr != nil {
			continue
		}
		if _, statErr := os.Stat(path); statErr == nil {
			continue
		} else if !os.IsNotExist(statErr) {
			continue
		}
		if err = f.migrateTaskEvents(id); err != nil {
			// 单个任务迁移失败不影响其他任务：它仍按旧格式工作，下次启动再试。
			fmt.Fprintf(os.Stderr, "milo: skip event migration for task %s: %v\n", id, err)
			continue
		}
		migrated++
	}
	return migrated, nil
}

func (f *Store) migrateTaskEvents(id string) error {
	unlock, err := storage.LockTaskStorage(f.Root, id)
	if err != nil {
		return err
	}
	defer unlock()
	// 持锁后重新确认：执行中的任务可能刚刚自己完成了迁移。
	path, err := f.taskEventsPath(id)
	if err != nil {
		return err
	}
	if _, err = os.Stat(path); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	t, _, err := f.loadTaskMetadata(id)
	if err != nil {
		return err
	}
	if len(t.Events) == 0 {
		return nil
	}
	if err = f.writeTaskEvents(id, t.Events); err != nil {
		return err
	}
	return f.writeTaskMetadata(t)
}
