//go:build !windows

package platform

import "os"

// ShowError 在非 Windows 平台上是空操作：打包的 macOS 客户端有自己的失败提示。
func ShowError(title, message string) {}

// OpenAppWindow 在非 Windows 平台上不可用，调用方退回系统默认浏览器或 open(1)。
func OpenAppWindow(url, profileDir string) (*os.Process, <-chan struct{}) { return nil, nil }

// RestrictedProcess 在非 Windows 平台上没有意义：进程的完整性级别只在 Windows 上区分。
func RestrictedProcess() bool { return false }
