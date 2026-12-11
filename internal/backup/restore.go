package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/containers"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/internal/vm"
	"github.com/greenbeanorg/skep/pkg/models"
)

// restorePayload is guest.restore's payload: what the agent's route
// decided, so the task restores exactly that.
type restorePayload struct {
	BackupID string `json:"backup_id"`
	File     string `json:"file"`
	Kind     string `json:"kind"`
	GuestID  string `json:"guest_id"`
	Name     string `json:"name"`
	Pool     string `json:"pool"`
	// DiskIDs are the new disks' IDs by role.
	DiskIDs map[string]string `json:"disk_ids,omitempty"`
	Dropped []string          `json:"media_dropped,omitempty"`
	// Mode is RestoreOver for a restore over the original (amendment 6),
	// whose NewRows are the rows it writes (overRows).
	Mode    string          `json:"mode,omitempty"`
	NewRows json.RawMessage `json:"new_rows,omitempty"`
}

func validateRestore(raw json.RawMessage) error {
	var p restorePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	if !hostops.ValidID(p.BackupID) || !hostops.ValidID(p.GuestID) || (p.Kind != hostops.OwnerVM && p.Kind != hostops.OwnerContainer) ||
		!models.ValidGuestName(p.Name) || p.Pool == "" || p.File == "" {
		return errors.New("invalid restore")
	}
	return nil
}

// refusedRestore is a restore_refused error.
var refusedRestore = models.RestoreRefused

// formatRefusal turns the reader's error into restore_refused, naming the
// part.
func formatRefusal(err error) error {
	var fe *FormatError
	if !errors.As(err, &fe) {
		return err
	}
	d := map[string]any{}
	if fe.Part != "" {
		d["part"] = fe.Part
	}
	return refusedRestore(fe.Reason, "the backup file is refused: "+fe.Error(), d)
}

// Restore checks a restore as a new guest and submits guest.restore with
// the new guest's rows inserted with the task (D14, D15, D16). The kind is
// the one skep-api's permission check allowed.
func (s *Service) Restore(ctx context.Context, who Caller, req models.AgentRestoreRequest) (models.RestoreStarted, error) {
	treq := tasks.Request{Type: models.TaskGuestRestore, Actor: who.Actor, PeerUID: who.PeerUID, RequestID: who.RequestID,
		OriginNode: who.OriginNode, Envelope: who.Envelope}
	refuse := func(err error) (models.RestoreStarted, error) {
		var me *models.Error
		if errors.As(err, &me) {
			s.o.Engine.Refuse(ctx, treq, audit.Denied, me)
		}
		return models.RestoreStarted{}, err
	}
	switch {
	case !hostops.ValidID(req.BackupID):
		return refuse(models.Invalid("invalid backup ID"))
	case req.Kind != hostops.OwnerVM && req.Kind != hostops.OwnerContainer:
		return refuse(models.Invalid("kind must be vm or container"))
	case req.Mode != "" && req.Mode != models.RestoreNew && req.Mode != models.RestoreOver:
		return refuse(models.Invalid(`mode must be "new" or "over"`))
	case s.o.Ops.Backup == nil:
		return refuse(refusedRestore(models.ReasonInvalid, "restores are not available on this host", nil))
	case req.Mode == models.RestoreOver:
		return s.restoreOver(ctx, treq, refuse, req)
	case !models.ValidGuestName(req.Name):
		return refuse(models.Invalid("the name is not a valid guest name"))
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
	pool, err := s.restorePool(h, req.Pool)
	if err != nil {
		return refuse(err)
	}
	var missing []string
	for _, b := range def.Bridges {
		if !slices.Contains(s.o.Bridges, b) {
			missing = append(missing, b)
		}
	}
	if len(missing) > 0 {
		return refuse(refusedRestore(models.ReasonMissingBridges, "this node does not have the bridges "+strings.Join(missing, ", ")+
			" the guest's NICs use; add them to network.bridges first", map[string]any{"bridges": missing}))
	}
	p, err := s.o.Ops.ZFS.Pool(ctx, pool)
	if err != nil {
		return refuse(err)
	}
	if f.file.SizeBytes > p.AvailableBytes {
		return refuse(refusedRestore(models.ReasonNoSpace, "the restore needs about "+strconv.FormatInt(f.file.SizeBytes, 10)+
			" bytes and the pool "+pool+" has "+strconv.FormatInt(p.AvailableBytes, 10)+" available",
			map[string]any{"pool": pool, "needed_bytes": f.file.SizeBytes, "free_bytes": p.AvailableBytes}))
	}
	pl := restorePayload{BackupID: h.BackupID, File: f.file.Path, Kind: h.Kind, Name: req.Name, Pool: pool}
	var companion tasks.Companion
	now := s.o.Now().UTC()
	switch h.Kind {
	case hostops.OwnerVM:
		row, dropped, err := vm.FromDefinition(*def.VM, "", req.Name, pool, s.o.NodeID, now, nil)
		if err != nil {
			return refuse(err)
		}
		pl.GuestID, pl.Dropped, pl.DiskIDs = row.ID, dropped, map[string]string{}
		for _, disk := range row.Disks {
			pl.DiskIDs["disk"+strconv.Itoa(disk.Slot)] = disk.ID
		}
		companion = func(ctx context.Context, tx *sql.Tx) error {
			return s.o.VMs.InsertTx(ctx, tx, row, s.o.Ops.Conf.DatasetRoot)
		}
	default:
		id, err := s.o.NewContainerID(ctx)
		if err != nil {
			return refuse(err)
		}
		row, err := containers.FromDefinition(*def.Container, id, req.Name, pool, now, nil)
		if err != nil {
			return refuse(err)
		}
		pl.GuestID = row.ID
		companion = func(ctx context.Context, tx *sql.Tx) error { return s.o.Containers.InsertTx(ctx, tx, s.o.NodeID, row) }
	}
	payload, err := json.Marshal(pl)
	if err != nil {
		return models.RestoreStarted{}, err
	}
	treq.ResourceType, treq.ResourceID, treq.Payload, treq.Companion = ResourceRestore, pl.GuestID, payload, companion
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.slotFree(ctx, s.restores, pl.GuestID, MaxRestores) {
		treq.Payload, treq.Companion = nil, nil
		return refuse(refusedRestore(models.ReasonBusy, "this node already runs a restore; try again when it has finished", nil))
	}
	t, _, err := s.o.Engine.Submit(ctx, treq)
	if err != nil {
		return models.RestoreStarted{}, err
	}
	s.restores[pl.GuestID] = t.ID
	return models.RestoreStarted{Task: t.Public(), GuestID: pl.GuestID, Kind: h.Kind, Name: req.Name, Pool: pool}, nil
}

// restorePool is the pool asked for, or the backup's when this node has
// it (D14).
func (s *Service) restorePool(h Header, asked string) (string, error) {
	var zfs []string
	for _, p := range s.o.Ops.Conf.Pools {
		if !s.o.Ops.Conf.IsDirectory(p) {
			zfs = append(zfs, p)
		}
	}
	pool := asked
	if pool == "" {
		pool = h.Datasets[0].Pool
		if !slices.Contains(zfs, pool) {
			return "", refusedRestore(models.ReasonNoPool, "this node has no pool "+pool+", the backup's; name one of its pools ("+
				strings.Join(zfs, ", ")+")", map[string]any{"pool": pool, "pools": zfs})
		}
	}
	if s.o.Ops.Conf.IsDirectory(pool) {
		return "", refusedRestore(models.ReasonDirectoryPool, "the pool "+pool+" is a directory pool; guests are restored into ZFS pools only",
			map[string]any{"pool": pool})
	}
	if !slices.Contains(zfs, pool) {
		return "", refusedRestore(models.ReasonNoPool, "this node has no pool "+pool+"; its pools are "+strings.Join(zfs, ", "),
			map[string]any{"pool": pool, "pools": zfs})
	}
	return pool, nil
}

// runRestore is guest.restore (D15, D16, D17).
func (s *Service) runRestore(ctx context.Context, task tasks.Task, report tasks.Reporter) (any, error) {
	var p restorePayload
	if err := json.Unmarshal(task.Payload, &p); err != nil {
		return nil, err
	}
	if p.Mode == models.RestoreOver {
		return s.runOver(ctx, task, report, p)
	}
	sess, err := s.register(p.GuestID, task.ID, refusedRestore)
	if err != nil {
		s.dropRows(p)
		return nil, failure(err)
	}
	defer s.unregister(p.GuestID, sess)
	start := s.o.Now()
	owner := hostops.Owner{Kind: p.Kind, ID: p.GuestID}
	res, received, err := s.restore(ctx, task, report, p, owner)
	if err != nil {
		if received {
			s.undoRestore(p, owner, task.ID)
		} else {
			s.dropRows(p)
		}
		return nil, err
	}
	res.Seconds = s.o.Now().Sub(start).Seconds()
	return res, nil
}

// restore says whether anything was received: only then is there a
// temporary tree to destroy.
func (s *Service) restore(ctx context.Context, task tasks.Task, report tasks.Reporter, p restorePayload, owner hostops.Owner) (models.RestoreResult, bool, error) {
	received := false
	d, err := s.open()
	if err != nil {
		return models.RestoreResult{}, received, failure(dirRefusal(err, refusedRestore))
	}
	defer d.Close()
	report.Progress("checking the backup file", nil)
	h, err := s.verify(ctx, d, p)
	if err != nil {
		return models.RestoreResult{}, received, failure(err)
	}
	def, err := replication.ParseDefinition(h.Definition)
	if err != nil {
		return models.RestoreResult{}, received, failure(formatRefusal(bad(models.ReasonInvalid, "", "the definition does not parse: %v", err)))
	}
	if err := s.o.Ops.Backup.PrepareRestore(ctx, p.Pool, p.Kind); err != nil {
		return models.RestoreResult{}, received, s.step("prepare the pool", err)
	}
	received = true
	datasets, err := s.receive(ctx, d, p, owner, task.ID, report)
	if err != nil {
		return models.RestoreResult{}, received, err
	}
	report.Progress("moving the guest into place", nil)
	if err := s.o.Ops.Backup.DropRestoringSnapshots(ctx, p.Pool, owner, task.ID, h.BackupID); err != nil {
		return models.RestoreResult{}, received, s.step("destroy the received backup snapshots", err)
	}
	if _, err := s.o.Ops.Backup.FinishRestore(ctx, p.Pool, owner, task.ID); err != nil {
		return models.RestoreResult{}, received, s.step("move the guest into place", err)
	}
	if p.Kind == hostops.OwnerVM && len(def.UEFIVars) > 0 {
		if err := s.o.Ops.Backup.WriteVMVars(p.GuestID, def.UEFIVars); err != nil {
			return models.RestoreResult{}, received, s.step("write the UEFI variables", err)
		}
	}
	at := s.o.Now().UTC()
	if p.Kind == hostops.OwnerVM {
		err = s.o.VMs.SetProvisioned(ctx, p.GuestID, at)
	} else {
		err = s.o.Containers.SetProvisioned(ctx, p.GuestID, at)
	}
	if err != nil {
		return models.RestoreResult{}, received, s.step("mark the guest provisioned", err)
	}
	s.log.Info("guest restored from a backup", "guest_id", p.GuestID, "name", p.Name, "backup_id", p.BackupID)
	dropped := p.Dropped
	if dropped == nil {
		dropped = []string{}
	}
	return models.RestoreResult{GuestID: p.GuestID, Name: p.Name, Kind: p.Kind, Pool: p.Pool, Datasets: datasets, BackupID: p.BackupID,
		OriginalGuestID: h.GuestID, OriginalName: h.Name, MediaDropped: dropped, TemplateID: def.TemplateID, ClonedFrom: def.ClonedFrom}, true, nil
}

// openBackup opens the payload's file and checks that it still holds the
// backup.
func openBackup(d *Dir, p restorePayload) (*Reader, func(), error) {
	sub, name, err := openRel(d, p.File)
	if err != nil {
		return nil, nil, err
	}
	at := d
	if sub != nil {
		at = sub
	}
	f, _, err := at.OpenFile(name)
	if err != nil {
		if sub != nil {
			sub.Close()
		}
		return nil, nil, err
	}
	closeAll := func() {
		f.Close()
		if sub != nil {
			sub.Close()
		}
	}
	r, err := NewReader(f)
	if err != nil {
		closeAll()
		return nil, nil, formatRefusal(err)
	}
	if r.Header().BackupID != p.BackupID || r.Header().Kind != p.Kind {
		closeAll()
		return nil, nil, refusedRestore(models.ReasonInvalid, "the file "+p.File+" no longer holds the backup "+p.BackupID, nil)
	}
	return r, closeAll, nil
}

// verify reads the whole file once and checks every checksum before
// anything is received (D15).
func (s *Service) verify(ctx context.Context, d *Dir, p restorePayload) (Header, error) {
	r, closeAll, err := openBackup(d, p)
	if err != nil {
		return Header{}, err
	}
	defer closeAll()
	for {
		if err := ctx.Err(); err != nil {
			return Header{}, err
		}
		_, part, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Header{}, formatRefusal(err)
		}
		if _, err := io.Copy(io.Discard, ctxReader{ctx, part}); err != nil {
			return Header{}, formatRefusal(err)
		}
	}
	if err := r.Close(); err != nil {
		return Header{}, formatRefusal(err)
	}
	return r.Header(), nil
}

// receive reads the file again and receives each part into the
// temporary tree; the reader checks every checksum again.
func (s *Service) receive(ctx context.Context, d *Dir, p restorePayload, owner hostops.Owner, taskID string, report tasks.Reporter) ([]models.BackupDataset, error) {
	return s.receiveWith(ctx, d, p, owner, taskID, report, s.o.Ops.Backup.ReceiveRestoring)
}

// receiveFunc is ReceiveRestoring or ReceiveOver.
type receiveFunc func(ctx context.Context, pool string, o hostops.Owner, taskID, rel, kind, diskID string, r io.Reader) error

func (s *Service) receiveWith(ctx context.Context, d *Dir, p restorePayload, owner hostops.Owner, taskID string, report tasks.Reporter,
	recv receiveFunc) ([]models.BackupDataset, error) {
	r, closeAll, err := openBackup(d, p)
	if err != nil {
		return nil, failure(err)
	}
	defer closeAll()
	var out []models.BackupDataset
	for i := 0; ; i++ {
		ph, part, err := r.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, failure(formatRefusal(err))
		}
		diskID := ""
		if ph.Role != "root" {
			if diskID = p.DiskIDs[ph.Role]; diskID == "" {
				return nil, failure(refusedRestore(models.ReasonInvalid, "the backup's "+ph.Role+" is not a disk of the definition", nil))
			}
		}
		report.Progress("receiving "+ph.Role, map[string]any{"part": i + 1, "parts": len(r.Header().Datasets)})
		cr := &countReader{r: ctxReader{ctx, part}}
		if err := recv(ctx, p.Pool, owner, taskID, RelOf(ph.Role), ph.Type, diskID, cr); err != nil {
			if fe := (*FormatError)(nil); errors.As(err, &fe) {
				return nil, failure(formatRefusal(err))
			}
			return nil, s.step("receive "+ph.Role, err)
		}
		if _, err := io.Copy(io.Discard, cr); err != nil {
			return nil, failure(formatRefusal(err))
		}
		out = append(out, models.BackupDataset{Role: ph.Role, Type: ph.Type, Pool: p.Pool, Bytes: cr.n})
	}
	if err := r.Close(); err != nil {
		return nil, failure(formatRefusal(err))
	}
	return out, nil
}

// undoRestore destroys what a failed restore received and its rows, with
// its own context.
func (s *Service) undoRestore(p restorePayload, owner hostops.Owner, taskID string) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if err := s.o.Ops.Backup.DestroyRestoring(ctx, p.Pool, owner, taskID); err != nil {
		s.log.Error("backup: could not destroy the datasets of a failed restore; the agent's next start destroys them",
			"guest_id", p.GuestID, "task_id", taskID, "error", err)
		return
	}
	s.dropRows(p)
}

// dropRows deletes the rows of a restore that did not finish. A guest
// whose datasets are already in place keeps its rows: it stays
// unprovisioned until it is deleted.
func (s *Service) dropRows(p restorePayload) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if s.o.Ops.Backup != nil {
		if t, err := s.o.Ops.Backup.BackupTree(ctx, p.Pool, hostops.Owner{Kind: p.Kind, ID: p.GuestID}); err == nil && len(t.Datasets) > 0 {
			s.log.Error("backup: a failed restore left its guest in place, not provisioned; delete it", "guest_id", p.GuestID)
			return
		}
	}
	var err error
	if p.Kind == hostops.OwnerVM {
		err = s.o.VMs.Delete(ctx, p.GuestID)
	} else {
		err = s.o.Containers.Delete(ctx, p.GuestID)
	}
	if err != nil && !errors.Is(err, models.ErrNotFound) {
		s.log.Error("backup: could not delete the rows of a failed restore", "guest_id", p.GuestID, "error", err)
	}
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}
