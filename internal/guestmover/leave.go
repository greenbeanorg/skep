package guestmover

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// NotTargetText is the not_target refusal's advice (D23 step 1).
const NotTargetText = "change the target first, wait for its first copy, then move"

// run is a move this node runs as the guest's old owner (D23).
type run struct {
	m                               *Mover
	kind, guestID, moveID, from, to string
	clusterID                       string
	wasRunning, discard             bool

	// ctx ends when the move is asked to abort before the owner entry, or
	// when skep-api stops.
	ctx    context.Context
	cancel context.CancelFunc

	mu        sync.Mutex
	st        step
	ownerSent bool
	// abortDetail and abortActor are set by an abort asked before the
	// owner entry.
	abortDetail, abortActor string
	base                    models.ReplicaBase
}

func (r *run) set(name, message string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.st.name != name {
		r.st.since = r.m.o.Now()
	}
	r.st.name, r.st.message = name, message
}

func (r *run) say(message string) {
	r.mu.Lock()
	r.st.message = message
	r.mu.Unlock()
}

func (r *run) view() step {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.st
}

func (r *run) req() models.GuestMoveRequest {
	return models.GuestMoveRequest{Kind: r.kind, GuestID: r.guestID, MoveID: r.moveID, ClusterID: r.clusterID, DiscardSnapshots: r.discard}
}

// requestAbort asks the run to abort before its owner entry; it reports
// false once the owner entry may have been written.
func (r *run) requestAbort(detail, actor string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ownerSent {
		return false
	}
	if r.abortDetail == "" {
		r.abortDetail, r.abortActor = detail, actor
	}
	r.cancel()
	return true
}

func (r *run) aborted() (string, string, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.abortDetail, r.abortActor, r.abortDetail != ""
}

// Start is POST …/move on the guest's owner (D23 steps 1 and 2): every
// check, then the entry guest.moving started. The rest of the move goes on
// after the answer.
func (m *Mover) Start(ctx context.Context, kind, guestID string, req models.MoveRequest) (models.MoveStarted, error) {
	var out models.MoveStarted
	if !m.quorum() {
		return out, auth.NoQuorum(auth.OutcomeNotWritten, "this node has no quorum: no move starts; nothing was written")
	}
	a, err := m.read(ctx, 0, 0)
	if err != nil {
		return out, auth.NoQuorum(auth.OutcomeNotWritten, "skep-cluster did not answer: no move starts; nothing was written")
	}
	switch {
	case a.FeatureLevel < 2:
		return out, models.MoveRefused(models.ReasonLevel, haapi.LevelText, nil)
	case !a.Current:
		return out, models.MoveRefused(models.ReasonNotCurrent, "this node's copy of the cluster state is not current", nil)
	}
	g, ok := a.Find(guestID)
	if !ok || g.Owner != a.NodeID || g.Kind != kind {
		return out, models.MoveRefused(models.ReasonNotOwner, "this node does not own the guest", nil)
	}
	if g.Busy() {
		return out, models.MoveRefused(models.ReasonMoving, "the guest is moving already, or its activation is pending", nil)
	}
	to := req.To
	if m.o.Resolve != nil {
		if to, err = m.o.Resolve(req.To, a.NodeID); err != nil {
			return out, models.MoveRefused(models.ReasonNotTarget, err.Error(), nil)
		}
	}
	if g.Replication == nil || g.Replication.Target != to {
		return out, models.MoveRefused(models.ReasonNotTarget, "a guest moves only to its replication target: "+NotTargetText, nil)
	}
	if maint, err := m.o.Relay.Peers(a.NodeID, to); maint {
		return out, models.MoveRefused(models.ReasonMaintenance, "this node or the target is in maintenance", nil)
	} else if err != nil {
		return out, models.MoveRefused(models.ReasonTargetUnusable, "the target cannot be used now: "+err.Error(), nil)
	}
	if rr, ok := g.Ready(to); !ok || !rr.Ready || len(rr.MissingBridges) > 0 {
		return out, models.MoveRefused(models.ReasonNotReady, "the target has not said its replica is ready to start", nil)
	}
	r := &run{m: m, kind: kind, guestID: guestID, moveID: m.o.NewID(), from: a.NodeID, to: to, clusterID: a.ClusterID,
		discard: req.DiscardSnapshots, st: step{since: m.o.Now()}}
	r.ctx, r.cancel = context.WithCancel(m.ctx)
	// Whose move takes the slot decides the reason: this node's copy of the
	// state can be behind the guest's own first entry (amendment 11).
	reason, text := models.ReasonMoving, ""
	m.mu.Lock()
	switch {
	case m.run != nil && m.run.guestID == guestID:
		text = "the guest is moving already"
	case m.settling[guestID]:
		text = "the end of the guest's last move is still being finished here"
	case m.run != nil:
		reason, text = models.ReasonBusy, "this node runs a move already; one at a time"
	default:
		m.run = r
	}
	m.mu.Unlock()
	if text != "" {
		r.cancel()
		return out, models.MoveRefused(reason, text, nil)
	}
	release := func() {
		m.mu.Lock()
		if m.run == r {
			m.run = nil
		}
		m.mu.Unlock()
		r.cancel()
	}
	actx := moveCaller(ctx)
	check, err := m.o.Agent.CheckMove(actx, r.req())
	if err != nil {
		release()
		return out, err
	}
	if _, err := m.o.Relay.ActivationCheck(actx, to, guestID, ""); err != nil {
		release()
		return out, err
	}
	tr, err := m.o.Relay.TargetReplica(actx, to, guestID)
	if err != nil {
		release()
		return out, err
	}
	if g.HighlyAvailable() && !tr.HAAllowed {
		release()
		return out, models.MoveRefused(models.ReasonNoWatchdog, "HA is on for the guest, and the target's agent does not accept HA without a "+
			"watchdog: set ha.allow_without_watchdog on it, or turn HA off first", nil)
	}
	mode := ""
	if tr.State == models.ReplicaReady && tr.Base != nil {
		mode, err = m.o.Agent.NextMode(actx, kind, guestID, tr.Base)
		if err != nil {
			release()
			return out, err
		}
	}
	if mode != "increment" {
		release()
		return out, models.MoveRefused(models.ReasonFullCopyNeeded, "the next copy to the target would be a full copy; "+
			"let replication make an increment first", nil)
	}
	r.wasRunning = check.Running
	r.set(models.MoveStepMarking, "marking the guest moving")
	o, said, err := m.writeFirst(ctx, opID(r.moveID, "started"), userActor(ctx),
		haapi.MovingData{GuestID: guestID, MoveID: r.moveID, Phase: clusterstate.MovePhaseStarted, To: to, WasRunning: r.wasRunning})
	if o != applied {
		release()
		if o == refused {
			return out, models.MoveRefused(cmpOr(refusal(err), models.ReasonMoving), "the cluster refused the move: "+err.Error(), nil)
		}
		m.log.Warn("move: not started, the first entry could not be written", "guest_id", guestID, "move_id", r.moveID, "outcome", said, "error", err)
		if said == auth.OutcomeNotWritten {
			return out, auth.NoQuorum(said, "the cluster has no quorum: the move was not started; nothing was written")
		}
		return out, auth.NoQuorum(said, "the cluster did not say whether the move was written. It may still appear; it then aborts by itself, "+
			"and the guest is left running. The guest's move status shows it (GET …/move)")
	}
	m.log.Info("move: started", "guest_id", guestID, "move_id", r.moveID, "to", to, "was_running", r.wasRunning)
	sctx := m.systemCtx(actx)
	if !m.go_(func() { r.drive(sctx) }) {
		release()
		return out, errStopped
	}
	return models.MoveStarted{MoveID: r.moveID, GuestID: guestID, From: a.NodeID, To: to, WasRunning: r.wasRunning,
		MediaDropped: nonNil(check.MediaDropped), SnapshotsDiscarded: check.SnapshotsDiscarded}, nil
}

// errAbort is a step that ends the move before the owner entry (D26).
type errAbort struct {
	detail string
	err    error
}

func (e errAbort) Error() string { return e.detail + ": " + errText(e.err) }

// drive is D23 steps 2 to 9, then the abort when one is due.
func (r *run) drive(ctx context.Context) {
	m := r.m
	defer func() {
		m.mu.Lock()
		if m.run == r {
			m.run = nil
		}
		m.mu.Unlock()
		r.cancel()
	}()
	err := r.forward(r.ctx, ctx)
	if m.ctx.Err() != nil {
		return // skep-api stops: the next start takes the move up (D26)
	}
	var ea errAbort
	switch {
	case err == nil:
		r.changeOwner(ctx)
	case errors.As(err, &ea):
		m.log.Warn("move: aborted", "guest_id", r.guestID, "move_id", r.moveID, "detail", ea.detail, "error", ea.err)
		r.abort(ctx, ea.detail, "skep:move")
	default:
		detail, actor, ok := r.aborted()
		if !ok {
			detail, actor = "failed", haapi.ActorMove
		}
		r.abort(ctx, detail, actor)
	}
}

// forward is D23 steps 2 to 7. rctx ends on an abort; ctx carries the
// caller.
func (r *run) forward(rctx, ctx context.Context) error {
	m := r.m
	ctx = withCancel(ctx, rctx)
	// 2: this node's state shows the move.
	if _, err := r.stalled(ctx, func(c context.Context) error {
		_, err := m.await(c, func(a haapi.Answer) bool {
			g, ok := a.Find(r.guestID)
			return ok && g.Moving != nil && g.Moving.MoveID == r.moveID
		})
		return err
	}); err != nil {
		return r.why("marking", err)
	}
	// 3: the leave row.
	r.set(models.MoveStepMarking, "the agent marks the guest leaving")
	if err := r.task(ctx, func(c context.Context) (models.Task, error) {
		return m.o.Agent.SubmitMove(c, models.TaskGuestLeave, r.req())
	}); err != nil {
		return r.why("leave_refused", err)
	}
	// 4: a copy while it runs.
	if r.wasRunning {
		r.set(models.MoveStepCopying, "copying the guest while it runs")
		if _, err := r.copy(ctx, false); err != nil {
			return r.why("copy_failed", err)
		}
	}
	// 5: the stop, then a VM's force-stop; then it must be stopped.
	r.set(models.MoveStepStopping, "stopping the guest")
	if err := r.stop(ctx); err != nil {
		return r.why("stop_failed", err)
	}
	// 6: the last copy, an increment.
	r.set(models.MoveStepLastCopy, "copying the stopped guest a last time")
	res, err := r.copy(ctx, true)
	if err != nil {
		return r.why("copy_failed", err)
	}
	if res.Mode != "increment" {
		return errAbort{"full_copy", errors.New("the last copy was not an increment")}
	}
	r.mu.Lock()
	r.base = res.Base
	r.mu.Unlock()
	// 7: the target's base is the last copy's, and it can activate it.
	r.set(models.MoveStepConfirming, "asking the target to confirm its copy")
	tr, err := m.o.Relay.TargetReplica(ctx, r.to, r.guestID)
	if err != nil {
		return r.why("confirm_failed", err)
	}
	if tr.State != models.ReplicaReady || tr.Base == nil || !tr.Base.Same(res.Base) {
		return errAbort{"base_mismatch", errors.New("the target's replica is not the last copy")}
	}
	if _, err := m.o.Relay.ActivationCheck(ctx, r.to, r.guestID, res.Base.Snapshot); err != nil {
		return r.why("activation_refused", err)
	}
	return nil
}

// why turns a step's error into the abort it causes, or the operator's.
func (r *run) why(detail string, err error) error {
	if d, _, ok := r.aborted(); ok {
		return errAbort{d, err}
	}
	if errors.Is(err, errStalled) {
		return errAbort{"stalled", err}
	}
	if r.m.ctx.Err() != nil {
		return errStopped
	}
	return errAbort{detail, err}
}

// stalled runs fn, ending it when it takes StallAfter (D26); without
// quorum it is run again, never ended for it.
func (r *run) stalled(ctx context.Context, fn func(context.Context) error) (bool, error) {
	for {
		c, cancel := context.WithTimeout(ctx, r.m.o.StallAfter)
		err := fn(c)
		cancel()
		if err != nil && ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			if !r.m.quorum() {
				r.say("waiting for quorum")
				continue
			}
			return true, errStalled
		}
		return false, err
	}
}

// task submits a task and waits for it; a refusal for want of quorum is
// asked again (D26: without quorum nothing aborts).
func (r *run) task(ctx context.Context, submit func(context.Context) (models.Task, error)) error {
	_, err := r.taskDetail(ctx, submit)
	return err
}

func (r *run) taskDetail(ctx context.Context, submit func(context.Context) (models.Task, error)) (models.TaskDetail, error) {
	for {
		t, err := submit(ctx)
		if noQuorum(err) {
			r.say("waiting for quorum")
			if err := sleep(ctx, min(r.m.o.RetryEvery, 5*time.Second)); err != nil {
				return models.TaskDetail{}, err
			}
			continue
		}
		if err != nil {
			return models.TaskDetail{}, err
		}
		return r.m.waitTask(ctx, t.ID)
	}
}

func (r *run) copy(ctx context.Context, last bool) (models.ReplicateResult, error) {
	var res models.ReplicateResult
	d, err := r.taskDetail(ctx, func(c context.Context) (models.Task, error) {
		return r.m.o.Relay.RunMove(c, r.kind, r.guestID, r.moveID, last)
	})
	if err != nil {
		return res, err
	}
	return res, result(d, &res)
}

// stopAgain is how often one move asks a VM again to shut down after the
// agent's restart interrupted the stop (amendment 10, section 5).
const stopAgain = 3

// stop is D23 step 5: the guest must be in state stopped, and nothing else
// counts (amendment 10). A stop already under way is waited for; then the
// guest is stopped, and a VM that does not stop is forced off. A VM's
// shutdown outlives the agent: a stop that the agent's restart interrupted
// is asked again with its full time, not followed by the force-stop. A
// graceful stop the agent does not take now is asked again until the step's
// time is over; the force-stop follows only one that it accepted (amendment
// 11).
func (r *run) stop(ctx context.Context) error {
	m := r.m
	until := m.o.Now().Add(m.o.StallAfter)
	ways := []bool{false}
	if r.kind == "vm" {
		ways = append(ways, true)
	}
	var last error
	again, accepted := 0, false
next:
	for _, force := range ways {
		for !force || accepted {
			// An agent that does not answer the read is asked again as well.
			stopped, err := r.stopped(ctx)
			if _, _, passes := passing(err); stopped || (err != nil && (force || !passes)) {
				return err
			}
			if force {
				r.say("the guest did not shut down in time; forcing it off")
			}
			var d models.TaskDetail
			taken := false
			d, last = r.taskDetail(ctx, func(c context.Context) (models.Task, error) {
				t, err := m.o.Agent.Stop(c, r.kind, r.guestID, force)
				taken = err == nil
				return t, err
			})
			accepted = accepted || taken
			if ctx.Err() != nil || r.ctx.Err() != nil { // ctx ends a little after r.ctx (withCancel)
				return context.Canceled
			}
			if r.kind == "vm" && !force && d.Status == models.TaskInterrupted && again < stopAgain && m.o.Now().Before(until) {
				again++
				r.say("the agent restarted while the guest was shutting down; asking the guest again")
				continue
			}
			why, busy, passes := passing(last)
			switch {
			case busy != "":
				r.say("waiting for the guest's task to end")
			case taken || force || !passes || (accepted && m.o.Now().After(until)):
				continue next
			case m.o.Now().After(until):
				return fmt.Errorf("%w: %s", errStalled, why)
			default:
				r.say("waiting to stop the guest: " + why)
			}
			if err := m.pause(ctx, busy, until); err != nil {
				return err
			}
		}
	}
	// A guest that has just stopped is refused a stop as not running before
	// its state says stopped: the agent looks at a VM every watch_interval
	// (a minute at most), and a jail's stop clears up first.
	record := m.o.Now().Add(min(m.o.StallAfter, 90*time.Second))
	for {
		if stopped, err := r.stopped(ctx); err != nil || stopped {
			return err
		}
		var me *models.Error
		if !errors.As(last, &me) || (me.Code != models.CodeVMNotRunning && me.Code != models.CodeContainerNotRunning) || m.o.Now().After(record) {
			break
		}
		if err := sleep(ctx, min(m.o.RetryEvery, 2*time.Second)); err != nil {
			return err
		}
	}
	if last == nil {
		last = errors.New("the guest is not stopped after its stop")
	}
	return last
}

func (r *run) stopped(ctx context.Context) (bool, error) {
	_, state, err := r.m.o.Agent.Guest(ctx, r.kind, r.guestID)
	return err == nil && state == stateStopped, err
}

// changeOwner is D23 step 8: guest.owner, repeated with the same op ID
// until the state shows the new owner, the move over, or the entry
// refused; then step 9, or the rest of the abort. An abort accepted before
// the entry is sent is kept: nothing is written and the move aborts
// (review fix F7).
func (r *run) changeOwner(ctx context.Context) {
	m := r.m
	r.mu.Lock()
	detail, actor := r.abortDetail, r.abortActor
	r.ownerSent = detail == ""
	base := r.base
	r.mu.Unlock()
	if detail != "" {
		r.abort(ctx, detail, actor)
		return
	}
	r.set(models.MoveStepChangingOwner, "changing the guest's owner")
	data := haapi.OwnerData{GuestID: r.guestID, To: r.to, Reason: clusterstate.OwnerReasonMove, MoveID: r.moveID, Base: base.Snapshot}
	sent := false // the entry is known to have applied
	for {
		out, err := m.write(ctx, clusterstate.TypeGuestOwner, opID(r.moveID, "owner"), haapi.ActorMove, data)
		a, ok := m.current(ctx)
		g, found := a.Find(r.guestID)
		sent = sent || out == applied
		switch {
		case ok && found && g.Owner == r.to, ok && !found && sent:
			// Not listed: the new owner has deleted the guest or replicates
			// it elsewhere by now (review fix F9).
			r.toReplica(ctx, base.Snapshot)
			return
		case ok && moved(a, r.guestID, r.moveID, r.from):
			// An abort won (D25): the rest of it.
			r.abortRest(ctx)
			return
		case out == refused && ok:
			m.log.Warn("move: the owner entry was refused; the move aborts", "guest_id", r.guestID, "move_id", r.moveID, "error", err)
			r.abort(ctx, "owner_refused", haapi.ActorMove)
			return
		}
		if out == unknown {
			r.say("skep-cluster did not say whether the owner changed; asking again")
		}
		if err := sleep(ctx, min(m.o.RetryEvery, 2*time.Second)); err != nil {
			return
		}
	}
}

// errNoBase is a conversion whose base no one knows yet.
var errNoBase = errors.New("the base of the move's last copy is not known yet")

// rowBase is the base of the agent's row of the move, and whether the
// agent holds one.
func (m *Mover) rowBase(ctx context.Context, guestID, moveID string) (string, bool, error) {
	rows, err := m.o.Agent.MoveRows(moveCaller(ctx))
	if err != nil {
		return "", false, err
	}
	for _, r := range rows {
		if r.GuestID == guestID && r.MoveID == moveID {
			return r.Base, true, nil
		}
	}
	return "", false, nil
}

// toReplica is D23 step 9: the old copy becomes the new replica, tried
// again until it is done (it never gives up).
func (r *run) toReplica(ctx context.Context, base string) {
	r.set(models.MoveStepConverting, "turning this node's copy into the replica")
	r.m.convert(ctx, r.kind, r.guestID, r.moveID, r.clusterID, base, r.say)
}

// convert submits guest.to_replica until it succeeds.
func (m *Mover) convert(ctx context.Context, kind, guestID, moveID, clusterID, base string, say func(string)) {
	req := models.GuestMoveRequest{Kind: kind, GuestID: guestID, MoveID: moveID, ClusterID: clusterID, Base: base}
	for {
		if req.Base == "" {
			// A move taken up after a restart, whose activation is no
			// longer pending, knows no base: the agent's leave row of the
			// move holds its last copy's. No row: nothing is left to
			// convert.
			b, found, err := m.rowBase(ctx, guestID, moveID)
			if err == nil && !found {
				m.setProblem(guestID, "")
				return
			}
			req.Base = b
		}
		var t models.Task
		err := errNoBase
		if req.Base != "" {
			t, err = m.o.Agent.SubmitMove(ctx, models.TaskGuestToReplica, req)
		}
		if err == nil {
			_, err = m.waitTask(ctx, t.ID)
		}
		if err == nil {
			m.setProblem(guestID, "")
			m.log.Info("move: the old copy is the replica now", "guest_id", guestID, "move_id", moveID)
			return
		}
		if ctx.Err() != nil {
			return
		}
		if clusterUnknown(err) {
			m.setProblem(guestID, "the old copy of a moved guest is not a replica yet: "+waitingForCluster)
			say(waitingForCluster)
			if m.pause(ctx, "", time.Time{}) != nil {
				return
			}
			continue
		}
		if judgedWrongly(err, models.ReasonStillOwner) {
			m.judgeAgain(guestID, moveID, err)
			return
		}
		m.setProblem(guestID, "the old copy of a moved guest could not be turned into its replica: "+errText(err))
		say("turning the old copy into the replica failed; trying again: " + errText(err))
		if sleep(ctx, m.o.RetryEvery) != nil {
			return
		}
	}
}

// abort is D25: the entry, the wait for the state, the cancel, the start.
func (r *run) abort(ctx context.Context, detail, actor string) {
	m := r.m
	r.set(models.MoveStepAborting, "aborting the move")
	for {
		out, err := m.writeUntil(ctx, r.say, clusterstate.TypeGuestMoving, opID(r.moveID, "aborted"), actor,
			endedData(r.guestID, r.moveID, clusterstate.MoveAborted, detail))
		if ctx.Err() != nil {
			return
		}
		a, ok := m.current(ctx)
		g, found := a.Find(r.guestID)
		switch {
		case ok && found && g.Owner == r.to && g.Owner != r.from:
			// The abort lost: the owner changed (D25). Go on at step 9.
			base := r.base.Snapshot
			if g.Activation != nil {
				base = g.Activation.Base
			}
			r.toReplica(ctx, base)
			return
		case ok && moved(a, r.guestID, r.moveID, r.from):
			r.abortRest(ctx)
			return
		case ok && !found:
			// Neither the owner nor the target any more: the move is over.
			// The agent's leave row, if any, is D27's (review fix F9).
			m.log.Info("move: the guest is no longer this node's; the abort ends", "guest_id", r.guestID, "move_id", r.moveID)
			return
		case out == applied:
			// Applied, not yet in this node's state: wait for it.
			if _, err := m.await(ctx, func(a haapi.Answer) bool {
				g, found := a.Find(r.guestID)
				return !found || moved(a, r.guestID, r.moveID, r.from) || g.Owner == r.to
			}); err != nil {
				return
			}
			continue
		}
		m.log.Warn("move: the abort entry was refused; reading the state again", "guest_id", r.guestID, "error", err)
		if sleep(ctx, min(m.o.RetryEvery, 5*time.Second)) != nil {
			return
		}
	}
}

// abortRest is D25 steps 3 and 4, once the state shows the move over and
// this node the owner.
func (r *run) abortRest(ctx context.Context) {
	r.set(models.MoveStepAborting, "giving the guest back")
	r.m.giveBack(ctx, r.kind, r.guestID, r.moveID, r.clusterID, r.wasRunning, r.say)
}

// giveBack cancels the leave row and starts the guest when the cancel says
// that it ran before and is stopped, or is stopping (D25 steps 3 and 4,
// D27). A cancel the guest's stop refuses is asked again when that has
// ended (review fix F6).
func (m *Mover) giveBack(ctx context.Context, kind, guestID, moveID, clusterID string, wasRunning bool, say func(string)) {
	req := models.GuestMoveRequest{Kind: kind, GuestID: guestID, MoveID: moveID, ClusterID: clusterID}
	var res models.GuestMoveResult
	for {
		t, err := m.o.Agent.SubmitMove(ctx, models.TaskGuestLeaveCancel, req)
		if err == nil {
			var d models.TaskDetail
			if d, err = m.waitTask(ctx, t.ID); err == nil {
				err = result(d, &res)
			}
		}
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return
		}
		if _, busy, _ := passing(err); busy != "" {
			say("waiting for the guest's task to end")
			if m.pause(ctx, busy, time.Time{}) != nil {
				return
			}
			continue
		}
		if clusterUnknown(err) {
			m.setProblem(guestID, "an aborted move's guest is not given back yet: "+waitingForCluster)
			say(waitingForCluster)
			if m.pause(ctx, "", time.Time{}) != nil {
				return
			}
			continue
		}
		if judgedWrongly(err, models.ReasonMoveOpen) {
			m.judgeAgain(guestID, moveID, err)
			return
		}
		m.setProblem(guestID, "an aborted move's leave row could not be cancelled: "+errText(err))
		say("cancelling the leave failed; trying again")
		if sleep(ctx, m.o.RetryEvery) != nil {
			return
		}
	}
	m.setProblem(guestID, "")
	// No row was left: an earlier cancel, whose answer was lost, says it.
	if res.StartDue || (!res.Changed && wasRunning && m.waitOwed(ctx, kind, guestID, moveID, wasRunning)) {
		m.startAgain(ctx, kind, guestID, moveID, wasRunning, res.Stopping || !res.StartDue, say)
	}
}

// judgedWrongly says that the agent saw in a confirmed state that what it
// was asked is wrong: this node judged from an older state, as after a
// restart of skep-cluster (amendment 12). Asking the same again cannot
// help.
func judgedWrongly(err error, reason string) bool {
	var me *models.Error
	return errors.As(err, &me) && me.Code == models.CodeMoveRefused && me.Details["reason"] == reason
}

// judgeAgain leaves the agent's leave row to the next look at the rows
// (D27), which judges it from the state as it is then.
func (m *Mover) judgeAgain(guestID, moveID string, err error) {
	m.setProblem(guestID, "")
	m.log.Warn("move: the agent sees another state of the cluster; the leave row is judged again", "guest_id", guestID, "move_id", moveID, "error", err)
}

// withCancel is ctx's values, ended also when stop ends.
func withCancel(ctx, stop context.Context) context.Context {
	c, cancel := context.WithCancel(ctx)
	context.AfterFunc(stop, cancel)
	return c
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	var me *models.Error
	if errors.As(err, &me) {
		return me.Message
	}
	return err.Error()
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
