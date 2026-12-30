package api

import (
	"context"
	"net/http"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// HASettings is the HA setting of a guest (ADR 0014 amendment 13, D16):
// hasetting.Service.
type HASettings interface {
	Get(ctx context.Context, kind, guestID string) (models.HAView, error)
	Set(ctx context.Context, kind, guestID string, on bool) (models.HAView, error)
	// Refuse refuses what is not possible while HA is on for the guest.
	Refuse(ctx context.Context, guestID, what string) error
}

// ActionHASet is PUT …/ha's access-audit action.
const ActionHASet = "ha.set"

// What refuseWhileHA refuses, as models.HAOn words it.
const (
	haDelete      = "it is deleted"
	haRestoreOver = "it is restored over"
)

// haRoutes are D16's routes: guest scope, forwarded to the owner; GET
// served without quorum.
func (h *handler) haRoutes() []route {
	return []route{
		{http.MethodGet, "/vms/{id}/ha", auth.PermVMRead, nil, h.getHA(clusterstate.KindVM), servedWithoutQuorum, scopeGuest, true},
		{http.MethodPut, "/vms/{id}/ha", auth.PermHAManage, nil, h.putHA(clusterstate.KindVM), needsQuorum, scopeGuest, true},
		{http.MethodGet, "/containers/{id}/ha", auth.PermContainerRead, nil, h.getHA(clusterstate.KindContainer), servedWithoutQuorum, scopeGuest, true},
		{http.MethodPut, "/containers/{id}/ha", auth.PermHAManage, nil, h.putHA(clusterstate.KindContainer), needsQuorum, scopeGuest, true},
	}
}

// refuseWhileHA refuses a delete or a restore over early, from the
// cluster's state (D13); the agent refuses it too, from its own flag.
func (h *handler) refuseWhileHA(r *http.Request, id, what string) error {
	if h.ha == nil {
		return nil
	}
	return h.ha.Refuse(r.Context(), id, what)
}

func (h *handler) getHA(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _, ok := h.heldGuest(kind, h.ha != nil, w, r)
		if !ok {
			return
		}
		v, err := h.ha.Get(r.Context(), kind, id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusOK, v)
	}
}

func (h *handler) putHA(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, name, ok := h.heldGuest(kind, h.ha != nil, w, r)
		if !ok {
			return
		}
		var req models.HASetRequest
		if !decodeBody(w, r, &req) {
			return
		}
		if req.On == nil {
			httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "the body must be {\"on\": true} or {\"on\": false}")
			return
		}
		v, err := h.ha.Set(r.Context(), kind, id, *req.On)
		d := map[string]any{"guest_id": id, "name": name, "on": *req.On, "node": h.selfNodeID(r.Context())}
		if v.MarkLeft != nil {
			d["mark_left"] = v.MarkLeft.Code
		}
		resource := models.VMResource
		if kind == clusterstate.KindContainer {
			resource = models.ContainerResource
		}
		h.auditBackup(r, ActionHASet, resource, id, d, err)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusOK, v)
	}
}
