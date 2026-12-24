package replication

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// A full copy replaces a replica in steps (D13), each durable before the
// next; the sweep, at the agent's start and before every receive, takes a
// replica from wherever a crash left it. Until R3 the old copy is intact
// and the record's base and definition still describe it.
//
//	crash point                    on disk and in the record          the sweep
//	-----------------------------  ---------------------------------  -----------------------------------
//	receiving a first copy         receiving; <G>.next partial        destroys <G>.next, deletes the record
//	receiving over a ready replica ready; <G>, <G>.next partial       destroys <G>.next; <G> stays ready
//	after R1 (record replacing)    replacing; <G>, <G>.next           R2, R3, R4, R5
//	after R2 (<G> -> <G>.old)      replacing; <G>.old, <G>.next       R3, R4, R5
//	after R3 (<G>.next -> <G>)     replacing; <G>.old, <G> (new)      R4, R5
//	after R4 (hold, ready)         ready; <G>.old, <G>                R5
//	after R5                       ready; <G>                         nothing
//
// A ready replica also gets its base held and any other replication
// snapshot of <G> released and destroyed (what an increment cut between
// its record and its hold leaves). TestCrashTable has one case per row.

// replace runs R2 to R4 of a replacing record, or R5 when r5 is set.
func (s *Service) replace(ctx context.Context, id string, r5 bool) error {
	repl, pool := s.opts.Ops.Repl, s.opts.Pool
	if r5 {
		return repl.DestroyReplica(ctx, pool, id, hostops.ReplicaOld)
	}
	rec, ok, err := s.opts.Store.Replica(ctx, id)
	if err != nil || !ok || rec.State != models.ReplicaReplacing {
		return err
	}
	next, err := repl.ReplicaTree(ctx, pool, id, hostops.ReplicaNext)
	if err != nil {
		return err
	}
	if len(next.Datasets) > 0 {
		main, err := repl.ReplicaTree(ctx, pool, id, hostops.ReplicaMain)
		if err != nil {
			return err
		}
		if len(main.Datasets) > 0 { // R2
			if err := repl.RenameReplica(ctx, pool, id, hostops.ReplicaMain, hostops.ReplicaOld); err != nil {
				return err
			}
		}
		if err := repl.RenameReplica(ctx, pool, id, hostops.ReplicaNext, hostops.ReplicaMain); err != nil { // R3
			return err
		}
	}
	main, err := repl.ReplicaTree(ctx, pool, id, hostops.ReplicaMain)
	if err != nil {
		return err
	}
	n, _ := hostops.ParseReplicationName(rec.Pending.Base.Snapshot)
	if have, ok := baseOf(main, n); !ok || !have.Same(rec.Pending.Base) {
		return fmt.Errorf("replication: replica %s: the copy being installed is not in %s; discard the replica", id, main.Top)
	}
	if err := repl.HoldReplica(ctx, pool, id, hostops.ReplicaMain, n); err != nil { // R4
		return err
	}
	p := rec.Pending
	rec.State, rec.Base, rec.Definition, rec.MACs, rec.OriginNode, rec.Bytes, rec.Pending, rec.ReceivedAt =
		models.ReplicaReady, &p.Base, p.Definition, p.MACs, p.OriginNode, p.Bytes, nil, time.Now().UTC()
	return s.opts.Store.PutReplica(ctx, rec)
}

// sweep brings one guest's replica to a state the table above allows.
func (s *Service) sweep(ctx context.Context, id string) error {
	if moving, err := s.moving(ctx, id); err != nil || moving {
		return err
	}
	repl, pool := s.opts.Ops.Repl, s.opts.Pool
	if repl == nil || pool == "" {
		return nil
	}
	rec, have, err := s.opts.Store.Replica(ctx, id)
	if err != nil {
		return err
	}
	if !have || rec.State != models.ReplicaReplacing {
		if err := repl.DestroyReplica(ctx, pool, id, hostops.ReplicaNext); err != nil {
			return err
		}
	}
	switch {
	case !have:
		return nil
	case rec.State == models.ReplicaReceiving:
		return s.opts.Store.DeleteReplica(ctx, id)
	case rec.State == models.ReplicaReplacing:
		if err := s.replace(ctx, id, false); err != nil {
			return err
		}
	}
	if err := s.replace(ctx, id, true); err != nil {
		return err
	}
	return s.tidy(ctx, rec.GuestID)
}

// tidy destroys any dataset under a ready replica that its base does not
// name (review fix F1 c), holds its base, rolls back to the base every
// dataset that holds a snapshot newer than it (review fix G1: destroying
// the snapshot would leave its contents, and ZFS refuses an increment onto
// a dataset changed since its newest snapshot), and drops the replication
// snapshots older than the base.
func (s *Service) tidy(ctx context.Context, id string) error {
	repl, pool := s.opts.Ops.Repl, s.opts.Pool
	rec, ok, err := s.opts.Store.Replica(ctx, id)
	if err != nil || !ok || rec.State != models.ReplicaReady {
		return err
	}
	all, err := repl.ReplicaContents(ctx, pool, id, hostops.ReplicaMain)
	if err != nil {
		return err
	}
	var gone []string
	for _, d := range all.Datasets {
		_, named := rec.Base.GUIDs[all.Rel(d.Name)]
		if named || slices.ContainsFunc(gone, func(g string) bool { return strings.HasPrefix(d.Name, g+"/") }) {
			continue
		}
		s.log.Warn("a dataset the replica's base does not name is destroyed", "guest_id", id, "dataset", d.Name)
		if err := repl.DestroyReplicaDescendant(ctx, pool, id, d.Name); err != nil {
			return err
		}
		gone = append(gone, d.Name)
	}
	base, _ := hostops.ParseReplicationName(rec.Base.Snapshot)
	if err := repl.HoldReplica(ctx, pool, id, hostops.ReplicaMain, base); err != nil {
		return err
	}
	tree, err := repl.ReplicaTree(ctx, pool, id, hostops.ReplicaMain)
	if err != nil {
		return err
	}
	rolled := false
	for _, d := range tree.Datasets {
		if newerThan(tree, d.Name, rec.Base.Snapshot) {
			s.log.Warn("a replica dataset is rolled back to its base", "guest_id", id, "dataset", d.Name)
			if err := repl.RollbackReplica(ctx, pool, id, tree.Rel(d.Name), base); err != nil {
				return err
			}
			rolled = true
		}
	}
	if rolled {
		if tree, err = repl.ReplicaTree(ctx, pool, id, hostops.ReplicaMain); err != nil {
			return err
		}
	}
	seen := map[int64]bool{base: true}
	for _, sn := range tree.Snapshots {
		_, short, _ := cutAt(sn.Name)
		if n, ok := hostops.ParseReplicationName(short); ok && !seen[n] {
			seen[n] = true
			if err := repl.DropReplicaSnapshot(ctx, pool, id, hostops.ReplicaMain, n); err != nil {
				return err
			}
		}
	}
	return nil
}

// newerThan reports whether the dataset named has a snapshot created after
// its snapshot @short.
func newerThan(tree hostops.Tree, name, short string) bool {
	var at int64 = -1
	for _, sn := range tree.Snapshots {
		if sn.Name == name+"@"+short {
			at = sn.CreateTxg
		}
	}
	for _, sn := range tree.Snapshots {
		if ds, _, _ := cutAt(sn.Name); at >= 0 && ds == name && sn.CreateTxg > at {
			return true
		}
	}
	return false
}

// Sweep runs the sweep for every record, at the agent's start; a replica
// that cannot be swept is logged and left for the next receive.
func (s *Service) Sweep(ctx context.Context) error {
	if repl, pool := s.opts.Ops.Repl, s.opts.Pool; repl != nil && pool != "" {
		if err := repl.ProtectReplicaParent(ctx, pool); err != nil {
			s.log.Error("the replicas' parent dataset was not set to mountpoint=none", "error", err)
		}
	}
	recs, err := s.opts.Store.Replicas(ctx)
	if err != nil {
		return err
	}
	for _, r := range recs {
		if err := s.sweep(ctx, r.GuestID); err != nil {
			s.log.Error("a replica was not swept", "guest_id", r.GuestID, "error", err)
		}
	}
	return nil
}

// DiscardResult is guest.replica.discard's result.
type DiscardResult struct {
	GuestID   string   `json:"guest_id"`
	Destroyed []string `json:"datasets_destroyed"`
}

// AuditDetails implements tasks.Audited.
func (r DiscardResult) AuditDetails() map[string]any {
	return map[string]any{"guest_id": r.GuestID, "datasets_destroyed": r.Destroyed}
}

// runDiscard is guest.replica.discard (D16).
func (s *Service) runDiscard(ctx context.Context, task tasks.Task, report tasks.Reporter) (any, error) {
	id := task.ResourceID
	if owner, err := s.opts.Store.GuestExists(ctx, id); err != nil {
		return nil, err
	} else if owner {
		return nil, refused(models.ReasonIsOwner, "this node holds the guest itself; only a replica can be discarded")
	}
	if moving, err := s.moving(ctx, id); err != nil {
		return nil, err
	} else if moving {
		return nil, refused(models.ReasonMoving, "the guest is moving on this node; its replica is left alone until the move has ended")
	}
	// End an open receive, and keep any other from opening.
	for {
		s.mu.Lock()
		sess, open := s.receives[id]
		if !open {
			sess = &receiveSession{cancel: func() {}, done: make(chan struct{})}
			s.receives[id] = sess
			s.mu.Unlock()
			defer func() {
				s.mu.Lock()
				delete(s.receives, id)
				s.mu.Unlock()
				close(sess.done)
			}()
			break
		}
		s.mu.Unlock()
		report.Progress("ending the open receive", nil)
		sess.cancel()
		select {
		case <-sess.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	res := DiscardResult{GuestID: id, Destroyed: []string{}}
	if repl, pool := s.opts.Ops.Repl, s.opts.Pool; repl != nil && pool != "" {
		for _, slot := range []hostops.ReplicaSlot{hostops.ReplicaNext, hostops.ReplicaOld, hostops.ReplicaMain} {
			t, err := repl.ReplicaContents(ctx, pool, id, slot)
			if err != nil {
				return nil, err
			}
			if len(t.Datasets) == 0 {
				continue
			}
			if err := repl.DestroyReplica(ctx, pool, id, slot); err != nil {
				return nil, err
			}
			res.Destroyed = append(res.Destroyed, t.Top)
		}
	}
	if err := s.opts.Store.DeleteReplica(ctx, id); err != nil {
		return nil, err
	}
	return res, nil
}
