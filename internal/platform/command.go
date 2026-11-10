package platform

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// CommandContext 与 exec.CommandContext 相同，只是在 Windows 上先把 npm、pnpm、yarn
// 生成的 .cmd 包装脚本换成它实际调用的程序（见 ResolveCommand）。
func CommandContext(ctx context.Context, name string, args ...string) *exec.Cmd {
	name, args = ResolveCommand(name, args)
	return exec.CommandContext(ctx, name, args...)
}

// ResolveCommand 返回真正要启动的程序和参数。Unix 上原样返回。
//
// Windows 上用 npm 安装的 claude、codex、lark-cli 是 .cmd 脚本，启动它们要经过 cmd.exe：
// 多行参数在换行处被截断，引号、%、^、& 被重新解释，整条命令行也只剩 8191 个字符。
// Milo 传给运行器的系统提示词和 JSON 配置都会因此损坏，所以改为直接启动脚本背后的
// node 和 JS 入口（或原生 exe）。认不出的脚本仍按原样启动。
func ResolveCommand(name string, args []string) (string, []string) {
	if !resolveShims {
		return name, args
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return name, args
	}
	program, prefix, ok := resolveShim(path, 0)
	if !ok {
		return name, args
	}
	return program, append(prefix, args...)
}

// shimTarget 匹配包装脚本最后转发 %* 的那一处："%dp0%\…" 或 "%~dp0\…" 后紧跟 %*。
var shimTarget = regexp.MustCompile(`"%(?:~dp0|dp0%)\\?([^"%]+)"\s*%\*`)

// shimRunsNode 判断脚本是否用 node 运行目标：npm 写 _prog=node，pnpm 写 node.exe 或裸 node。
var shimRunsNode = regexp.MustCompile(`(?i)(?:_prog=node|node\.exe|(?:^|[\s(])node\s+")`)

// resolveShim 把一个 .cmd/.bat 包装脚本解析成 程序 + 前置参数；yarn 的脚本会再指向
// 另一个 .cmd，最多跟三层。
func resolveShim(path string, depth int) (string, []string, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".cmd" && ext != ".bat" || depth > 2 {
		return "", nil, false
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() > 64<<10 {
		return "", nil, false
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", nil, false
	}
	dir := filepath.Dir(path)
	target, runsNode, ok := parseShim(string(content))
	if !ok {
		return "", nil, false
	}
	target = filepath.Join(dir, filepath.FromSlash(target))
	if _, err := os.Stat(target); err != nil {
		return "", nil, false
	}
	switch strings.ToLower(filepath.Ext(target)) {
	case ".exe", ".com":
		return target, nil, true
	case ".cmd", ".bat":
		return resolveShim(target, depth+1)
	}
	if !runsNode {
		return "", nil, false
	}
	node := filepath.Join(dir, "node.exe")
	if info, err := os.Stat(node); err != nil || info.IsDir() {
		if node, err = exec.LookPath("node"); err != nil {
			return "", nil, false
		}
	}
	return node, []string{target}, true
}

// parseShim 从脚本内容里取出目标（相对脚本目录、用 / 分隔）以及它是否由 node 运行。
func parseShim(content string) (string, bool, bool) {
	matches := shimTarget.FindAllStringSubmatch(content, -1)
	if len(matches) == 0 {
		return "", false, false
	}
	target := strings.ReplaceAll(matches[len(matches)-1][1], `\`, "/")
	return target, shimRunsNode.MatchString(content), true
}
