package flow

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

var ErrBusy = errors.New("record is busy; retry after execution completes")
var ErrConfirmation = errors.New("confirmation must match the current name")

// OwnedDir 拒绝路径穿越及存储祖先目录中的符号链接。
// 配置的根目录可信，但集合或记录均不得重定向到根目录之外。
func OwnedDir(root, kind, id string) (string, error) {
	if (kind != "runs" && kind != "conversations" && kind != "tasks") || !ValidID(id) {
		return "", errors.New("invalid record ID")
	}
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(resolved, kind, id)
	for _, p := range []string{filepath.Join(resolved, kind), dir} {
		info, e := os.Lstat(p)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return "", e
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("unsafe storage directory: %s", kind)
		}
	}
	return dir, nil
}

func LockRecord(root, kind, id string, exclusive bool) (func(), error) {
	return lockRecord(root, kind, id, exclusive, "")
}

func lockRecord(root, kind, id string, exclusive bool, suffix string) (func(), error) {
	return lockRecordMode(root, kind, id, exclusive, suffix, false)
}

// 短暂的存储事务独立于执行租约，允许运行期间修改名称，但与删除互斥。
func LockTaskStorage(root, id string) (func(), error) {
	return lockRecordMode(root, "tasks", id, true, ".storage", true)
}

func lockRecordMode(root, kind, id string, exclusive bool, suffix string, wait bool) (func(), error) {
	if _, err := OwnedDir(root, kind, id); err != nil {
		return nil, err
	}
	locks := filepath.Join(root, ".record-locks")
	if err := os.Mkdir(locks, 0700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	info, err := os.Lstat(locks)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("unsafe lock directory")
	}
	path := filepath.Join(locks, kind+"-"+id+suffix)
	fd, err := syscall.Open(path, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	// The execution lease belongs to Milo, never to an Agent process. Keep the
	// explicit call as defense in depth on platforms where open flags vary.
	syscall.CloseOnExec(fd)
	f := os.NewFile(uintptr(fd), path)
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
		if !wait {
			mode |= syscall.LOCK_NB
		}
	}
	if err = syscall.Flock(fd, mode); err != nil {
		f.Close()
		return nil, ErrBusy
	}
	unlock := func() { syscall.Flock(fd, syscall.LOCK_UN); f.Close() }
	if _, err = os.Lstat(path + ".deleted"); err == nil {
		unlock()
		return nil, os.ErrNotExist
	} else if !os.IsNotExist(err) {
		unlock()
		return nil, err
	}
	if _, err = OwnedDir(root, kind, id); err != nil {
		unlock()
		return nil, err
	}
	return unlock, nil
}

// RemoveOwnedRecord 要求持有独占的 LockRecord 租约。
// RemoveAll 解除后代符号链接而不跟随它们；不使用任何已存储的外部路径。
func RemoveOwnedRecord(root, kind, id string) error {
	if kind == "tasks" {
		unlock, err := LockTaskStorage(root, id)
		if err != nil {
			return err
		}
		defer unlock()
	}
	dir, err := OwnedDir(root, kind, id)
	if err != nil {
		return err
	}
	if _, err = os.Lstat(dir); err != nil {
		return err
	}
	marker := filepath.Join(root, ".record-locks", kind+"-"+id+".deleted")
	// 先删除：发生 I/O 失败时不得报告成功或隐藏仍保留的数据。
	if err = os.RemoveAll(dir); err != nil {
		return err
	}
	return SyncWrite(marker, nil, 0600)
}
