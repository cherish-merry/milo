package task

import (
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// Milo 按命令名（claude、codex、grok、dsh）在 PATH 里找运行时；PATH 里没有就判定为没装。
// 但不少人其实装了，只是命令不在 PATH 里：ChatGPT 桌面应用自带的 codex、编辑器插件带的 codex、
// nvm / volta / bun 装在版本目录里的 CLI、Grok 装在 ~/.grok/bin……这里列出这些常见位置，
// 检测不到时去找一找，界面据此说明「找到了，但不在 PATH 里」，并能把它链接进 ~/.local/bin。
// 只列查证过或安装器文档写明的位置；找不到就当没装，不扫整个磁盘。

// userHomeDir、hostOS 可在测试中替换。
var (
	userHomeDir = os.UserHomeDir
	hostOS      = runtime.GOOS
)

// offPathPatterns 是命令 name 的常见安装位置（glob），按查找顺序。
func offPathPatterns(goos, home, name string) []string {
	exe := name
	if goos == "windows" {
		exe = name + ".exe"
	}
	// 按目标系统的分隔符拼路径：在 Windows 上为 darwin/linux 生成候选时也必须用 "/"。
	joinPath := path.Join
	if goos == "windows" {
		joinPath = filepath.Join
	}
	join := func(parts ...string) string { return joinPath(append([]string{home}, parts...)...) }
	var patterns []string
	switch name {
	case "codex":
		if goos == "darwin" {
			// ChatGPT 桌面应用自带 Codex CLI（2026-11 在本机查证：Contents/Resources/codex-cli/bin/codex）。
			for _, app := range []string{"ChatGPT.app", "Codex.app"} {
				patterns = append(patterns, joinPath("/Applications", app, "Contents", "Resources", "codex-cli", "bin", "codex"), join("Applications", app, "Contents", "Resources", "codex-cli", "bin", "codex"))
			}
		}
		// VS Code、Cursor 里的 Codex 插件自带 codex。
		for _, editor := range []string{".vscode", ".cursor", ".windsurf"} {
			patterns = append(patterns, join(editor, "extensions", "openai.chatgpt-*", "bin", "*", exe))
		}
	case "claude":
		// 旧版 Claude Code 的「本地安装」放在 ~/.claude/local。
		patterns = append(patterns, join(".claude", "local", exe))
	case "grok":
		patterns = append(patterns, join(".grok", "bin", exe))
	}
	if goos == "windows" {
		return patterns
	}
	// Node 写的 CLI（Claude Code 的 npm 版、Codex 的 npm 版、dsh）常装在 Node 版本管理器的目录里，登录 shell 之外不在 PATH 上。
	patterns = append(patterns,
		join(".npm-global", "bin", name),
		join(".nvm", "versions", "node", "*", "bin", name),
		join(".volta", "bin", name),
		join(".bun", "bin", name),
		join(".local", "share", "pnpm", name),
	)
	if goos == "darwin" {
		patterns = append(patterns, join("Library", "pnpm", name))
	}
	return patterns
}

// FindOffPath 在常见位置里找命令 name 的可执行文件，找不到返回空串。同一位置有多个版本（例如 nvm）时取排序最后的。
// name 只取文件名部分，自定义的绝对路径不在这里找。
func FindOffPath(name string) string {
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." {
		return ""
	}
	home, err := userHomeDir()
	if err != nil || home == "" {
		return ""
	}
	for _, pattern := range offPathPatterns(hostOS, home, name) {
		matches, _ := filepath.Glob(pattern)
		sort.Strings(matches)
		for i := len(matches) - 1; i >= 0; i-- {
			if executableFile(matches[i]) {
				return matches[i]
			}
		}
	}
	return ""
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return hostOS == "windows" || info.Mode().Perm()&0o111 != 0
}

// LinkDir 是「加入 PATH」时放链接的目录：~/.local/bin。Claude Code 和 Codex 的官方安装器也装在这里，
// Milo 启动时总会把它并进 PATH（见 cmd/milo 的 commonRunnerPaths）。
func LinkDir() (string, error) {
	home, err := userHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "bin"), nil
}
