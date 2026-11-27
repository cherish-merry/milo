package task

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/milo-dev/milo/internal/clientpath"
	"github.com/milo-dev/milo/internal/executor"
)

var (
	// ErrFileTooLarge 表示文件超过界面预览的上限。
	ErrFileTooLarge = errors.New("文件太大，这里不预览；用本机应用打开")
	// ErrFileOutsideWorkspace 表示路径不在任务工作目录内（或指向目录本身）。
	ErrFileOutsideWorkspace = errors.New("只预览任务工作目录内的文件")
)

// OpenTaskFile 打开任务工作目录（或任务文件目录）里的一个文件供界面预览（Agent 在过程里读过的图片）。
// 不保存副本、不核对版本：看到的就是现在磁盘上的内容。路径相对工作目录，或是工作目录内的绝对路径；
// 文件可能在用户设备上，按受限读取逐级校验路径，和产物一样分块取回。
func (f *Store) OpenTaskFile(taskID, name string, limit int64) (io.ReadCloser, int64, error) {
	t, err := f.LoadTask(taskID)
	if err != nil {
		return nil, 0, err
	}
	workspace, err := f.TaskExecutionDirectory(t)
	if err != nil {
		return nil, 0, err
	}
	base, rel, ok := fileLocation(workspace, f.TaskFileRoots(t), name)
	if !ok {
		return nil, 0, ErrFileOutsideWorkspace
	}
	ex, err := f.ExecutorFor(t)
	if err != nil {
		return nil, 0, err
	}
	ctx, cancel := workspaceContext()
	defer cancel()
	file, err := ex.ReadConfined(ctx, executor.ConfinedRead{Base: base, Name: rel})
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", os.ErrNotExist, err)
	}
	if file.Size > limit {
		return nil, 0, ErrFileTooLarge
	}
	return &confinedReader{ex: ex, base: base, name: rel, size: file.Size}, file.Size, nil
}

// workspaceRelative 把路径换算成相对工作目录的干净形式：相对路径不能跳出去（..），绝对路径必须在工作目录内，
// 工作目录本身不算文件。执行器的受限读取只接受这种形式。
func workspaceRelative(workspace, name string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false
	}
	if clientpath.IsAbs(name) {
		clean, root := clientpath.Clean(name), clientpath.Clean(workspace)
		if clean == root || !clientpath.Within(clean, root) {
			return "", false
		}
		name = strings.TrimLeft(strings.TrimPrefix(clean, root), `/\`)
	}
	name = strings.ReplaceAll(name, `\`, "/")
	if name == "" || !filepath.IsLocal(name) || path.Clean(name) != name {
		return "", false
	}
	return name, true
}
