package guestmove

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/pkg/models"
)

// leaveRefusals refuse as a move does.
var leaveRefusals = replication.Refusals{Verb: "moved", Err: models.MoveRefused}

// CheckLeave is the check of a move on the old owner (D12). It changes
// nothing. guest.leave runs it again.
func (s *Service) CheckLeave(ctx context.Context, req models.GuestMoveRequest) (models.MoveCheck, error) {
	out := models.MoveCheck{GuestID: req.GuestID, Kind: req.Kind, MediaDropped: []string{}, Snapshots: []string{}}
	if s.o.Ops.Moves == nil {
		return out, models.MoveRefused(models.ReasonReplicaPool, "this node cannot move guests", nil)
	}
	def, pool, err := replication.Load(ctx, s.o.Ops, s.o.Guests, req.Kind, req.GuestID, leaveRefusals)
	if err != nil {
		return out, err
	}
	o := hostops.Owner{Kind: req.Kind, ID: req.GuestID}
	if s.o.Pool == "" || pool != s.o.Pool {
		return out, models.MoveRefused(models.ReasonReplicaPool, "the guest is in the pool "+pool+
			", not in this node's replication pool "+s.o.Pool+"; a move stays within the replication pool",
			map[string]any{"pool": pool, "replication_pool": s.o.Pool})
	}
	if s.o.Ops.Repl == nil {
		return out, models.MoveRefused(models.ReasonReplicaPool, "this node cannot replicate guests", nil)
	}
	tree, err := s.o.Ops.Repl.ReplicationTree(ctx, pool, o)
	if err != nil {
		return out, err
	}
	if err := replication.CheckUnencrypted(tree, leaveRefusals); err != nil {
		return out, err
	}
	if s.o.Busy != nil {
		if err := s.o.Busy(ctx, req.Kind, req.GuestID); err != nil {
			return out, err
		}
	}
	switch {
	case def.Container != nil && def.Container.State == models.ContainerFailed:
		return out, models.MoveRefused(models.ReasonQuarantined, "the jail is quarantined; delete or repair it first", nil)
	case def.VM != nil && def.VM.Observed.State == models.VMFailed:
		return out, models.MoveRefused(models.ReasonFailed, "the VM is in state failed; stop it or force-stop it first", nil)
	case def.VM != nil && !def.VM.Provisioned, def.Container != nil && !def.Container.Provisioned:
		return out, models.MoveRefused(models.ReasonBusy, "the guest is not provisioned yet", nil)
	}
	snaps, err := s.o.Ops.Moves.MoveSnapshots(ctx, pool, o)
	if err != nil {
		return out, err
	}
	for _, sn := range snaps {
		out.Snapshots = append(out.Snapshots, sn.Name)
	}
	if len(snaps) > 0 && !req.DiscardSnapshots {
		return out, models.MoveRefused(models.ReasonHasSnapshots, "the guest has snapshots that a move would lose ("+
			strings.Join(out.Snapshots, ", ")+"); delete them, or move it with discard_snapshots",
			map[string]any{"snapshots": out.Snapshots})
	}
	for _, sn := range snaps {
		if len(sn.Clones) > 0 {
			return out, models.MoveRefused(models.ReasonHasClones, "a clone depends on the snapshot "+sn.Name+"; delete the clone first",
				map[string]any{"snapshot": sn.Name, "clones": sn.Clones})
		}
		if sn.ForeignHold != "" {
			return out, models.MoveRefused(models.ReasonHeld, "the snapshot "+sn.Name+" has a hold "+sn.ForeignHold+
				" that Skep did not take; release it first", map[string]any{"snapshot": sn.Name, "tag": sn.ForeignHold})
		}
	}
	places, err := s.o.Ops.Moves.MovePlaces(ctx, pool, o)
	if err != nil {
		return out, err
	}
	if places.Replica || places.Next || places.Old {
		return out, models.MoveRefused(models.ReasonReplicaPresent, "this node holds a replica of the guest under replica/"+
			req.GuestID+"; it must be empty before the guest can move away", nil)
	}
	running, err := s.isRunning(ctx, req.Kind, req.GuestID)
	if err != nil {
		return out, err
	}
	out.Running, out.SnapshotsDiscarded = running, len(snaps)
	if def.Media != nil {
		out.MediaDropped = def.Media
	}
	return out, nil
}

func (s *Service) isRunning(ctx context.Context, kind, id string) (bool, error) {
	if s.o.Running != nil {
		return s.o.Running(ctx, kind, id)
	}
	if kind == hostops.OwnerVM {
		vm, err := s.o.Guests.VM(ctx, id)
		st := vm.Observed.State
		return st == models.VMRunning || st == "starting" || st == "stopping", err
	}
	c, err := s.o.Guests.Container(ctx, id)
	return c.State == models.ContainerRunning || c.State == "starting" || c.State == "stopping", err
}

// CheckActivation is the activation's check on the new owner (D17). It
// changes nothing. base, when given, is the base the replica must be at.
func (s *Service) CheckActivation(ctx context.Context, guestID, base string) (models.MoveCheck, error) {
	rec, def, err := s.readyReplica(ctx, guestID, base)
	if err != nil {
		return models.MoveCheck{}, err
	}
	out := models.MoveCheck{GuestID: guestID, Kind: rec.Kind, MediaDropped: []string{}, Snapshots: []string{}}
	if def.Media != nil {
		out.MediaDropped = def.Media
	}
	return out, s.checkClashes(ctx, rec, def, "")
}

// readyReplica returns the guest's replica record, ready (and at base when
// given), with its definition.
func (s *Service) readyReplica(ctx context.Context, guestID, base string) (recordView, replication.Definition, error) {
	rec, ok, err := s.o.Replicas.Replica(ctx, guestID)
	if err != nil {
		return recordView{}, replication.Definition{}, err
	}
	if !ok || rec.State != models.ReplicaReady || rec.Base == nil {
		return recordView{}, replication.Definition{}, models.ActivationRefused(models.ReasonNotReady,
			"this node holds no ready replica of the guest", nil)
	}
	if base != "" && rec.Base.Snapshot != base {
		return recordView{}, replication.Definition{}, models.ActivationRefused(models.ReasonWrongBase,
			"the replica here is at "+rec.Base.Snapshot+", not at "+base, map[string]any{"base": rec.Base.Snapshot})
	}
	def, err := replication.ParseDefinition(rec.Definition)
	if err != nil {
		return recordView{}, replication.Definition{}, err
	}
	return recordView{Kind: rec.Kind, Base: *rec.Base, Definition: rec.Definition, MACs: rec.MACs}, def, nil
}

type recordView struct {
	Kind       string
	Base       models.ReplicaBase
	Definition json.RawMessage
	MACs       []string
}

// checkClashes is D17's checks of what the guest would take on this node.
// moveID is the move of an activation under way here, whose own place it
// may hold.
func (s *Service) checkClashes(ctx context.Context, rec recordView, def replication.Definition, moveID string) error {
	id, name := "", ""
	switch {
	case def.VM != nil:
		id, name = def.VM.ID, def.VM.Name
	case def.Container != nil:
		id, name = def.Container.ID, def.Container.Name
	default:
		return errors.New("guestmove: the replica's definition holds no guest")
	}
	if exists, err := s.o.Replicas.GuestExists(ctx, id); err != nil {
		return err
	} else if exists {
		return models.ActivationRefused(models.ReasonNameInUse, "a guest with the ID "+id+" exists on this node", nil)
	}
	if taken, err := s.o.Rows.NameTaken(ctx, rec.Kind, name); err != nil {
		return err
	} else if taken {
		return models.ActivationRefused(models.ReasonNameInUse, "a "+rec.Kind+" named "+name+" exists on this node",
			map[string]any{"name": name})
	}
	for _, mac := range def.MACAddresses {
		if err := s.o.Replicas.MACHeld(ctx, mac); err != nil {
			var me *models.Error
			if errors.As(err, &me) {
				return models.ActivationRefused(models.ReasonMACInUse, "the MAC address "+mac+" is held by another guest on this node",
					map[string]any{"mac_address": mac})
			}
			return err
		}
	}
	if rec.Kind == hostops.OwnerContainer {
		prefix := hostops.JailInterfacePrefix(id)
		if taken, err := s.o.Rows.InterfacePrefixTaken(ctx, prefix); err != nil {
			return err
		} else if taken {
			return models.ActivationRefused(models.ReasonInterfaceInUse, "a jail on this node has the interface prefix "+prefix,
				map[string]any{"prefix": prefix})
		}
	}
	var missing []string
	for _, b := range def.Bridges {
		if b != "" && !slices.Contains(s.o.Bridges, b) {
			missing = append(missing, b)
		}
	}
	if len(missing) > 0 {
		return models.ActivationRefused(models.ReasonMissingBridges, "this node lacks the bridges "+strings.Join(missing, ", "),
			map[string]any{"missing_bridges": missing})
	}
	if def.VM != nil {
		if s.o.Bhyve != nil {
			if err := s.o.Bhyve(ctx); err != nil {
				return models.ActivationRefused(models.ReasonBhyve, "bhyve is not available on this node: "+err.Error(), nil)
			}
		}
		if s.o.Firmware != nil {
			if err := s.o.Firmware(ctx, *def.VM); err != nil {
				return models.ActivationRefused(models.ReasonFirmwareMissing, err.Error(), nil)
			}
		}
	}
	places, err := s.o.Ops.Moves.MovePlaces(ctx, s.o.Pool, hostops.Owner{Kind: rec.Kind, ID: id})
	if err != nil {
		return err
	}
	if places.Guest && moveID == "" {
		return models.ActivationRefused(models.ReasonPlaceTaken, "the guest's place on this node holds a dataset", nil)
	}
	return nil
}
