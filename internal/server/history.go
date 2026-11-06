package server

import (
	"errors"
	"net/http"
	"os"
	"strconv"

	"github.com/milo-dev/milo/internal/flow"
)

func (s *Service) registerFlowHistory(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/flows/{id}/revisions", s.listFlowRevisions)
	mux.HandleFunc("GET /api/flows/{id}/revisions/{revision}", s.getFlowRevision)
	mux.HandleFunc("POST /api/flows/{id}/revisions/{revision}/restore", s.restoreFlowRevision)
}

func historyError(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, flow.ErrFlowRevisionConflict):
		status = http.StatusConflict
	case errors.Is(err, flow.ErrInvalidFlowHistoryRequest):
		status = http.StatusBadRequest
	case errors.Is(err, os.ErrNotExist):
		status = http.StatusNotFound
	}
	writeError(w, status, err)
}

func historyRevision(r *http.Request) (int, error) {
	revision, err := strconv.Atoi(r.PathValue("revision"))
	if err != nil || revision < 1 {
		return 0, flow.ErrInvalidFlowHistoryRequest
	}
	return revision, nil
}

func (s *Service) listFlowRevisions(w http.ResponseWriter, r *http.Request) {
	revisions, err := s.Store.ListFlowRevisions(r.PathValue("id"))
	if err != nil {
		historyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": revisions, "latest_revision": revisions[0].Revision})
}

func (s *Service) getFlowRevision(w http.ResponseWriter, r *http.Request) {
	revision, err := historyRevision(r)
	if err != nil {
		historyError(w, err)
		return
	}
	spec, err := s.Store.LoadFlow(r.PathValue("id"), revision)
	if err != nil {
		historyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"flow": projectFlow(spec)})
}

func (s *Service) restoreFlowRevision(w http.ResponseWriter, r *http.Request) {
	revision, err := historyRevision(r)
	if err != nil {
		historyError(w, err)
		return
	}
	var body struct {
		BaseRevision int `json:"base_revision"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	spec, err := s.Store.RestoreFlow(r.PathValue("id"), revision, body.BaseRevision)
	if err != nil {
		historyError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"flow": projectFlow(spec)})
}
