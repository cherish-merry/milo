package server

import (
	"errors"
	"io"
	"net/http"

	"github.com/milo-dev/milo/internal/prompt"
	"github.com/milo-dev/milo/internal/runner"
)

// EnableDebugPrompts fails closed rather than silently replacing an invalid override.
func (s *Service) EnableDebugPrompts() error {
	store, err := prompt.NewPromptStore(s.DataDir)
	if err != nil {
		return err
	}
	s.PromptStore, s.DebugPrompts = store, true
	if s.Store != nil {
		s.Store.Prompts = store
	}
	if a, ok := s.Agent.(runner.ClaudeCodeAgent); ok {
		a.Prompts = store
		s.Agent = a
	}
	return nil
}

func (s *Service) runtimePrompts() *prompt.PromptStore {
	if s.DebugPrompts {
		return s.PromptStore
	}
	return nil
}

func (s *Service) debugPrompts(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !s.DebugPrompts {
		writeError(w, 404, http.ErrNotSupported)
		return
	}
	if s.PromptStore == nil {
		writeError(w, 503, errors.New("prompt store unavailable"))
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, 200, s.PromptStore.Snapshot())
		return
	}
	var catalog prompt.PromptCatalog
	var err error
	r.Body = http.MaxBytesReader(w, r.Body, prompt.MaxPromptCatalogBytes)
	if r.Method == http.MethodPost {
		var input struct {
			Revision int `json:"revision"`
		}
		if err = decodeJSON(r, &input); err != nil {
			writeError(w, 400, err)
			return
		}
		if input.Revision < 1 || input.Revision >= 9007199254740991 {
			writeError(w, 400, errors.New("positive revision required"))
			return
		}
		catalog, err = s.PromptStore.Reset(input.Revision)
	} else {
		var data []byte
		data, err = io.ReadAll(r.Body)
		if err == nil {
			catalog, err = prompt.DecodePromptCatalog(data)
		}
		if err != nil {
			writeError(w, 400, err)
			return
		}
		catalog, err = s.PromptStore.Save(catalog)
	}
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, prompt.ErrPromptConflict) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, 200, catalog)
}
