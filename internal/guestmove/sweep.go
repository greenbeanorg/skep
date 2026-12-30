package guestmove

import (
	"context"
	"fmt"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The start sweep (D20) finishes an activating or a converting row whose
// task is not running, from what is on disk; it never undoes one. A
// leaving row is left to skep-api. A row that fits no rule is left and
// named by the health check (Rows' Problem).
//
// The crash table, one row per pair of steps (each has its test in
// sweep_test.go):
//
//	guest.to_replica (old owner)             on disk                        the sweep
//	after the row leaving                    guest in its place             nothing (skep-api's)
//	after step 2 (row converting)            guest in its place             steps 3 to 7
//	after step 3 (snapshots dropped)         guest in its place             steps 3 to 7
//	after step 4 (renamed to replica/)       tree under replica/<id>        steps 4 (rest) to 7
//	after step 5 (rolled back)               tree under replica/<id>        steps 6, 7
//	after step 6 (directories removed)       tree under replica/<id>        step 7
//	after step 7                             replica record, no row         nothing
//
//	guest.activate (new owner)               on disk                        the sweep
//	after step 2 (row activating)            tree under replica/<id>        steps 3 to 6
//	after step 3 (properties set)            tree under replica/<id>        steps 3 to 6
//	after step 4 (renamed into place)        tree in the guest's place      steps 5, 6
//	after step 5 (mounted, quota, vars)      tree in the guest's place      step 6
//	after step 6                             guest's rows, no row           nothing

// Before a row is finished the cluster's state must show that it is right
// (look.go): one read for all rows of a sweep.

// SweepEvery is the period of the sweep after the start, and WaitingEvery
// that of the rows that wait only for the cluster's state.
const (
	SweepEvery   = time.Minute
	WaitingEvery = 5 * time.Second
)

// Sweep runs once over every row.
func (s *Service) Sweep(ctx context.Context) error { return s.sweep(ctx, false) }

// sweep is one sweep; waiting limits it to the rows that wait for the
// cluster's state.
func (s *Service) sweep(ctx context.Context, waiting bool) error {
	rows, err := s.o.Store.List(ctx)
	if err != nil {
		return err
	}
	var todo []database.MoveRow
	for _, r := range rows {
		if r.State != models.MoveLeaving && s.due(r.GuestID, waiting) {
			todo = append(todo, r)
		}
	}
	if len(todo) == 0 {
		return nil
	}
	limit, cancel := context.WithTimeout(ctx, sweepLook)
	state, readErr := s.o.Cluster.Read(limit)
	cancel()
	for _, r := range todo {
		release, ok := s.hold(r.GuestID)
		if !ok {
			continue // its task runs
		}
		err := s.finishRow(ctx, r, state, readErr)
		release()
		switch {
		case err == nil:
		case unknown(err):
			if s.setWaiting(r.GuestID, state, readErr, r.ClusterID) {
				s.log.Warn("move sweep: a row waits for the cluster's state", "guest_id", r.GuestID, "state", r.State, "move_id", r.MoveID, "error", err)
			}
		default:
			s.setProblem(r.GuestID, err.Error())
			s.log.Warn("move sweep: a row is left", "guest_id", r.GuestID, "state", r.State, "move_id", r.MoveID, "error", err)
		}
	}
	return nil
}

// finishRow finishes a row that the cluster's state allows to be finished.
// The caller holds the guest.
func (s *Service) finishRow(ctx context.Context, r database.MoveRow, state haapi.Answer, readErr error) error {
	// Its task may have ended between the list and the hold.
	now, ok, err := s.o.Store.Get(ctx, r.GuestID)
	if err != nil {
		return err
	}
	if !ok || now.MoveID != r.MoveID || now.State != r.State {
		return nil
	}
	if r.State == models.MoveActivating || r.State == models.MoveConverting {
		if readErr != nil {
			return models.ClusterStateUnknown(readErr.Error())
		}
		if why := usable(state, s.o.NodeID, r.ClusterID); why != "" {
			return models.ClusterStateUnknown(why)
		}
		if err := mayFinish(r)(state); err != nil {
			return err
		}
	}
	return s.settle(ctx, r.GuestID, r.State, state)
}

// due says whether a sweep looks at a guest's row: every row, or only one
// that waits for the cluster's state.
func (s *Service) due(id string, waiting bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.running[id] && (!waiting || s.waiting[id])
}

// setWaiting records that a row waits for the cluster's state, and reports
// whether it did not before. A node that left the move's cluster waits
// without end; the problem says so.
func (s *Service) setWaiting(id string, state haapi.Answer, readErr error, cluster string) bool {
	problem := waitingForCluster
	switch {
	case readErr != nil:
	case state.Removed:
		problem += ", which will not come: this node was removed from its cluster"
	case cluster != "" && state.ClusterID != "" && state.ClusterID != cluster:
		problem += ", which will not come: this node is in another cluster than the move's"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	was := s.waiting[id]
	s.waiting[id], s.problems[id] = true, problem
	return !was
}

// settle finishes a row; seen is the answer it was judged by.
func (s *Service) settle(ctx context.Context, guestID, state string, seen haapi.Answer) error {
	switch state {
	case models.MoveActivating:
		_, err := s.activate(ctx, guestID, seen)
		return err
	case models.MoveConverting:
		_, err := s.convert(ctx, guestID)
		return err
	}
	return fmt.Errorf("a move row in state %s fits no rule", state)
}

// SweepLoop sweeps every SweepEvery until ctx ends, and the rows that wait
// for the cluster's state every WaitingEvery.
func (s *Service) SweepLoop(ctx context.Context) {
	all, some := time.NewTicker(SweepEvery), time.NewTicker(WaitingEvery)
	defer all.Stop()
	defer some.Stop()
	for {
		var err error
		select {
		case <-ctx.Done():
			return
		case <-all.C:
			err = s.sweep(ctx, false)
		case <-some.C:
			err = s.sweep(ctx, true)
		}
		if err != nil {
			s.log.Warn("move sweep", "error", err)
		}
	}
}
