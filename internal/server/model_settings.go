package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/milo-dev/milo/internal/runner"
)

func (s *Service) registerModelSettings(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/model-settings", s.getModelSettings)
	mux.HandleFunc("GET /api/model-settings/{runtime}/models", s.getRuntimeModels)
	mux.HandleFunc("PUT /api/model-settings/{runtime}", s.putModelSettings)
	// Claude Code、Codex 可以有多条自定义连接：按 id 新增、修改、删除，其他连接不受影响。
	mux.HandleFunc("POST /api/model-settings/{runtime}/connections", s.postModelConnection)
	mux.HandleFunc("PUT /api/model-settings/{runtime}/connections/{id}", s.putModelConnection)
	mux.HandleFunc("DELETE /api/model-settings/{runtime}/connections/{id}", s.deleteModelConnection)
}

func (s *Service) getModelSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	store := runner.ModelSettingsStore{Root: s.DataDir}
	values := make([]runner.ModelSettings, 0, 4)
	for _, runtime := range []string{"claude-code", "codex", runner.DeepSeekRuntime, runner.GrokRuntime} {
		value, err := store.Load(runtime)
		if err != nil {
			writeError(w, http.StatusInternalServerError, runner.ErrModelSettingsStorage)
			return
		}
		values = append(values, value)
	}
	writeJSON(w, http.StatusOK, map[string]any{"runtimes": values})
}

func (s *Service) putModelSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input runner.ModelSettingsUpdate
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("invalid model settings request"))
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		writeError(w, http.StatusBadRequest, errors.New("invalid model settings request"))
		return
	}
	value, err := (runner.ModelSettingsStore{Root: s.DataDir}).Save(r.PathValue("runtime"), input)
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, runner.ErrModelSettingsValidation) {
			status = http.StatusBadRequest
		}
		writeError(w, status, err)
		return
	}
	s.invalidateRuntimes()
	writeJSON(w, http.StatusOK, value)
}

func decodeModelConnection(w http.ResponseWriter, r *http.Request) (runner.ModelConnectionInput, bool) {
	var input runner.ModelConnectionInput
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536))
	decoder.DisallowUnknownFields()
	var extra any
	if decoder.Decode(&input) != nil || decoder.Decode(&extra) != io.EOF {
		writeError(w, http.StatusBadRequest, errors.New("invalid model connection request"))
		return input, false
	}
	return input, true
}

// writeModelConnectionResult 回写保存后的设置（不含密钥）和这条连接；校验失败是 400，连接不存在是 404。
func (s *Service) writeModelConnectionResult(w http.ResponseWriter, value runner.ModelSettings, connection *runner.ModelConnection, err error) {
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, runner.ErrModelSettingsValidation):
			status = http.StatusBadRequest
		case errors.Is(err, runner.ErrModelConnectionNotFound):
			status = http.StatusNotFound
		}
		writeError(w, status, err)
		return
	}
	s.invalidateRuntimes()
	body := map[string]any{"settings": value}
	if connection != nil {
		body["connection"] = connection
	}
	writeJSON(w, http.StatusOK, body)
}

func (s *Service) postModelConnection(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	input, ok := decodeModelConnection(w, r)
	if !ok {
		return
	}
	value, connection, err := (runner.ModelSettingsStore{Root: s.DataDir}).AddModelConnection(r.PathValue("runtime"), input)
	s.writeModelConnectionResult(w, value, &connection, err)
}

func (s *Service) putModelConnection(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	input, ok := decodeModelConnection(w, r)
	if !ok {
		return
	}
	value, connection, err := (runner.ModelSettingsStore{Root: s.DataDir}).UpdateModelConnection(r.PathValue("runtime"), r.PathValue("id"), input)
	s.writeModelConnectionResult(w, value, &connection, err)
}

func (s *Service) deleteModelConnection(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	value, err := (runner.ModelSettingsStore{Root: s.DataDir}).DeleteModelConnection(r.PathValue("runtime"), r.PathValue("id"))
	s.writeModelConnectionResult(w, value, nil, err)
}
