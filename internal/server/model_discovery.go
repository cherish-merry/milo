package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"

	"github.com/milo-dev/milo/internal/runner"
)

func (s *Service) getRuntimeModels(w http.ResponseWriter, r *http.Request) {
	if !workspaceAllowed(w, r) {
		return
	}
	runtime := r.PathValue("runtime")
	if runtime != "claude-code" && runtime != "codex" && runtime != runner.DeepSeekRuntime && runtime != runner.GrokRuntime {
		writeError(w, http.StatusBadRequest, errors.New("model discovery is not supported by this runtime"))
		return
	}
	taskID, workspaceID := r.URL.Query().Get("task_id"), r.URL.Query().Get("workspace_id")
	if taskID != "" && workspaceID != "" {
		writeError(w, http.StatusBadRequest, errors.New("choose a task or a workspace, not both"))
		return
	}
	var workspace string
	if taskID != "" {
		t, err := s.Store.LoadTask(taskID)
		if err != nil {
			writeLoadError(w, err)
			return
		}
		// 任务只决定在哪个目录里读模型目录，不限定运行时：模型菜单要列出其他运行时的模型，供对话中途切换。
		switch {
		case t.Device() != "":
			// 运行器在服务端，工作目录在设备上：留空，下面在临时隔离目录探测，与新任务一致。
		case t.Workspace != nil:
			workspace, err = s.Store.TaskExecutionDirectory(t)
		default:
			var dir string
			dir, err = s.Store.TaskDir(t.ID)
			workspace = filepath.Join(dir, "workspace")
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, errors.New("task workspace is unavailable"))
			return
		}
	} else if workspaceID != "" {
		item, err := s.Store.ResolveTaskWorkspace(workspaceID)
		if err != nil {
			writeError(w, http.StatusBadRequest, errors.New("workspace is unavailable"))
			return
		}
		if item.Device == "" {
			workspace = item.Path
		}
	}
	if workspace == "" {
		var err error
		workspace, err = os.MkdirTemp("", "milo-model-discovery-")
		if err != nil {
			writeError(w, http.StatusInternalServerError, runner.ErrModelDiscovery)
			return
		}
		defer os.RemoveAll(workspace)
	}
	settings := &runner.ModelSettingsStore{Root: s.DataDir}
	type discoverer interface {
		DiscoverModels(context.Context, string) (runner.RuntimeModels, error)
	}
	var source discoverer = runner.CodexAgent{Settings: settings}
	name := "Codex"
	if runtime == runner.DeepSeekRuntime {
		name = "DeepSeek"
		source = runner.DeepSeekAgent{Settings: settings}
	}
	if runtime == runner.GrokRuntime {
		name = "Grok"
		source = runner.GrokAgent{Settings: settings}
	}
	if runtime == "claude-code" {
		name = "Claude"
		var ok bool
		if source, ok = runner.WithAgentModelSettings(s.Agent, settings).(discoverer); !ok {
			source = runner.ClaudeCodeAgent{Settings: settings}
		}
	}
	models, err := source.DiscoverModels(r.Context(), workspace)
	if err != nil {
		message := "Could not read the local " + name + " model list. Refresh to retry; existing selections are unchanged."
		if runner.ResolveLocale(r.Header.Get("Accept-Language")) == "zh-CN" {
			message = "无法读取本地 " + name + " 模型列表，请刷新重试；已有模型选择保持不变。"
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"code": "model_discovery_failed", "error": message})
		return
	}
	writeJSON(w, http.StatusOK, models)
}
