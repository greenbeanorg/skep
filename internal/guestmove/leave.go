package guestmove

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// runLeave is guest.leave (D13): D12's checks, then the row leaving.
// Nothing else changes on disk. A row of the same move is a repeat.
func (s *Service) runLeave(ctx context.Context, t tasks.Task, _ tasks.Reporter) (any, error) {
	req, err := parseRequest(t.Payload, false)
	if err != nil {
		return nil, err
	}
	res := result{models.GuestMoveResult{GuestID: req.GuestID, Kind: req.Kind, MoveID: req.MoveID, State: models.MoveLeaving}}
	if row, ok, err := s.o.Store.Get(ctx, req.GuestID); err != nil {
		return nil, err
	} else if ok {
		if row.MoveID == req.MoveID && row.State == models.MoveLeaving {
			res.WasRunning = row.WasRunning
			return res, nil
		}
		return nil, models.MoveBusy(row.Kind, row.GuestID, row.State, row.MoveID)
	}
	if req.ClusterID == "" {
		return nil, models.Invalid("guest.leave needs the cluster ID")
	}
	check, err := s.CheckLeave(ctx, req)
	if err != nil {
		return nil, err
	}
	row := database.MoveRow{GuestID: req.GuestID, Kind: req.Kind, State: models.MoveLeaving, MoveID: req.MoveID,
		ClusterID: req.ClusterID, WasRunning: check.Running, DiscardSnapshots: req.DiscardSnapshots, Since: s.o.Now()}
	if err := s.o.Store.Insert(ctx, row); err != nil {
		return nil, err
	}
	res.WasRunning, res.Changed, res.MediaDropped, res.SnapshotsDiscarded = check.Running, true, check.MediaDropped, check.SnapshotsDiscarded
	return res, nil
}

// runCancel is guest.leave.cancel (D14): a leaving row of that move goes.
// No row: nothing to do. A converting row is refused. Its start_due says
// that the guest ran before the move and does not now (review fix F5), or
// still runs with a stop begun: desired_state is stopped (amendment 10).
func (s *Service) runCancel(ctx context.Context, t tasks.Task, _ tasks.Reporter) (any, error) {
	req, err := parseRequest(t.Payload, false)
	if err != nil {
		return nil, err
	}
	res := result{models.GuestMoveResult{GuestID: req.GuestID, Kind: req.Kind, MoveID: req.MoveID}}
	row, ok, err := s.o.Store.Get(ctx, req.GuestID)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		return res, nil
	case row.MoveID != req.MoveID:
		return nil, models.MoveBusy(row.Kind, row.GuestID, row.State, row.MoveID)
	case row.State != models.MoveLeaving:
		return nil, models.MoveRefused(models.ReasonConverting, "the move's row is "+row.State+"; it can no longer be cancelled here",
			map[string]any{"state": row.State})
	}
	// The agent's own look: the move must be over (amendment 12, D11).
	if _, err := s.look(ctx, row.ClusterID, mayCancel(row.GuestID, row.MoveID)); err != nil {
		return nil, err
	}
	// Read before the row goes: a cancel that fails here is asked again.
	running, err := s.o.Running(ctx, row.Kind, row.GuestID)
	if err != nil {
		return nil, err
	}
	due := row.WasRunning
	if due && running {
		if due, err = s.stopBegun(ctx, row.Kind, row.GuestID); err != nil {
			return nil, err
		}
	}
	if err := s.o.Store.Delete(ctx, req.GuestID, req.MoveID, models.MoveLeaving); err != nil {
		return nil, err
	}
	res.WasRunning, res.Changed, res.StartDue = row.WasRunning, true, due
	res.Stopping = due && running
	return res, nil
}

// stopBegun says whether the last action asked of a guest was a stop.
func (s *Service) stopBegun(ctx context.Context, kind, guestID string) (bool, error) {
	if kind == hostops.OwnerVM {
		v, err := s.o.Guests.VM(ctx, guestID)
		return v.DesiredState == models.VMStopped, err
	}
	c, err := s.o.Guests.Container(ctx, guestID)
	return c.DesiredState == models.ContainerStopped, err
}

// CheckStopped refuses, with reason running, a guest that this host shows
// active: running, starting, stopping, or failed with a live instance.
func (s *Service) CheckStopped(ctx context.Context, kind, guestID string) error {
	running, err := s.o.Running(ctx, kind, guestID)
	if err == nil && running {
		err = models.MoveRefused(models.ReasonRunning, "the guest runs; its last copy and its conversion to a replica need it stopped", nil)
	}
	return err
}

// SetBase records the base of a copy of a move (guest.replicate with the
// row's move_id, D15): guest.to_replica requires the final snapshot to be
// the last such copy's, in name and GUIDs (D19 step 1).
func (s *Service) SetBase(ctx context.Context, guestID, moveID string, base models.ReplicaBase) error {
	return s.o.Store.Advance(ctx, guestID, moveID, models.MoveLeaving, models.MoveLeaving, &base, nil, nil)
}

// runToReplica is guest.to_replica on the old owner (D19).
func (s *Service) runToReplica(ctx context.Context, t tasks.Task, _ tasks.Reporter) (any, error) {
	req, err := parseRequest(t.Payload, true)
	if err != nil {
		return nil, err
	}
	release, ok := s.hold(req.GuestID)
	if !ok {
		return nil, models.MoveBusy(req.Kind, req.GuestID, models.MoveConverting, req.MoveID)
	}
	defer release()
	row, ok, err := s.o.Store.Get(ctx, req.GuestID)
	switch {
	case err != nil:
		return nil, err
	case !ok:
		// Done already, or never begun: the replica record says which.
		if rec, found, err := s.o.Replicas.Replica(ctx, req.GuestID); err == nil && found && rec.Base != nil && rec.Base.Snapshot == req.Base {
			return result{models.GuestMoveResult{GuestID: req.GuestID, Kind: req.Kind, MoveID: req.MoveID}}, nil
		}
		return nil, models.MoveRefused(models.ReasonNoMove, "this node holds no move row of the guest", nil)
	case row.MoveID != req.MoveID:
		return nil, models.MoveBusy(row.Kind, row.GuestID, row.State, row.MoveID)
	}
	// The agent's own look: another node must own the guest (amendment 12,
	// D11); also before a converting row is finished, as the sweep does.
	if row.State == models.MoveLeaving || row.State == models.MoveConverting {
		if _, err := s.look(ctx, row.ClusterID, mayConvert(row.GuestID)); err != nil {
			return nil, err
		}
	}
	if row.State == models.MoveLeaving {
		if err := s.prepareConversion(ctx, req, row); err != nil {
			return nil, err
		}
	} else if row.State != models.MoveConverting {
		return nil, models.MoveRefused(models.ReasonConverting, "the move's row is "+row.State, nil)
	}
	n, err := s.convert(ctx, req.GuestID)
	if err != nil {
		return nil, err
	}
	return result{models.GuestMoveResult{GuestID: req.GuestID, Kind: req.Kind, MoveID: req.MoveID, Changed: true,
		SnapshotsDiscarded: n}}, nil
}

// prepareConversion is D19 steps 1 and 2: the guest stopped, the final
// snapshot the last copy's on every dataset, the definition stored, the
// row converting.
func (s *Service) prepareConversion(ctx context.Context, req models.GuestMoveRequest, row database.MoveRow) error {
	if err := s.CheckStopped(ctx, req.Kind, req.GuestID); err != nil {
		return err
	}
	if row.Base == nil || row.Base.Snapshot != req.Base {
		return models.MoveRefused(models.ReasonWrongBase, "the final snapshot "+req.Base+" is not the last copy of this move", nil)
	}
	def, pool, err := replication.Load(ctx, s.o.Ops, s.o.Guests, req.Kind, req.GuestID, leaveRefusals)
	if err != nil {
		return err
	}
	tree, err := s.o.Ops.Repl.ReplicationTree(ctx, pool, hostops.Owner{Kind: req.Kind, ID: req.GuestID})
	if err != nil {
		return err
	}
	if err := sameBase(tree, *row.Base); err != nil {
		return err
	}
	raw, err := json.Marshal(def)
	if err != nil {
		return err
	}
	return s.o.Store.Advance(ctx, req.GuestID, req.MoveID, models.MoveLeaving, models.MoveConverting, nil, raw, nil)
}

// sameBase checks that base's snapshot is on every dataset of tree with
// base's GUIDs, and that the tree has no dataset base does not name.
func sameBase(tree hostops.Tree, base models.ReplicaBase) error {
	if len(tree.Datasets) != len(base.GUIDs) {
		return models.MoveRefused(models.ReasonWrongBase, "the guest's datasets are not those of its last copy", nil)
	}
	for _, d := range tree.Datasets {
		want, ok := base.GUIDs[tree.Rel(d.Name)]
		if !ok {
			return models.MoveRefused(models.ReasonWrongBase, "the dataset "+d.Name+" is not in the last copy", nil)
		}
		found := false
		for _, sn := range tree.Snapshots {
			if sn.Name == d.Name+"@"+base.Snapshot && sn.GUID == want {
				found = true
			}
		}
		if !found {
			return models.MoveRefused(models.ReasonWrongBase, "the dataset "+d.Name+" has no @"+base.Snapshot+" with the last copy's GUID", nil)
		}
	}
	return nil
}

// convert is D19 steps 3 to 7 from a converting row, each safe to repeat.
// It answers the number of the guest's own snapshots it discarded.
func (s *Service) convert(ctx context.Context, guestID string) (int, error) {
	row, ok, err := s.o.Store.Get(ctx, guestID)
	if err != nil {
		return 0, err
	}
	if !ok || row.State != models.MoveConverting || row.Base == nil || len(row.Definition) == 0 {
		return 0, errors.New("guestmove: no complete converting row")
	}
	def, err := replication.ParseDefinition(row.Definition)
	if err != nil {
		return 0, err
	}
	n, _ := hostops.ParseReplicationName(row.Base.Snapshot)
	o := hostops.Owner{Kind: row.Kind, ID: guestID}
	discarded := 0
	if row.Kind == hostops.OwnerContainer {
		if _, err := s.o.Ops.Jails.DestroyJailInterfaces(ctx, guestID); err != nil {
			return 0, err
		}
	}
	if places, err := s.o.Ops.Moves.MovePlaces(ctx, s.o.Pool, o); err != nil {
		return 0, err
	} else if places.Guest {
		snaps, err := s.o.Ops.Moves.MoveSnapshots(ctx, s.o.Pool, o)
		if err != nil {
			return 0, err
		}
		discarded = len(snaps)
	}
	if err := s.o.Ops.Moves.GuestToReplica(ctx, s.o.Pool, o, n, row.DiscardSnapshots); err != nil {
		return 0, err
	}
	if row.Kind == hostops.OwnerVM {
		if err := s.o.Ops.Files.RemoveVM(ctx, guestID); err != nil {
			return 0, err
		}
	} else if err := s.o.Ops.Jails.RemoveJailRun(guestID); err != nil {
		return 0, err
	}
	// The record names no origin: this agent does not know the new owner;
	// its first copy names itself.
	rec := database.ReplicaRecord{GuestID: guestID, Kind: row.Kind, State: models.ReplicaReady, Base: row.Base,
		Definition: row.Definition, MACs: def.MACAddresses, ReceivedAt: s.o.Now()}
	err = s.o.Store.Finish(ctx, guestID, row.MoveID, models.MoveConverting, func(ctx context.Context, tx *sql.Tx) error {
		if err := database.PutReplicaTx(ctx, tx, rec); err != nil {
			return err
		}
		return s.o.Rows.DeleteGuest(ctx, tx, row.Kind, guestID)
	})
	if err != nil {
		return 0, err
	}
	s.setProblem(guestID, "")
	s.log.Info("move: the guest is a replica now", "guest_id", guestID, "move_id", row.MoveID, "base", row.Base.Snapshot)
	return discarded, nil
}
