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
}

func (h *handler) registerBackups(add func(string, http.HandlerFunc)) {
	add("/backups", h.backupsRoute)
	add("/backups/restore", h.backupRestore)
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
