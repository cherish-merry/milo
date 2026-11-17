package task

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/milo-dev/milo/internal/platform"
	"github.com/milo-dev/milo/internal/runner"
)

const LegacyTaskRuntime = "claude-code"

// RuntimeInfo 有意不包含可执行文件路径和凭据元数据。
// 已安装不等于已认证，可用也绝不授予工具权限。
type RuntimeInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Installed   bool   `json:"installed"`
	Available   bool   `json:"available"`
	TaskCapable bool   `json:"task_capable"`
	Reason      string `json:"reason,omitempty"`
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
	if !provider.Info.TaskCapable {
		return nil, errors.New("runtime does not support the task protocol")
	}
	if !provider.Info.Available || provider.Agent == nil {
		return nil, errors.New("runtime is unavailable; refresh local discovery")
	}
	return provider.Agent, nil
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
	claude := RuntimeInfo{ID: LegacyTaskRuntime, Name: "Claude Code", TaskCapable: true}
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
		probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		probe := platform.CommandContext(probeCtx, path, "--help")
		// 被探测程序若派生了持有 stdout 的子进程，超时后仍会一直等管道关闭；WaitDelay 保证探测按时返回。
		probe.WaitDelay = time.Second
		out, err := probe.Output()
		cancel()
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
	}
	return TaskProvider{Info: claude, Agent: claudeAgent}
}

func discoverCodex(ctx context.Context, agent runner.Agent) TaskProvider {
	codex := RuntimeInfo{ID: "codex", Name: "Codex", TaskCapable: false}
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
	// 三个子命令的帮助互不依赖，同时探测，按原来的顺序判定。
	commands := [][]string{{"--help"}, {"exec", "--help"}, {"exec", "resume", "--help"}}
	outputs := make([][]byte, len(commands))
	errs := make([]error, len(commands))
	var wg sync.WaitGroup
	for i, command := range commands {
		wg.Add(1)
		go func(i int, command []string) {
			defer wg.Done()
			probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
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
	info := RuntimeInfo{ID: runner.GrokRuntime, Name: "Grok"}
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
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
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
	info := RuntimeInfo{ID: runner.DeepSeekRuntime, Name: "DeepSeek"}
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
	// dsh 是 Node 程序，首次启动 profile 要初始化目录，给的时间比其他 CLI 宽一些。
	probeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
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
