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

	"github.com/milo-dev/milo/internal/datadir"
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
	data := fs.String("data", "", "data directory (development override), defaults to ~/.milo")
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
	explicit := dataDir != ""
	if dataDir == "" {
		resolved, err := datadir.Default()
		if err != nil {
			return err
		}
		dataDir = resolved
	}
	dataDir, err := prepareDataDir(dataDir, !explicit)
	if err != nil {
		return err
	}
	// Finder gives the bundle a bare PATH, so runner CLIs such as claude or
	// codex would look missing until the login shell environment is restored.
	adoptLoginShellPath()
	logDir, _ := datadir.Resolve(dataDir)
	logFile, err := os.OpenFile(filepath.Join(logDir, "client.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		defer logFile.Close()
		fmt.Fprintf(logFile, "\n=== Milo client %s start %s ===\n", buildVersion, time.Now().Format(time.RFC3339))
		out = clientOutput{pipe: out, log: logFile}
	}
	if *exitOnStdinEOF {
		shutDownWhenStdinCloses()
	}
	return runServer(serverOptions{dataDir: dataDir, projectRoot: dataDir, port: *port, debugPrompts: *debugPrompts, openBrowser: !*noOpen, singleInstance: true, desktop: *desktop, quitWithWindow: true, allowPortableData: !explicit}, out)
}

// portableDataDir 返回 exe 旁边的便携数据目录（exe 所在目录下的 milo-data）。
// 受限环境里未签名程序写不了默认目录时，把数据放在程序旁边至少还能启动；
// 只有 Windows 上有这个顾虑，其他平台的程序目录不一定可写。
func portableDataDir() (string, bool) {
	if runtime.GOOS != "windows" {
		return "", false
	}
	exe, err := os.Executable()
	if err != nil {
		return "", false
	}
	return filepath.Join(filepath.Dir(exe), "milo-data"), true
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

// adoptLoginShellPath merges the PATH a login shell would produce into the
// current environment, keeping the inherited entries as a fallback.
func adoptLoginShellPath() {
	if runtime.GOOS == "windows" {
		// Windows 的 PATH 由系统环境变量提供，没有登录 shell 的 rc 文件要读。
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Without a PATH from the login shell (timeout, broken rc files) the
	// inherited PATH plus the usual runner directories is the fallback.
	shellPath, _ := platform.LoginShellVariable(ctx, "PATH")
	merged := mergePaths(shellPath, os.Getenv("PATH"), commonRunnerPaths())
	if merged != "" {
		os.Setenv("PATH", merged)
	}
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

// openInterface 打开界面；应用窗口打开时返回浏览器进程和它的退出通道，
// 让调用方可以在窗口关闭时一起退出（退回系统浏览器时返回 nil）。
func openInterface(port int, dataDir string) (*os.Process, <-chan struct{}) {
	url := fmt.Sprintf("http://127.0.0.1:%d", port)
	// Windows 上优先开一个独立的应用窗口（Edge/Chrome 的 --app 模式），
	// 没有地址栏和标签页，看起来就是一个桌面应用；起不来再退回默认浏览器。
	// 进程本身被降成低完整性时跳过：它启动的浏览器同样受限，窗口会加载失败。
	if !platform.RestrictedProcess() {
		if proc, exited := platform.OpenAppWindow(url, filepath.Join(dataDir, "browser-profile")); proc != nil {
			return proc, exited
		}
	}
	if runtime.GOOS == "windows" {
		_ = exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
		return nil, nil
	}
	command := "xdg-open"
	if runtime.GOOS == "darwin" {
		command = "open"
	}
	path, err := exec.LookPath(command)
	if err != nil {
		return nil, nil
	}
	_ = exec.Command(path, url).Start()
	return nil, nil
}

func reportClientFailure(cause error) {
	switch runtime.GOOS {
	case "darwin":
		script := fmt.Sprintf(`display dialog %s with title "Milo" buttons {"好"} default button 1 with icon stop`, appleScriptString("Milo 启动失败：\n\n"+cause.Error()))
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		_ = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script).Run()
	case "windows":
		// 双击启动没有终端，控制台一闪就关，失败原因只能靠弹窗看到。
		platform.ShowError("Milo 启动失败", cause.Error()+"\n\n常见原因：数据目录不可写（默认 %USERPROFILE%\\.milo），或者选错了端口。")
	}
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
	return writeInstanceState(dataDir, instanceState{PID: os.Getpid(), Port: port})
}

// publishInstanceWindow 记下应用窗口的浏览器进程，下一次启动据此判断窗口是不是还开着。
func publishInstanceWindow(dataDir string, port, browserPID int) error {
	return writeInstanceState(dataDir, instanceState{PID: os.Getpid(), Port: port, BrowserPID: browserPID})
}

// instanceState 是 client.json 的内容：正在运行的本地服务，以及它打开的应用窗口
// （退回系统浏览器时 BrowserPID 为 0）。
type instanceState struct {
	PID        int `json:"pid"`
	Port       int `json:"port"`
	BrowserPID int `json:"browser_pid,omitempty"`
}

func writeInstanceState(dataDir string, state instanceState) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return os.WriteFile(instanceStatePath(dataDir), body, 0o600)
}

func readInstanceState(dataDir string) instanceState {
	body, err := os.ReadFile(instanceStatePath(dataDir))
	if err != nil {
		return instanceState{}
	}
	var state instanceState
	if json.Unmarshal(body, &state) != nil {
		return instanceState{}
	}
	return state
}

// instanceWindowAlive 报告已有实例的应用窗口是否还开着。窗口关掉时浏览器进程退出，
// 本地服务也跟着退出，所以这里返回 false 就可以放心再打开一次界面。
func instanceWindowAlive(dataDir string) bool {
	state := readInstanceState(dataDir)
	return state.BrowserPID > 0 && platform.ProcessAlive(state.BrowserPID)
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
	state := readInstanceState(dataDir)
	// A state file whose writer is gone describes a server that no longer exists.
	if state.PID > 0 && !platform.ProcessAlive(state.PID) {
		return 0
	}
	return state.Port
}
