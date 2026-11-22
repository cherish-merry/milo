//go:build windows

package platform

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// Rename 原子替换目标文件。Windows 上杀毒软件和索引器会短暂占用刚写完的文件，
// 那一刻 MoveFileEx 会返回 Access denied 或 sharing violation；稍等重试就能过去，
// 不重试的话用户看到的是"保存时报错"。
func Rename(from, to string) error {
	delay := 10 * time.Millisecond
	var err error
	for attempt := 0; attempt < 5; attempt++ {
		if err = os.Rename(from, to); err == nil {
			return nil
		}
		if !retryableRename(err) {
			return err
		}
		time.Sleep(delay)
		delay *= 2
	}
	return err
}

// retryableRename 判断错误是不是"文件正被短暂占用"，这类错误重试有效。
// syscall 没有导出这两个错误码，直接按 Win32 的数值比较：
// ERROR_ACCESS_DENIED=5，ERROR_SHARING_VIOLATION=32。
func retryableRename(err error) bool {
	return errors.Is(err, syscall.Errno(32)) ||
		errors.Is(err, syscall.Errno(5)) ||
		errors.Is(err, os.ErrPermission)
}
