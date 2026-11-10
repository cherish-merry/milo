//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

var (
	kernel32                       = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx                 = kernel32.NewProc("LockFileEx")
	procUnlockFileEx               = kernel32.NewProc("UnlockFileEx")
	procGetFileInformationByHandle = kernel32.NewProc("GetFileInformationByHandle")
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	// 一次锁住整个文件，和 Unix 上的 flock 语义对齐。
	lockAllBytesLow  = 0xffffffff
	lockAllBytesHigh = 0xffffffff
	// ERROR_LOCK_VIOLATION：非阻塞加锁时锁已被别的句柄占用。
	errLockViolation = syscall.Errno(33)
)

// OpenRead 以只读方式打开文件。Windows 没有 O_NOFOLLOW，改为打开前后各取一次
// 文件信息：Lstat 拿到的是链接本身，打开后拿到的是目标，两者不同就拒绝。
func OpenRead(path string) (*os.File, error) {
	before, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	after, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !os.SameFile(before, after) {
		file.Close()
		return nil, &os.PathError{Op: "open", Path: path, Err: errors.New("refusing to follow a link")}
	}
	return file, nil
}

// OpenReadFlags 是 OpenRead 使用的一组 os.Root.OpenFile 标志。
// os.Root 已经把路径限制在根目录内，这里只需要只读。
func OpenReadFlags() int {
	return os.O_RDONLY
}

// SyncDir 在 Windows 上是空操作：FlushFileBuffers 不接受目录句柄，
// 目录项改动由文件系统日志保证，改名本身已经原子。
func SyncDir(string) error {
	return nil
}

// OpenLockFile 创建或打开一个锁文件。
func OpenLockFile(path string, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, perm)
}

// Lock 用 LockFileEx 给文件加锁；blocking 为假时锁被占用就立即返回错误。
func Lock(file *os.File, exclusive, blocking bool) error {
	flags := uint32(0)
	if exclusive {
		flags |= lockfileExclusiveLock
	}
	if !blocking {
		flags |= lockfileFailImmediately
	}
	overlapped := new(syscall.Overlapped)
	ok, _, err := procLockFileEx.Call(file.Fd(), uintptr(flags), 0, lockAllBytesLow, lockAllBytesHigh, uintptr(unsafe.Pointer(overlapped)))
	if ok == 0 {
		if err != syscall.Errno(0) {
			return fmt.Errorf("lock %s: %w", file.Name(), err)
		}
		return fmt.Errorf("lock %s: %w", file.Name(), errLockViolation)
	}
	return nil
}

// Unlock 释放文件锁。
func Unlock(file *os.File) error {
	overlapped := new(syscall.Overlapped)
	ok, _, err := procUnlockFileEx.Call(file.Fd(), 0, lockAllBytesLow, lockAllBytesHigh, uintptr(unsafe.Pointer(overlapped)))
	if ok == 0 {
		if err != syscall.Errno(0) {
			return fmt.Errorf("unlock %s: %w", file.Name(), err)
		}
		return fmt.Errorf("unlock %s failed", file.Name())
	}
	return nil
}

// DirWritable 检查目录能否真正写入：Windows 没有 access(2)，用一次临时的
// 探测文件代替，判断的是实际结果而不是权限位。
func DirWritable(path string) error {
	probe, err := os.CreateTemp(path, ".milo-write-check-*")
	if err != nil {
		return err
	}
	name := probe.Name()
	probe.Close()
	return os.Remove(name)
}

type byHandleFileInformation struct {
	FileAttributes     uint32
	CreationTime       syscall.Filetime
	LastAccessTime     syscall.Filetime
	LastWriteTime      syscall.Filetime
	VolumeSerialNumber uint32
	FileSizeHigh       uint32
	FileSizeLow        uint32
	NumberOfLinks      uint32
	FileIndexHigh      uint32
	FileIndexLow       uint32
}

// HardLinkCount 返回文件的硬链接数。
func HardLinkCount(file *os.File) (uint32, bool) {
	var info byHandleFileInformation
	ok, _, _ := procGetFileInformationByHandle.Call(file.Fd(), uintptr(unsafe.Pointer(&info)))
	if ok == 0 {
		return 0, false
	}
	return info.NumberOfLinks, true
}
