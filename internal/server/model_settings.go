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
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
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
