package task

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"

	"github.com/milo-dev/milo/internal/clientpath"
	"github.com/milo-dev/milo/internal/runner"
)

// taskFilesSubdir 是任务文件目录在 <数据目录>/tasks/<id>/ 下的名字。同级的 task.json、events.jsonl、artifacts/
// 是 Milo 自己的记录，Agent 读写的那份 task.json 放进子目录，不和它们混在一起。
const taskFilesSubdir = "work"

// filesDirs 缓存每个任务的任务文件目录：位置一经确定不再变，不必每次都问设备。
var filesDirs sync.Map

// TaskFilesDir 是任务给 Agent 读写的目录（task.json、deliverables/、uploads/、history.md）在执行设备上的绝对路径。
// 放在设备上 Milo 数据目录的 tasks/<id>/work/ 下，不在项目里生成 .milo：清理项目目录不会删掉任务记录和交付物
// （用户 11-27：清理仓库时把整个 .milo 删了，正在跑的任务的安装包一起没了）。
// 旧任务的文件已经在工作目录的 .milo 里时继续用原位置，已登记的产出路径不变。
func (f *Store) TaskFilesDir(t *Task) (string, error) {
	if !runner.UUIDPattern.MatchString(t.ID) {
		return "", errors.New("invalid task ID")
	}
	key := f.Root + "\x00" + t.Device() + "\x00" + t.ID
	if dir, ok := filesDirs.Load(key); ok {
		return dir.(string), nil
	}
	workspace, err := f.TaskExecutionDirectory(t)
	if err != nil {
		return "", err
	}
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return "", err
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	legacy := filepath.Join(workspace, ".milo")
	if t.Workspace != nil {
		legacy = filepath.Join(legacy, "tasks", t.ID)
	}
	dir := ""
	if _, err := ex.Stat(ctx, filepath.Join(legacy, "task.json")); err == nil {
		dir = legacy
	} else {
		info, err := ex.Info(ctx)
		if err != nil {
			return "", err
		}
		if info.DataDir == "" {
			return "", errors.New("设备没有提供 Milo 数据目录，无法存放任务文件")
		}
		dir = clientpath.Join(info.DataDir, clientpath.Join("tasks", clientpath.Join(t.ID, taskFilesSubdir)))
	}
	filesDirs.Store(key, dir)
	return dir, nil
}

// taskDirectory 是写进会话规则的任务文件目录（以分隔符结尾）；取不到时退回旧的相对位置，规则仍然可读。
func (f *Store) taskDirectory(t *Task) string {
	dir, err := f.TaskFilesDir(t)
	if err != nil {
		if t.Workspace != nil {
			return ".milo/tasks/" + t.ID + "/"
		}
		return ".milo/"
	}
	sep := "/"
	if clientpath.IsWindows(dir) {
		sep = `\`
	}
	return strings.TrimSuffix(dir, sep) + sep
}

// TaskFileRoots 是这一轮 Agent 在工作目录之外需要读写的目录：自己的任务文件目录；
// 成员子任务的交付物写在群主的交付目录里，再加上群主的任务文件目录。
func (f *Store) TaskFileRoots(t *Task) []string {
	var roots []string
	if dir, err := f.TaskFilesDir(t); err == nil {
		roots = append(roots, dir)
	}
	if t.Parent != nil && t.Parent.TaskID != "" {
		if parent, err := f.LoadTask(t.Parent.TaskID); err == nil && parent.Device() == t.Device() {
			if dir, err := f.TaskFilesDir(parent); err == nil {
				roots = append(roots, dir)
			}
		}
	}
	return append(roots, f.groupFolderPaths(t)...)
}

// ensureDeliverables 在这一轮开始前建好交付目录（自己的，成员子任务再加群主的）：
// Agent 不用再自己新建，越界的建目录命令也就不会去问用户（用户 12-04：群聊一直要授权）。
func (f *Store) ensureDeliverables(t *Task) {
	targets := []*Task{t}
	if t.Parent != nil && t.Parent.TaskID != "" {
		if parent, err := f.LoadTask(t.Parent.TaskID); err == nil && parent.Device() == t.Device() {
			targets = append(targets, parent)
		}
	}
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	for _, item := range targets {
		if dir, err := f.TaskFilesDir(item); err == nil {
			_ = ex.MkdirAll(ctx, clientpath.Join(dir, "deliverables"), 0o700)
		}
	}
}

// TaskGroupID 是任务所属的群：群聊和群下任务记在 GroupID，成员子任务记在 Parent。
func TaskGroupID(t *Task) string {
	if t.GroupID != "" {
		return t.GroupID
	}
	if t.Parent != nil {
		return t.Parent.GroupID
	}
	return ""
}

// GroupFolderList 是任务所在群里添加的、和任务在同一台设备上的目录。
func (f *Store) GroupFolderList(t *Task) []TaskWorkspace {
	id := TaskGroupID(t)
	if id == "" || f.GroupFolders == nil {
		return nil
	}
	var list []TaskWorkspace
	for _, folder := range f.GroupFolders(id) {
		if folder.Device == t.Device() && folder.Path != "" {
			list = append(list, folder)
		}
	}
	return list
}

func (f *Store) groupFolderPaths(t *Task) []string {
	var paths []string
	for _, folder := range f.GroupFolderList(t) {
		paths = append(paths, folder.Path)
	}
	return paths
}

// fileLocation 把产出、版本或预览的路径拆成 ReadConfined 用的根目录和相对路径：
// 相对路径和工作目录内的绝对路径按工作目录；其他绝对路径必须在 roots（任务文件目录）之一里。
func fileLocation(workspace string, roots []string, name string) (string, string, bool) {
	if rel, ok := workspaceRelative(workspace, name); ok {
		return workspace, rel, true
	}
	if clientpath.IsAbs(strings.TrimSpace(name)) {
		for _, root := range roots {
			if rel, ok := workspaceRelative(root, name); ok {
				return root, rel, true
			}
		}
	}
	return "", "", false
}
