package server

import (
	"context"
	"net/http"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"

	"github.com/milo-dev/milo/internal/remoteturn"
	"github.com/milo-dev/milo/internal/runner"
	"github.com/milo-dev/milo/internal/task"
)

func (s *Service) taskProviders(ctx context.Context) task.TaskProviders {
	return s.taskProvidersFresh(ctx, false)
}

// taskProvidersFresh 在 refresh 为真时重新探测本地 CLI，否则使用缓存（见 discoverRuntimes）。
func (s *Service) taskProvidersFresh(_ context.Context, refresh bool) task.TaskProviders {
	providers := s.discoverRuntimes(refresh)
	settings := s.modelSettings
	if settings == nil {
		settings = &runner.ModelSettingsStore{Root: s.DataDir}
	}
	// 不修改发现器可能重复返回的共享 map 或适配器。
	wired := make(task.TaskProviders, len(providers))
	for id, provider := range providers {
		provider.Agent = runner.WithAgentModelSettings(provider.Agent, settings)
		wired[id] = provider
	}
	// 远程推理：Agent 在推理服务器上运行，文件和命令回到本机执行；连上推理服务后可用。
	remote := task.RuntimeInfo{ID: runner.ServiceRuntime, Name: "Milo Cloud", TaskCapable: true}
	if service, err := settings.LoadInferenceService(); err == nil && service.URL != "" && service.Token != "" {
		remote.Installed, remote.Available = true, true
	} else {
		remote.Reason = "not_configured"
	}
	wired[runner.ServiceRuntime] = task.TaskProvider{Info: remote, Agent: remoteturn.Client{Settings: settings, Sync: s.skillSync}}
	return wired
}

// runtimeView 是接口返回的一行：探测结果加上 Milo 正在替它做的安装或登录（见 runtime_actions.go），
// 以及展示给用户看的安装、登录命令原文（用户不想让 Milo 动手时可以复制到终端自己跑）。
type runtimeView struct {
	task.RuntimeInfo
	Action         *runtimeAction `json:"action,omitempty"`
	InstallCommand string         `json:"install_command,omitempty"`
	LoginCommand   string         `json:"login_command,omitempty"`
	// Binary 是在 PATH 里找的命令名；FoundAt、LinkCommand 见 runtime_path.go（只对本机请求给出）。
	Binary      string `json:"binary,omitempty"`
	FoundAt     string `json:"found_at,omitempty"`
	LinkCommand string `json:"link_command,omitempty"`
}

func (s *Service) listRuntimes(w http.ResponseWriter, r *http.Request) {
	// 设置页的「刷新」带 refresh=1：重新探测本地 CLI。
	refresh := r.URL.Query().Get("refresh") == "1"
	providers := s.taskProvidersFresh(r.Context(), refresh)
	local := localWorkspaceRequest(r)
	infos := make([]runtimeView, 0, len(providers))
	for _, p := range providers {
		view := runtimeView{RuntimeInfo: p.Info, Action: s.runtimeActionView(p.Info.ID)}
		// 有官方安装方式的才算能一键装（DeepSeek 还要本机有 Node 24.9 以上），其余显示手动安装说明。
		if command, ok := installCommand(runtime.GOOS, p.Info.ID); ok && (p.Info.ID != "deepseek" || p.Info.Installed || deepSeekInstallable(r.Context(), refresh)) {
			view.InstallCommand = command.Display
			view.Install = task.InstallManaged
		} else if p.Info.Install != "" {
			view.Install = task.InstallManual
		}
		if binary := s.runtimeBinary(p.Info.ID); binary != "" {
			if command, ok := loginCommand(p.Info.ID, binary); ok {
				view.LoginCommand = command.Display
			}
			view.Binary = filepath.Base(binary)
			if local {
				s.fillPathHelp(&view)
			}
		}
		infos = append(infos, view)
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].ID < infos[j].ID })
	w.Header().Set("Cache-Control", "no-store")
	payload := map[string]any{"default_runtime": task.LegacyTaskRuntime, "runtimes": infos}
	// Milo 查找命令的目录：引导和设置里说明「PATH 里没有 codex，所以检测不到」时给用户看。
	if local {
		payload["search_dirs"] = searchDirs()
	}
	// Windows 没有 Git for Windows 也能用，只是 Agent 执行命令会走 PowerShell；引导里提一句。
	if runtime.GOOS == "windows" {
		if _, err := exec.LookPath("git"); err != nil {
			payload["git_missing"] = true
		}
	}
	writeJSON(w, http.StatusOK, payload)
}
