package server

import (
	"context"
	"net/http"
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
	remote := task.RuntimeInfo{ID: runner.ServiceRuntime, Name: "Milo 推理服务", TaskCapable: true}
	if service, err := settings.LoadInferenceService(); err == nil && service.URL != "" && service.Token != "" {
		remote.Installed, remote.Available = true, true
	} else {
		remote.Reason = "not_configured"
	}
	wired[runner.ServiceRuntime] = task.TaskProvider{Info: remote, Agent: remoteturn.Client{Settings: settings, Sync: s.skillSync}}
	return wired
}

func (s *Service) listRuntimes(w http.ResponseWriter, r *http.Request) {
	// 设置页的「刷新」带 refresh=1：重新探测本地 CLI。
	providers := s.taskProvidersFresh(r.Context(), r.URL.Query().Get("refresh") == "1")
	infos := make([]task.RuntimeInfo, 0, len(providers))
	for _, p := range providers {
		infos = append(infos, p.Info)
	}
	sort.Slice(infos, func(i, j int) bool { return infos[i].ID < infos[j].ID })
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"default_runtime": task.LegacyTaskRuntime, "runtimes": infos})
}
