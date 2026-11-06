package server

import (
	"errors"
	"net/http"

	"github.com/milo-dev/milo/internal/flow"
)

func (s *Service) editFlow(w http.ResponseWriter, r *http.Request) {
	var edit flow.CatalogEdit
	if err := decodeJSON(r, &edit); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	spec, err := s.Store.EditFlow(r.PathValue("id"), edit)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, flow.ErrFlowRevisionConflict) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"flow": projectFlow(spec)})
}
