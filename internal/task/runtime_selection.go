package task

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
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
// 发现过程不进行认证、不调用推理，也不授予权限。
func DiscoverTaskProviders(ctx context.Context, agent runner.Agent) TaskProviders {
	result := TaskProviders{}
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
	result[LegacyTaskRuntime] = TaskProvider{Info: claude, Agent: claudeAgent}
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
	} else {
		codex.Installed = true
		codex.Available, codex.TaskCapable = true, true
		for _, command := range [][]string{{"--help"}, {"exec", "--help"}, {"exec", "resume", "--help"}} {
			probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			probe := platform.CommandContext(probeCtx, codexBinary, command...)
			probe.WaitDelay = time.Second
			out, err := probe.Output()
			cancel()
			if err != nil {
				codex.Reason = "probe_failed"
			} else {
				flags := []string{"--json", "--output-schema", "--model", "--image", "--skip-git-repo-check"}
				if len(command) == 1 {
					flags = []string{"--cd"}
				}
				for _, flag := range flags {
					if !strings.Contains(string(out), flag) {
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
	}
	result["codex"] = TaskProvider{Info: codex, Agent: codexAgent}
	return result
}
