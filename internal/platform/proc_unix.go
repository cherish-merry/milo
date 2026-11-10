//go:build !windows

package platform

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// resolveShims 为假：Unix 上的 npm 包装是带 shebang 的脚本，内核直接执行，不经过额外的解释器。
const resolveShims = false

// PrepareCommand 让命令在自己的进程组里运行，取消时才能把整组子进程一起结束。
func PrepareCommand(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// KillCommand 结束命令所在进程组（含它派生的工具子进程）；组已经消失时退回结束单进程。
func KillCommand(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

// TermSignals 是要求后端正常退出的信号；SIGTERM 在有活动任务时会被忽略。
func TermSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}

// TerminateSignal 是会"请求停止服务"的那个信号，用于判断它是否该被推迟。
func TerminateSignal() os.Signal {
	return syscall.SIGTERM
}

// ProcessAlive 判断进程是否还在运行，用于识别残留的单实例状态文件。
func ProcessAlive(pid int) bool {
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// IgnoreBrokenPipe 让写往已关闭管道的日志返回 EPIPE 而不是结束进程。
func IgnoreBrokenPipe() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
}
