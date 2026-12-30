package guestmove

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/containers"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/internal/vm"
	"github.com/greenbeanorg/skep/pkg/models"
)

// newRows is what an activation inserts (D16 step 2): the guest's rows as
// this node will hold them, with the UEFI variables, which never travel in
// a task's payload.
type newRows struct {
	VM           *models.VM        `json:"vm,omitempty"`
	Container    *models.Container `json:"container,omitempty"`
	UEFIVars     []byte            `json:"uefi_vars,omitempty"`
	MediaDropped []string          `json:"media_dropped"`
	TemplateID   string            `json:"template_id,omitempty"`
	ClonedFrom   string            `json:"cloned_from,omitempty"`
	// quotaNotSet is what activate found, not a part of the row.
	quotaNotSet bool
}

// runActivate is guest.activate on the new owner (D16).
func (s *Service) runActivate(ctx context.Context, t tasks.Task, _ tasks.Reporter) (any, error) {
	req, err := parseRequest(t.Payload, true)
	if err != nil {
		return nil, err
	}
	release, ok := s.hold(req.GuestID)
	if !ok {
		return nil, models.MoveBusy(req.Kind, req.GuestID, models.MoveActivating, req.MoveID)
	}
	defer release()
	row, ok, err := s.o.Store.Get(ctx, req.GuestID)
	switch {
	case err != nil:
		return nil, err
	case ok && row.MoveID != req.MoveID:
		return nil, models.MoveBusy(row.Kind, row.GuestID, row.State, row.MoveID)
	case ok && row.State != models.MoveActivating:
		return nil, models.ActivationRefused(models.ReasonConverting, "this node holds the guest's move row in state "+row.State, nil)
	case !ok:
		if done, err := s.activated(ctx, req); err != nil || done != nil {
			return done, err
		}
	}
	// The agent's own look, before the row is written and again before a
	// row that is there is finished (amendment 12, D11).
	seen, err := s.look(ctx, "", mayActivate(req.GuestID, req.MoveID, req.Base))
	if err != nil {
		return nil, err
	}
	if !ok {
		if err := s.prepareActivation(ctx, req); err != nil {
			return nil, err
		}
	}
	rows, err := s.activate(ctx, req.GuestID, seen)
	if err != nil {
		return nil, err
	}
	return result{models.GuestMoveResult{GuestID: req.GuestID, Kind: req.Kind, MoveID: req.MoveID, Changed: true,
		MediaDropped: rows.MediaDropped, TemplateID: rows.TemplateID, ClonedFrom: rows.ClonedFrom, QuotaNotSet: rows.quotaNotSet}}, nil
}

// activated answers a finished activation of this move: the guest's rows
// are here and no replica record or row is left.
func (s *Service) activated(ctx context.Context, req models.GuestMoveRequest) (any, error) {
	exists, err := s.o.Replicas.GuestExists(ctx, req.GuestID)
	if err != nil || !exists {
		return nil, err
	}
	if _, found, err := s.o.Replicas.Replica(ctx, req.GuestID); err != nil || found {
		return nil, err
	}
	return result{models.GuestMoveResult{GuestID: req.GuestID, Kind: req.Kind, MoveID: req.MoveID}}, nil
}

// prepareActivation is D16 steps 1 and 2: the replica ready at the base,
// its datasets holding exactly that base, D17's checks, then the row
// activating with the new rows.
func (s *Service) prepareActivation(ctx context.Context, req models.GuestMoveRequest) error {
	rec, def, err := s.readyReplica(ctx, req.GuestID, req.Base)
	if err != nil {
		return err
	}
	if rec.Kind != req.Kind {
		return models.ActivationRefused(models.ReasonNotReady, "the replica here is a "+rec.Kind+", not a "+req.Kind, nil)
	}
	tree, err := s.o.Ops.Repl.ReplicaTree(ctx, s.o.Pool, req.GuestID, hostops.ReplicaMain)
	if err != nil {
		return err
	}
	if err := sameBase(tree, rec.Base); err != nil {
		return models.ActivationRefused(models.ReasonWrongBase, "the replica's datasets are not at its recorded base: "+err.Error(), nil)
	}
	if err := s.checkClashes(ctx, rec, def, ""); err != nil {
		return err
	}
	rows, err := s.buildRows(def)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	return s.o.Store.Insert(ctx, database.MoveRow{GuestID: req.GuestID, Kind: req.Kind, State: models.MoveActivating, MoveID: req.MoveID,
		Base: &rec.Base, Definition: rec.Definition, NewRows: raw, Since: s.o.Now()})
}

// buildRows makes the guest's rows from the definition (D16 step 2): its
// own ID, name, creation time and MAC addresses; this node's replication
// pool; media dropped; no template or clone source.
func (s *Service) buildRows(def replication.Definition) (newRows, error) {
	out := newRows{MediaDropped: []string{}, TemplateID: def.TemplateID, ClonedFrom: def.ClonedFrom, UEFIVars: def.UEFIVars}
	now := s.o.Now()
	switch {
	case def.VM != nil:
		keep := make([]string, len(def.VM.NICs))
		for i, n := range def.VM.NICs {
			keep[i] = n.MACAddress
		}
		row, dropped, err := vm.FromDefinition(*def.VM, def.VM.ID, def.VM.Name, s.o.Pool, s.o.NodeID, now, keep)
		if err != nil {
			return out, err
		}
		row.CreatedAt = def.VM.CreatedAt
		out.VM = &row
		if dropped != nil {
			out.MediaDropped = dropped
		}
	case def.Container != nil:
		keep := make([]string, len(def.Container.NICs))
		for i, n := range def.Container.NICs {
			keep[i] = n.MACAddress
		}
		row, err := containers.FromDefinition(*def.Container, def.Container.ID, def.Container.Name, s.o.Pool, now, keep)
		if err != nil {
			return out, err
		}
		row.CreatedAt = def.Container.CreatedAt
		out.Container = &row
	default:
		return out, errors.New("guestmove: the definition holds no guest")
	}
	return out, nil
}

// activate is D16 steps 3 to 6 from an activating row, each safe to
// repeat. seen is the confirmed answer the activation was judged by: with
// HA on in it the guest gets its HA flag with its rows (amendment 13).
func (s *Service) activate(ctx context.Context, guestID string, seen haapi.Answer) (newRows, error) {
	var rows newRows
	row, ok, err := s.o.Store.Get(ctx, guestID)
	if err != nil {
		return rows, err
	}
	if !ok || row.State != models.MoveActivating || row.Base == nil || len(row.NewRows) == 0 {
		return rows, errors.New("guestmove: no complete activating row")
	}
	if err := json.Unmarshal(row.NewRows, &rows); err != nil {
		return rows, fmt.Errorf("guestmove: the row's new rows: %w", err)
	}
	n, _ := hostops.ParseReplicationName(row.Base.Snapshot)
	o := hostops.Owner{Kind: row.Kind, ID: guestID}
	disks := map[string]string{}
	if rows.VM != nil {
		for _, d := range rows.VM.Disks {
			if d.Media == "" {
				disks[fmt.Sprintf("disk%d", d.Slot)] = d.ID
			}
		}
	}
	// A node that never held a guest of this kind has no dataset to rename
	// it under: made as a restore makes it (review fix F1).
	if err := s.o.Ops.Backup.PrepareRestore(ctx, s.o.Pool, row.Kind); err != nil {
		return rows, err
	}
	if err := s.o.Ops.Moves.ReplicaToGuest(ctx, s.o.Pool, o, n, disks); err != nil {
		return rows, err
	}
	if rows.Container != nil && rows.Container.Limits.DiskQuota > 0 {
		// The owner has changed: a quota ZFS refuses because the copy uses
		// more is left out, never a reason to stop (review fix F2).
		err := s.o.Ops.Jails.SetJailQuota(ctx, s.o.Pool, guestID, int64(rows.Container.Limits.DiskQuota))
		var me *models.Error
		if errors.As(err, &me) && me.Code == models.CodeContainerDiskQuotaBelowUsage {
			rows.quotaNotSet = true
			s.log.Warn("move: the jail's disk quota is below what its copy uses; the jail has no quota now", "guest_id", guestID,
				"move_id", row.MoveID, "disk_quota", int64(rows.Container.Limits.DiskQuota), "error", me.Message)
		} else if err != nil {
			return rows, err
		}
	}
	if rows.VM != nil && len(rows.UEFIVars) > 0 {
		if err := s.o.Ops.Backup.WriteVMVars(guestID, rows.UEFIVars); err != nil {
			return rows, err
		}
	}
	err = s.o.Store.Finish(ctx, guestID, row.MoveID, models.MoveActivating, func(ctx context.Context, tx *sql.Tx) error {
		if rows.VM != nil {
			if err := s.o.Rows.InsertVM(ctx, tx, *rows.VM); err != nil {
				return err
			}
		} else if err := s.o.Rows.InsertContainer(ctx, tx, *rows.Container); err != nil {
			return err
		}
		g, _ := seen.Find(guestID)
		if err := database.ArriveTx(ctx, tx, guestID, row.Kind, seen.ClusterID, g.HighlyAvailable(), s.o.Now()); err != nil {
			return err
		}
		return database.DeleteReplicaTx(ctx, tx, guestID)
	})
	if err != nil {
		return rows, err
	}
	s.setProblem(guestID, "")
	s.log.Info("move: the replica is the guest now", "guest_id", guestID, "move_id", row.MoveID, "base", row.Base.Snapshot)
	return rows, nil
}
