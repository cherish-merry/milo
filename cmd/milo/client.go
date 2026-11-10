package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/milo-dev/milo/internal/platform"
	"github.com/milo-dev/milo/internal/webui"
)

// buildVersion names the build in client.log. scripts/package-mac.sh stamps it
// with -ldflags "-X main.buildVersion=<version>-<revision>[-dirty]".
var buildVersion = "dev"

// clientApp backs the packaged desktop client: user-level data directory, a
// free port, one running instance, and the interface opened for the tester.
func clientApp(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("app", flag.ContinueOnError)
	data := fs.String("data", "", "data directory, defaults to the user application support directory")
	debugPrompts := fs.Bool("debug-prompts", false, "enable local prompt viewing and live editing")
	exitOnStdinEOF := fs.Bool("exit-on-stdin-eof", false, "shut down gracefully once stdin closes; only for a parent that keeps stdin open for its lifetime")
	noOpen := fs.Bool("no-open", false, "do not open the interface after start")
	desktop := fs.Bool("desktop", false, "run inside the desktop shell: sign-in opens the system browser, and the shell brings its window back when sign-in finishes")
	port := fs.Int("port", 0, "listen port, 0 picks a free one")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("app accepts no arguments and requires a valid port")
	}
	if !webui.Available() {
		return errors.New("this binary carries no interface bundle; build the client with make mac-dmg")
	}
	dataDir := *data
	if dataDir == "" {
		dataDir = os.Getenv("MILO_DATA_DIR")
	}
	if dataDir == "" {
		resolved, err := defaultClientDataDir()
		if err != nil {
			return err
		}
		dataDir = resolved
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	// Finder gives the bundle a bare PATH, so runner CLIs such as claude or
	// codex would look missing until the login shell environment is restored.
	adoptLoginShellPath()
	logFile, err := os.OpenFile(filepath.Join(dataDir, "client.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		defer logFile.Close()
		fmt.Fprintf(logFile, "\n=== Milo client %s start %s ===\n", buildVersion, time.Now().Format(time.RFC3339))
		out = clientOutput{pipe: out, log: logFile}
	}
	if *exitOnStdinEOF {
		shutDownWhenStdinCloses()
	}
	return runServer(serverOptions{dataDir: dataDir, projectRoot: dataDir, port: *port, debugPrompts: *debugPrompts, openBrowser: !*noOpen, singleInstance: true, desktop: *desktop}, out)
}

// clientOutput writes every line to the parent's pipe and to client.log
// independently: a pipe broken because the desktop shell is gone must not cut
// the shutdown log short, and a full disk must not hide the port from the shell.
type clientOutput struct{ pipe, log io.Writer }

func (o clientOutput) Write(p []byte) (int, error) {
	_, pipeErr := o.pipe.Write(p)
	_, logErr := o.log.Write(p)
	if pipeErr != nil && logErr != nil {
		return 0, pipeErr
	}
	return len(p), nil
}

// shutDownWhenStdinCloses stops the server once the desktop shell is gone. The
// shell holds the only write end of our stdin and the kernel closes it however
// the shell exits, a crash included, so EOF or a read error means nobody is left
// to stop us. SIGINT takes the Ctrl+C path: active turns are cancelled before
// the server closes and the data directory lock is released.
//
// Only a parent that keeps stdin open may ask for this: a bundle launched from
// Finder has stdin on /dev/null and would shut down at once.
func shutDownWhenStdinCloses() {
	// The shell's stdout pipe breaks together with stdin. With SIGPIPE delivered
	// to a channel, a shutdown message written there fails with EPIPE instead of
	// killing the process mid-shutdown; unlike signal.Ignore, child processes
	// still start with the default SIGPIPE disposition.
	platform.IgnoreBrokenPipe()
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		requestShutdown()
	}()
}

func defaultClientDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "Milo"), nil
	case "windows":
		// 不用 %LOCALAPPDATA%\Milo：那是桌面安装包（NSIS，当前用户）的程序目录。按应用标识
		// （与 tauri.conf.json 的 identifier 一致）存放，和 WebView2 数据在一起，卸载时勾选
		// “删除应用数据”会一并清理。
		local := os.Getenv("LOCALAPPDATA")
		if local == "" {
			local = filepath.Join(home, "AppData", "Local")
		}
		return filepath.Join(local, "app.milo.client"), nil
	}
	return filepath.Join(home, ".local", "share", "milo"), nil
}

func launchedFromBundle() bool {
	path, err := os.Executable()
	return err == nil && bundledExecutable(path)
}

// bundleArgs drops the process serial number macOS may append when launching a
// bundle, leaving only flags the client command understands.
func bundleArgs(args []string) []string {
	kept := make([]string, 0, len(args))
	for _, arg := range args {
		if strings.HasPrefix(arg, "-psn_") {
			continue
		}
		kept = append(kept, arg)
	}
	return kept
}

func bundledExecutable(path string) bool {
	return strings.Contains(path, ".app/Contents/MacOS/")
}

const pathMarker = "__MILO_PATH__"

// adoptLoginShellPath merges the PATH a login shell would produce into the
// current environment, keeping the inherited entries as a fallback.
func adoptLoginShellPath() {
	if runtime.GOOS == "windows" {
		// Windows 的 PATH 由系统环境变量提供，没有登录 shell 的 rc 文件要读。
		return
	}
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/zsh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	script := fmt.Sprintf("printf '%s%%s%s' \"$PATH\"", pathMarker, pathMarker)
	command := exec.CommandContext(ctx, shell, "-ilc", script)
	// A background job started from the user's rc files inherits stdout and can
	// hold the pipe open long after the shell exits or is killed on timeout;
	// WaitDelay stops Output from waiting on it and keeps what was printed.
	command.WaitDelay = time.Second
	output, _ := command.Output()
	// Without a marked PATH (timeout, broken rc files) the inherited PATH plus
	// the usual runner directories is the fallback.
	merged := mergePaths(extractMarkedPath(string(output)), os.Getenv("PATH"), commonRunnerPaths())
	if merged != "" {
		os.Setenv("PATH", merged)
	}
}

func extractMarkedPath(output string) string {
	start := strings.Index(output, pathMarker)
	if start < 0 {
		return ""
	}
	rest := output[start+len(pathMarker):]
	end := strings.Index(rest, pathMarker)
	if end < 0 {
		return ""
	}
	return rest[:end]
}

// mergePaths concatenates PATH lists in order, dropping empty and repeated
// entries so the login shell keeps priority over the inherited environment.
func mergePaths(lists ...string) string {
	seen := map[string]bool{}
	var entries []string
	for _, list := range lists {
		for _, entry := range strings.Split(list, string(os.PathListSeparator)) {
			entry = strings.TrimSpace(entry)
			if entry == "" || seen[entry] {
				continue
			}
			seen[entry] = true
			entries = append(entries, entry)
		}
	}
	return strings.Join(entries, string(os.PathListSeparator))
}

func commonRunnerPaths() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	paths := []string{"/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin", "/usr/sbin", "/sbin"}
	if home, err := os.UserHomeDir(); err == nil {
		paths = append([]string{filepath.Join(home, ".local", "bin")}, paths...)
	}
	return strings.Join(paths, string(os.PathListSeparator))
}

func openInterface(port int) {
	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	if runtime.GOOS == "windows" {
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
		return
	}
	command := "xdg-open"
	if runtime.GOOS == "darwin" {
		command = "open"
	}
	path, err := exec.LookPath(command)
	if err != nil {
		return
	}
	_ = exec.Command(path, url).Start()
}

func reportClientFailure(cause error) {
	if runtime.GOOS != "darwin" {
		return
	}
	script := fmt.Sprintf(`display dialog %s with title "Milo" buttons {"好"} default button 1 with icon stop`, appleScriptString("Milo 启动失败：\n\n"+cause.Error()))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_ = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script).Run()
}

func appleScriptString(text string) string {
	escaped := strings.ReplaceAll(text, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	escaped = strings.ReplaceAll(escaped, "\n", `\n`)
	return `"` + escaped + `"`
}

func instanceLockPath(dataDir string) string  { return filepath.Join(dataDir, "client.lock") }
func instanceStatePath(dataDir string) string { return filepath.Join(dataDir, "client.json") }

// claimInstance returns a release function when this process may own the data
// directory, or the port of the instance that already owns it.
func claimInstance(dataDir string) (func(), int, error) {
	file, err := platform.OpenLockFile(instanceLockPath(dataDir), 0o600)
	if err != nil {
		return nil, 0, err
	}
	if err := platform.Lock(file, true, false); err != nil {
		file.Close()
		port, err := waitForInstancePort(dataDir)
		return nil, port, err
	}
	// An owner killed before cleaning up leaves its old port behind; drop it so
	// a second launch waits for this instance's port instead of a dead one.
	os.Remove(instanceStatePath(dataDir))
	return func() {
		platform.Unlock(file)
		file.Close()
	}, 0, nil
}

func publishInstance(dataDir string, port int) error {
	body, err := json.Marshal(map[string]int{"pid": os.Getpid(), "port": port})
	if err != nil {
		return err
	}
	return os.WriteFile(instanceStatePath(dataDir), body, 0o600)
}

// waitForInstancePort gives an owner that holds the lock but is still starting
// a moment to publish its port, instead of reporting port 0 to the caller.
func waitForInstancePort(dataDir string) (int, error) {
	deadline := time.Now().Add(3 * time.Second)
	for {
		if port := readInstancePort(dataDir); port > 0 {
			return port, nil
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("another Milo instance holds %s but has not reported its port; wait for it to finish starting or quit it, then try again", dataDir)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func readInstancePort(dataDir string) int {
	body, err := os.ReadFile(instanceStatePath(dataDir))
	if err != nil {
		return 0
	}
	var state struct {
		PID  int `json:"pid"`
		Port int `json:"port"`
	}
	if err := json.Unmarshal(body, &state); err != nil {
		return 0
	}
	// A state file whose writer is gone describes a server that no longer exists.
	if state.PID > 0 && !platform.ProcessAlive(state.PID) {
		return 0
	}
	return state.Port
}
