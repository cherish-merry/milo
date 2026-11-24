package server

import (
	"errors"
	"net/http"

	"github.com/milo-dev/milo/internal/task"
)

// startSuggestedTask 按 Agent 的建议把新目标放进新任务：沿用原任务的工作目录、运行器、模型和权限，
// 不继承对话，原任务清除建议。
func (s *Service) startSuggestedTask(w http.ResponseWriter, r *http.Request, t *task.Task) {
	if t.NewTask == nil {
		writeError(w, http.StatusConflict, errors.New("这个任务没有待处理的新任务建议"))
		return
	}
	goal := t.NewTask.Goal
	created, err := s.Store.CreateTaskInWorkspace(goal, t.EffectiveRuntime(), t.Workspace)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	created.PermissionMode = t.EffectivePermissionMode()
	created.Model = t.Model
	if err = s.Store.SaveTask(created); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err = s.Store.DismissNewTask(t); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err = s.Store.SaveTask(t); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err = s.startTask(r, created.ID, goal, nil); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	created, err = s.Store.LoadTask(created.ID)
	if err != nil {
		writeLoadError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"task": task.TaskProjection(created), "active": s.taskActive(created.ID)})
}
