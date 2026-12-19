package guestmove

import (
	"context"
	"fmt"
	"time"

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

// SweepEvery is the period of the sweep after the start.
const SweepEvery = time.Minute

// Sweep runs once over every row.
func (s *Service) Sweep(ctx context.Context) error {
	rows, err := s.o.Store.List(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.State == models.MoveLeaving {
			continue
		}
		release, ok := s.hold(r.GuestID)
		if !ok {
			continue // its task runs
		}
		err := s.settle(ctx, r.GuestID, r.State)
		release()
		if err != nil {
			s.setProblem(r.GuestID, err.Error())
			s.log.Warn("move sweep: a row is left", "guest_id", r.GuestID, "state", r.State, "move_id", r.MoveID, "error", err)
		}
	}
	return nil
}

func (s *Service) settle(ctx context.Context, guestID, state string) error {
	switch state {
	case models.MoveActivating:
		_, err := s.activate(ctx, guestID)
		return err
	case models.MoveConverting:
		_, err := s.convert(ctx, guestID)
		return err
	}
	return fmt.Errorf("a move row in state %s fits no rule", state)
}

// SweepLoop runs Sweep every SweepEvery until ctx ends.
func (s *Service) SweepLoop(ctx context.Context) {
	t := time.NewTicker(SweepEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.Sweep(ctx); err != nil {
				s.log.Warn("move sweep", "error", err)
			}
		}
	}
}
