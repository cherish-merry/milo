package server

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"

	"github.com/milo-dev/milo/internal/executor"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
	"github.com/milo-dev/milo/internal/toolbridge"
)

// 远程执行的装配：模式只在这里和启动参数里出现，任务逻辑只依赖执行器和工具接口。

// EnableRemote 接受设备上 agentd 的连接（用 token 鉴权）。之后每个任务创建时选择在本机还是在某台设备上执行。
func (s *Service) EnableRemote(token string) error {
	if len(token) < 16 {
		return errors.New("agent token must be at least 16 characters")
	}
	s.hub = executor.NewHub(token, executor.Local{DataDir: s.DataDir})
	s.Store.Exec = s.hub
	return nil
}

// DisableLocalTasks 不再接受在服务所在机器上执行的新任务：服务部署在别人的机器上时，只允许在用户自己的设备上执行。
func (s *Service) DisableLocalTasks() { s.remoteOnly = true }

// validateLocation 校验新任务的执行位置；设备需在线，远程执行只支持 Claude Code。
func (s *Service) validateLocation(device, runtime string) error {
	if device == "" {
		if s.remoteOnly {
			return errors.New("这个 Milo 服务只在你的设备上执行任务，请在执行位置里选择设备")
		}
		return nil
	}
	if s.hub == nil {
		return errors.New("这个 Milo 服务没有启用远程执行")
	}
	if _, err := s.hub.For(device); err != nil {
		return err
	}
	if runtime != task.LegacyTaskRuntime {
		return errors.New("远程执行目前只支持 Claude Code：Codex、DeepSeek 和 Grok 无法把命令和文件操作转发到你的设备")
	}
	return nil
}

// EnableToolProxy 让本机工作目录的任务也走工具桥：在一台机器上验证远程执行的整条路径。
func (s *Service) EnableToolProxy() { s.proxyTools = true }

// SetBridgeBase 记录运行器访问工具桥的地址，只能是服务端本机回环地址。
func (s *Service) SetBridgeBase(base string) { s.bridgeBase = base }

// AgentHandler 是 agentd 的连接入口；未启用远程模式时为 nil。
// 它不经过本机同源校验（设备来自其他机器），由连接令牌鉴权。
func (s *Service) AgentHandler() http.Handler {
	if s.hub == nil {
		return nil
	}
	return s.hub
}

func (s *Service) registerRemote(mux *http.ServeMux) {
	// 运行器在服务端本机调用工具桥；本机同源校验之外，每轮还有独立令牌。
	mux.Handle("/api/mcp/{token}", s.bridge)
	mux.HandleFunc("GET /api/agent/devices", s.agentDevices)
}

func (s *Service) agentDevices(w http.ResponseWriter, _ *http.Request) {
	devices := []executor.DeviceStatus{}
	if s.hub != nil {
		devices = s.hub.Devices()
	}
	writeJSON(w, http.StatusOK, map[string]any{"remote": s.hub != nil, "local": !s.remoteOnly, "proxy_tools": s.proxyTools, "devices": devices})
}

// taskTools 决定本轮用哪套工具：工作目录在设备上（或打开了工具代理）时用工具桥，否则用运行器自带的工具。
func (s *Service) taskTools(ctx context.Context, t *task.Task, workspace string) (*runner.ProxiedTools, func(), error) {
	if t.Device() == "" && !s.proxyTools {
		return nil, nil, nil
	}
	if s.bridgeBase == "" {
		return nil, nil, errors.New("tool bridge address is not configured")
	}
	ex, err := s.Store.ExecutorFor(t)
	if err != nil {
		return nil, nil, err
	}
	info, err := ex.Info(ctx)
	if err != nil {
		return nil, nil, err
	}
	dir, err := s.Store.TaskDir(t.ID)
	if err != nil {
		return nil, nil, err
	}
	token, release := s.bridge.Open(&toolbridge.Session{Exec: ex, Root: workspace, Shell: info.Shell})
	return &runner.ProxiedTools{MCPURL: s.bridgeBase + "/api/mcp/" + token, HostDir: filepath.Join(dir, "agent-host"), Brief: toolbridge.Brief(s.runtimePrompts(), info, workspace)}, release, nil
}
