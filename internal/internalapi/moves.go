package internalapi

import (
	"context"
	"net/http"

	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// MovesBackend is a planned move's agent side (*guestmove.Service, ADR
// 0014 amendment 9).
type MovesBackend interface {
	Submit(ctx context.Context, who replication.Caller, typ string, req models.GuestMoveRequest) (tasks.Task, error)
	CheckLeave(ctx context.Context, req models.GuestMoveRequest) (models.MoveCheck, error)
	CheckActivation(ctx context.Context, guestID, base string) (models.MoveCheck, error)
	Moving(ctx context.Context, guestID string) (*models.GuestMoving, error)
	Rows(ctx context.Context) ([]models.GuestMoveRow, error)
}

// moveTasks maps a move route's last path element to its task type (D11).
var moveTasks = map[string]string{
	"/moves/leave":        models.TaskGuestLeave,
	"/moves/leave-cancel": models.TaskGuestLeaveCancel,
	"/moves/activate":     models.TaskGuestActivate,
	"/moves/to-replica":   models.TaskGuestToReplica,
}

func (h *handler) registerMoves(add func(string, http.HandlerFunc)) {
	for path, typ := range moveTasks {
		add(path, h.moveTask(typ))
	}
	add("/moves", h.movesList)
	add("/moves/check", h.moveCheck)
	add("/replicas/{id}/activation-check", h.activationCheck)
}

func (h *handler) moveTask(typ string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req models.GuestMoveRequest
		if !decode(w, r, &req) {
			return
		}
		t, err := h.moves.Submit(r.Context(), replicationCaller(r), typ, req)
		if err != nil {
			httpkit.Fail(h.log, w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusAccepted, t.Public())
	}
}

func (h *handler) movesList(w http.ResponseWriter, r *http.Request) {
	rows, err := h.moves.Rows(r.Context())
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, map[string]any{"items": rows})
}

// moveCheck is D12's check on the old owner: a read.
func (h *handler) moveCheck(w http.ResponseWriter, r *http.Request) {
	var req models.GuestMoveRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := h.moves.CheckLeave(r.Context(), req)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, res)
}

// activationCheck is D17's check on the new owner: a read.
func (h *handler) activationCheck(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !idRE.MatchString(id) {
		httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "invalid guest ID")
		return
	}
	var body struct {
		Base string `json:"base,omitempty"`
	}
	if !decode(w, r, &body) {
		return
	}
	res, err := h.moves.CheckActivation(r.Context(), id, body.Base)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, res)
}

// markMoving sets a guest's moving from its move row (D10: lists and reads
// of a guest say it is moving). A failed read leaves it unset.
func (h *handler) markMoving(ctx context.Context, id string) *models.GuestMoving {
	if h.moves == nil {
		return nil
	}
	m, err := h.moves.Moving(ctx, id)
	if err != nil {
		h.log.Warn("could not read a guest's move row", "guest_id", id, "error", err)
		return nil
	}
	return m
}
