package internalapi

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/internal/tasks"
)

// maintenanceDocument is the answer of both maintenance operations (step
// 8f-2, D16).
func maintenanceDocument(m tasks.Maintenance) agentproto.Maintenance {
	d := agentproto.Maintenance{Enabled: m.Enabled}
	if m.Enabled {
		at := m.Since.UTC()
		d.Since, d.ChangedBy = &at, m.ChangedBy
	}
	return d
}

// maintenance serves the two maintenance operations; authorize has
// admitted the caller for the method.
func (h *handler) maintenance(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		httpkit.WriteJSON(w, r, http.StatusOK, maintenanceDocument(h.engine.CurrentMaintenance(r.Context())))
		return
	}
	var req agentproto.MaintenanceRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
	if err == nil {
		if _, terr := dec.Token(); terr != io.EOF {
			err = io.ErrUnexpectedEOF
		}
	}
	if err != nil || req.Enabled == nil {
		httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, `the body must be {"enabled":true} or {"enabled":false}; nothing was changed`)
		return
	}
	m, err := h.engine.SetMaintenance(r.Context(), *req.Enabled, drainActor(r))
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, maintenanceDocument(m))
}
