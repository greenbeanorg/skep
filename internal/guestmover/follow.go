package guestmover

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Follow is the mover's loop until ctx ends or Stop (D22): it follows
// ha-read, a long poll, and after each current answer takes up what this
// node has to do: a new owner's activation and start (D24), a move this
// node began and no longer runs (D26), and an agent's leave row whose move
// is over (D27). It looks at the agent's rows at least every RetryEvery.
func (m *Mover) Follow(ctx context.Context) {
	ctx = withCancel(ctx, m.ctx)
	var after uint64
	lastRows := time.Time{}
	for ctx.Err() == nil {
		a, err := m.read(ctx, after, m.o.PollWait)
		if err != nil {
			if sleep(ctx, min(time.Second, m.o.RetryEvery)) != nil {
				return
			}
			continue
		}
		after = a.Index
		if !a.Current {
			// Nothing is judged from a state that is not current; read
			// again without spinning.
			if sleep(ctx, min(time.Second, m.o.RetryEvery)) != nil {
				return
			}
			continue
		}
		m.pass(ctx, a)
		if now := m.o.Now(); now.Sub(lastRows) >= m.o.RetryEvery || !m.isStarted() {
			if !m.rows(ctx, a) {
				continue // the agent does not answer: asked again soon
			}
			lastRows = now
			m.lookDown(moveCaller(ctx), a)
			if !m.isStarted() {
				m.oweStarts(a)
			}
			m.mu.Lock()
			m.started = true
			m.mu.Unlock()
		}
	}
}

func (m *Mover) isStarted() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.started
}

// pass takes up the guests of a current answer.
func (m *Mover) pass(ctx context.Context, a haapi.Answer) {
	for _, g := range a.Guests {
		switch {
		case g.Owner == a.NodeID && (g.Activation != nil || (g.Moving != nil && g.Moving.To == a.NodeID)):
			m.arrive(ctx, g.ID, g.Kind)
		case g.Owner == a.NodeID && g.Moving != nil && g.Moving.From == a.NodeID:
			m.orphan(ctx, a, g)
		}
	}
}

// orphan is D26's last case: this node owns a guest with a move under way
// that it does not run (skep-api started again): the move aborts.
func (m *Mover) orphan(ctx context.Context, a haapi.Answer, g haapi.Guest) {
	m.mu.Lock()
	if (m.run != nil && m.run.moveID == g.Moving.MoveID) || m.settling[g.ID] {
		m.mu.Unlock()
		return
	}
	r := &run{m: m, kind: g.Kind, guestID: g.ID, moveID: g.Moving.MoveID, from: g.Moving.From, to: g.Moving.To,
		clusterID: a.ClusterID, wasRunning: g.Moving.WasRunning}
	r.ctx, r.cancel = context.WithCancel(m.ctx)
	m.settling[g.ID] = true
	m.mu.Unlock()
	m.log.Warn("move: a move this node began is under way and no step of it runs here; it aborts", "guest_id", g.ID, "move_id", r.moveID)
	ok := m.go_(func() {
		defer m.unsettle(g.ID)
		defer r.cancel()
		r.abort(moveCaller(m.ctx), "restarted", haapi.ActorMove)
	})
	if !ok {
		m.unsettle(g.ID)
	}
}

func (m *Mover) unsettle(id string) {
	m.mu.Lock()
	delete(m.settling, id)
	m.mu.Unlock()
	m.poke()
}

// rows is D27: an agent's leave row whose move is not running here, judged
// from a current answer with the same cluster ID; and D33's old rows. It
// reports false when the agent did not answer.
func (m *Mover) rows(ctx context.Context, a haapi.Answer) bool {
	actx := moveCaller(ctx)
	list, err := m.o.Agent.MoveRows(actx)
	if err != nil {
		return false
	}
	now := m.o.Now()
	for _, row := range list {
		key := "row:" + row.GuestID
		if row.State != models.MoveLeaving {
			if now.Sub(row.Since) > m.o.StallAfter {
				m.setProblem(key, fmt.Sprintf("the agent's %s row of the guest %s is older than ten minutes%s", row.State, row.GuestID, withProblem(row.Problem)))
			} else {
				m.setProblem(key, "")
			}
			continue
		}
		m.mu.Lock()
		busy := (m.run != nil && m.run.guestID == row.GuestID) || m.settling[row.GuestID]
		m.mu.Unlock()
		if busy {
			continue
		}
		if row.ClusterID != a.ClusterID {
			m.setProblem(key, "the agent holds a leave row of the guest "+row.GuestID+" written in another cluster ("+row.ClusterID+"); nothing is done with it")
			continue
		}
		g, ok := a.Find(row.GuestID)
		switch {
		case ok && g.Owner == a.NodeID && g.Moving != nil && g.Moving.MoveID == row.MoveID:
			// Its move is under way here: pass's orphan aborts it.
		case ok && g.Owner == a.NodeID && g.Moving == nil:
			m.settle(row.GuestID, row.MoveID, finishRow, func(c context.Context) {
				m.giveBack(c, row.Kind, row.GuestID, row.MoveID, row.ClusterID, row.WasRunning, func(string) {})
			})
		case !ok || g.Owner != a.NodeID:
			base := row.Base
			if ok && g.Activation != nil && g.Activation.MoveID == row.MoveID {
				base = g.Activation.Base
			}
			if base == "" {
				m.setProblem(key, "the agent holds a leave row of the guest "+row.GuestID+" that another node owns, without the base of a last copy")
				continue
			}
			m.settle(row.GuestID, row.MoveID, finishRow, func(c context.Context) {
				m.convert(c, row.Kind, row.GuestID, row.MoveID, row.ClusterID, base, func(string) {})
			})
		}
		if now.Sub(row.Since) > m.o.StallAfter {
			m.setProblem(key, "the agent's leaving row of the guest "+row.GuestID+" is older than ten minutes")
		} else {
			m.setProblem(key, "")
		}
	}
	for k := range m.snapshotProblems() {
		if id, ok := strings.CutPrefix(k, "row:"); ok && !slices.ContainsFunc(list, func(r models.GuestMoveRow) bool { return r.GuestID == id }) {
			m.setProblem(k, "")
		}
	}
	return true
}

func withProblem(p string) string {
	if p == "" {
		return ""
	}
	return ": " + p
}

// finishRow is settle's word for a leave row (D27).
const finishRow = "finishing an agent's leave row"

// settle runs fn for a guest whose move is over, one at a time per guest.
func (m *Mover) settle(guestID, moveID, what string, fn func(context.Context)) {
	m.mu.Lock()
	if m.settling[guestID] {
		m.mu.Unlock()
		return
	}
	m.settling[guestID] = true
	m.mu.Unlock()
	m.log.Info("move: "+what, "guest_id", guestID, "move_id", moveID)
	if !m.go_(func() { defer m.unsettle(guestID); fn(moveCaller(m.ctx)) }) {
		m.unsettle(guestID)
	}
}

func (m *Mover) snapshotProblems() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]string, len(m.problems))
	for k, v := range m.problems {
		out[k] = v
	}
	return out
}

// arrive is D24 on the new owner, from the state alone: the activation,
// guest.activated, the start when the guest ran, guest.moving ended
// completed. A refused or failed activation is tried again every
// RetryEvery; it is never given up and never turned back.
func (m *Mover) arrive(ctx context.Context, guestID, kind string) {
	m.mu.Lock()
	if _, ok := m.arriving[guestID]; ok {
		m.mu.Unlock()
		return
	}
	st := &step{since: m.o.Now()}
	m.arriving[guestID] = st
	m.mu.Unlock()
	set := func(name, msg string) {
		m.mu.Lock()
		if st.name != name {
			st.since = m.o.Now()
		}
		st.name, st.message = name, msg
		m.mu.Unlock()
	}
	ok := m.go_(func() {
		defer func() {
			m.mu.Lock()
			delete(m.arriving, guestID)
			m.mu.Unlock()
		}()
		m.arriveSteps(moveCaller(m.ctx), guestID, kind, set)
	})
	if !ok {
		m.mu.Lock()
		delete(m.arriving, guestID)
		m.mu.Unlock()
	}
}

func (m *Mover) arriveSteps(ctx context.Context, guestID, kind string, set func(string, string)) {
	startFailed, waiting := false, false
	for ctx.Err() == nil {
		a, ok := m.current(ctx)
		g, found := a.Find(guestID)
		switch {
		case !ok:
			if sleep(ctx, min(time.Second, m.o.RetryEvery)) != nil {
				return
			}
			continue
		case !found || g.Owner != a.NodeID:
			return
		case g.Activation != nil:
			if !waiting { // otherwise the step goes on saying for what
				set(models.MoveStepActivating, "activating the guest's copy here")
			}
			req := models.GuestMoveRequest{Kind: kind, GuestID: guestID, MoveID: g.Activation.MoveID, ClusterID: a.ClusterID, Base: g.Activation.Base}
			t, err := m.o.Agent.SubmitMove(ctx, models.TaskGuestActivate, req)
			if err == nil {
				_, err = m.waitTask(ctx, t.ID)
			}
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				if waiting = clusterUnknown(err); waiting {
					m.setProblem(guestID, "the activation of a moved guest is "+waitingForCluster)
					set(models.MoveStepActivating, waitingForCluster)
					if m.pause(ctx, "", time.Time{}) != nil {
						return
					}
					continue
				}
				m.setProblem(guestID, "the activation of a moved guest failed; it is tried again every 30 seconds: "+errText(err))
				set(models.MoveStepActivating, "the activation failed; trying again: "+errText(err))
				if sleep(ctx, m.o.RetryEvery) != nil {
					return
				}
				continue
			}
			m.setProblem(guestID, "")
			out, err := m.writeUntil(ctx, func(s string) { set(models.MoveStepActivating, s) }, clusterstate.TypeGuestActivated,
				opID(g.Activation.MoveID, "activated"), haapi.ActorMove, haapi.ActivatedData{GuestID: guestID, MoveID: g.Activation.MoveID})
			if out == refused {
				m.log.Warn("move: guest.activated was refused; reading the state again", "guest_id", guestID, "error", err)
			}
			if _, err := m.await(ctx, func(a haapi.Answer) bool {
				g, _ := a.Find(guestID)
				return g.Activation == nil
			}); err != nil {
				return
			}
		case g.Moving != nil && g.Moving.To == a.NodeID:
			moveID := g.Moving.MoveID
			// starting is shown only for a guest that ran (review fix F11).
			ending := models.MoveStepActivating
			if g.Moving.WasRunning {
				ending = models.MoveStepStarting
			}
			if g.Moving.WasRunning && !startFailed {
				set(ending, "starting the guest on its new node")
				if err := m.startGuest(ctx, kind, guestID, func(s string) { set(ending, s) }); err != nil {
					if ctx.Err() != nil {
						return
					}
					m.log.Warn("move: the guest did not start on its new node", "guest_id", guestID, "error", err)
					startFailed = true
				}
			}
			detail := ""
			if startFailed {
				detail = models.MoveDetailStartFailed
			}
			set(ending, "ending the move")
			out, err := m.writeUntil(ctx, func(s string) { set(ending, s) }, clusterstate.TypeGuestMoving,
				opID(moveID, "completed"), haapi.ActorMove, endedData(guestID, moveID, clusterstate.MoveCompleted, detail))
			if out == applied {
				m.log.Info("move: completed", "guest_id", guestID, "move_id", moveID, "start_failed", startFailed)
			} else {
				m.log.Warn("move: the completed entry was refused; reading the state again", "guest_id", guestID, "error", err)
			}
			if _, err := m.await(ctx, func(a haapi.Answer) bool {
				g, _ := a.Find(guestID)
				return g.Moving == nil || g.Moving.MoveID != moveID
			}); err != nil {
				return
			}
		default:
			return
		}
	}
}

// Abort is POST …/move/abort on the guest's owner (D25, D29).
func (m *Mover) Abort(ctx context.Context, kind, guestID, moveID string) (models.MoveAbortStarted, error) {
	out := models.MoveAbortStarted{MoveID: moveID, GuestID: guestID}
	if !m.quorum() {
		return out, auth.NoQuorum(auth.OutcomeNotWritten, "this node has no quorum: the move goes on; nothing was written")
	}
	a, ok := m.current(ctx)
	if !ok {
		return out, auth.NoQuorum(auth.OutcomeNotWritten, "this node's copy of the cluster state is not current; nothing was written")
	}
	g, found := a.Find(guestID)
	switch {
	case !found || g.Kind != kind:
		return out, models.MoveRefused(models.ReasonNoMove, "no such guest", nil)
	case g.Moving == nil || g.Moving.MoveID != moveID:
		if g.LastMove != nil && g.LastMove.MoveID == moveID {
			return out, models.MoveRefused(models.ReasonTooLate, "the move has ended", nil)
		}
		return out, models.MoveRefused(models.ReasonNoMove, "no move with this ID is under way", nil)
	case g.Owner != a.NodeID || g.Moving.From != a.NodeID:
		return out, models.MoveRefused(models.ReasonTooLate, "the guest's owner has changed: the move can no longer be aborted", nil)
	}
	m.mu.Lock()
	r := m.run
	m.mu.Unlock()
	if r != nil && r.moveID == moveID {
		if r.requestAbort("operator", userActor(ctx)) {
			return out, nil
		}
		// The owner entry may be on its way: the abort entry decides.
		o, err := m.write(ctx, clusterstate.TypeGuestMoving, opID(moveID, "aborted"), userActor(ctx),
			endedData(guestID, moveID, clusterstate.MoveAborted, "operator"))
		switch o {
		case applied:
			return out, nil
		case refused:
			return out, models.MoveRefused(models.ReasonTooLate, "the guest's owner changed first: "+errText(err), nil)
		}
		return out, auth.NoQuorum(auth.OutcomeUnknown, "skep-cluster did not say whether the abort was written; ask again")
	}
	m.orphan(ctx, a, g)
	return out, nil
}

// Show is GET …/move (D29): no quorum is needed; the answer may then be
// older.
func (m *Mover) Show(ctx context.Context, kind, guestID string) (models.MoveView, error) {
	v := models.MoveView{GuestID: guestID}
	a, err := m.read(ctx, 0, 0)
	if err != nil {
		return v, auth.NoQuorum(auth.OutcomeNotWritten, "skep-cluster did not answer")
	}
	g, found := a.Find(guestID)
	if found && g.Kind != kind {
		found = false
	}
	if found {
		if g.Moving != nil {
			v.Moving, v.MoveID, v.From, v.To = true, g.Moving.MoveID, g.Moving.From, g.Moving.To
		}
		v.ActivationPending = g.Activation != nil
		if l := g.LastMove; l != nil {
			v.LastMove = &models.LastMove{MoveID: l.MoveID, From: l.From, To: l.To, Result: l.Result, Detail: l.Detail}
			v.StartFailed = l.Result == clusterstate.MoveCompleted && l.Detail == models.MoveDetailStartFailed
		}
	}
	m.mu.Lock()
	var st *step
	if m.run != nil && m.run.guestID == guestID {
		s := m.run.view()
		st = &s
	} else if s, ok := m.arriving[guestID]; ok {
		c := *s
		st = &c
	}
	m.mu.Unlock()
	if st != nil && st.name != "" {
		since := st.since
		v.Step, v.Message, v.Since = st.name, st.message, &since
	}
	return v, nil
}

// Activating reports whether this node owns the guest with its
// activation pending (D30): a read of it answers 409 resource_busy,
// reason activating, not 404.
func (m *Mover) Activating(ctx context.Context, guestID string) bool {
	a, err := m.read(ctx, 0, 0)
	if err != nil {
		return false
	}
	g, ok := a.Find(guestID)
	return ok && g.Owner == a.NodeID && g.Activation != nil
}

// CheckName is the health check's name (D33).
const CheckName = "moves"

// Health is D33: not critical, from memory only. It names a failing
// activation, a waiting move, an old row, another cluster's row and a
// guest that did not start again after an abort.
func (m *Mover) Health(context.Context) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var parts []string
	if r := m.run; r != nil {
		st := r.view()
		if m.o.Now().Sub(st.since) > m.o.StallAfter/2 {
			parts = append(parts, fmt.Sprintf("the move of %s has been at %s since %s: %s", r.guestID, cmp.Or(st.name, "its first checks"),
				st.since.UTC().Format(time.RFC3339), st.message))
		}
	}
	keys := make([]string, 0, len(m.problems))
	for k := range m.problems {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		parts = append(parts, m.problems[k])
	}
	for _, id := range slices.Sorted(maps.Keys(m.downs)) {
		parts = append(parts, "the move of "+id+" was aborted and "+id+" did not start again: "+m.downs[id].reason)
	}
	return strings.Join(parts, "; ")
}
