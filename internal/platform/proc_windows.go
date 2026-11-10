//go:build windows

package platform

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"unsafe"
)

var (
	procOpenProcess        = kernel32.NewProc("OpenProcess")
	procGetExitCodeProcess = kernel32.NewProc("GetExitCodeProcess")
)

const (
	processQueryLimitedInformation = 0x1000
	stillActive                    = 259
)

// resolveShims 为真：.cmd 包装脚本要经过 cmd.exe，参数会被改写（见 ResolveCommand）。
const resolveShims = true

// PrepareCommand 让命令在自己的控制台进程组里运行，Ctrl+C 不会打到父进程。
func PrepareCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP}
}

// KillCommand 结束命令进程树。Windows 没有进程组信号，用 taskkill /T 收掉
// node 包装进程派生的子进程；taskkill 不可用时退回结束单个进程。
func KillCommand(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	kill := exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid))
	kill.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := kill.Run(); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

// TermSignals 是要求后端正常退出的信号。Windows 只支持 Ctrl+C（os.Interrupt）；
// 关闭控制台窗口时系统直接结束进程，不经过这里。
func TermSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}

// TerminateSignal 在 Windows 上没有对应信号：Ctrl+C 总是立即生效。
func TerminateSignal() os.Signal {
	return nil
}

// ProcessAlive 判断进程是否还在运行，用于识别残留的单实例状态文件。
func ProcessAlive(pid int) bool {
	handle, _, _ := procOpenProcess.Call(processQueryLimitedInformation, 0, uintptr(uint32(pid)))
	if handle == 0 {
		return false
	}
	defer syscall.CloseHandle(syscall.Handle(handle))
	var code uint32
	ok, _, _ := procGetExitCodeProcess.Call(handle, uintptr(unsafe.Pointer(&code)))
	if ok == 0 {
		return false
	}
	return code == stillActive
}

// IgnoreBrokenPipe 在 Windows 上是空操作：没有 SIGPIPE，写坏管道只会返回错误。
func IgnoreBrokenPipe() {}
