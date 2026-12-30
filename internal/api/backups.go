package api

import (
	"context"
	"errors"
	"net/http"
	"regexp"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// BackupBackend is guest backups on this node's agent (the agent client).
type BackupBackend interface {
	Backups(ctx context.Context) (models.BackupList, error)
	Backup(ctx context.Context, req models.BackupRequest) (models.Task, error)
	Restore(ctx context.Context, req models.AgentRestoreRequest) (models.RestoreStarted, error)
	SetAsides(ctx context.Context) (models.SetAsideList, error)
	DiscardSetAside(ctx context.Context, id string, req models.SetAsideDiscardRequest) (models.Task, error)
}

// backupIDRE is a backup's ID: a UUID as Skep generates it.
var backupIDRE = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// Access-audit actions of the backup routes (ADR 0014 amendment 5).
const (
	ActionBackupCreate  = "backup.create"
	ActionBackupRestore = "backup.restore"
)

// backupRoutes are D13, D14 and D20's routes.
func (h *handler) backupRoutes() []route {
	return []route{
		{http.MethodGet, "/backups", auth.PermSystemRead, nil, h.listBackups, servedWithoutQuorum, scopeNode, true},
		{http.MethodPost, "/backups/restore", auth.PermBackupManage, nil, h.restoreBackup, needsQuorum, scopeNode, true},
		// A backup changes no shared state (B12.3): served without quorum.
		{http.MethodPost, "/vms/{id}/backups", auth.PermBackupManage, nil, h.backupGuest(clusterstate.KindVM), servedWithoutQuorum, scopeGuest, true},
		{http.MethodPost, "/containers/{id}/backups", auth.PermBackupManage, nil, h.backupGuest(clusterstate.KindContainer), servedWithoutQuorum, scopeGuest, true},
	}
}

// auditBackup writes a backup route's access-audit entry; a refusal by a
// rule is denied, as a guest write's is.
func (h *handler) auditBackup(r *http.Request, action, resourceType, id string, details map[string]any, err error) {
	who, _ := identityFrom(r.Context())
	e := audit.AccessEntry{ActorID: who.User.ID, ActorName: who.User.Username, Action: action, ResourceType: resourceType,
		ResourceID: id, Outcome: audit.Success, Details: details}
	if err != nil {
		e.Outcome = audit.Failure
		var me *models.Error
		switch {
		case errors.As(err, &me):
			details["error_code"] = me.Code
			if reason, ok := me.Details["reason"]; ok {
				details["reason"] = reason
			}
			if me.Code == models.CodeBackupRefused || me.Code == models.CodeRestoreRefused || me.Code == models.CodeVMNameTaken ||
				me.Code == models.CodeContainerNameTaken || me.Code == models.CodeSetAsideRefused ||
				me.Code == models.CodeHARefused || me.Code == models.CodeHAOn {
				e.Outcome = audit.Denied
			}
		case errors.Is(err, models.ErrNotFound):
			details["error_code"] = httpkit.CodeNotFound
		}
	}
	h.writeAudit(r, e)
}

// listBackups is GET /backups: the agent's list as it is, with the
// directory check's last outcome.
func (h *handler) listBackups(w http.ResponseWriter, r *http.Request) {
	if h.backups == nil {
		h.fail(w, r, models.ErrNotFound)
		return
	}
	list, err := h.backups.Backups(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpkit.WriteJSON(w, r, http.StatusOK, list)
}

// backupGuest is POST /vms/{id}/backups and POST /containers/{id}/backups:
// guest.backup on the owner, the user the actor.
func (h *handler) backupGuest(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var id, name string
		var ok bool
		var err error
		resource := models.VMResource
		if kind == clusterstate.KindVM {
			if id, ok = vmID(w, r); ok {
				var v models.VM
				v, err = h.vms.VM(r.Context(), id)
				name = v.Name
			}
		} else {
			resource = models.ContainerResource
			if id, ok = containerID(w, r); ok {
				var c models.Container
				c, err = h.containers.Container(r.Context(), id)
				name = c.Name
			}
		}
		if !ok {
			return
		}
		if err == nil && h.backups == nil {
			err = models.ErrNotFound
		}
		// Keep N for a backup by hand (step 9a-3c, D21): from a fresh
		// ha-read, or why it is not applied.
		var out models.BackupStarted
		if err == nil {
			if h.jobs != nil {
				out.Keep, out.KeepNotApplied = h.jobs.KeepFor(r.Context(), id)
			} else {
				out.KeepNotApplied = "keep N is not applied: this server has no backup jobs"
			}
			out.Task, err = h.backups.Backup(r.Context(), models.BackupRequest{Kind: kind, GuestID: id, Keep: out.Keep})
		}
		d := map[string]any{"guest_id": id, "name": name}
		if err == nil {
			d["task_id"] = out.Task.ID
		}
		if out.Keep > 0 {
			d["keep"] = out.Keep
		}
		h.auditBackup(r, ActionBackupCreate, resource, id, d, err)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpkit.WriteJSON(w, r, http.StatusAccepted, out)
	}
}

// restoreBackup is POST /backups/restore (D14): the backup's kind decides
// the further permission; the name is reserved in the cluster as a
// create's is; then guest.restore on this node's agent.
func (h *handler) restoreBackup(w http.ResponseWriter, r *http.Request) {
	var req models.RestoreRequest
	if !decodeBody(w, r, &req) {
		return
	}
	d := map[string]any{"backup_id": req.BackupID, "node": h.selfNodeID(r.Context())}
	fail := func(err error) {
		h.auditBackup(r, ActionBackupRestore, "backup", req.BackupID, d, err)
		h.fail(w, r, err)
	}
	switch {
	case !backupIDRE.MatchString(req.BackupID):
		fail(models.Invalid("backup_id must be a backup's ID"))
		return
	case req.Mode == models.RestoreOver && (req.Name != "" || req.Pool != ""):
		fail(models.Invalid("a restore over the original takes no name or pool: the guest is the one the backup was made from, in its pool"))
		return
	case req.Mode != models.RestoreNew && req.Mode != models.RestoreOver:
		fail(models.Invalid(`mode must be "new" or "over"`))
		return
	case h.backups == nil:
		fail(models.ErrNotFound)
		return
	}
	list, err := h.backups.Backups(r.Context())
	if err != nil {
		fail(err)
		return
	}
	var item *models.BackupFile
	for i := range list.Items {
		if list.Items[i].BackupID == req.BackupID {
			item = &list.Items[i]
			break
		}
	}
	switch {
	case !list.Configured:
		fail(models.RestoreRefused(models.ReasonNotConfigured,
			"this node has no backup directory: set backup.directory in agent.json and restart skep_agent", nil))
		return
	case list.Directory != nil && !list.Directory.OK:
		fail(models.RestoreRefused(models.ReasonDirectoryUnsafe, "the backup directory is not safe: "+list.Directory.Problem, nil))
		return
	case item == nil:
		fail(models.ErrNotFound)
		return
	}
	perm := auth.PermVMWrite
	if item.Kind == clusterstate.KindContainer {
		perm = auth.PermContainerWrite
	}
	if !h.requireAlso(w, r, http.MethodPost, "/backups/restore", perm) {
		return
	}
	if req.Mode == models.RestoreOver {
		h.restoreOver(w, r, req, *item, d, fail)
		return
	}
	name := req.Name
	if name == "" {
		name = item.Name
	}
	d["guest_id"], d["name"], d["new_name"], d["pool"] = item.GuestID, item.Name, name, req.Pool
	r, key, ok := h.reserveGuest(w, r, item.Kind, name, func(r *http.Request, err error) {
		h.auditBackup(r, ActionBackupRestore, "backup", req.BackupID, d, err)
	})
	if !ok {
		return
	}
	started, err := h.backups.Restore(r.Context(), models.AgentRestoreRequest{BackupID: req.BackupID, Kind: item.Kind, Name: name, Pool: req.Pool})
	h.settleGuest(r, item.Kind, name, key, started.GuestID, started.Task, err)
	if err != nil {
		fail(err)
		return
	}
	d["pool"], d["new_guest_id"], d["task_id"] = started.Pool, started.GuestID, started.Task.ID
	h.auditBackup(r, ActionBackupRestore, "backup", req.BackupID, d, nil)
	httpkit.WriteJSON(w, r, http.StatusAccepted, started)
}
