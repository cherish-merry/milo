//go:build !windows

package platform

import "os"

// Rename 原子替换目标文件；Unix 上改名本身是原子的，不需要重试。
func Rename(from, to string) error {
	return os.Rename(from, to)
}
