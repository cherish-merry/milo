package toolbridge

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/milo-dev/milo/internal/executor"
)

// serverExec 是推理服务器上开放目录（记忆目录）的执行器：文件读写在本机完成，
// 写入受目录配额限制；不执行任何命令——命令只在用户电脑上执行。
type serverExec struct {
	executor.Local
	dir *ServerDir
}

var errServerCommand = errors.New("云端服务器上不能执行命令；命令请用 Bash 在用户电脑上执行")

func (e *serverExec) Run(context.Context, executor.Command) (executor.Result, error) {
	e.dir.rejected.Add(1)
	return executor.Result{}, errServerCommand
}

func (e *serverExec) WriteFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error {
	if err := e.allow(path, int64(len(data)), false); err != nil {
		return err
	}
	return e.Local.WriteFile(ctx, path, data, perm)
}

func (e *serverExec) CreateFile(ctx context.Context, path string, data []byte, perm fs.FileMode) error {
	if err := e.allow(path, int64(len(data)), false); err != nil {
		return err
	}
	return e.Local.CreateFile(ctx, path, data, perm)
}

func (e *serverExec) AppendFile(ctx context.Context, path string, data []byte) error {
	if err := e.allow(path, int64(len(data)), true); err != nil {
		return err
	}
	return e.Local.AppendFile(ctx, path, data)
}

// allow 检查写完之后目录是否还在配额内：size 是新内容的大小，appending 时在原文件大小上追加。
func (e *serverExec) allow(path string, size int64, appending bool) error {
	d := e.dir
	if d.MaxBytes <= 0 && d.MaxFiles <= 0 {
		return nil
	}
	target := filepath.Clean(path)
	var total int64
	files, exists := 0, false
	_ = filepath.WalkDir(d.Dir, func(p string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return nil
		}
		if filepath.Clean(p) == target {
			exists = true
			if appending {
				total += info.Size()
			}
			files++
			return nil
		}
		total += info.Size()
		files++
		return nil
	})
	if !exists {
		files++
	}
	if d.MaxBytes > 0 && total+size > d.MaxBytes {
		d.rejected.Add(1)
		return fmt.Errorf("记忆目录已满：总大小上限 %d KB，写入后会是 %d KB。请先整理或删掉不需要的记忆", d.MaxBytes>>10, (total+size)>>10)
	}
	if d.MaxFiles > 0 && files > d.MaxFiles {
		d.rejected.Add(1)
		return fmt.Errorf("记忆目录的文件已达上限（%d 个），请先合并或删掉不需要的记忆文件", d.MaxFiles)
	}
	return nil
}

var _ executor.Executor = (*serverExec)(nil)
