package platform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// loginShellMarker 把登录 shell 启动脚本自己的输出（欢迎语、版本管理器提示）和变量值分开。
const loginShellMarker = "__milo_login_env__"

var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidEnvName 判断是不是合法的环境变量名。
func ValidEnvName(name string) bool { return envNamePattern.MatchString(name) }

// LoginShellVariable 返回用户登录 shell 里某个环境变量的值：以交互登录方式启动 $SHELL，读到的是
// ~/.zprofile、~/.zshrc 等配置文件执行之后的结果。后端不是从终端启动时（桌面应用、被其他程序拉起），
// 这些文件里导出的变量不在本进程环境里，用它补。没有导出、值为空、超时，或在 Windows 上
// （环境变量由系统提供，没有 shell 配置文件要读）都返回 false。值只返回给调用方，不写进本进程环境。
func LoginShellVariable(ctx context.Context, name string) (string, bool) {
	if runtime.GOOS == "windows" || !ValidEnvName(name) {
		return "", false
	}
	shell := os.Getenv("SHELL")
	if !filepath.IsAbs(shell) {
		shell = "/bin/sh"
		if runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		}
	}
	// 变量名作为位置参数传入，不拼进脚本；printenv 在变量不存在时什么也不输出。
	command := exec.CommandContext(ctx, shell, "-ilc", `printf '%s' "$0"; exec printenv "$1"`, loginShellMarker, name)
	// 配置文件里启动的后台任务会继承 stdout，在 shell 退出或超时被结束后仍占着管道；
	// WaitDelay 让 Output 不再等它，保留已经打印的内容。
	command.WaitDelay = time.Second
	output, _ := command.Output()
	_, value, ok := strings.Cut(string(output), loginShellMarker)
	if !ok {
		return "", false
	}
	value = strings.TrimSuffix(value, "\n")
	if strings.TrimSpace(value) == "" {
		return "", false
	}
	return value, true
}
