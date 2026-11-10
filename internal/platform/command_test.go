package platform

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// npm 7+ 的 cmd-shim 为带 node shebang 的入口生成的脚本。
const npmShim = "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET dp0=%~dp0\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\n\r\n" +
	"IF EXIST \"%dp0%\\node.exe\" (\r\n  SET \"_prog=%dp0%\\node.exe\"\r\n) ELSE (\r\n  SET \"_prog=node\"\r\n  SET PATHEXT=%PATHEXT:;.JS;=;%\r\n)\r\n\r\n" +
	"endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & \"%_prog%\"  \"%dp0%\\node_modules\\@anthropic-ai\\claude-code\\cli.js\" %*\r\n"

// npm 为原生可执行文件生成的脚本：没有 node，直接转发。
const npmExeShim = "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET dp0=%~dp0\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\n" +
	"\"%dp0%\\node_modules\\@larksuite\\cli\\bin\\lark-cli.exe\"   %*\r\n"

// pnpm 的 @pnpm/cmd-shim：两条分支各转发一次。
const pnpmShim = "@SETLOCAL\r\n@IF NOT DEFINED NODE_PATH (\r\n  @SET \"NODE_PATH=C:\\pnpm\\global\\5\\.pnpm\\node_modules\"\r\n) ELSE (\r\n  @SET \"NODE_PATH=%NODE_PATH%;C:\\pnpm\\global\\5\\.pnpm\\node_modules\"\r\n)\r\n" +
	"@IF EXIST \"%~dp0\\node.exe\" (\r\n  \"%~dp0\\node.exe\"  \"%~dp0\\global\\5\\node_modules\\@openai\\codex\\bin\\codex.js\" %*\r\n) ELSE (\r\n  @SET PATHEXT=%PATHEXT:;.JS;=;%\r\n  node  \"%~dp0\\global\\5\\node_modules\\@openai\\codex\\bin\\codex.js\" %*\r\n)\r\n"

// yarn classic 全局 bin 目录里的脚本只是再转给 node_modules\.bin 下的 .cmd。
const yarnShim = "@\"%~dp0\\..\\Data\\global\\node_modules\\.bin\\claude.cmd\"   %*\r\n"

// 以 sh 为解释器的入口：既不是 node 也不是 exe，不应改写。
const shShim = "@ECHO off\r\nSETLOCAL\r\nCALL :find_dp0\r\n\"%dp0%\\sh.exe\"  \"%dp0%\\node_modules\\tool\\run.sh\" %*\r\n"

func TestParseShim(t *testing.T) {
	cases := []struct {
		name, content, target string
		node, ok              bool
	}{
		{"npm", npmShim, "node_modules/@anthropic-ai/claude-code/cli.js", true, true},
		{"npm exe", npmExeShim, "node_modules/@larksuite/cli/bin/lark-cli.exe", false, true},
		{"pnpm", pnpmShim, "global/5/node_modules/@openai/codex/bin/codex.js", true, true},
		{"yarn", yarnShim, "../Data/global/node_modules/.bin/claude.cmd", false, true},
		{"sh", shShim, "node_modules/tool/run.sh", false, true},
		{"plain batch", "@echo off\r\necho hello\r\n", "", false, false},
	}
	for _, c := range cases {
		target, node, ok := parseShim(c.content)
		if target != c.target || node != c.node || ok != c.ok {
			t.Errorf("%s: parseShim = %q, %v, %v; want %q, %v, %v", c.name, target, node, ok, c.target, c.node, c.ok)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestResolveShim(t *testing.T) {
	root := t.TempDir()
	npm := filepath.Join(root, "npm")
	writeFile(t, filepath.Join(npm, "claude.cmd"), npmShim)
	writeFile(t, filepath.Join(npm, "node.exe"), "")
	script := filepath.Join(npm, "node_modules", "@anthropic-ai", "claude-code", "cli.js")
	writeFile(t, script, "")

	program, prefix, ok := resolveShim(filepath.Join(npm, "claude.cmd"), 0)
	if !ok || program != filepath.Join(npm, "node.exe") || !reflect.DeepEqual(prefix, []string{script}) {
		t.Fatalf("npm shim resolved to %q %q %v", program, prefix, ok)
	}

	// yarn 的外层脚本指向另一个 .cmd，跟进去再解析。
	yarnBin := filepath.Join(root, "Yarn", "bin")
	writeFile(t, filepath.Join(yarnBin, "claude.cmd"), yarnShim)
	inner := filepath.Join(root, "Yarn", "Data", "global", "node_modules", ".bin")
	writeFile(t, filepath.Join(inner, "claude.cmd"), npmExeShim)
	exe := filepath.Join(inner, "node_modules", "@larksuite", "cli", "bin", "lark-cli.exe")
	writeFile(t, exe, "")
	program, prefix, ok = resolveShim(filepath.Join(yarnBin, "claude.cmd"), 0)
	if !ok || program != exe || len(prefix) != 0 {
		t.Fatalf("yarn shim resolved to %q %q %v", program, prefix, ok)
	}

	// 目标文件不存在、或解释器不是 node 时保持原样。
	missing := filepath.Join(root, "missing")
	writeFile(t, filepath.Join(missing, "claude.cmd"), npmShim)
	if _, _, ok := resolveShim(filepath.Join(missing, "claude.cmd"), 0); ok {
		t.Fatal("shim with a missing target should not resolve")
	}
	sh := filepath.Join(root, "sh")
	writeFile(t, filepath.Join(sh, "tool.cmd"), shShim)
	writeFile(t, filepath.Join(sh, "node_modules", "tool", "run.sh"), "")
	if _, _, ok := resolveShim(filepath.Join(sh, "tool.cmd"), 0); ok {
		t.Fatal("non-node shim should not resolve")
	}

	// 自己指向自己的脚本不会无限递归。
	loop := filepath.Join(root, "loop")
	writeFile(t, filepath.Join(loop, "a.cmd"), "@\"%~dp0\\a.cmd\" %*\r\n")
	if _, _, ok := resolveShim(filepath.Join(loop, "a.cmd"), 0); ok {
		t.Fatal("self-referencing shim should not resolve")
	}
}

func TestShellArgs(t *testing.T) {
	cases := []struct {
		shell string
		login bool
		want  []string
	}{
		{"cmd.exe", false, []string{"/c", "echo hi"}},
		{"pwsh", true, []string{"-NoLogo", "-Command", "echo hi"}},
		{"powershell.exe", false, []string{"-NoProfile", "-NonInteractive", "-Command", "echo hi"}},
		{"/bin/zsh", true, []string{"-lc", "echo hi"}},
		{`C:\Program Files\Git\bin\bash.exe`, false, []string{"-c", "echo hi"}},
	}
	for _, c := range cases {
		if got := shellArgs(c.shell, "echo hi", c.login); !reflect.DeepEqual(got, c.want) {
			t.Errorf("shellArgs(%q, %v) = %q, want %q", c.shell, c.login, got, c.want)
		}
	}
}
