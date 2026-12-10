package task

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

// metadataSnapshot 是保存前校验要用的那部分磁盘元数据。写事件时每条都要和磁盘比对不可变字段、合并任务文档，
// 以前每次都整份读取并解析 task.json；现在按文件身份（inode、大小、修改时间）缓存，文件没变就不再读。
// 别的进程或别的写入方改了文件，身份就变了，下一次照常重读。
type metadataSnapshot struct {
	info           os.FileInfo
	raw            []byte
	document       json.RawMessage
	workspace      *TaskWorkspace
	runtime        string
	sessionRuntime string
	rounds         int
	// plan 是磁盘上的清单，带着 Milo 记的轮次和时间。
	plan []MilestoneUpdate
}

// metadataCache 以 task.json 的绝对路径为键，所有 Store 共用（同一数据目录可能有多个 Store 值）。
var metadataCache sync.Map

func (f *Store) metadataPath(id string) (string, error) {
	dir, err := f.TaskDir(id)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "task.json"), nil
}

func snapshotOf(info os.FileInfo, raw []byte, t *Task) *metadataSnapshot {
	snapshot := &metadataSnapshot{plan: append([]MilestoneUpdate(nil), t.Plan...), info: info, raw: raw, document: append(json.RawMessage(nil), t.Document...), runtime: t.Runtime, sessionRuntime: t.SessionRuntime, rounds: t.Rounds}
	if t.Workspace != nil {
		workspace := *t.Workspace
		snapshot.workspace = &workspace
	}
	return snapshot
}

func sameFile(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// diskMetadata 返回磁盘上的元数据快照；文件身份没变时直接用缓存。调用方持有任务存储锁。
func (f *Store) diskMetadata(id string) (*metadataSnapshot, error) {
	path, err := f.metadataPath(id)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(path)
	if err != nil {
		metadataCache.Delete(path)
		return nil, err
	}
	if cached, ok := metadataCache.Load(path); ok && sameFile(cached.(*metadataSnapshot).info, info) {
		return cached.(*metadataSnapshot), nil
	}
	t, raw, err := f.loadTaskMetadata(id)
	if err != nil {
		return nil, err
	}
	snapshot := snapshotOf(info, raw, t)
	metadataCache.Store(path, snapshot)
	return snapshot, nil
}

// rememberMetadata 在写完 task.json 后记下新的快照，下一条事件不必再读回来。
func (f *Store) rememberMetadata(id string, t *Task, raw []byte) {
	path, err := f.metadataPath(id)
	if err != nil {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		metadataCache.Delete(path)
		return
	}
	metadataCache.Store(path, snapshotOf(info, raw, t))
}
