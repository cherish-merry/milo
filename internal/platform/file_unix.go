//go:build !windows

package platform

import (
	"os"
	"syscall"
)

// OpenRead 以只读方式打开文件，不跟随最后一级符号链接，也不会在 FIFO 上阻塞。
func OpenRead(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

// OpenReadFlags 是 OpenRead 使用的一组 os.Root.OpenFile 标志。
func OpenReadFlags() int {
	return os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
}

// OpenLockFile 创建或打开一个锁文件：读写、不跟随符号链接、执行时不泄漏给子进程。
func OpenLockFile(path string, perm os.FileMode) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, uint32(perm.Perm()))
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

// Lock 对已打开的文件加锁；blocking 为假时锁被占用就立即返回错误。
func Lock(file *os.File, exclusive, blocking bool) error {
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	if !blocking {
		mode |= syscall.LOCK_NB
	}
	return syscall.Flock(int(file.Fd()), mode)
}

// Unlock 释放文件锁。
func Unlock(file *os.File) error {
	return syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
}

// SyncDir 把目录项改动刷到磁盘，先写临时文件再改名才真正落盘。
func SyncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// DirWritable 检查当前用户对目录是否有读、写和进入权限。
func DirWritable(path string) error {
	return syscall.Access(path, 7)
}

// HardLinkCount 返回文件的硬链接数；平台不支持时返回 false。
func HardLinkCount(file *os.File) (uint32, bool) {
	var stat syscall.Stat_t
	if err := syscall.Fstat(int(file.Fd()), &stat); err != nil {
		return 0, false
	}
	return uint32(stat.Nlink), true
}
