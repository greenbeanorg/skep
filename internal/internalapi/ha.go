package internalapi

import (
	"context"
	"net/http"

	"github.com/greenbeanorg/skep/internal/ha"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// HABackend is the agent's keeper of the node's lease (*ha.Keeper).
type HABackend interface {
	State() ha.State
}

// HAGuestsBackend is the agent's HA flags and findings (*guestha.Service,
// ADR 0014 amendment 13).
type HAGuestsBackend interface {
	State(ctx context.Context) (models.AgentHA, error)
	Set(ctx context.Context, who replication.Caller, req models.HATask) (tasks.Task, error)
	Clear(ctx context.Context, who replication.Caller, req models.HATask) (tasks.Task, error)
}

func (h *handler) haState(w http.ResponseWriter, r *http.Request) {
	httpkit.WriteJSON(w, r, http.StatusOK, h.ha.State())
}

// haGuestsRoute reads both tables, or submits guest.ha.set.
func (h *handler) haGuestsRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		h.haTask(h.haGuests.Set)(w, r)
		return
	}
	st, err := h.haGuests.State(r.Context())
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, st)
}

func (h *handler) haTask(submit func(context.Context, replication.Caller, models.HATask) (tasks.Task, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req models.HATask
		if !decode(w, r, &req) {
			return
		}
		t, err := submit(r.Context(), replicationCaller(r), req)
		if err != nil {
			httpkit.Fail(h.log, w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusAccepted, t.Public())
	}
}
