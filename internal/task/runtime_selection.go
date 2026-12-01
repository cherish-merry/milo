package task

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/platform"
	"github.com/milo-dev/milo/internal/runner"
)

const LegacyTaskRuntime = "claude-code"

// RuntimeInfo 有意不包含可执行文件路径和凭据元数据。
// 已安装不等于已认证，可用也绝不授予工具权限。
//
// Version 是 CLI 自报的版本；Auth 是登录探测的结果（只读，不发起登录）；Account 是登录的账号，只用于显示；
// Install 说明 Milo 能不能一键安装：managed 是调官方安装器，manual 只给命令让用户自己装。
type RuntimeInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Installed   bool   `json:"installed"`
	Available   bool   `json:"available"`
	TaskCapable bool   `json:"task_capable"`
	Reason      string `json:"reason,omitempty"`
	Version     string `json:"version,omitempty"`
	Auth        string `json:"auth,omitempty"`
	Account     string `json:"account,omitempty"`
	Install     string `json:"install,omitempty"`
}

// 登录探测的三种结果：unknown 表示没探测或探测不了（老版本 CLI、Grok、DeepSeek），按可用处理，第一次跑任务时再由 CLI 自己报错。
const (
	AuthSignedIn      = "signed_in"
	AuthLoginRequired = "login_required"
	AuthUnknown       = "unknown"
	InstallManaged    = "managed"
	InstallManual     = "manual"
)

// helpProbeTimeout 是 Claude Code、Codex 能力探测（--help）的超时：十来个探测进程同时启动，
// 机器忙（刚跑完构建、Windows 杀毒扫描）时原来的 2 秒会把可用的 CLI 误判成探测失败。
const helpProbeTimeout = 8 * time.Second

// deepSeekProbeTimeout 是 dsh ACP 能力探测的超时：dsh 是 Node 程序，加载 ACP profile 冷启动实测
// 可达 5–12 秒，原来的 8 秒会把可用的 dsh 误判成探测失败。
const deepSeekProbeTimeout = 20 * time.Second

// probeOutput 运行一次只读探测（--help、--version、登录状态）并返回合并的输出：带超时，
// 被探测程序若派生了持有管道的子进程，WaitDelay 保证探测按时返回。
func probeOutput(ctx context.Context, timeout time.Duration, binary string, args ...string) ([]byte, error) {
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	probe := platform.CommandContext(probeCtx, binary, args...)
	probe.WaitDelay = time.Second
	return probe.CombinedOutput()
}

var versionPattern = regexp.MustCompile(`\d+\.\d+\.\d+[\w.-]*`)

// parseVersion 从 `--version` 的输出里取版本号：Claude Code 打印 "2.1.3 (Claude Code)"，Codex 打印 "codex-cli 0.98.0"。
func parseVersion(out []byte) string { return versionPattern.FindString(string(out)) }

// claudeAuth 解析 `claude auth status` 的 JSON：loggedIn 为真是已登录，email 用于显示。
// 老版本没有这个子命令、输出不是 JSON 时记 unknown。
func claudeAuth(out []byte, _ error) (string, string) {
	start := bytes.IndexByte(out, '{')
	if start < 0 {
		return AuthUnknown, ""
	}
	var status struct {
		LoggedIn *bool  `json:"loggedIn"`
		Email    string `json:"email"`
	}
	if json.NewDecoder(bytes.NewReader(out[start:])).Decode(&status) != nil || status.LoggedIn == nil {
		return AuthUnknown, ""
	}
	if !*status.LoggedIn {
		return AuthLoginRequired, ""
	}
	return AuthSignedIn, status.Email
}

// codexAuth 按 `codex login status` 判断：退出码 0 已登录；明确说没登录时要登录；其余（老版本没有子命令、超时）未知。
func codexAuth(out []byte, err error) string {
	if err == nil {
		return AuthSignedIn
	}
	if strings.Contains(strings.ToLower(string(out)), "not logged in") {
		return AuthLoginRequired
	}
	return AuthUnknown
}

// codexAuthStatus 在 `codex login status` 之外看配置：API key 模式的 provider 本来就不需要登录，
// 配了固定令牌或 env_key 时按已登录处理，避免把可用的 Codex 卡在“未登录”而读不到模型。
func codexAuthStatus(out []byte, err error, configured bool) string {
	if configured {
		return AuthSignedIn
	}
	return codexAuth(out, err)
}

type TaskProvider struct {
	Info  RuntimeInfo
	Agent runner.Agent
}

type TaskProviders map[string]TaskProvider

func (p TaskProviders) Resolve(id string) (runner.Agent, error) {
	provider, ok := p[id]
	if !ok {
		return nil, fmt.Errorf("unknown runtime %q", id)
	}
	if !provider.Info.TaskCapable || !provider.Info.Available || provider.Agent == nil {
		return nil, unavailableError(provider.Info)
	}
	return provider.Agent, nil
}

// RuntimeUnavailableError 说明运行时为什么用不了、用户该做什么，不再笼统地说“不支持任务协议”。
// Error() 是英文；给用户看时按界面语言用 Message（见 LocalizeError）。
type RuntimeUnavailableError struct {
	ID, Name, Reason string
}

func unavailableError(info RuntimeInfo) error {
	name := info.Name
	if name == "" {
		name = info.ID
	}
	return &RuntimeUnavailableError{ID: info.ID, Name: name, Reason: info.Reason}
}

func (e *RuntimeUnavailableError) Error() string { return e.Message("en") }

// Message 按 locale 给出提示：zh 开头用中文，其余英文。
func (e *RuntimeUnavailableError) Message(locale string) string {
	zh := strings.HasPrefix(strings.ToLower(locale), "zh")
	pick := func(chinese, english string) string {
		if zh {
			return chinese
		}
		return english
	}
	switch e.Reason {
	case "not_installed":
		return pick(fmt.Sprintf("本机没有找到 %s，请安装后在设置的运行时里重新检测，或换一个运行时", e.Name),
			fmt.Sprintf("%s was not found on this computer. Install it and detect runtimes again in Settings, or switch to another runtime", e.Name))
	case "probe_failed":
		return pick(fmt.Sprintf("%s 本机检测没有通过（命令超时或启动失败），请在设置的运行时里重新检测后再发送", e.Name),
			fmt.Sprintf("The local check for %s failed (the command timed out or did not start). Detect runtimes again in Settings, then resend", e.Name))
	case "missing_capabilities":
		return pick(fmt.Sprintf("%s 版本太旧，缺少 Milo 需要的功能，请升级后在设置的运行时里重新检测", e.Name),
			fmt.Sprintf("%s is too old and lacks features Milo needs. Update it, then detect runtimes again in Settings", e.Name))
	case "not_configured":
		return pick(fmt.Sprintf("%s 还没有登录，请先在设置里登录", e.Name),
			fmt.Sprintf("%s is not signed in. Sign in from Settings first", e.Name))
	}
	return pick(fmt.Sprintf("%s 暂时不可用，请在设置的运行时里重新检测", e.Name),
		fmt.Sprintf("%s is unavailable right now. Detect runtimes again in Settings", e.Name))
}

// LocalizeError 把运行时不可用的错误换成 locale 对应语言的提示，其他错误原样返回。
func LocalizeError(err error, locale string) error {
	var unavailable *RuntimeUnavailableError
	if errors.As(err, &unavailable) {
		return errors.New(unavailable.Message(locale))
	}
	return err
}

func (t *Task) EffectiveRuntime() string {
	if t.Runtime == "" {
		return LegacyTaskRuntime
	}
	return t.Runtime
}

// DiscoverTaskProviders 仅使用 --help 探测本地 CLI。
// 发现过程不进行认证、不调用推理，也不授予权限。四个运行时互不相关，并行探测：
// 总耗时取最慢的那一个（通常是 Node 写的 dsh），而不是逐个相加。
func DiscoverTaskProviders(ctx context.Context, agent runner.Agent) TaskProviders {
	var mu sync.Mutex
	var wg sync.WaitGroup
	result := TaskProviders{}
	for id, discover := range map[string]func(context.Context, runner.Agent) TaskProvider{
		LegacyTaskRuntime:      discoverClaude,
		"codex":                discoverCodex,
		runner.DeepSeekRuntime: discoverDeepSeek,
		runner.GrokRuntime:     discoverGrok,
	} {
		wg.Add(1)
		go func(id string, discover func(context.Context, runner.Agent) TaskProvider) {
			defer wg.Done()
			provider := discover(ctx, agent)
			mu.Lock()
			result[id] = provider
			mu.Unlock()
		}(id, discover)
	}
	wg.Wait()
	return result
}

// RuntimeBinaries 是发现时会探测的可执行文件名；服务端据此判断 CLI 是否装上、卸载或升级过，决定缓存是否失效。
func RuntimeBinaries(agent runner.Agent) []string {
	names := []string{"claude", "codex", "grok", "dsh"}
	switch a := agent.(type) {
	case runner.ClaudeCodeAgent:
		if a.Binary != "" {
			names[0] = a.Binary
		}
	case *runner.ClaudeCodeAgent:
		if a != nil && a.Binary != "" {
			names[0] = a.Binary
		}
	case runner.CodexAgent:
		if a.Binary != "" {
			names[1] = a.Binary
		}
	case *runner.CodexAgent:
		if a != nil && a.Binary != "" {
			names[1] = a.Binary
		}
	case runner.GrokAgent:
		if a.Binary != "" {
			names[2] = a.Binary
		}
	case runner.DeepSeekAgent:
		if a.Binary != "" {
			names[3] = a.Binary
		}
	}
	return names
}

func discoverClaude(ctx context.Context, agent runner.Agent) TaskProvider {
	claude := RuntimeInfo{ID: LegacyTaskRuntime, Name: "Claude Code", TaskCapable: true, Install: InstallManaged, Auth: AuthUnknown}
	binary := "claude"
	probe := false
	switch a := agent.(type) {
	case runner.ClaudeCodeAgent:
		probe = a.Runner == nil
		if a.Binary != "" {
			binary = a.Binary
		}
	case *runner.ClaudeCodeAgent:
		probe = a.Runner == nil
		if a.Binary != "" {
			binary = a.Binary
		}
	}
	claudeAgent := agent
	switch agent.(type) {
	case runner.CodexAgent, *runner.CodexAgent:
		claudeAgent = nil
	}
	if claudeAgent == nil {
		claude.Reason = "adapter_unavailable"
	} else if !probe {
		// 嵌入方和离线测试使用显式注入的适配器。
		claude.Installed, claude.Available = true, true
	} else if path, err := exec.LookPath(binary); err != nil {
		claude.Reason = "not_installed"
	} else {
		claude.Installed = true
		// 能力、版本、登录状态三个探测互不依赖，同时进行；登录探测只读，不发起登录。
		var version, auth, account string
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			out, _ := probeOutput(ctx, 2*time.Second, path, "--version")
			version = parseVersion(out)
		}()
		go func() {
			defer wg.Done()
			auth, account = claudeAuth(probeOutput(ctx, 5*time.Second, path, "auth", "status"))
		}()
		out, err := probeOutput(ctx, helpProbeTimeout, path, "--help")
		if err != nil {
			claude.Reason = "probe_failed"
		} else {
			claude.Available = true
			for _, flag := range []string{"--output-format", "--session-id", "--resume", "--json-schema", "--tools", "--permission-mode", "--permission-prompts", "--strict-mcp-config", "--disable-slash-commands"} {
				if !strings.Contains(string(out), flag) {
					claude.Available = false
					claude.Reason = "missing_capabilities"
					break
				}
			}
		}
		wg.Wait()
		claude.Version, claude.Auth, claude.Account = version, auth, account
	}
	return TaskProvider{Info: claude, Agent: claudeAgent}
}

func discoverCodex(ctx context.Context, agent runner.Agent) TaskProvider {
	codex := RuntimeInfo{ID: "codex", Name: "Codex", TaskCapable: false, Install: InstallManaged, Auth: AuthUnknown}
	codexBinary := "codex"
	codexAgent := runner.Agent(runner.CodexAgent{})
	if a, ok := agent.(runner.CodexAgent); ok {
		codexAgent = a
		if a.Binary != "" {
			codexBinary = a.Binary
		}
	}
	if a, ok := agent.(*runner.CodexAgent); ok && a != nil {
		codexAgent = a
		if a.Binary != "" {
			codexBinary = a.Binary
		}
	}
	if _, err := exec.LookPath(codexBinary); err != nil {
		codex.Reason = "not_installed"
		return TaskProvider{Info: codex, Agent: codexAgent}
	}
	codex.Installed = true
	codex.Available, codex.TaskCapable = true, true
	// 三个子命令的帮助互不依赖，同时探测，按原来的顺序判定；版本和登录状态也一起探测。
	commands := [][]string{{"--help"}, {"exec", "--help"}, {"exec", "resume", "--help"}}
	outputs := make([][]byte, len(commands))
	errs := make([]error, len(commands))
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		out, _ := probeOutput(ctx, 2*time.Second, codexBinary, "--version")
		codex.Version = parseVersion(out)
	}()
	go func() {
		defer wg.Done()
		out, err := probeOutput(ctx, 5*time.Second, codexBinary, "login", "status")
		codex.Auth = codexAuthStatus(out, err, runner.CodexConfiguredAuth())
	}()
	for i, command := range commands {
		wg.Add(1)
		go func(i int, command []string) {
			defer wg.Done()
			probeCtx, cancel := context.WithTimeout(ctx, helpProbeTimeout)
			defer cancel()
			probe := platform.CommandContext(probeCtx, codexBinary, command...)
			probe.WaitDelay = time.Second
			outputs[i], errs[i] = probe.Output()
		}(i, command)
	}
	wg.Wait()
	for i, command := range commands {
		if errs[i] != nil {
			codex.Reason = "probe_failed"
		} else {
			flags := []string{"--json", "--output-schema", "--model", "--image", "--skip-git-repo-check"}
			if len(command) == 1 {
				flags = []string{"--cd"}
			}
			for _, flag := range flags {
				if !strings.Contains(string(outputs[i]), flag) {
					codex.Reason = "missing_capabilities"
					break
				}
			}
		}
		if codex.Reason != "" {
			codex.Available, codex.TaskCapable = false, false
			break
		}
	}
	return TaskProvider{Info: codex, Agent: codexAgent}
}

// discoverGrok 探测本机 grok（Grok Build CLI）是否带 ACP stdio 模式；只读 --help，不登录、不调用模型。
// 是否已登录要到建会话时才知道，未登录时任务会报错并提示运行 `grok login`。
func discoverGrok(ctx context.Context, agent runner.Agent) TaskProvider {
	info := RuntimeInfo{ID: runner.GrokRuntime, Name: "Grok", Install: InstallManual, Auth: AuthUnknown}
	grok := runner.GrokAgent{}
	switch a := agent.(type) {
	case runner.GrokAgent:
		grok = a
	case *runner.GrokAgent:
		if a != nil {
			grok = *a
		}
	}
	if grok.Runner != nil {
		// 嵌入方和离线测试使用显式注入的适配器。
		info.Installed, info.Available, info.TaskCapable = true, true, true
		return TaskProvider{Info: info, Agent: grok}
	}
	binary := grok.Binary
	if binary == "" {
		binary = "grok"
	}
	path, err := exec.LookPath(binary)
	if err != nil {
		info.Reason = "not_installed"
		return TaskProvider{Info: info, Agent: grok}
	}
	info.Installed = true
	probeCtx, cancel := context.WithTimeout(ctx, helpProbeTimeout)
	defer cancel()
	probe := platform.CommandContext(probeCtx, path, "--no-auto-update", "agent", "--help")
	probe.WaitDelay = time.Second
	out, err := probe.Output()
	switch {
	case err != nil:
		info.Reason = "probe_failed"
	case !strings.Contains(string(out), "stdio") || !strings.Contains(string(out), "--always-approve") || !strings.Contains(string(out), "--no-leader"):
		info.Reason = "missing_capabilities"
	default:
		info.Available, info.TaskCapable = true, true
	}
	return TaskProvider{Info: info, Agent: grok}
}

// discoverDeepSeek 探测本机 dsh（DeepSeek Harness）是否带 ACP 服务；只读 --help，不登录、不调用模型。
func discoverDeepSeek(ctx context.Context, agent runner.Agent) TaskProvider {
	info := RuntimeInfo{ID: runner.DeepSeekRuntime, Name: "DeepSeek", Install: InstallManual, Auth: AuthUnknown}
	deepseek := runner.DeepSeekAgent{}
	switch a := agent.(type) {
	case runner.DeepSeekAgent:
		deepseek = a
	case *runner.DeepSeekAgent:
		if a != nil {
			deepseek = *a
		}
	}
	if deepseek.Runner != nil {
		// 嵌入方和离线测试使用显式注入的适配器。
		info.Installed, info.Available, info.TaskCapable = true, true, true
		return TaskProvider{Info: info, Agent: deepseek}
	}
	binary := deepseek.Binary
	if binary == "" {
		binary = "dsh"
	}
	path, err := exec.LookPath(binary)
	if err != nil {
		info.Reason = "not_installed"
		return TaskProvider{Info: info, Agent: deepseek}
	}
	info.Installed = true
	// dsh 是 Node 程序，加载 ACP profile 冷启动要数秒到十几秒，给的时间比其他 CLI 宽。
	probeCtx, cancel := context.WithTimeout(ctx, deepSeekProbeTimeout)
	defer cancel()
	probe := platform.CommandContext(probeCtx, path, "--profile", "acp", "--help")
	probe.WaitDelay = time.Second
	out, err := probe.Output()
	switch {
	case err != nil:
		info.Reason = "probe_failed"
	case !strings.Contains(string(out), "Agent Client Protocol"):
		info.Reason = "missing_capabilities"
	default:
		info.Available, info.TaskCapable = true, true
	}
	return TaskProvider{Info: info, Agent: deepseek}
}
