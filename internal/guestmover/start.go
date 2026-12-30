package guestmover

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The start that ends a move, on either node (review fixes F4 to F6).

// down is a guest an aborted move left stopped, for the health check, with
// the state's index when it was found so.
type down struct {
	kind, reason string
	index        uint64
}

// passing says whether a refusal passes by itself, in words, with the task
// it names if any (F4). An agent of another build, during an upgrade, is
// one that does not answer. Maintenance does not pass.
func passing(err error) (why, taskID string, ok bool) {
	var me *models.Error
	if errors.Is(err, errStopping) || errors.Is(err, errStarting) {
		return err.Error(), "", true
	}
	if !errors.As(err, &me) {
		return "the agent does not answer in time", "", errors.Is(err, context.DeadlineExceeded)
	}
	switch me.Code {
	case models.CodeAgentUnavailable, models.CodeAgentVersionMismatch, models.CodeQueueFull, models.CodeShuttingDown:
	case models.CodeClusterStateUnknown:
		return waitingForCluster, "", true
	case models.CodeHANoLease:
		return waitingForLease, "", true
	case models.CodeNodeDraining:
		if me.Details["reason"] == models.ReasonMaintenance {
			return "", "", false
		}
	case models.CodeResourceBusy:
		taskID, _ = me.Details["task_id"].(string)
	default:
		return "", "", false
	}
	return me.Message, taskID, true
}

// waitingForCluster is a step's message while the agent does not know the
// cluster's state (amendment 12).
const waitingForCluster = "waiting for the cluster's state"

// waitingForLease is a step's message while the agent refuses an HA guest's
// start for want of a lease (amendment 13).
const waitingForLease = "waiting for this node's lease"

// clusterUnknown says that the agent refused a task only because it could
// not read a confirmed state of the cluster.
func clusterUnknown(err error) bool {
	var me *models.Error
	return errors.As(err, &me) && me.Code == models.CodeClusterStateUnknown
}

// waitsForCluster says that a start's task failed only for want of a lease
// or of a confirmed state (amendment 13): it is asked again.
func waitsForCluster(e *models.TaskError) bool {
	return e != nil && (e.Code == models.CodeHANoLease || e.Code == models.CodeClusterStateUnknown)
}

// errStopping is a start asked while the guest still stops, errStarting one
// asked while it starts already (amendment 11).
var (
	errStopping = errors.New("the guest is still stopping")
	errStarting = errors.New("the guest is starting already")
)

// taskEnd waits until a task has ended, whatever it came to; a task the
// agent does not know has. It waits until the time given (zero: for ever),
// longer only for a task of the caller's own that runs.
func (m *Mover) taskEnd(ctx context.Context, id string, until time.Time, own bool) (models.TaskDetail, error) {
	for {
		d, err := m.o.Agent.Task(ctx, id)
		if (err == nil && d.Status.Terminal()) || errors.Is(err, models.ErrNotFound) {
			return d, nil
		}
		runs := own && err == nil && d.Status == models.TaskRunning
		if !until.IsZero() && !runs && m.o.Now().After(until) {
			return d, errStalled
		}
		if err := sleep(ctx, m.o.Poll); err != nil {
			return d, err
		}
	}
}

// startGuest starts a stopped guest. What passes by itself is waited for,
// StallAfter at the most, saying why; anything else is the error. A guest
// that runs, or that is not here, needs nothing.
func (m *Mover) startGuest(ctx context.Context, kind, id string, say func(string)) error {
	until := m.o.Now().Add(m.o.StallAfter)
	for {
		exists, state, err := m.o.Agent.Guest(ctx, kind, id)
		if err == nil && (!exists || state == stateRunning) {
			return nil
		}
		var t models.Task
		switch {
		case err == nil && state == stateStopping:
			err = errStopping
		case err == nil && state == models.VMStarting:
			err = errStarting
		}
		if err == nil {
			t, err = m.o.Agent.Start(ctx, kind, id)
		}
		if err == nil {
			d, werr := m.taskEnd(ctx, t.ID, until, true)
			switch {
			case werr != nil:
				return werr
			case d.Status == models.TaskSucceeded:
				return nil
			case d.Status == models.TaskInterrupted:
				err = &models.Error{Code: models.CodeShuttingDown, Message: "the agent stopped during the start"}
			case d.Error != nil:
				err = &models.Error{Code: d.Error.Code, Message: d.Error.Message, Details: d.Error.Details}
				if !waitsForCluster(d.Error) {
					return err
				}
			default:
				return fmt.Errorf("the start ended %s", d.Status)
			}
		}
		why, busy, ok := passing(err)
		if !ok {
			return err
		}
		if m.o.Now().After(until) {
			return fmt.Errorf("%w: %s", errStalled, why)
		}
		say("waiting to start the guest: " + why)
		if err := m.pause(ctx, busy, until); err != nil {
			return err
		}
	}
}

// pause waits before a step is asked again: for the end of the task busy
// names (no longer than until), or 5 s.
func (m *Mover) pause(ctx context.Context, busy string, until time.Time) error {
	if busy == "" {
		return sleep(ctx, min(m.o.RetryEvery, 5*time.Second))
	}
	if _, err := m.taskEnd(ctx, busy, until, false); err != nil {
		return err
	}
	return sleep(ctx, m.o.Poll)
}

// awaitStopped waits, StallAfter at the most, until a guest whose start is
// owed has stopped: a stop begun during the move can outlive the abort
// (amendment 10). It waits only while the start is still owed: any later
// task on the guest ends the wait, and the guest is left as it is. ask is
// false for a guest that had stopped when the cancel answered: its start is
// not asked about again.
func (m *Mover) awaitStopped(ctx context.Context, kind, guestID, moveID string, ranBefore, ask bool, say func(string)) (bool, error) {
	until := m.o.Now().Add(m.o.StallAfter)
	for ; ; ask = true {
		exists, state, err := m.o.Agent.Guest(ctx, kind, guestID)
		over := err == nil && (state == stateStopped || state == models.VMFailed)
		if (err == nil && !exists) || (over && !ask) {
			return exists, nil
		}
		// Asked after the state: a task that ended the guest is seen here.
		if due, unfinished, oerr := m.owed(ctx, kind, guestID, moveID, ranBefore); oerr == nil && unfinished == "" && (over || !due) {
			return due, nil
		}
		if m.o.Now().After(until) {
			if err != nil {
				return false, fmt.Errorf("%w: %s", errStalled, errText(err))
			}
			m.log.Warn("move: the guest did not stop after the abort; it is left as it is", "guest_id", guestID, "move_id", moveID, "state", state)
			return false, nil
		}
		say("waiting for the guest to stop, to start it again")
		if err := sleep(ctx, min(m.o.RetryEvery, 2*time.Second)); err != nil {
			return false, err
		}
	}
}

// startAgain is the start after an abort, once the guest has stopped; the
// health check says when the guest stays down (F4).
func (m *Mover) startAgain(ctx context.Context, kind, guestID, moveID string, ranBefore, ask bool, say func(string)) {
	due, err := m.awaitStopped(ctx, kind, guestID, moveID, ranBefore, ask, say)
	if due {
		say("starting the guest again")
		err = m.startGuest(ctx, kind, guestID, say)
	}
	if err == nil || ctx.Err() != nil {
		return
	}
	m.log.Warn("move: the guest did not start again after the abort", "guest_id", guestID, "move_id", moveID, "error", err)
	m.mu.Lock()
	m.downs[guestID] = down{kind: kind, reason: errText(err), index: m.seen}
	m.mu.Unlock()
}

// lookDown drops the guests the health check names as down that run now,
// are gone, or are moved again (F4).
func (m *Mover) lookDown(ctx context.Context, a haapi.Answer) {
	m.mu.Lock()
	list := maps.Clone(m.downs)
	m.mu.Unlock()
	for id, d := range list {
		g, _ := a.Find(id)
		over := a.Index >= d.index && (g.Owner != a.NodeID || g.Busy())
		if exists, state, err := m.o.Agent.Guest(ctx, d.kind, id); over || (err == nil && (!exists || state == stateRunning)) {
			m.mu.Lock()
			delete(m.downs, id)
			m.mu.Unlock()
		}
	}
}

// owed reads from the agent's tasks whether an aborted move still owes the
// guest its start (F5): the newest task on the guest's own resource is the
// succeeded guest.leave.cancel of that move with start_due. Cancels that
// found no row are passed over; after any other task the guest is left
// alone. unfinished names a cancel under way; for an interrupted one, which
// may have deleted the row, the answer is ranBefore, unless the guest runs.
func (m *Mover) owed(ctx context.Context, kind, guestID, moveID string, ranBefore bool) (due bool, unfinished string, err error) {
	opts := models.TaskListOptions{Limit: 200}
	for {
		page, err := m.o.Agent.Tasks(ctx, opts)
		if err != nil {
			return false, "", err
		}
		for _, t := range page.Items {
			if t.ResourceType != kind || t.ResourceID != guestID {
				continue
			}
			// A change of HA is no answer to who starts the guest
			// (amendment 13).
			if t.Type == models.TaskGuestHASet || t.Type == models.TaskGuestHAClear {
				continue
			}
			// Nor is a start that the agent refused in its task for want of
			// a lease: startGuest would have asked again.
			if (t.Type == models.TaskVMStart || t.Type == models.TaskContainerStart) && t.Status == models.TaskFailed && waitsForCluster(t.Error) {
				continue
			}
			switch {
			case t.Type != models.TaskGuestLeaveCancel:
				return false, "", nil
			case !t.Status.Terminal():
				return false, t.ID, nil
			case t.Status == models.TaskInterrupted:
				_, state, err := m.o.Agent.Guest(ctx, kind, guestID)
				return ranBefore && state != stateRunning, "", err
			case t.Status != models.TaskSucceeded:
				continue
			}
			var res models.GuestMoveResult
			d, err := m.o.Agent.Task(ctx, t.ID) // the list has no results
			if err == nil {
				err = result(d, &res)
			}
			if err != nil {
				return false, "", err
			}
			if res.MoveID != moveID || res.Changed {
				return res.MoveID == moveID && res.StartDue, "", nil
			}
		}
		if page.NextCursor == "" {
			return false, "", nil
		}
		opts.Cursor = page.NextCursor
	}
}

// waitOwed is owed once the agent answers and no cancel is under way.
func (m *Mover) waitOwed(ctx context.Context, kind, guestID, moveID string, ranBefore bool) bool {
	for {
		due, unfinished, err := m.owed(ctx, kind, guestID, moveID, ranBefore)
		if err == nil && unfinished == "" {
			return due
		}
		if m.pause(ctx, unfinished, time.Time{}) != nil {
			return false
		}
	}
}

// oweStarts is F5, once at the mover's start: each guest this node owns
// whose last move was aborted here is started when the agent's tasks say
// that its start is owed, once it has stopped.
func (m *Mover) oweStarts(a haapi.Answer) {
	for _, g := range a.Guests {
		l := g.LastMove
		if g.Owner != a.NodeID || g.Busy() || l == nil || l.Result != clusterstate.MoveAborted || l.From != a.NodeID || !l.WasRunning {
			continue
		}
		m.settle(g.ID, l.MoveID, "looking whether an aborted move owes the guest its start", func(ctx context.Context) {
			if m.waitOwed(ctx, g.Kind, g.ID, l.MoveID, false) {
				m.startAgain(ctx, g.Kind, g.ID, l.MoveID, false, true, func(string) {})
			}
		})
	}
}
