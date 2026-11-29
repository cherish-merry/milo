package task

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func useFakeHome(t *testing.T, goos string) string {
	t.Helper()
	home := t.TempDir()
	previousHome, previousOS := userHomeDir, hostOS
	userHomeDir = func() (string, error) { return home, nil }
	hostOS = goos
	t.Cleanup(func() { userHomeDir, hostOS = previousHome, previousOS })
	return home
}

func writeExecutable(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), mode); err != nil {
		t.Fatal(err)
	}
}

// 四个运行时的命令都会去常见位置找：找到可执行文件就报出来，找不到或不可执行当没装。
func TestFindOffPathCoversEveryRuntime(t *testing.T) {
	if runtime.GOOS == "windows" {
		// 测试写出的假可执行文件在 Windows 上没有可执行位（权限位不生效），会被当成不可执行。
		t.Skip("executable-bit semantics are POSIX-only")
	}
	home := useFakeHome(t, "linux")
	if got := FindOffPath("codex"); got != "" {
		t.Fatalf("empty home found %q", got)
	}
	grok := filepath.Join(home, ".grok", "bin", "grok")
	writeExecutable(t, grok, 0o755)
	claude := filepath.Join(home, ".claude", "local", "claude")
	writeExecutable(t, claude, 0o755)
	// nvm 里有两个版本时取排序最后的。
	writeExecutable(t, filepath.Join(home, ".nvm", "versions", "node", "v20.1.0", "bin", "dsh"), 0o755)
	newer := filepath.Join(home, ".nvm", "versions", "node", "v22.3.0", "bin", "dsh")
	writeExecutable(t, newer, 0o755)
	codex := filepath.Join(home, ".vscode", "extensions", "openai.chatgpt-1.2.3-darwin-arm64", "bin", "macos-aarch64", "codex")
	writeExecutable(t, codex, 0o755)
	for name, want := range map[string]string{"grok": grok, "claude": claude, "dsh": newer, "codex": codex, "/usr/local/bin/grok": grok} {
		if got := FindOffPath(name); got != want {
			t.Fatalf("FindOffPath(%q) = %q, want %q", name, got, want)
		}
	}
	// 不可执行的文件不算。
	writeExecutable(t, filepath.Join(home, ".volta", "bin", "notexec"), 0o644)
	if got := FindOffPath("notexec"); got != "" {
		t.Fatalf("non-executable found %q", got)
	}
}

// macOS 上 ChatGPT 桌面应用自带的 codex 在 /Applications 下，不在用户目录；这里只验证这个位置在候选里。
func TestOffPathPatternsIncludeChatGPTApp(t *testing.T) {
	patterns := offPathPatterns("darwin", "/Users/me", "codex")
	want := "/Applications/ChatGPT.app/Contents/Resources/codex-cli/bin/codex"
	for _, pattern := range patterns {
		if pattern == want {
			return
		}
	}
	t.Fatalf("patterns %q miss %q", patterns, want)
}
