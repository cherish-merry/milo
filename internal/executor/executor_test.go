package executor

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// 同一组用例分别跑在 Local 和经 agentd 协议转发的 Remote 上：两种模式必须行为一致。
func executors(t *testing.T, root string) map[string]Executor {
	t.Helper()
	policy, err := RootsPolicy([]string{root})
	if err != nil {
		t.Fatal(err)
	}
	server, agent := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = Serve(ctx, agent, agent, Local{Roots: []string{root}}, policy)
	}()
	remote := newRemote("test-device", server, server, server, newKeyedMutex())
	t.Cleanup(func() {
		remote.Close()
		cancel()
		agent.Close()
		<-done
	})
	return map[string]Executor{"local": Local{}, "remote": remote}
}

func tempRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestFileOperations(t *testing.T) {
	root := tempRoot(t)
	for name, ex := range executors(t, root) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			dir := filepath.Join(root, name, "a", "b")
			if err := ex.MkdirAll(ctx, dir, 0o755); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "doc.json")
			if _, err := ex.ReadFile(ctx, path, 0); !os.IsNotExist(err) {
				t.Fatalf("missing file: want not-exist, got %v", err)
			}
			if err := ex.WriteFile(ctx, path, []byte(`{"ok":true}`), 0o600); err != nil {
				t.Fatal(err)
			}
			data, err := ex.ReadFile(ctx, path, 0)
			if err != nil || string(data) != `{"ok":true}` {
				t.Fatalf("read back %q %v", data, err)
			}
			if _, err = ex.ReadFile(ctx, path, 3); !errors.Is(err, ErrTooLarge) {
				t.Fatalf("limit: want too large, got %v", err)
			}
			info, err := ex.Lstat(ctx, path)
			if err != nil || info.Size != 11 || info.IsDir() || (runtime.GOOS != "windows" && info.Mode.Perm() != 0o600) {
				t.Fatalf("lstat %+v %v", info, err)
			}
			upload := filepath.Join(dir, "upload.txt")
			if err = ex.CreateFile(ctx, upload, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err = ex.CreateFile(ctx, upload, []byte("y"), 0o644); !errors.Is(err, fs.ErrExist) {
				t.Fatalf("exclusive create: want exist, got %v", err)
			}
			if err = ex.AppendFile(ctx, upload, []byte("yz")); err != nil {
				t.Fatal(err)
			}
			if data, err = ex.ReadFile(ctx, upload, 0); err != nil || string(data) != "xyz" {
				t.Fatalf("append %q %v", data, err)
			}
			canonical, err := ex.CheckDir(ctx, dir)
			if err != nil || canonical != dir {
				t.Fatalf("check dir %q %v", canonical, err)
			}
			if _, err = ex.CheckDir(ctx, path); err == nil {
				t.Fatal("check dir accepted a file")
			}
			rel, _ := filepath.Rel(root, path)
			file, err := ex.ReadConfined(ctx, ConfinedRead{Base: root, Name: rel, Hash: true, Limit: 1 << 20})
			if err != nil || file.Size != 11 || len(file.SHA256) != 64 || string(file.Content) != `{"ok":true}` {
				t.Fatalf("confined %+v %v", file, err)
			}
			part, err := ex.ReadConfined(ctx, ConfinedRead{Base: root, Name: rel, Offset: 1, Limit: 4})
			if err != nil || string(part.Content) != `"ok"` || part.SHA256 != "" {
				t.Fatalf("confined range %+v %v", part, err)
			}
			link := filepath.Join(dir, "link.json")
			// Windows 默认不允许普通用户建符号链接（需要开发者模式或管理员），没有链接就跳过这条断言。
			if err = os.Symlink(path, link); err == nil {
				linkRel, _ := filepath.Rel(root, link)
				if _, err = ex.ReadConfined(ctx, ConfinedRead{Base: root, Name: linkRel, Hash: true}); err == nil {
					t.Fatal("confined read followed a symlink")
				}
			}
			unlock, err := ex.Lock(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			waitCtx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
			defer cancel()
			if name == "remote" {
				if _, err = ex.Lock(waitCtx, path); err == nil {
					t.Fatal("second lock acquired while held")
				}
			}
			unlock()
		})
	}
}

func TestRun(t *testing.T) {
	// 这条用例断言的是 POSIX shell 的输出（pwd、$VAR、yes|head、sleep）。
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell and POSIX command-line tools")
	}
	root := tempRoot(t)
	for name, ex := range executors(t, root) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			result, err := ex.Run(ctx, Command{Name: "/bin/sh", Args: []string{"-c", "pwd; echo $MILO_TEST; echo oops >&2; exit 3"}, Dir: root, Env: []string{"MILO_TEST=hello"}})
			if err != nil {
				t.Fatal(err)
			}
			if got := string(result.Stdout); got != root+"\nhello\n" || string(result.Stderr) != "oops\n" || result.ExitCode != 3 {
				t.Fatalf("run %+v", result)
			}
			var exit *ExitError
			if !errors.As(result.Err(), &exit) || exit.Code != 3 {
				t.Fatalf("exit error %v", result.Err())
			}
			result, err = ex.Run(ctx, Command{Name: "/bin/sh", Args: []string{"-c", "cat"}, Dir: root, Stdin: []byte("piped")})
			if err != nil || string(result.Stdout) != "piped" {
				t.Fatalf("stdin %+v %v", result, err)
			}
			started := time.Now()
			result, err = ex.Run(ctx, Command{Name: "/bin/sh", Args: []string{"-c", "sleep 5"}, Dir: root, Timeout: 200 * time.Millisecond})
			if err != nil || !result.TimedOut || time.Since(started) > 4*time.Second {
				t.Fatalf("timeout %+v %v after %s", result, err, time.Since(started))
			}
			cancelCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
			defer cancel()
			started = time.Now()
			if _, err = ex.Run(cancelCtx, Command{Name: "/bin/sh", Args: []string{"-c", "sleep 5"}, Dir: root}); err == nil || time.Since(started) > 4*time.Second {
				t.Fatalf("cancel: %v after %s", err, time.Since(started))
			}
			result, err = ex.Run(ctx, Command{Name: "/bin/sh", Args: []string{"-c", "yes | head -c 5000"}, Dir: root, MaxOutput: 100})
			if err != nil || len(result.Stdout) != 100 || !result.Truncated {
				t.Fatalf("output cap %d %v %v", len(result.Stdout), result.Truncated, err)
			}
		})
	}
}

func TestSearch(t *testing.T) {
	root := tempRoot(t)
	files := map[string]string{
		"main.go":             "package main\nfunc Hello() {}\n",
		"pkg/util.go":         "package pkg\n// hello there\n",
		"pkg/deep/x.ts":       "export const hello = 1\n",
		"node_modules/m/m.go": "func Hello() {}\n",
		".git/config":         "hello\n",
		"docs/readme.md":      "Hello docs\n",
		"pkg/bin.dat":         "hello\x00binary",
		"pkg/deep/中文 文件.txt":  "你好 hello\n",
	}
	for rel, content := range files {
		path := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for name, ex := range executors(t, root) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			glob, err := ex.Glob(ctx, GlobQuery{Root: root, Pattern: "**/*.go"})
			if err != nil {
				t.Fatal(err)
			}
			if got := relPaths(root, glob.Paths); got != "main.go,pkg/util.go" {
				t.Fatalf("glob **/*.go = %s", got)
			}
			glob, err = ex.Glob(ctx, GlobQuery{Root: root, Pattern: "*.go"})
			if err != nil || relPaths(root, glob.Paths) != "main.go" {
				t.Fatalf("glob *.go = %v %v", glob.Paths, err)
			}
			glob, err = ex.Glob(ctx, GlobQuery{Root: "/elsewhere", Pattern: filepath.Join(root, "pkg", "**", "*.{ts,txt}")})
			if err != nil || relPaths(root, glob.Paths) != "pkg/deep/x.ts,pkg/deep/中文 文件.txt" {
				t.Fatalf("absolute glob = %v %v", glob.Paths, err)
			}
			grep, err := ex.Grep(ctx, GrepQuery{Root: root, Pattern: "hello", IgnoreCase: true, Mode: "files_with_matches"})
			if err != nil {
				t.Fatal(err)
			}
			if got := relPaths(root, grep.Lines); got != "docs/readme.md,main.go,pkg/deep/x.ts,pkg/deep/中文 文件.txt,pkg/util.go" {
				t.Fatalf("grep files = %s", got)
			}
			grep, err = ex.Grep(ctx, GrepQuery{Root: root, Pattern: "Hello", Glob: "*.go"})
			if err != nil || len(grep.Lines) != 1 || !strings.HasSuffix(grep.Lines[0], "main.go:2:func Hello() {}") {
				t.Fatalf("grep content = %v %v", grep.Lines, err)
			}
			grep, err = ex.Grep(ctx, GrepQuery{Root: filepath.Join(root, "pkg", "util.go"), Pattern: "hello", Mode: "count"})
			if err != nil || len(grep.Lines) != 1 || !strings.HasSuffix(grep.Lines[0], "util.go:1") {
				t.Fatalf("grep count = %v %v", grep.Lines, err)
			}
		})
	}
}

func relPaths(root string, paths []string) string {
	rel := make([]string, 0, len(paths))
	for _, path := range paths {
		r, _ := filepath.Rel(root, path)
		rel = append(rel, filepath.ToSlash(r))
	}
	sortStrings(rel)
	return strings.Join(rel, ",")
}

func sortStrings(items []string) {
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && items[j] < items[j-1]; j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

// slowCommand 返回一个会跑一阵的命令，用来验证断线时进行中的调用立即失败。
func slowCommand() (string, []string) {
	if runtime.GOOS == "windows" {
		// 用单个进程：Windows 上结束进程树的 taskkill 在受限环境里可能被拒绝，
		// 这里只验证调用会被取消，不依赖树结束。
		return "ping.exe", []string{"-n", "30", "127.0.0.1"}
	}
	return "/bin/sh", []string{"-c", "sleep 5"}
}

func TestRemotePolicyAndOffline(t *testing.T) {
	root := tempRoot(t)
	outside := tempRoot(t)
	remote := executors(t, root)["remote"].(*Remote)
	ctx := context.Background()
	if _, err := remote.ReadFile(ctx, filepath.Join(outside, "x"), 0); !errors.Is(err, ErrOutsideRoots) {
		t.Fatalf("outside root: want policy error, got %v", err)
	}
	// Windows 上普通用户建不了符号链接时，跳过"链接指向根目录外"的检查。
	if err := os.Symlink(outside, filepath.Join(root, "escape")); err == nil {
		if err := remote.WriteFile(ctx, filepath.Join(root, "escape", "x"), []byte("x"), 0o600); !errors.Is(err, ErrOutsideRoots) {
			t.Fatalf("symlink escape: want policy error, got %v", err)
		}
	}
	if _, err := remote.Run(ctx, Command{Name: "/bin/pwd", Dir: outside}); !errors.Is(err, ErrOutsideRoots) {
		t.Fatalf("run outside root: want policy error, got %v", err)
	}
	if _, err := remote.Glob(ctx, GlobQuery{Root: root, Pattern: filepath.Join(outside, "*")}); !errors.Is(err, ErrOutsideRoots) {
		t.Fatalf("absolute glob outside root: want policy error, got %v", err)
	}
	// 进行中的调用在断线时立即失败，不等超时、不重放。
	name, args := slowCommand()
	errs := make(chan error, 1)
	go func() {
		_, err := remote.Run(ctx, Command{Name: name, Args: args, Dir: root})
		errs <- err
	}()
	time.Sleep(100 * time.Millisecond)
	remote.Close()
	select {
	case err := <-errs:
		if !errors.Is(err, ErrDeviceOffline) {
			t.Fatalf("in-flight call: want offline, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("in-flight call did not fail on disconnect")
	}
	if _, err := remote.Stat(ctx, root); !errors.Is(err, ErrDeviceOffline) {
		t.Fatalf("after close: want offline, got %v", err)
	}
}
