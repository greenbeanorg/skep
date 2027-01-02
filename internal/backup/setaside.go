package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/containers"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/internal/vm"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Restore over the original and set-aside copies (ADR 0014 amendment 6;
// step 9a-3b). The guest's datasets as they were are renamed under
// <pool>/<root>/setaside, never destroyed here; only a discard
// (guest.set_aside.discard, on an explicit request) destroys a copy, and
// no sweep, start rule or failure path does.

// ResourceSetAside is guest.set_aside.discard's resource, by the copy's ID.
const ResourceSetAside = "set_aside"

// SetAsideRows is the set_aside table (database.SetAsideStore).
type SetAsideRows interface {
	InsertPending(ctx context.Context, r models.SetAsideRecord) error
	List(ctx context.Context) ([]models.SetAsideRecord, error)
	Get(ctx context.Context, id string) (models.SetAsideRecord, error)
	Delete(ctx context.Context, id string) error
	Keep(ctx context.Context, id string, replace func(ctx context.Context, tx *sql.Tx) error) error
}

// SnapshotRows reads a guest's user snapshots with their clones
// (database.SnapshotStore).
type SnapshotRows interface {
	List(ctx context.Context, kind, resourceID string) ([]models.Snapshot, error)
}

// overRows are the rows a restore over writes (the intent row's new_rows).
// UEFIVars is empty in the task's payload: the task adds them from the
// file it has verified (review fix G1).
type overRows struct {
	VM        *models.VM        `json:"vm,omitempty"`
	Container *models.Container `json:"container,omitempty"`
	UEFIVars  []byte            `json:"uefi_vars,omitempty"`
}

// refuseOver are the refusals of "the guest as it is now could not be
// backed up" (D3).
var refuseOver = replication.Refusals{Verb: "restored over", Err: models.RestoreRefused}

// overGuest is what a restore over needs of the guest as it is.
type overGuest struct {
	def       replication.Definition
	pool      string
	name      string
	snapshots []string
}

// checkOver is D3's checks of the guest (not the file's): it exists here,
// it could be backed up, its bridges, it is stopped, nothing was cloned
// from it, and (busy) nothing of it is unfinished. It changes nothing.
func (s *Service) checkOver(ctx context.Context, kind, guestID string, backupDef replication.Definition, busy bool) (overGuest, error) {
	var g overGuest
	def, pool, err := s.backupable(ctx, models.BackupRequest{Kind: kind, GuestID: guestID}, refuseOver)
	if errors.Is(err, models.ErrNotFound) {
		return g, refusedRestore(models.ReasonNotFound, "the guest this backup was made from no longer exists on this node; restore it as a new guest",
			map[string]any{"guest_id": guestID})
	}
	if err != nil {
		return g, err
	}
	if s.o.HAOn == nil {
		return g, refusedRestore(models.ReasonInvalid, "restores over the original are not available on this host", nil)
	}
	if err := s.o.HAOn(ctx, guestID, "it is restored over"); err != nil {
		return g, err
	}
	g.def, g.pool = def, pool
	if def.VM != nil {
		g.name = def.VM.Name
	} else if def.Container != nil {
		g.name = def.Container.Name
	}
	var missing []string
	for _, b := range backupDef.Bridges {
		if !slices.Contains(s.o.Bridges, b) {
			missing = append(missing, b)
		}
	}
	if len(missing) > 0 {
		return g, refusedRestore(models.ReasonMissingBridges, "this node does not have the bridges "+strings.Join(missing, ", ")+
			" the backup's NICs use; add them to network.bridges first", map[string]any{"bridges": missing})
	}
	if s.o.Active != nil {
		running, state, err := s.o.Active(ctx, kind, guestID)
		if err != nil {
			return g, err
		}
		if running {
			return g, refusedRestore(models.ReasonRunning, "the guest is "+state+"; stop it first: a restore over the original needs it stopped",
				map[string]any{"guest_id": guestID, "state": state})
		}
	}
	var clones []string
	if s.o.Snapshots != nil {
		snaps, err := s.o.Snapshots.List(ctx, kind, guestID)
		if err != nil {
			return g, err
		}
		for _, sn := range snaps {
			g.snapshots = append(g.snapshots, sn.Name)
			for _, c := range sn.Clones {
				clones = append(clones, c.Name)
			}
		}
	}
	if zc, err := s.o.Ops.Backup.GuestClones(ctx, pool, hostops.Owner{Kind: kind, ID: guestID}); err != nil {
		return g, err
	} else if len(clones) == 0 {
		clones = zc
	}
	if len(clones) > 0 {
		return g, refusedRestore(models.ReasonHasClones, "the guest's snapshots have clones ("+strings.Join(clones, ", ")+"); delete them first",
			map[string]any{"guest_id": guestID, "clones": clones})
	}
	if busy {
		return g, s.overBusy(ctx, guestID)
	}
	return g, nil
}

// overBusy refuses a guest with a backup, a restore over or a replication
// copy unfinished (D3).
func (s *Service) overBusy(ctx context.Context, guestID string) error {
	refuse := refusedRestore(models.ReasonBusy, "a backup, a restore or a replication copy of the guest has not finished; try again when it has",
		map[string]any{"guest_id": guestID})
	s.mu.Lock()
	_, running := s.sessions[guestID]
	backup, settling := s.backups[guestID], s.settling[guestID]
	s.mu.Unlock()
	if running || settling || (backup != "" && s.live(ctx, backup)) {
		return refuse
	}
	if s.o.History != nil {
		list, err := s.o.History.ResourceTasks(ctx, replication.ResourceReplication, guestID, models.TaskGuestReplicate, 1)
		if err != nil {
			return err
		}
		if len(list) > 0 && !list[0].Status.Terminal() {
			return refuse
		}
	}
	return nil
}

// MoveBusy refuses a move of a guest with a backup or a restore
// unfinished, or a restore over that has not settled (ADR 0014 amendment
// 9, D12 busy). A replication copy is not counted: the move waits for it.
func (s *Service) MoveBusy(ctx context.Context, _, guestID string) error {
	refuse := models.MoveRefused(models.ReasonBusy, "a backup or a restore of the guest has not finished; try again when it has",
		map[string]any{"guest_id": guestID})
	s.mu.Lock()
	_, running := s.sessions[guestID]
	backup, settling := s.backups[guestID], s.settling[guestID]
	s.mu.Unlock()
	if running || settling || (backup != "" && s.live(ctx, backup)) {
		return refuse
	}
	if s.o.SetAsides != nil {
		list, err := s.o.SetAsides.List(ctx)
		if err != nil {
			return err
		}
		for _, r := range list {
			if r.GuestID == guestID && r.State == models.SetAsidePending {
				return refuse
			}
		}
	}
	return nil
}

// restoreOver checks a restore over the original and submits guest.restore
// on the guest's own resource (D1 to D5, D8).
func (s *Service) restoreOver(ctx context.Context, treq tasks.Request, refuse func(error) (models.RestoreStarted, error),
	req models.AgentRestoreRequest) (models.RestoreStarted, error) {
	if req.Name != "" || req.Pool != "" {
		return refuse(models.Invalid("a restore over the original takes no name or pool"))
	}
	d, err := s.open()
	if err != nil {
		return refuse(dirRefusal(err, refusedRestore))
	}
	defer d.Close()
	f, err := s.find(ctx, d, req.BackupID)
	if err != nil {
		return refuse(err)
	}
	h := f.hdr
	if h.Kind != req.Kind {
		return refuse(refusedRestore(models.ReasonKind, "the backup is of a "+h.Kind+", not a "+req.Kind, nil))
	}
	def, err := replication.ParseDefinition(h.Definition)
	if err != nil {
		return refuse(formatRefusal(bad(models.ReasonInvalid, "", "the definition does not parse: %v", err)))
	}
	treq.ResourceType, treq.ResourceID = h.Kind, h.GuestID
	g, err := s.checkOver(ctx, h.Kind, h.GuestID, def, true)
	if err != nil {
		return refuse(err)
	}
	if err := s.poolRoom(ctx, g.pool, f.file.SizeBytes); err != nil {
		return refuse(err)
	}
	pl := restorePayload{BackupID: h.BackupID, File: f.file.Path, Kind: h.Kind, GuestID: h.GuestID, Name: g.name, Pool: g.pool,
		Mode: models.RestoreOver}
	rows, err := s.newRows(ctx, g, def, &pl)
	if err != nil {
		return refuse(err)
	}
	if pl.NewRows, err = json.Marshal(rows); err != nil {
		return models.RestoreStarted{}, err
	}
	payload, err := json.Marshal(pl)
	if err != nil {
		return models.RestoreStarted{}, err
	}
	treq.Payload = payload
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.slotFree(ctx, s.restores, pl.GuestID, MaxRestores) {
		treq.Payload = nil
		return refuse(refusedRestore(models.ReasonBusy, "this node already runs a restore; try again when it has finished", nil))
	}
	t, _, err := s.o.Engine.Submit(ctx, treq)
	if err != nil {
		return models.RestoreStarted{}, err
	}
	s.restores[pl.GuestID] = t.ID
	return models.RestoreStarted{Task: t.Public(), GuestID: pl.GuestID, Kind: h.Kind, Name: g.name, Pool: g.pool, Mode: models.RestoreOver,
		SetAsideID: t.ID}, nil
}

// Unsettled is the engine's gate (review fix G2): a request that changes a
// guest with a pending set-aside row is refused before a task exists, with
// resource_busy naming the restore's task. A stop is not refused; reads
// are not tasks.
func (s *Service) Unsettled(ctx context.Context, req tasks.Request) error {
	switch req.ResourceType {
	case models.VMResource, models.ContainerResource, ResourceBackup, replication.ResourceReplication:
	default:
		return nil
	}
	if s.o.SetAsides == nil || req.Type == models.TaskVMStop || req.Type == models.TaskVMForceStop || req.Type == models.TaskContainerStop {
		return nil
	}
	list, err := s.o.SetAsides.List(ctx)
	if err != nil {
		return err
	}
	for _, r := range list {
		if r.State == models.SetAsidePending && r.GuestID == req.ResourceID {
			return &models.Error{Code: models.CodeResourceBusy, Message: "a restore over the original of this guest has not been settled; " +
				"the agent settles it within a minute, and the health check set_aside names it until then",
				Details: map[string]any{"task_id": r.TaskID}}
		}
	}
	return nil
}

// poolRoom refuses a restore the pool has no room for (the file's bytes).
func (s *Service) poolRoom(ctx context.Context, pool string, need int64) error {
	p, err := s.o.Ops.ZFS.Pool(ctx, pool)
	if err != nil {
		return err
	}
	if need > p.AvailableBytes {
		return refusedRestore(models.ReasonNoSpace, "the restore needs about "+strconv.FormatInt(need, 10)+
			" bytes and the pool "+pool+" has "+strconv.FormatInt(p.AvailableBytes, 10)+" available",
			map[string]any{"pool": pool, "needed_bytes": need, "free_bytes": p.AvailableBytes})
	}
	return nil
}

// newRows is D8: the backup's definition with the guest's ID, name and
// MAC addresses (by NIC position), its present pool, new disk IDs.
func (s *Service) newRows(ctx context.Context, g overGuest, def replication.Definition, pl *restorePayload) (overRows, error) {
	now := s.o.Now().UTC()
	var rows overRows
	if pl.Kind == hostops.OwnerVM {
		if def.VM == nil || g.def.VM == nil {
			return rows, refusedRestore(models.ReasonKind, "the backup's definition has no VM", nil)
		}
		var keep []string
		for _, n := range g.def.VM.NICs {
			keep = append(keep, n.MACAddress)
		}
		row, dropped, err := vm.FromDefinition(*def.VM, pl.GuestID, pl.Name, pl.Pool, s.o.NodeID, now, keep)
		if err != nil {
			return rows, err
		}
		row.CreatedAt = g.def.VM.CreatedAt
		pl.Dropped, pl.DiskIDs = dropped, map[string]string{}
		for _, disk := range row.Disks {
			pl.DiskIDs["disk"+strconv.Itoa(disk.Slot)] = disk.ID
		}
		rows.VM = &row
		return rows, nil
	}
	if def.Container == nil || g.def.Container == nil {
		return rows, refusedRestore(models.ReasonKind, "the backup's definition has no container", nil)
	}
	var keep []string
	for _, n := range g.def.Container.NICs {
		keep = append(keep, n.MACAddress)
	}
	row, err := containers.FromDefinition(*def.Container, pl.GuestID, pl.Name, pl.Pool, now, keep)
	if err != nil {
		return rows, err
	}
	row.CreatedAt = g.def.Container.CreatedAt
	rows.Container = &row
	return rows, nil
}

// runOver is guest.restore over the original (D5 to D7).
func (s *Service) runOver(ctx context.Context, task tasks.Task, report tasks.Reporter, p restorePayload) (any, error) {
	defer s.dropSlot(p.GuestID, task.ID)
	start := s.o.Now()
	if err := s.overBusy(ctx, p.GuestID); err != nil {
		return nil, failure(err)
	}
	if s.o.Guard == nil {
		return nil, failure(refusedRestore(models.ReasonInvalid, "restores over the original are not available on this host", nil))
	}
	release, err := s.o.Guard(ctx, p.GuestID, task.Actor)
	if err != nil {
		return nil, err
	}
	defer release()
	owner := hostops.Owner{Kind: p.Kind, ID: p.GuestID}
	d, err := s.open()
	if err != nil {
		return nil, failure(dirRefusal(err, refusedRestore))
	}
	defer d.Close()
	report.Progress("checking the backup file", nil)
	h, err := s.verify(ctx, d, p)
	if err != nil {
		return nil, failure(err)
	}
	def, err := replication.ParseDefinition(h.Definition)
	if err != nil {
		return nil, failure(formatRefusal(bad(models.ReasonInvalid, "", "the definition does not parse: %v", err)))
	}
	g, err := s.checkOver(ctx, p.Kind, p.GuestID, def, false)
	if err != nil {
		return nil, failure(err)
	}
	if g.pool != p.Pool {
		return nil, failure(refusedRestore(models.ReasonInvalid, "the guest's pool changed since the restore was asked for; ask again", nil))
	}
	if err := withVars(&p, def); err != nil {
		return nil, err
	}
	datasets, err := s.receiveOver(ctx, d, p, owner, task.ID, h.BackupID, report)
	if err != nil {
		s.undoReceive(p, owner, task.ID)
		return nil, err
	}
	rec, err := s.intent(ctx, task, p, g)
	if err != nil {
		s.undoReceive(p, owner, task.ID)
		return nil, err
	}
	report.Progress("setting the guest's present datasets aside", nil)
	if err := s.overSteps(ctx, rec, owner); err != nil {
		if serr := s.settleNow(rec); serr != nil {
			s.log.Error("backup: a failed restore over the original could not be settled; the agent tries again within a minute",
				"set_aside_id", rec.ID, "guest_id", rec.GuestID, "error", serr)
		}
		return nil, err
	}
	s.log.Info("guest restored over the original; its datasets as they were are set aside", "guest_id", p.GuestID, "name", p.Name,
		"backup_id", p.BackupID, "set_aside", rec.Dataset)
	dropped := p.Dropped
	if dropped == nil {
		dropped = []string{}
	}
	snaps := g.snapshots
	if snaps == nil {
		snaps = []string{}
	}
	return models.RestoreResult{GuestID: p.GuestID, Name: p.Name, Kind: p.Kind, Pool: p.Pool, Datasets: datasets, BackupID: p.BackupID,
		OriginalGuestID: h.GuestID, OriginalName: h.Name, MediaDropped: dropped, TemplateID: def.TemplateID, ClonedFrom: def.ClonedFrom,
		Seconds: s.o.Now().Sub(start).Seconds(), Mode: models.RestoreOver, SetAsideID: rec.ID, SetAsideDataset: rec.Dataset,
		SnapshotsSetAside: snaps}, nil
}

// withVars puts the verified file's UEFI variables into the payload's
// new rows, which the intent row keeps: they never travel in a task's
// payload, which they could outgrow (review fix G1).
func withVars(p *restorePayload, def replication.Definition) error {
	if p.Kind != hostops.OwnerVM || len(def.UEFIVars) == 0 {
		return nil
	}
	var rows overRows
	if err := json.Unmarshal(p.NewRows, &rows); err != nil {
		return err
	}
	rows.UEFIVars = def.UEFIVars
	b, err := json.Marshal(rows)
	p.NewRows = b
	return err
}

func (s *Service) dropSlot(guestID, taskID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.restores[guestID] == taskID {
		delete(s.restores, guestID)
	}
}

// receiveOver is D6 step 2: every part received beside the guest's
// datasets, then the backup snapshots the streams brought destroyed.
func (s *Service) receiveOver(ctx context.Context, d *Dir, p restorePayload, owner hostops.Owner, taskID, backupID string,
	report tasks.Reporter) ([]models.BackupDataset, error) {
	datasets, err := s.receiveWith(ctx, d, p, owner, taskID, report, s.o.Ops.Backup.ReceiveOver)
	if err != nil {
		return nil, err
	}
	if err := s.o.Ops.Backup.DropRestoringSnapshots(ctx, p.Pool, owner, taskID, backupID); err != nil {
		return nil, s.step("destroy the received backup snapshots", err)
	}
	return datasets, nil
}

// undoReceive destroys the temporary tree of a restore over that failed
// before its intent row; the guest's rows and datasets were not touched.
func (s *Service) undoReceive(p restorePayload, owner hostops.Owner, taskID string) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if err := s.o.Ops.Backup.DestroyRestoring(ctx, p.Pool, owner, taskID); err != nil {
		s.log.Error("backup: could not destroy the datasets of a failed restore; the agent's next start destroys them",
			"guest_id", p.GuestID, "task_id", taskID, "error", err)
	}
}

// intent is D6 step 3: the set-aside's name, checked free, and the intent
// row in state pending.
func (s *Service) intent(ctx context.Context, task tasks.Task, p restorePayload, g overGuest) (models.SetAsideRecord, error) {
	at := s.o.Now().UTC().Truncate(time.Second)
	name, err := hostops.SetAsideName(p.GuestID, at)
	if err != nil {
		return models.SetAsideRecord{}, failure(err)
	}
	parent, err := s.o.Ops.Conf.SetAsideParent(p.Pool)
	if err != nil {
		return models.SetAsideRecord{}, failure(err)
	}
	busy := refusedRestore(models.ReasonBusy, "a set-aside copy of this guest was made in the same second; try again",
		map[string]any{"guest_id": p.GuestID})
	if _, copyThere, err := s.o.Ops.Backup.SetAsidePlace(ctx, p.Pool, hostops.Owner{Kind: p.Kind, ID: p.GuestID}, name); err != nil {
		return models.SetAsideRecord{}, s.step("look for the set-aside copy", err)
	} else if copyThere {
		return models.SetAsideRecord{}, failure(busy)
	}
	def, err := json.Marshal(g.def)
	if err != nil {
		return models.SetAsideRecord{}, err
	}
	rec := models.SetAsideRecord{ID: task.ID, GuestID: p.GuestID, Kind: p.Kind, GuestName: p.Name, Pool: p.Pool, Dataset: parent + "/" + name,
		Definition: def, NewRows: p.NewRows, Reason: models.SetAsideRestore, BackupID: p.BackupID, TaskID: task.ID,
		State: models.SetAsidePending, SetAsideAt: at}
	if err := s.o.SetAsides.InsertPending(ctx, rec); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return rec, failure(busy)
		}
		return rec, err
	}
	return rec, nil
}

// overSteps are D6 steps 4 to 6.
func (s *Service) overSteps(ctx context.Context, rec models.SetAsideRecord, owner hostops.Owner) error {
	name := path.Base(rec.Dataset)
	if _, err := s.o.Ops.Backup.SetAsideGuest(ctx, rec.Pool, owner, name); err != nil {
		return s.step("set the guest's datasets aside", err)
	}
	if _, err := s.o.Ops.Backup.FinishRestore(ctx, rec.Pool, owner, rec.TaskID); err != nil {
		return s.step("move the restored datasets into place", err)
	}
	return s.finish(ctx, rec)
}

// finish is D6 step 6 (and step 5's UEFI variables): the guest's rows
// replaced by the intent row's, its snapshot rows deleted, the row kept,
// in one transaction.
func (s *Service) finish(ctx context.Context, rec models.SetAsideRecord) error {
	var rows overRows
	if err := json.Unmarshal(rec.NewRows, &rows); err != nil {
		return fmt.Errorf("backup: the set-aside row %s: new_rows: %w", rec.ID, err)
	}
	if rows.VM != nil && len(rows.UEFIVars) > 0 {
		if err := s.o.Ops.Backup.WriteVMVars(rec.GuestID, rows.UEFIVars); err != nil {
			return s.step("write the UEFI variables", err)
		}
	}
	err := s.o.SetAsides.Keep(ctx, rec.ID, func(ctx context.Context, tx *sql.Tx) error {
		switch {
		case rows.VM != nil && rows.VM.ID == rec.GuestID:
			return s.o.VMs.ReplaceTx(ctx, tx, *rows.VM, s.o.Ops.Conf.DatasetRoot)
		case rows.Container != nil && rows.Container.ID == rec.GuestID:
			return s.o.Containers.ReplaceTx(ctx, tx, s.o.NodeID, *rows.Container)
		}
		return fmt.Errorf("backup: the set-aside row %s has no rows for guest %s", rec.ID, rec.GuestID)
	})
	if err != nil {
		return s.step("write the guest's rows", err)
	}
	return nil
}

// errUnsettled is a pending row no rule of D7 fits; errActive and
// errNoRows leave a row for the next pass (review fixes G3, G4).
var (
	errUnsettled = errors.New("the row fits no rule: neither the guest's place nor the set-aside copy holds a dataset")
	errActive    = errors.New("the guest is running; its rows are replaced once it has stopped")
	errNoRows    = errors.New("the guest's rows are gone; no rule is applied to a guest this node no longer has")
)

// settle is D7: what a pending row's restore over left, decided from what
// is on disk. Each rule is idempotent; none destroys a dataset in the
// guest's place or a set-aside copy (only the temporary .restoring- tree).
func (s *Service) settle(ctx context.Context, rec models.SetAsideRecord) (string, error) {
	owner := hostops.Owner{Kind: rec.Kind, ID: rec.GuestID}
	name := path.Base(rec.Dataset)
	if want, err := s.o.Ops.Conf.SetAsideDataset(rec.Pool, name); err != nil || want != rec.Dataset {
		return "", fmt.Errorf("backup: the set-aside row %s names %q, not a set-aside copy of its guest", rec.ID, rec.Dataset)
	}
	guest, copyThere, err := s.o.Ops.Backup.SetAsidePlace(ctx, rec.Pool, owner, name)
	if err != nil {
		return "", err
	}
	if copyThere && !s.guestExists(ctx, rec.Kind, rec.GuestID) {
		return "", errNoRows
	}
	switch {
	case guest && !copyThere:
		// Before the set-aside rename: nothing of the guest changed.
		if err := s.o.Ops.Backup.DestroyRestoring(ctx, rec.Pool, owner, rec.TaskID); err != nil {
			return "", err
		}
		if err := s.o.Ops.Backup.MountGuest(ctx, rec.Pool, owner); err != nil {
			return "", err
		}
		return "dropped", s.o.SetAsides.Delete(ctx, rec.ID)
	case !guest && copyThere:
		// Between the two renames: the guest goes back as it was.
		if err := s.o.Ops.Backup.UndoSetAside(ctx, rec.Pool, owner, name); err != nil {
			return "", err
		}
		if err := s.o.Ops.Backup.DestroyRestoring(ctx, rec.Pool, owner, rec.TaskID); err != nil {
			return "", err
		}
		return "undone", s.o.SetAsides.Delete(ctx, rec.ID)
	case guest && copyThere:
		// After the rename into place: the rest is done, once the guest
		// is stopped.
		if s.o.Active != nil {
			if running, _, err := s.o.Active(ctx, rec.Kind, rec.GuestID); err != nil {
				return "", err
			} else if running {
				return "", errActive
			}
		}
		if err := s.o.Ops.Backup.ProtectSetAside(ctx, rec.Pool, owner, name); err != nil {
			return "", err
		}
		if err := s.o.Ops.Backup.MountGuest(ctx, rec.Pool, owner); err != nil {
			return "", err
		}
		return "finished", s.finish(ctx, rec)
	}
	return "", errUnsettled
}

// settleNow is settle for a failed task, with its own context.
func (s *Service) settleNow(rec models.SetAsideRecord) error {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	done, err := s.settle(ctx, rec)
	if err == nil {
		s.log.Info("backup: a failed restore over the original was settled", "set_aside_id", rec.ID, "guest_id", rec.GuestID, "rule", done)
	}
	return err
}

// SweepSetAside settles every pending row whose task is not running (D7):
// the agent's start calls it before it accepts a task, and CheckLoop once
// a minute (review fix F1). A row no rule fits is left alone, and the
// health check names it. Each row's outcome is logged once per change.
func (s *Service) SweepSetAside(ctx context.Context) {
	if s.o.SetAsides == nil || s.o.Ops.Backup == nil {
		return
	}
	list, err := s.o.SetAsides.List(ctx)
	if err != nil {
		s.note("", "list: "+err.Error(), func() { s.log.Error("backup: could not read the set-aside rows", "error", err) })
		return
	}
	s.note("", "", func() {})
	pending := map[string]bool{}
	for _, rec := range list {
		if rec.State == models.SetAsidePending {
			pending[rec.ID] = true
			s.settleRow(ctx, rec)
		}
	}
	s.mu.Lock()
	for id := range s.logged {
		if id != "" && !pending[id] {
			delete(s.logged, id)
		}
	}
	s.mu.Unlock()
}

// settleRow settles one pending row under the guest's guard, never while
// its task or a restore of its guest runs.
func (s *Service) settleRow(ctx context.Context, rec models.SetAsideRecord) {
	s.mu.Lock()
	busy := s.settling[rec.GuestID] || s.live(ctx, rec.TaskID)
	if t := s.restores[rec.GuestID]; t != "" && s.live(ctx, t) {
		busy = true
	}
	if !busy {
		s.settling[rec.GuestID] = true
	}
	s.mu.Unlock()
	if busy {
		return
	}
	defer func() {
		s.mu.Lock()
		delete(s.settling, rec.GuestID)
		s.mu.Unlock()
	}()
	if s.o.Guard != nil {
		release, err := s.o.Guard(ctx, rec.GuestID, models.TaskActor{ID: audit.System, Name: audit.System})
		if err != nil {
			s.note(rec.ID, "guard: "+err.Error(), func() {
				s.log.Error("backup: could not take the guest's guard to settle a restore over the original", "set_aside_id", rec.ID,
					"guest_id", rec.GuestID, "error", err)
			})
			return
		}
		defer release()
	}
	rec, err := s.o.SetAsides.Get(ctx, rec.ID)
	if err != nil || rec.State != models.SetAsidePending {
		return
	}
	done, err := s.settle(ctx, rec)
	if err != nil {
		guest, copyThere, _ := s.o.Ops.Backup.SetAsidePlace(ctx, rec.Pool, hostops.Owner{Kind: rec.Kind, ID: rec.GuestID}, path.Base(rec.Dataset))
		s.note(rec.ID, "left: "+err.Error(), func() {
			s.log.Error("backup: an unfinished restore over the original was left as it is", "set_aside_id", rec.ID, "guest_id", rec.GuestID,
				"dataset", rec.Dataset, "guest_dataset_found", guest, "set_aside_found", copyThere, "error", err)
		})
		return
	}
	s.note(rec.ID, "settled", func() {
		s.log.Info("backup: an unfinished restore over the original was settled", "set_aside_id", rec.ID, "guest_id", rec.GuestID, "rule", done)
	})
}

// note runs log when key's outcome differs from the last one logged.
func (s *Service) note(key, outcome string, log func()) {
	s.mu.Lock()
	same := s.logged[key] == outcome
	s.logged[key] = outcome
	s.mu.Unlock()
	if !same {
		log()
	}
}

func (s *Service) live(ctx context.Context, taskID string) bool {
	t, err := s.o.Engine.Get(ctx, taskID)
	return err == nil && !t.Status.Terminal()
}

// SetAsideProbe is the health check set_aside (D15): it reads the table
// only, never ZFS.
func (s *Service) SetAsideProbe(ctx context.Context) string {
	if s.o.SetAsides == nil {
		return ""
	}
	list, err := s.o.SetAsides.List(ctx)
	if err != nil {
		return "the set-aside copies cannot be read: " + err.Error()
	}
	var kept, left []string
	n := 0
	for _, r := range list {
		switch {
		case r.State == models.SetAsideKept:
			n++
			if len(kept) < 5 {
				kept = append(kept, r.GuestName+" ("+r.SetAsideAt.UTC().Format("2006-01-02 15:04")+" UTC)")
			}
		case !s.live(ctx, r.TaskID):
			left = append(left, r.GuestName+" ("+r.ID+")")
		}
	}
	var parts []string
	switch n {
	case 0:
	case 1:
		parts = append(parts, "1 set-aside copy waits to be discarded: "+strings.Join(kept, ", "))
	default:
		more := ""
		if n > len(kept) {
			more = fmt.Sprintf(" and %d more", n-len(kept))
		}
		parts = append(parts, fmt.Sprintf("%d set-aside copies wait to be discarded: %s%s", n, strings.Join(kept, ", "), more))
	}
	if len(left) > 0 {
		parts = append(parts, "an unfinished restore over the original was left as it is (see the agent log): "+strings.Join(left, ", "))
	}
	return strings.Join(parts, "; ")
}

// SetAsides lists the node's set-aside copies (D13): the table, with each
// copy's used when ZFS answers in time.
func (s *Service) SetAsides(ctx context.Context) (models.SetAsideList, error) {
	out := models.SetAsideList{NodeID: s.o.NodeID, NodeName: s.o.NodeName, Items: []models.SetAsideCopy{}, Unfinished: []models.SetAsideCopy{}}
	if s.o.SetAsides == nil {
		return out, nil
	}
	list, err := s.o.SetAsides.List(ctx)
	if err != nil {
		return out, err
	}
	zctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for _, r := range list {
		c := models.SetAsideCopy{ID: r.ID, GuestID: r.GuestID, GuestName: r.GuestName, Kind: r.Kind, Reason: r.Reason, BackupID: r.BackupID,
			TaskID: r.TaskID, SetAsideAt: r.SetAsideAt, Pool: r.Pool, Dataset: r.Dataset, GuestExists: s.guestExists(ctx, r.Kind, r.GuestID)}
		if s.o.Ops.Backup != nil && zctx.Err() == nil {
			if used, err := s.o.Ops.Backup.SetAsideUsed(zctx, r.Pool, path.Base(r.Dataset)); err == nil {
				c.UsedBytes = &used
			}
		}
		if r.State == models.SetAsideKept {
			out.Items = append(out.Items, c)
		} else {
			out.Unfinished = append(out.Unfinished, c)
		}
	}
	return out, nil
}

func (s *Service) guestExists(ctx context.Context, kind, id string) bool {
	var err error
	if kind == hostops.OwnerVM {
		_, err = s.o.Guests.VM(ctx, id)
	} else {
		_, err = s.o.Guests.Container(ctx, id)
	}
	return err == nil
}

type discardPayload struct {
	ID string `json:"id"`
}

func validateDiscard(raw json.RawMessage) error {
	var p discardPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if !hostops.ValidID(p.ID) {
		return errors.New("invalid set-aside copy ID")
	}
	return nil
}

// DiscardSetAside checks a discard and submits guest.set_aside.discard
// (D17): the copy exists, is kept, and the guest ID typed back is its.
func (s *Service) DiscardSetAside(ctx context.Context, who Caller, id string, req models.SetAsideDiscardRequest) (tasks.Task, error) {
	treq := tasks.Request{Type: models.TaskSetAsideDiscard, ResourceType: ResourceSetAside, ResourceID: id, Actor: who.Actor,
		PeerUID: who.PeerUID, RequestID: who.RequestID, OriginNode: who.OriginNode, Envelope: who.Envelope}
	refuse := func(err error) (tasks.Task, error) {
		var me *models.Error
		if errors.As(err, &me) {
			s.o.Engine.Refuse(ctx, treq, audit.Denied, me)
		}
		return tasks.Task{}, err
	}
	if !hostops.ValidID(id) || s.o.SetAsides == nil {
		return tasks.Task{}, fmt.Errorf("set-aside copy %q: %w", id, models.ErrNotFound)
	}
	rec, err := s.o.SetAsides.Get(ctx, id)
	if err != nil {
		return tasks.Task{}, err
	}
	if rec.State != models.SetAsideKept {
		return refuse(models.SetAsideRefused(models.ReasonBusy, "the restore that set this copy aside has not settled; try again when it has",
			map[string]any{"id": id}))
	}
	if req.GuestID != rec.GuestID {
		return refuse(models.Invalid("guest_id is not the guest of the set-aside copy " + id))
	}
	payload, err := json.Marshal(discardPayload{ID: id})
	if err != nil {
		return tasks.Task{}, err
	}
	treq.Payload = payload
	t, _, err := s.o.Engine.Submit(ctx, treq)
	return t, err
}

// runDiscard is guest.set_aside.discard: Skep's holds released, the one
// dataset the row names destroyed, the row deleted. A failure part way
// leaves the row; a second discard finishes.
func (s *Service) runDiscard(ctx context.Context, task tasks.Task, report tasks.Reporter) (any, error) {
	var p discardPayload
	if err := json.Unmarshal(task.Payload, &p); err != nil {
		return nil, err
	}
	rec, err := s.o.SetAsides.Get(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if rec.State != models.SetAsideKept {
		return nil, failure(models.SetAsideRefused(models.ReasonBusy, "the restore that set this copy aside has not settled", map[string]any{"id": rec.ID}))
	}
	name := path.Base(rec.Dataset)
	if want, err := s.o.Ops.Conf.SetAsideDataset(rec.Pool, name); err != nil || want != rec.Dataset {
		return nil, failure(models.SetAsideRefused(models.ReasonInvalid, "the row names "+rec.Dataset+", not a set-aside copy", map[string]any{"id": rec.ID}))
	}
	report.Progress("destroying the set-aside copy", map[string]any{"dataset": rec.Dataset})
	released, err := s.o.Ops.Backup.DiscardSetAside(ctx, rec.Pool, hostops.Owner{Kind: rec.Kind, ID: rec.GuestID}, name)
	switch {
	case errors.Is(err, models.ErrNotFound):
		released = []string{}
	case err != nil:
		var me *models.Error
		if errors.As(err, &me) {
			return nil, failure(err)
		}
		return nil, s.step("destroy the set-aside copy", err)
	}
	if err := s.o.SetAsides.Delete(ctx, rec.ID); err != nil {
		return nil, err
	}
	s.log.Info("a set-aside copy was discarded", "set_aside_id", rec.ID, "guest_id", rec.GuestID, "dataset", rec.Dataset)
	return models.SetAsideDiscardResult{ID: rec.ID, GuestID: rec.GuestID, GuestName: rec.GuestName, Dataset: rec.Dataset, Reason: rec.Reason,
		Released: released}, nil
}
