package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// BackupJobs is the daily backup job (ADR 0014 step 9a-3c, D21, D23,
// D24): dailybackup.Service.
type BackupJobs interface {
	View(ctx context.Context, kind, guestID string) (models.BackupJobView, error)
	Set(ctx context.Context, kind, guestID string, req models.BackupJobSetRequest) (models.BackupJobView, error)
	KeepFor(ctx context.Context, guestID string) (int, string)
}

// ActionBackupJobSet is PUT …/backup-job's access-audit action.
const ActionBackupJobSet = "backup.job.set"

// backupJobRoutes are D23's and D24's routes: guest scope, forwarded to
// the owner; GET served without quorum.
func (h *handler) backupJobRoutes() []route {
	return []route{
		{http.MethodGet, "/vms/{id}/backup-job", auth.PermVMRead, nil, h.getBackupJob(clusterstate.KindVM), servedWithoutQuorum, scopeGuest, true},
		{http.MethodPut, "/vms/{id}/backup-job", auth.PermBackupManage, nil, h.putBackupJob(clusterstate.KindVM), needsQuorum, scopeGuest, true},
		{http.MethodGet, "/containers/{id}/backup-job", auth.PermContainerRead, nil, h.getBackupJob(clusterstate.KindContainer), servedWithoutQuorum, scopeGuest, true},
		{http.MethodPut, "/containers/{id}/backup-job", auth.PermBackupManage, nil, h.putBackupJob(clusterstate.KindContainer), needsQuorum, scopeGuest, true},
	}
}

// jobGuest is heldGuest of the backup-job routes.
func (h *handler) jobGuest(kind string, w http.ResponseWriter, r *http.Request) (string, string, bool) {
	return h.heldGuest(kind, h.jobs != nil, w, r)
}

// heldGuest checks the path's guest on this node: a valid ID, held by this
// node's agent, and that the route's service is there. It returns the
// guest's name.
func (h *handler) heldGuest(kind string, served bool, w http.ResponseWriter, r *http.Request) (string, string, bool) {
	var id, name string
	var ok bool
	var err error
	if kind == clusterstate.KindVM {
		if id, ok = vmID(w, r); ok {
			var v models.VM
			v, err = h.vms.VM(r.Context(), id)
			name = v.Name
		}
	} else {
		if id, ok = containerID(w, r); ok {
			var c models.Container
			c, err = h.containers.Container(r.Context(), id)
			name = c.Name
		}
	}
	if !ok {
		return "", "", false
	}
	if err == nil && !served {
		err = models.ErrNotFound
	}
	if err != nil {
		h.fail(w, r, err)
		return "", "", false
	}
	return id, name, true
}

func (h *handler) getBackupJob(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, _, ok := h.jobGuest(kind, w, r)
		if !ok {
			return
		}
		v, err := h.jobs.View(r.Context(), kind, id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusOK, v)
	}
}

// parseBackupJobSet reads PUT's body strictly: {"enabled": true, "keep":
// N} with N from 1 to 365, or {"enabled": false} alone.
func parseBackupJobSet(raw []byte) (models.BackupJobSetRequest, string) {
	var req models.BackupJobSetRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, "the body must be {\"enabled\": true, \"keep\": N} or {\"enabled\": false}"
	}
	switch {
	case req.Enabled == nil:
		return req, "enabled is required"
	case *req.Enabled && req.Keep == nil:
		return req, "keep is required with enabled true"
	case *req.Enabled && (*req.Keep < models.MinBackupKeep || *req.Keep > models.MaxBackupKeep):
		return req, "keep must be from 1 to 365"
	case !*req.Enabled && req.Keep != nil:
		return req, "turning the backup job off takes no keep"
	}
	return req, ""
}

func (h *handler) putBackupJob(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, name, ok := h.jobGuest(kind, w, r)
		if !ok {
			return
		}
		var raw json.RawMessage
		if !decodeBody(w, r, &raw) {
			return
		}
		req, problem := parseBackupJobSet(raw)
		if problem != "" {
			httpkit.WriteError(w, r, http.StatusBadRequest, httpkit.CodeInvalidRequest, problem)
			return
		}
		v, err := h.jobs.Set(r.Context(), kind, id, req)
		d := map[string]any{"guest_id": id, "name": name, "enabled": *req.Enabled, "node": h.selfNodeID(r.Context())}
		if req.Keep != nil {
			d["keep"] = *req.Keep
		}
		resource := models.VMResource
		if kind == clusterstate.KindContainer {
			resource = models.ContainerResource
		}
		h.auditBackup(r, ActionBackupJobSet, resource, id, d, err)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusOK, v)
	}
}
