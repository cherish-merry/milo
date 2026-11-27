package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/platform"
	"github.com/milo-dev/milo/internal/task"
)

// 运行时的安装和登录由 Milo 在后台跑官方命令：安装是运行官方安装器（不内置、不改二进制，装到用户目录，
// 之后由 CLI 自己更新），登录是运行 CLI 自己的登录命令（浏览器由 CLI 打开，凭据由 CLI 保存，Milo 不读不存）。
// 同一时刻只允许一个动作；输出写进 <数据目录>/logs/runtime-<id>-<kind>.log；动作结束让运行时探测缓存失效，
// 界面轮询 /api/runtimes 看到新的状态。

const (
	runtimeActionInstall = "install"
	runtimeActionLogin   = "login"
	installTimeout       = 10 * time.Minute
	loginTimeout         = 5 * time.Minute
	runtimeActionLogTail = 64 << 10
)

// runtimeAction 是一个运行时正在进行或刚失败的动作。
type runtimeAction struct {
	Kind  string `json:"kind"`
	State string `json:"state"`
	// URL 是从输出里解析到的登录页地址，给“重新打开登录页”用；Command 是展示给用户的命令原文。
	URL       string `json:"url,omitempty"`
	Command   string `json:"command,omitempty"`
	NeedsCode bool   `json:"needs_code,omitempty"`
	ExitCode  *int   `json:"exit_code,omitempty"`
	LastLine  string `json:"last_line,omitempty"`
	StartedAt string `json:"started_at"`

	cancel context.CancelFunc
	stdin  io.WriteCloser
	done   chan struct{}
	log    *os.File
	// pending 是最近一段还没换行的输出，用来识别不带换行的提示（“Paste code here >”）。
	pending string
}

type runtimeActionState struct {
	mu      sync.Mutex
	actions map[string]*runtimeAction
}

// runtimeCommand 是一个动作要执行的程序：Display 展示给用户，Name/Args 实际执行，Login 为真时按登录 shell 启动（读到和终端一致的 PATH）。
type runtimeCommand struct {
	Display string
	Name    string
	Args    []string
}

var errRuntimeActionBusy = errors.New("another install or login is still running")

// runtimeActionBinaries 把运行时 ID 对应到可执行文件名在 task.RuntimeBinaries 里的位置。
var runtimeActionBinaries = map[string]int{task.LegacyTaskRuntime: 0, "codex": 1, "grok": 2, "deepseek": 3}

// installCommands 是各运行时的官方安装器。只有 Claude Code 和 Codex 有，Grok 和 DeepSeek 只给命令让用户自己装。
func installCommand(goos, id string) (runtimeCommand, bool) {
	var unix, windows string
	switch id {
	case task.LegacyTaskRuntime:
		unix, windows = "curl -fsSL https://claude.ai/install.sh | bash", "irm https://claude.ai/install.ps1 | iex"
	case "codex":
		unix, windows = "curl -fsSL https://chatgpt.com/codex/install.sh | sh", "irm https://chatgpt.com/codex/install.ps1 | iex"
	default:
		return runtimeCommand{}, false
	}
	if goos == "windows" {
		return runtimeCommand{Display: windows, Name: "powershell", Args: []string{"-NoProfile", "-ExecutionPolicy", "Bypass", "-Command", windows}}, true
	}
	shell, args := platform.ShellCommand(unix, true)
	return runtimeCommand{Display: unix, Name: shell, Args: args}, true
}

// loginCommand 是各运行时自己的登录命令。
func loginCommand(id, binary string) (runtimeCommand, bool) {
	var args []string
	switch id {
	case task.LegacyTaskRuntime:
		args = []string{"auth", "login"}
	case "codex":
		args = []string{"login"}
	case "grok":
		args = []string{"login"}
	case "deepseek":
		args = []string{"web"}
	default:
		return runtimeCommand{}, false
	}
	return runtimeCommand{Display: binary + " " + strings.Join(args, " "), Name: binary, Args: args}, true
}

func (s *Service) runtimeActionsState() *runtimeActionState {
	s.runtimeActionsOnce.Do(func() { s.runtimeActions = &runtimeActionState{actions: map[string]*runtimeAction{}} })
	return s.runtimeActions
}

// runtimeActionView 返回给界面看的副本（不含进程句柄）；nil 表示这个运行时没有进行中或失败的动作。
func (s *Service) runtimeActionView(id string) *runtimeAction {
	state := s.runtimeActionsState()
	state.mu.Lock()
	defer state.mu.Unlock()
	action := state.actions[id]
	if action == nil {
		return nil
	}
	view := *action
	view.cancel, view.stdin, view.done, view.log = nil, nil, nil, nil
	return &view
}

func (s *Service) runtimeBinary(id string) string {
	index, ok := runtimeActionBinaries[id]
	if !ok {
		return ""
	}
	return task.RuntimeBinaries(s.Agent)[index]
}

// runtimeActionCommand 决定一个动作实际执行什么；测试用假命令替换。
func (s *Service) runtimeActionCommand(id, kind string) (runtimeCommand, error) {
	if s.runtimeCommandFor != nil {
		return s.runtimeCommandFor(id, kind)
	}
	switch kind {
	case runtimeActionInstall:
		command, ok := installCommand(runtime.GOOS, id)
		if !ok {
			return runtimeCommand{}, errors.New("this runtime has no managed installer; install it by hand")
		}
		return command, nil
	case runtimeActionLogin:
		binary := s.runtimeBinary(id)
		if binary == "" {
			return runtimeCommand{}, errors.New("unknown runtime")
		}
		path, err := exec.LookPath(binary)
		if err != nil {
			return runtimeCommand{}, errors.New("the runtime is not installed")
		}
		// 展示用命令名（claude auth login），执行用解析到的完整路径。
		command, _ := loginCommand(id, binary)
		return runtimeCommand{Display: command.Display, Name: path, Args: command.Args}, nil
	}
	return runtimeCommand{}, errors.New("unknown action")
}

// startRuntimeAction 发起安装或登录：同一时刻只有一个；上一次失败的记录被新动作替换。
func (s *Service) startRuntimeAction(id, kind string) (*runtimeAction, error) {
	if _, ok := runtimeActionBinaries[id]; !ok {
		return nil, errors.New("unknown runtime")
	}
	command, err := s.runtimeActionCommand(id, kind)
	if err != nil {
		return nil, err
	}
	state := s.runtimeActionsState()
	// 整个启动过程持锁：输出回调（runtimeActionWriter）也要这把锁，所以结束前不能再调会加锁的方法。
	state.mu.Lock()
	defer state.mu.Unlock()
	for _, running := range state.actions {
		if running.State == "running" {
			return nil, errRuntimeActionBusy
		}
	}
	logDir := filepath.Join(s.DataDir, "logs")
	_ = os.MkdirAll(logDir, 0o700)
	logFile, err := os.OpenFile(filepath.Join(logDir, "runtime-"+id+"-"+kind+".log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	timeout := loginTimeout
	if kind == runtimeActionInstall {
		timeout = installTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	action := &runtimeAction{Kind: kind, State: "running", Command: command.Display, StartedAt: s.Now().UTC().Format(time.RFC3339), cancel: cancel, done: make(chan struct{}), log: logFile}
	cmd := platform.CommandContext(ctx, command.Name, command.Args...)
	// 不是终端：让 CLI 不要输出颜色和进度动画；安装器把 PATH 写进 shell 配置，这里的进程 PATH 由 adoptInstallPaths 补齐。
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "FORCE_COLOR=0", "TERM=dumb")
	writer := &runtimeActionWriter{state: state, action: action}
	cmd.Stdout, cmd.Stderr = writer, writer
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		logFile.Close()
		return nil, err
	}
	action.stdin = stdin
	platform.PrepareCommand(cmd)
	cmd.Cancel = func() error { return platform.KillCommand(cmd) }
	// 安装器或登录命令可能派生了持有管道的子进程（打开浏览器的 helper）：不等它们。
	cmd.WaitDelay = 2 * time.Second
	fmt.Fprintf(logFile, "$ %s\n", command.Display)
	if err := cmd.Start(); err != nil {
		cancel()
		logFile.Close()
		return nil, err
	}
	state.actions[id] = action
	go s.finishRuntimeAction(state, id, action, cmd, ctx)
	view := *action
	view.cancel, view.stdin, view.done, view.log = nil, nil, nil, nil
	return &view, nil
}

// finishRuntimeAction 等命令结束：成功就清掉记录并让探测缓存失效，失败就留着退出码和最后一行输出。
func (s *Service) finishRuntimeAction(state *runtimeActionState, id string, action *runtimeAction, cmd *exec.Cmd, ctx context.Context) {
	err := cmd.Wait()
	action.cancel()
	adoptInstallPaths()
	state.mu.Lock()
	// 退出前最后一段没换行的输出也算最后一行。
	if tail := strings.TrimSpace(action.pending); tail != "" {
		action.LastLine, action.pending = tail, ""
	}
	if state.actions[id] == action {
		if err == nil {
			delete(state.actions, id)
		} else {
			action.State = "failed"
			code := -1
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				code = exit.ExitCode()
			}
			action.ExitCode = &code
			if ctx.Err() == context.DeadlineExceeded {
				action.LastLine = "timed out"
			} else if action.LastLine == "" {
				action.LastLine = err.Error()
			}
		}
	}
	state.mu.Unlock()
	fmt.Fprintf(action.log, "\n[exit: %v]\n", err)
	action.log.Close()
	s.invalidateRuntimes()
	close(action.done)
}

// cancelRuntimeAction 结束进行中的动作，或清掉失败的记录。
func (s *Service) cancelRuntimeAction(id string) bool {
	state := s.runtimeActionsState()
	state.mu.Lock()
	action := state.actions[id]
	if action == nil {
		state.mu.Unlock()
		return false
	}
	delete(state.actions, id)
	running := action.State == "running"
	state.mu.Unlock()
	if running {
		action.cancel()
		select {
		case <-action.done:
		case <-time.After(5 * time.Second):
		}
	}
	return true
}

// submitRuntimeActionCode 把浏览器显示的代码交给等着的登录命令。
func (s *Service) submitRuntimeActionCode(id, code string) error {
	state := s.runtimeActionsState()
	state.mu.Lock()
	action := state.actions[id]
	if action == nil || action.State != "running" {
		state.mu.Unlock()
		return errors.New("no login is waiting for a code")
	}
	action.NeedsCode = false
	stdin := action.stdin
	state.mu.Unlock()
	_, err := io.WriteString(stdin, strings.TrimSpace(code)+"\n")
	return err
}

var (
	ansiPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	urlPattern  = regexp.MustCompile(`https?://[^\s"'<>)\]]+`)
	// 登录命令等用户粘贴代码时的提示：Claude Code 打印 "Paste code here if prompted >"。
	codePromptPattern = regexp.MustCompile(`(?i)(paste|enter)[^\n]{0,40}code|code here`)
)

// loginPageURL 从一整行输出里找登录页链接（按整行找，长链接被拆在两次输出里也不会截断）。
// 跳过本机地址：Codex 先打印 "Starting local login server on http://localhost:1455."，那是它自己的回调服务，不是登录页。
func loginPageURL(line string) string {
	for _, raw := range urlPattern.FindAllString(line, -1) {
		raw = strings.TrimRight(raw, ".,;:!?'\"")
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" {
			continue
		}
		switch host := strings.ToLower(parsed.Hostname()); {
		case host == "localhost", host == "127.0.0.1", host == "::1", strings.HasSuffix(host, ".localhost"):
			continue
		}
		return raw
	}
	return ""
}

// runtimeActionWriter 把命令输出写进日志，同时记下最后一行、第一个链接和是否在等代码。
type runtimeActionWriter struct {
	state  *runtimeActionState
	action *runtimeAction
}

func (w *runtimeActionWriter) Write(p []byte) (int, error) {
	_, _ = w.action.log.Write(p)
	text := ansiPattern.ReplaceAllString(strings.ReplaceAll(string(p), "\r", "\n"), "")
	w.state.mu.Lock()
	defer w.state.mu.Unlock()
	action := w.action
	action.pending += text
	lines := strings.Split(action.pending, "\n")
	action.pending = lines[len(lines)-1]
	for _, line := range lines[:len(lines)-1] {
		if line = strings.TrimSpace(line); line != "" {
			action.LastLine = line
			if action.URL == "" {
				action.URL = loginPageURL(line)
			}
		}
	}
	if codePromptPattern.MatchString(text) || codePromptPattern.MatchString(action.pending) {
		action.NeedsCode = true
	}
	if len(action.pending) > 4096 {
		action.pending = action.pending[len(action.pending)-4096:]
	}
	return len(p), nil
}

// adoptInstallPaths 把官方安装器放可执行文件的目录补进本进程的 PATH：装好后不重启也能探测到。
func adoptInstallPaths() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	dirs := []string{filepath.Join(home, ".local", "bin")}
	if runtime.GOOS == "windows" {
		if appdata := os.Getenv("APPDATA"); appdata != "" {
			dirs = append(dirs, filepath.Join(appdata, "npm"))
		}
	}
	current := os.Getenv("PATH")
	entries := strings.Split(current, string(os.PathListSeparator))
	var missing []string
	for _, dir := range dirs {
		found := false
		for _, entry := range entries {
			if strings.EqualFold(filepath.Clean(entry), dir) {
				found = true
				break
			}
		}
		if !found {
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				missing = append(missing, dir)
			}
		}
	}
	if len(missing) > 0 {
		os.Setenv("PATH", current+string(os.PathListSeparator)+strings.Join(missing, string(os.PathListSeparator)))
	}
}

func (s *Service) registerRuntimeActions(mux *http.ServeMux) {
	start := func(kind string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			action, err := s.startRuntimeAction(r.PathValue("id"), kind)
			if errors.Is(err, errRuntimeActionBusy) {
				writeError(w, http.StatusConflict, err)
				return
			}
			if err != nil {
				writeError(w, http.StatusBadRequest, err)
				return
			}
			writeJSON(w, http.StatusOK, action)
		}
	}
	mux.HandleFunc("POST /api/runtimes/{id}/install", start(runtimeActionInstall))
	mux.HandleFunc("POST /api/runtimes/{id}/link", s.linkRuntime)
	mux.HandleFunc("POST /api/runtimes/{id}/login", start(runtimeActionLogin))
	mux.HandleFunc("DELETE /api/runtimes/{id}/action", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !s.cancelRuntimeAction(r.PathValue("id")) {
			writeError(w, http.StatusNotFound, errors.New("no action to cancel"))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /api/runtimes/{id}/action/code", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		var input struct {
			Code string `json:"code"`
		}
		if err := decodeChatJSON(r, &input); err != nil || strings.TrimSpace(input.Code) == "" {
			writeError(w, http.StatusBadRequest, errors.New("code is required"))
			return
		}
		if err := s.submitRuntimeActionCode(r.PathValue("id"), input.Code); err != nil {
			writeError(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, s.runtimeActionView(r.PathValue("id")))
	})
	mux.HandleFunc("GET /api/runtimes/{id}/action/log", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		id := r.PathValue("id")
		if _, ok := runtimeActionBinaries[id]; !ok {
			writeError(w, http.StatusNotFound, errors.New("unknown runtime"))
			return
		}
		kind := r.URL.Query().Get("kind")
		if kind != runtimeActionInstall && kind != runtimeActionLogin {
			kind = runtimeActionInstall
		}
		data, err := os.ReadFile(filepath.Join(s.DataDir, "logs", "runtime-"+id+"-"+kind+".log"))
		if err != nil {
			writeError(w, http.StatusNotFound, errors.New("no log yet"))
			return
		}
		if len(data) > runtimeActionLogTail {
			data = data[len(data)-runtimeActionLogTail:]
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write(data)
	})
}
