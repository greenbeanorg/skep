package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Moves is a planned move of a guest to its replication target (ADR 0014
// amendment 9): guestmover.Mover. Nil answers the move routes 404.
type Moves interface {
	Start(ctx context.Context, kind, guestID string, req models.MoveRequest) (models.MoveStarted, error)
	Show(ctx context.Context, kind, guestID string) (models.MoveView, error)
	Abort(ctx context.Context, kind, guestID, moveID string) (models.MoveAbortStarted, error)
	// Activating reports whether this node owns the guest with its
	// activation pending (D30).
	Activating(ctx context.Context, guestID string) bool
}

// MoveCheck is the target's side of the node route
// POST /node/v1/replicas/{guest_id}/activation-check (D18):
// replrelay.Service.
type MoveCheck interface {
	ServeActivationCheck(ctx context.Context, origin, envelope, guestID, base string) (models.MoveCheck, error)
}

// moveIDRE is a move's ID: a lower-case UUID.
var moveIDRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Access-audit actions of the move routes.
const (
	actionMove      = "move.start"
	actionMoveAbort = "move.abort"
)

// moveRoutes are D29's routes: guest scope, forwarded to the owner, none
// takes the node parameter. The guest need not be on this node's agent:
// on the new owner a pending activation has none yet.
func (h *handler) moveRoutes() []route {
	return []route{
		{http.MethodPost, "/vms/{id}/move", auth.PermHAManage, nil, h.startMove("vm"), needsQuorum, scopeGuest, true},
		{http.MethodGet, "/vms/{id}/move", auth.PermVMRead, nil, h.showMove("vm"), servedWithoutQuorum, scopeGuest, true},
		{http.MethodPost, "/vms/{id}/move/abort", auth.PermHAManage, nil, h.abortMove("vm"), needsQuorum, scopeGuest, true},
		{http.MethodPost, "/containers/{id}/move", auth.PermHAManage, nil, h.startMove("container"), needsQuorum, scopeGuest, true},
		{http.MethodGet, "/containers/{id}/move", auth.PermContainerRead, nil, h.showMove("container"), servedWithoutQuorum, scopeGuest, true},
		{http.MethodPost, "/containers/{id}/move/abort", auth.PermHAManage, nil, h.abortMove("container"), needsQuorum, scopeGuest, true},
	}
}

// moveGuest is the path's guest ID, valid, with a mover.
func (h *handler) moveGuest(kind string, w http.ResponseWriter, r *http.Request) (string, bool) {
	var id string
	var ok bool
	if kind == "vm" {
		id, ok = vmID(w, r)
	} else {
		id, ok = containerID(w, r)
	}
	if !ok {
		return "", false
	}
	if h.moves == nil {
		h.fail(w, r, models.ErrNotFound)
		return "", false
	}
	return id, true
}

func (h *handler) startMove(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.moveGuest(kind, w, r)
		if !ok {
			return
		}
		var req models.MoveRequest
		if !decodeBody(w, r, &req) {
			return
		}
		if req.To == "" {
			httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "the body must name the node to move to")
			return
		}
		res, err := h.moves.Start(r.Context(), kind, id, req)
		h.auditMove(r, kind, actionMove, id, map[string]any{"to": req.To, "discard_snapshots": req.DiscardSnapshots, "move_id": res.MoveID}, err)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusAccepted, res)
	}
}

func (h *handler) showMove(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.moveGuest(kind, w, r)
		if !ok {
			return
		}
		v, err := h.moves.Show(r.Context(), kind, id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusOK, v)
	}
}

func (h *handler) abortMove(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := h.moveGuest(kind, w, r)
		if !ok {
			return
		}
		var req models.MoveAbortRequest
		if !decodeBody(w, r, &req) {
			return
		}
		if !moveIDRE.MatchString(req.MoveID) {
			httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "move_id must be a move's ID")
			return
		}
		res, err := h.moves.Abort(r.Context(), kind, id, req.MoveID)
		h.auditMove(r, kind, actionMoveAbort, id, map[string]any{"move_id": req.MoveID}, err)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusAccepted, res)
	}
}

// auditMove audits a move's request with its details.
func (h *handler) auditMove(r *http.Request, kind, action, id string, details map[string]any, err error) {
	who, _ := identityFrom(r.Context())
	rt := models.ContainerResource
	if kind == "vm" {
		rt = models.VMResource
	}
	e := audit.AccessEntry{ActorID: who.User.ID, ActorName: who.User.Username, Action: action, ResourceType: rt, ResourceID: id,
		Outcome: audit.Success, Details: map[string]any{}}
	for k, v := range details {
		if v != "" {
			e.Details[k] = v
		}
	}
	var me *models.Error
	if err != nil {
		e.Outcome = audit.Failure
		if errors.As(err, &me) {
			e.Details["error_code"] = me.Code
			if me.Code == models.CodeMoveRefused || me.Code == models.CodeActivationRefused || me.Code == models.CodeResourceBusy {
				e.Outcome = audit.Denied
			}
		}
	}
	h.writeAudit(r, e)
}

// activationBusy is D30: a guest this node owns whose activation is
// pending is answered 409 resource_busy, reason activating, never 404.
func (h *handler) activationBusy(w http.ResponseWriter, r *http.Request, err error) bool {
	if h.moves == nil || !errors.Is(err, models.ErrNotFound) {
		return false
	}
	id := r.PathValue("id")
	if id == "" || !nodeIDRE.MatchString(id) || !h.moves.Activating(r.Context(), id) {
		return false
	}
	httpkit.WriteErrorDetails(w, r, http.StatusConflict, models.CodeResourceBusy,
		"the guest is being activated on this node after a move; try again shortly",
		map[string]any{"reason": models.ReasonActivating, "guest_id": id})
	return true
}

// nodeActivationCheck is POST /node/v1/replicas/{guest_id}/activation-check
// (D18): a read; the body is {} or {"base": "skep-repl-N"}.
func (h *handler) nodeActivationCheck(w http.ResponseWriter, r *http.Request, acc *forward.NodeAccepted, guestID string) {
	mc, ok := h.repl.(MoveCheck)
	if !ok {
		h.fail(w, r, models.ErrNotFound)
		return
	}
	var body struct {
		Base string `json:"base,omitempty"`
	}
	if !decodeBody(w, r, &body) {
		return
	}
	res, err := mc.ServeActivationCheck(r.Context(), acc.Origin, acc.Envelope.Raw, guestID, body.Base)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, res)
}
