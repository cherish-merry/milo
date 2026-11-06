// Package platform 收拢 Milo 需要的、随操作系统不同的底层能力：
// 文件锁、不跟随符号链接的打开、进程组与信号，以及执行命令用的 shell。
// Unix 与 Windows 各有一份实现，调用方不直接接触 syscall。
package platform

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// DefaultShell 返回执行脚本用的 shell 路径（不含参数）。
// MILO_SHELL 可以显式指定；否则优先使用本机的 POSIX shell（Windows 上是 Git Bash 一类），
// 最后才退回系统自带的命令解释器。
func DefaultShell() string {
	if shell := strings.TrimSpace(os.Getenv("MILO_SHELL")); shell != "" {
		return shell
	}
	if shell := POSIXShell(); shell != "" {
		return shell
	}
	return nativeShell()
}

// POSIXShell 返回本机可用的 POSIX shell；Windows 没装 Git Bash 时返回空字符串。
func POSIXShell() string {
	if runtime.GOOS != "windows" {
		if shell := loginShell(); shell != "" {
			return shell
		}
		if _, err := os.Stat("/bin/sh"); err == nil {
			return "/bin/sh"
		}
		return ""
	}
	for _, candidate := range posixShellCandidates() {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// loginShell 是 Unix 上用户登录用的 shell；没有配置时返回空字符串。
func loginShell() string {
	shell := strings.TrimSpace(os.Getenv("SHELL"))
	if filepath.IsAbs(shell) {
		if info, err := os.Stat(shell); err == nil && !info.IsDir() {
			return shell
		}
	}
	return ""
}

// posixShellCandidates 列出 Windows 上常见安装位置的 bash/sh。
func posixShellCandidates() []string {
	var candidates []string
	if path, err := exec.LookPath("bash"); err == nil {
		candidates = append(candidates, path)
	}
	for _, root := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA") + `\Programs`} {
		if root == "" {
			continue
		}
		candidates = append(candidates,
			filepath.Join(root, "Git", "bin", "bash.exe"),
			filepath.Join(root, "Git", "usr", "bin", "bash.exe"),
			filepath.Join(root, "Git", "usr", "bin", "sh.exe"),
		)
	}
	return candidates
}

// nativeShell 是各系统自带的命令解释器，作为最后的兜底。
func nativeShell() string {
	if runtime.GOOS == "windows" {
		return "cmd.exe"
	}
	return "/bin/sh"
}

// ShellCommand 把一段脚本包装成可直接交给 exec 的命令与参数。
// login 为真时按登录 shell 启动（Unix 的 -l），让脚本读到和终端一致的 PATH。
func ShellCommand(script string, login bool) (string, []string) {
	return ShellCommandFor("", script, login)
}

// ShellCommandFor 用指定的 shell（空字符串表示本机默认）包装脚本。
func ShellCommandFor(shell, script string, login bool) (string, []string) {
	if strings.TrimSpace(shell) == "" {
		shell = DefaultShell()
	}
	return shell, shellArgs(shell, script, login)
}

// shellArgs 按 shell 类型选择参数：cmd 用 /c，PowerShell 用 -Command，
// 其余按 POSIX 约定用 -c / -lc。
func shellArgs(shell, script string, login bool) []string {
	name := strings.TrimSuffix(strings.ToLower(filepath.Base(shell)), ".exe")
	switch name {
	case "cmd":
		return []string{"/c", script}
	case "powershell", "pwsh":
		if login {
			return []string{"-NoLogo", "-Command", script}
		}
		return []string{"-NoProfile", "-NonInteractive", "-Command", script}
	}
	if login {
		return []string{"-lc", script}
	}
	return []string{"-c", script}
}
