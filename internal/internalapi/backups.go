package internalapi

import (
	"context"
	"net/http"

	"github.com/greenbeanorg/skep/internal/backup"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// BackupBackend is guest backups (*backup.Service).
type BackupBackend interface {
	List(ctx context.Context) (models.BackupList, error)
	Backup(ctx context.Context, who backup.Caller, req models.BackupRequest) (tasks.Task, error)
	Restore(ctx context.Context, who backup.Caller, req models.AgentRestoreRequest) (models.RestoreStarted, error)
	SetAsides(ctx context.Context) (models.SetAsideList, error)
	DiscardSetAside(ctx context.Context, who backup.Caller, id string, req models.SetAsideDiscardRequest) (tasks.Task, error)
	Status(ctx context.Context, req models.BackupStatusRequest) (models.BackupStatus, error)
}

func (h *handler) registerBackups(add func(string, http.HandlerFunc)) {
	add("/backups", h.backupsRoute)
	add("/backups/restore", h.backupRestore)
	add("/backups/status", h.backupStatus)
	add("/set-aside", h.setAsideList)
	add("/set-aside/{id}/discard", h.setAsideDiscard)
}

func (h *handler) setAsideList(w http.ResponseWriter, r *http.Request) {
	list, err := h.backups.SetAsides(r.Context())
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, list)
}

func (h *handler) setAsideDiscard(w http.ResponseWriter, r *http.Request) {
	var req models.SetAsideDiscardRequest
	if !decode(w, r, &req) {
		return
	}
	t, err := h.backups.DiscardSetAside(r.Context(), replicationCaller(r), r.PathValue("id"), req)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusAccepted, t.Public())
}

func (h *handler) backupsRoute(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		list, err := h.backups.List(r.Context())
		if err != nil {
			httpkit.Fail(h.log, w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusOK, list)
		return
	}
	var req models.BackupRequest
	if !decode(w, r, &req) {
		return
	}
	t, err := h.backups.Backup(r.Context(), replicationCaller(r), req)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusAccepted, t.Public())
}

func (h *handler) backupRestore(w http.ResponseWriter, r *http.Request) {
	var req models.AgentRestoreRequest
	if !decode(w, r, &req) {
		return
	}
	res, err := h.backups.Restore(r.Context(), replicationCaller(r), req)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusAccepted, res)
}

// backupStatus is the status read of a guest (step 9a-3c, D9): it changes
// nothing.
func (h *handler) backupStatus(w http.ResponseWriter, r *http.Request) {
	var req models.BackupStatusRequest
	if !decode(w, r, &req) {
		return
	}
	st, err := h.backups.Status(r.Context(), req)
	if err != nil {
		httpkit.Fail(h.log, w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, st)
}
