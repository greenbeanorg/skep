package api

import (
	"net/http"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// ActionSetAsideDiscard is a discard's access-audit action (ADR 0014
// amendment 6, D17).
const ActionSetAsideDiscard = "ha.set_aside.discard"

// setAsideRoutes are D14 and D17's routes: node scope, forwardable.
func (h *handler) setAsideRoutes() []route {
	return []route{
		{http.MethodGet, "/ha/set-aside", auth.PermSystemRead, nil, h.listSetAside, servedWithoutQuorum, scopeNode, true},
		{http.MethodPost, "/ha/set-aside/{id}/discard", auth.PermHAManage, nil, h.discardSetAside, needsQuorum, scopeNode, true},
	}
}

// listSetAside is GET /ha/set-aside: the agent's list as it is.
func (h *handler) listSetAside(w http.ResponseWriter, r *http.Request) {
	if h.backups == nil {
		h.fail(w, r, models.ErrNotFound)
		return
	}
	list, err := h.backups.SetAsides(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, list)
}

// discardSetAside is POST /ha/set-aside/{id}/discard: a set-aside copy
// destroyed on an administrator's explicit request, the guest ID typed
// back. The access audit names the copy as it was.
func (h *handler) discardSetAside(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !backupIDRE.MatchString(id) {
		httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, "invalid set-aside copy ID")
		return
	}
	var req models.SetAsideDiscardRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if h.backups == nil {
		h.fail(w, r, models.ErrNotFound)
		return
	}
	d := map[string]any{"set_aside_id": id, "guest_id": req.GuestID, "node": h.selfNodeID(r.Context())}
	if list, err := h.backups.SetAsides(r.Context()); err == nil {
		for _, c := range append(list.Items, list.Unfinished...) {
			if c.ID == id {
				d["guest_id"], d["guest_name"], d["dataset"], d["reason"] = c.GuestID, c.GuestName, c.Dataset, c.Reason
			}
		}
	}
	t, err := h.backups.DiscardSetAside(r.Context(), id, req)
	if err == nil {
		d["task_id"] = t.ID
	}
	h.auditBackup(r, ActionSetAsideDiscard, "set_aside", id, d, err)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusAccepted, t)
}

// restoreOver is POST /backups/restore with mode over (D1, D2): refused
// before the agent is asked when the cluster's inventory does not have the
// guest, another node owns it, or its kind is not the backup's. No name is
// reserved: the guest keeps its entry.
func (h *handler) restoreOver(w http.ResponseWriter, r *http.Request, req models.RestoreRequest, item models.BackupFile, d map[string]any,
	fail func(error)) {
	d["guest_id"], d["name"], d["mode"] = item.GuestID, item.Name, models.RestoreOver
	if h.guests == nil {
		e := auth.NoQuorum(auth.OutcomeNotWritten, "this node has no guest inventory")
		h.auditBackup(r, ActionBackupRestore, "backup", req.BackupID, d, e)
		httpkit.WriteErrorDetails(w, r, http.StatusServiceUnavailable, e.Code, e.Message, e.Details)
		return
	}
	ans, err := h.guests.List(r.Context())
	if err != nil {
		e := auth.NoQuorum(auth.OutcomeNotWritten, "skep-cluster's guest inventory cannot be read")
		h.auditBackup(r, ActionBackupRestore, "backup", req.BackupID, d, e)
		httpkit.WriteErrorDetails(w, r, http.StatusServiceUnavailable, e.Code, e.Message, e.Details)
		return
	}
	self := h.selfNodeID(r.Context())
	for _, g := range ans.Guests {
		if g.ID != item.GuestID {
			continue
		}
		d["name"] = g.Name
		switch {
		case g.Kind != item.Kind:
			fail(models.RestoreRefused(models.ReasonKind, "the guest "+item.GuestID+" is a "+g.Kind+" and the backup is of a "+item.Kind, nil))
		case g.Owner != self:
			fail(models.RestoreRefused(models.ReasonNotOwner, "restore over the original runs on the node that owns the guest; ask with --node "+
				clean(g.OwnerName), map[string]any{"guest_id": g.ID, "owner": clean(g.Owner), "owner_name": clean(g.OwnerName)}))
		default:
			started, err := h.backups.Restore(r.Context(), models.AgentRestoreRequest{BackupID: req.BackupID, Kind: item.Kind, Mode: models.RestoreOver})
			if err != nil {
				fail(err)
				return
			}
			d["task_id"], d["set_aside_id"] = started.Task.ID, started.SetAsideID
			h.auditBackup(r, ActionBackupRestore, "backup", req.BackupID, d, nil)
			httpkit.WriteJSON(w, r, http.StatusAccepted, started)
		}
		return
	}
	fail(models.RestoreRefused(models.ReasonNotFound, "the guest this backup was made from no longer exists; restore it as a new guest",
		map[string]any{"guest_id": item.GuestID}))
}
