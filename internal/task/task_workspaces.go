package task

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/flow"
)

// TaskWorkspace 是任务创建时固定的目录快照，不跟随全局选择变化。
// Device 为空表示目录在 Milo 服务所在的机器上；否则在该设备上，经 agentd 访问。
type TaskWorkspace struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Path   string `json:"path"`
	Device string `json:"device,omitempty"`
	// Managed 表示目录由 Milo 为任务新建（在设备上执行、没选工作目录的任务），不是用户选择的已有目录。
	// 创建任务时传入 Managed 的工作目录，表示在其 Device 上新建一个独立目录，原 Path 不沿用。
	Managed   bool      `json:"managed,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

func lockWorkspaceRegistry(root string) (func(), error) {
	fd, err := syscall.Open(filepath.Join(root, ".task-workspaces.lock"), syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(fd, syscall.LOCK_EX); err != nil {
		syscall.Close(fd)
		return nil, err
	}
	return func() { syscall.Flock(fd, syscall.LOCK_UN); syscall.Close(fd) }, nil
}

// ListTaskWorkspaces 列出某台设备上已登记的工作目录；空设备名是 Milo 服务所在的机器。
func (f *Store) ListTaskWorkspaces(device string) ([]TaskWorkspace, error) {
	items, err := f.readWorkspaceRegistry()
	if err != nil {
		return nil, err
	}
	visible := []TaskWorkspace{}
	for _, item := range items {
		if item.Device == device {
			visible = append(visible, item)
		}
	}
	return visible, nil
}

func (f *Store) readWorkspaceRegistry() ([]TaskWorkspace, error) {
	items := []TaskWorkspace{}
	data, err := os.ReadFile(filepath.Join(f.Root, "task-workspaces.json"))
	if os.IsNotExist(err) {
		return items, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal(data, &items); err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].UpdatedAt.After(items[j].UpdatedAt) })
	return items, nil
}

// WorkspaceExecutor 是设备的执行器，目录选择和登记都在那台设备上进行。
func (f *Store) WorkspaceExecutor(device string) (executor.Executor, error) {
	return f.Exec.For(device)
}

// createWorkspaceDirectory 在设备的 Milo 目录下新建一个空目录。
func createWorkspaceDirectory(ctx context.Context, ex executor.Executor, parts ...string) (string, error) {
	info, err := ex.Info(ctx)
	if err != nil {
		return "", err
	}
	if info.DataDir == "" {
		return "", errors.New("设备没有提供 Milo 数据目录")
	}
	path, err := filepath.Abs(filepath.Join(append([]string{info.DataDir}, parts...)...))
	if err != nil {
		return "", err
	}
	if err = ex.MkdirAll(ctx, filepath.Dir(path), 0700); err != nil {
		return "", err
	}
	if err = ex.Mkdir(ctx, path, 0700); err != nil {
		return "", err
	}
	return path, nil
}

func (f *Store) RegisterTaskWorkspace(device, name, path string, create bool) (*TaskWorkspace, error) {
	name = strings.TrimSpace(name)
	if len([]rune(name)) > 80 || strings.ContainsAny(name, "\r\n") {
		return nil, errors.New("工作空间名称最多 80 字且不能换行")
	}
	ex, err := f.WorkspaceExecutor(device)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(f.Root, 0700); err != nil {
		return nil, err
	}
	unlock, err := lockWorkspaceRegistry(f.Root)
	if err != nil {
		return nil, err
	}
	defer unlock()
	items, err := f.readWorkspaceRegistry()
	if err != nil {
		return nil, err
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	id := f.NewID()
	if create {
		if name == "" {
			name = f.Now().Format("2006-01-02-15-04-05")
		}
		if path, err = createWorkspaceDirectory(ctx, ex, "workspaces", id); err != nil {
			return nil, err
		}
	}
	path, err = ex.CheckDir(ctx, path)
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = filepath.Base(path)
	}
	item := TaskWorkspace{ID: id, Name: name, Path: path, Device: device, UpdatedAt: f.Now().UTC()}
	for i, old := range items {
		if old.Path == path && old.Device == device {
			item.ID = old.ID
			items = append(items[:i], items[i+1:]...)
			break
		}
	}
	items = append(items, item)
	data, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	if err = flow.SyncWrite(filepath.Join(f.Root, "task-workspaces.json"), data, 0600); err != nil {
		return nil, err
	}
	return &item, nil
}

func (f *Store) ResolveTaskWorkspace(id string) (*TaskWorkspace, error) {
	if id == "" {
		return nil, nil
	}
	items, err := f.readWorkspaceRegistry()
	if err != nil {
		return nil, err
	}
	for _, item := range items {
		if item.ID == id {
			ex, err := f.Exec.For(item.Device)
			if err != nil {
				return nil, err
			}
			ctx, cancel := workspaceContext()
			defer cancel()
			canonical, err := ex.CheckDir(ctx, item.Path)
			if err != nil {
				return nil, err
			}
			if canonical != item.Path {
				return nil, errors.New("工作空间目录已变化，请重新选择")
			}
			return &item, nil
		}
	}
	return nil, errors.New("工作空间不存在，请重新选择")
}

// newManagedWorkspace 在设备的 Milo 目录下为任务建独立工作目录；不登记到工作空间列表。
func (f *Store) newManagedWorkspace(device, taskID string) (*TaskWorkspace, error) {
	ex, err := f.Exec.For(device)
	if err != nil {
		return nil, err
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	path, err := createWorkspaceDirectory(ctx, ex, "tasks", taskID)
	if err != nil {
		return nil, err
	}
	if path, err = ex.CheckDir(ctx, path); err != nil {
		return nil, err
	}
	return &TaskWorkspace{Name: "任务目录", Path: path, Device: device, Managed: true, UpdatedAt: f.Now().UTC()}, nil
}

func (f *Store) TaskExecutionDirectory(t *Task) (string, error) {
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return "", err
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	if t.Workspace != nil {
		path, err := ex.CheckDir(ctx, t.Workspace.Path)
		if err != nil {
			return "", err
		}
		if path != t.Workspace.Path {
			return "", errors.New("任务固定目录已变化，拒绝切换工作空间")
		}
		return path, nil
	}
	dir, err := f.TaskDir(t.ID)
	if err != nil {
		return "", err
	}
	dir = filepath.Join(dir, "workspace")
	return dir, ex.MkdirAll(ctx, dir, 0700)
}
