package replrelay

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/pkg/models"
)

var t0 = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

// clock is a clock the test moves.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time  { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) set(t time.Time) { c.mu.Lock(); c.t = t; c.mu.Unlock() }

// simRun is one guest.replicate the fake agent holds.
type simRun struct {
	id, guest  string
	start, end time.Time
	status     models.TaskStatus
	reason     string
}

// simRuns is the fake agent's task store, read by its status read as the
// agent reads its own (D1).
type simRuns struct {
	mu   sync.Mutex
	runs []*simRun
	n    int
}

func (s *simRuns) add(guest string, at time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.n++
	id := fmt.Sprintf("t-%d", s.n)
	s.runs = append(s.runs, &simRun{id: id, guest: guest, start: at, status: models.TaskRunning})
	return id
}

// end ends the guest's unfinished run.
func (s *simRuns) end(guest string, at time.Time, st models.TaskStatus, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.runs {
		if r.guest == guest && r.status == models.TaskRunning {
			r.end, r.status, r.reason = at, st, reason
		}
	}
}

func (s *simRuns) status(req models.ReplicateRequest) (models.ReplicationStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := models.ReplicationStatus{GuestID: req.GuestID, Snapshots: []string{}, NextMode: "full"}
	for i := len(s.runs) - 1; i >= 0; i-- {
		r := s.runs[i]
		if r.guest != req.GuestID {
			continue
		}
		start, end := r.start, r.end
		if r.status == models.TaskRunning {
			out.RunningTaskID = r.id
			continue
		}
		if out.Last == nil {
			out.Last = &models.ReplicationRun{TaskID: r.id, Status: r.status, StartedAt: &start, FinishedAt: &end, Reason: r.reason}
		}
		if r.status == models.TaskSucceeded {
			out.LastAccepted = &models.ReplicationAccepted{TaskID: r.id, StartedAt: &start, FinishedAt: &end, Mode: "increment"}
			out.NextMode = "increment"
			break
		}
		if r.status == models.TaskFailed {
			out.FailuresInARow++
		}
	}
	return out, nil
}

// schedRig is ownerRig (smith owns guestA, replicated to star) with the
// scheduler's clock and, unless real is set, a launch that submits to the
// fake task store and keeps the guest's slot until the test ends the run.
type schedRig struct {
	*rig
	t        *testing.T
	clk      *clock
	sim      *simRuns
	mu       sync.Mutex
	launches []string // "guest@seconds actor"
}

func newSchedRig(t *testing.T, interval int64, fakeLaunch bool) *schedRig {
	r := ownerRig(t)
	r.ha.ans.Guests[0].Replication.IntervalS = interval
	s := &schedRig{rig: r, t: t, clk: &clock{t: t0}, sim: &simRuns{}}
	// Runs the test left reserved give their slots back before Stop waits
	// for them (cleanups run last first).
	t.Cleanup(func() {
		s.svc.waitScheduled()
		s.svc.mu.Lock()
		var left []string
		for id := range s.svc.runs {
			left = append(left, id)
		}
		s.svc.mu.Unlock()
		for _, id := range left {
			s.svc.release(id)
		}
	})
	r.svc.now = s.clk.now
	r.agent.statusFn = s.sim.status
	if fakeLaunch {
		r.svc.launchFn = func(ctx context.Context, kind, id string) (models.Task, error) {
			c, _ := agentproto.CallerFrom(ctx)
			s.mu.Lock()
			s.launches = append(s.launches, fmt.Sprintf("%s@%d %s", id[:1], int(s.clk.now().Sub(t0)/time.Second), c.ActorName))
			s.mu.Unlock()
			return models.Task{ID: s.sim.add(id, s.clk.now())}, nil
		}
	}
	return s
}

// at moves the clock to t0 + sec seconds and makes one pass.
func (s *schedRig) at(sec int) {
	s.clk.set(t0.Add(time.Duration(sec) * time.Second))
	s.ha.mu.Lock()
	a := s.ha.ans
	s.ha.mu.Unlock()
	s.svc.Pass(context.Background(), a)
	s.svc.waitScheduled()
}

// finish ends the guest's run at t0 + sec and gives its slot back.
func (s *schedRig) finish(guest string, sec int, st models.TaskStatus, reason string) {
	s.sim.end(guest, t0.Add(time.Duration(sec)*time.Second), st, reason)
	s.svc.release(guest)
}

func (s *schedRig) took() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	l := s.launches
	s.launches = nil
	return l
}

func (s *schedRig) want(step string, want ...string) {
	s.t.Helper()
	if got := s.took(); !slices.Equal(got, want) {
		s.t.Fatalf("%s: started %v, want %v", step, got, want)
	}
}

// V1 (D4): copies at the interval; a run that outlasts its interval is not
// doubled; a user's run moves the schedule; the tries after failures come
// at 60, 120, 240 s and never later than the interval; a success ends the
// doubling.
func TestScheduleTimes(t *testing.T) {
	s := newSchedRig(t, 60, true)
	// A run before t0, so that the first run is due at 0 by D4 (a guest
	// with no finished run waits FirstAfter: TestScheduleFirstCopyWaits).
	s.accepted(-60)
	s.at(0)
	s.want("the interval after the last run", "a@0 skep:replication")
	s.finish(guestA, 5, models.TaskSucceeded, "")
	s.at(10)
	s.at(59)
	s.want("before the interval")
	s.at(60)
	s.want("at the interval", "a@60 skep:replication")
	// This run outlasts two intervals: nothing is doubled meanwhile.
	s.at(120)
	s.at(150)
	s.want("while it runs")
	s.finish(guestA, 170, models.TaskSucceeded, "")
	s.at(171)
	s.want("after its end, before the next point")
	s.at(180)
	s.want("at the first point after its end", "a@180 skep:replication")
	s.finish(guestA, 182, models.TaskSucceeded, "")
	// A user's run at 200 takes the slot and moves the schedule.
	if err := s.svc.reserve(guestA); err != nil {
		t.Fatal(err)
	}
	s.sim.add(guestA, t0.Add(200*time.Second))
	s.at(240)
	s.want("the user's run is going")
	s.finish(guestA, 205, models.TaskSucceeded, "")
	s.at(241)
	s.want("before the interval after the user's run")
	s.at(260)
	s.want("the interval after the user's run", "a@260 skep:replication")

	// Failures, with an interval of 300 s: 60, 120, 240, then 300.
	s.ha.ans.Guests[0].Replication.IntervalS = 300
	s.finish(guestA, 270, models.TaskFailed, models.ReasonStreamEnded)
	s.at(271)
	s.at(329)
	s.want("before 60 s")
	s.at(330)
	s.want("60 s after the failure", "a@330 skep:replication")
	s.finish(guestA, 331, models.TaskFailed, models.ReasonStreamEnded)
	s.at(450)
	s.want("before 120 s")
	s.at(451)
	s.want("120 s after the second failure", "a@451 skep:replication")
	s.finish(guestA, 452, models.TaskFailed, models.ReasonStreamEnded)
	s.at(691)
	s.want("before 240 s")
	s.at(692)
	s.want("240 s after the third", "a@692 skep:replication")
	s.finish(guestA, 693, models.TaskFailed, models.ReasonStreamEnded)
	s.at(992)
	s.want("never later than the interval: before it")
	s.at(993)
	s.want("the interval after the fourth", "a@993 skep:replication")
	s.finish(guestA, 1000, models.TaskSucceeded, "")
	s.at(1001)
	s.at(1292)
	s.want("a success ends the doubling: before the interval")
	s.at(1293)
	s.want("the interval after the success's start", "a@1293 skep:replication")
	s.finish(guestA, 1294, models.TaskSucceeded, "")
}

// V3 (D6): with two runs going a third due guest waits and is not
// started; the one due longest starts first; a user's run and the
// scheduler's share the guest's slot.
func TestScheduleTwoAtOnce(t *testing.T) {
	s := newSchedRig(t, 60, true)
	const guestB, guestC = "bbbbbbbb-1111-4222-8333-444444444444", "cccccccc-1111-4222-8333-444444444444"
	s.ha.ans.Guests = append(s.ha.ans.Guests,
		haapi.Guest{ID: guestB, Kind: "container", Name: "web2", Owner: smith, Replication: &clusterstate.Replication{Target: star, IntervalS: 60}},
		haapi.Guest{ID: guestC, Kind: "container", Name: "web3", Owner: smith, Replication: &clusterstate.Replication{Target: star, IntervalS: 60}})
	// Last runs: C started at -100 (due longest), A at -70, B at -50.
	for _, g := range []struct {
		id  string
		sec int
	}{{guestC, -100}, {guestA, -70}, {guestB, -50}} {
		s.sim.add(g.id, t0.Add(time.Duration(g.sec)*time.Second))
		s.sim.end(g.id, t0.Add(time.Duration(g.sec+1)*time.Second), models.TaskSucceeded, "")
	}
	// A user's run of another guest holds one slot: one starts, the one
	// due longest.
	const other = "dddddddd-1111-4222-8333-444444444444"
	if err := s.svc.reserve(other); err != nil {
		t.Fatal(err)
	}
	s.at(0)
	s.want("one slot free: the one due longest first", "c@0 skep:replication")
	s.svc.release(other)
	s.at(1)
	s.want("the next due", "a@1 skep:replication")
	s.at(5)
	s.want("two going: the third waits")
	s.finish(guestC, 6, models.TaskSucceeded, "")
	s.at(9)
	s.want("a slot is free, but B is due at 10")
	s.at(10)
	s.want("a slot is free", "b@10 skep:replication")
	s.finish(guestA, 8, models.TaskSucceeded, "")
	s.finish(guestB, 9, models.TaskSucceeded, "")
	// The scheduler holds C's slot: a user's run of C is refused busy and
	// submits nothing.
	s.at(60)
	s.want("C is due", "c@60 skep:replication")
	s.agent.take()
	if _, err := s.svc.Run(asUser(context.Background()), "container", guestC); reasonOf(err) != models.ReasonBusy {
		t.Fatalf("a user's run beside the scheduler's: %v", err)
	}
	if calls := s.agent.take(); slices.Contains(calls, "Replicate") {
		t.Fatalf("the agent was asked: %v", calls)
	}
	s.finish(guestC, 61, models.TaskSucceeded, "")
	// A user's run holds A's slot when A is due: the scheduler does not
	// start A.
	if err := s.svc.reserve(guestA); err != nil {
		t.Fatal(err)
	}
	s.at(61)
	s.want("A's slot is the user's")
	s.svc.release(guestA)
}

// V4 (D8): after a restart no copy runs before it is due; an unfinished
// task this process did not start is neither cancelled nor doubled, and
// is shown as the run going.
func TestScheduleAfterRestart(t *testing.T) {
	s := newSchedRig(t, 60, true)
	s.sim.add(guestA, t0.Add(-30*time.Second))
	s.sim.end(guestA, t0.Add(-25*time.Second), models.TaskSucceeded, "")
	s.at(0)
	s.at(29)
	s.want("not due before the interval after the last run")
	s.at(30)
	s.want("due", "a@30 skep:replication")
	s.finish(guestA, 31, models.TaskSucceeded, "")

	// A new skep-api while the agent's task of guestA still runs.
	r := newSchedRig(t, 60, true)
	r.sim.add(guestA, t0.Add(-200*time.Second))
	r.sim.end(guestA, t0.Add(-190*time.Second), models.TaskSucceeded, "")
	found := r.sim.add(guestA, t0.Add(-10*time.Second))
	r.at(0)
	r.at(60)
	r.at(120)
	r.want("a run found is not doubled")
	v, err := r.svc.Get(asUser(context.Background()), "container", guestA)
	if err != nil || v.RunTaskID != found || v.Schedule == nil || v.Schedule.NextRunAt != nil {
		t.Fatalf("the run found is not shown: %+v %v", v, err)
	}
	if calls := r.agent.take(); slices.Contains(calls, "CancelTask") {
		t.Fatalf("the run found was cancelled: %v", calls)
	}
	// It ends: the guest is read again; its start (-10) moves the schedule.
	r.sim.end(guestA, t0.Add(121*time.Second), models.TaskFailed, models.ReasonStreamEnded)
	r.agent.mu.Lock()
	r.agent.status = models.TaskFailed
	r.agent.mu.Unlock()
	r.at(122)
	r.want("60 s after the failure, not before")
	r.at(181)
	r.want("60 s after the failure", "a@181 skep:replication")
	r.finish(guestA, 182, models.TaskSucceeded, "")
}

// V2 (D2): on an answer that is not current, below level 2, or without
// quorum, a pass makes no agent call and no node call.
func TestSchedulePassDoesNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(s *schedRig)
		why  string
	}{
		{"not current", func(s *schedRig) { s.ha.ans.Current = false }, WaitNotCurrent},
		{"level 1", func(s *schedRig) { s.ha.ans.FeatureLevel = 1 }, WaitLevel},
		{"no quorum", func(s *schedRig) { s.setQuorum(false) }, WaitNoQuorum},
	} {
		s := newSchedRig(t, 60, false)
		s.svc.RememberClear("container", guestA)
		c.set(s)
		s.at(0)
		s.at(120)
		if calls := s.agent.take(); len(calls) != 0 {
			t.Errorf("%s: the agent was called: %v", c.name, calls)
		}
		if len(s.nodes.sent) != 0 {
			t.Errorf("%s: a node was called: %v", c.name, s.nodes.sent)
		}
		if s.svc.skip != c.why {
			t.Errorf("%s: skip %q", c.name, s.svc.skip)
		}
	}
}

// waits makes one pass with the real launch and returns what the plan
// says of guestA, whether a run was tried (the check reads ha-read; a
// pass alone does not) and whether the agent was asked to replicate.
func (s *schedRig) waits(sec int) (string, int, bool, bool) {
	s.ha.mu.Lock()
	before := s.ha.reads
	s.ha.mu.Unlock()
	s.at(sec)
	calls := s.agent.take()
	s.ha.mu.Lock()
	tried := s.ha.reads > before
	s.ha.mu.Unlock()
	s.svc.mu.Lock()
	defer s.svc.mu.Unlock()
	p := s.svc.plan[guestA]
	if p == nil {
		return "dropped", 0, tried, slices.Contains(calls, "Replicate")
	}
	return p.waiting, p.fails(), tried, slices.Contains(calls, "Replicate")
}

// V5 (D7, D9): each waiting reason submits nothing and is not counted as a
// failure; the agent's drain and the target's busy are tried again after
// 60 s; a cancelled run is not a failure; a guest gone from the answer
// gets no call at all afterwards.
func TestScheduleWaiting(t *testing.T) {
	for _, c := range []struct {
		name   string
		set    func(s *schedRig)
		why    string
		again  int
		submit bool
	}{
		{"maintenance here", func(s *schedRig) { s.nodes.ans.Peers[0].Maintenance = true }, WaitMaintenance, 15, false},
		{"maintenance there", func(s *schedRig) { s.nodes.ans.Peers[2].Maintenance = true }, WaitMaintenance, 15, false},
		{"target unusable", func(s *schedRig) { s.nodes.ans.Peers[2].APIPin = "" }, WaitTargetUnusable, 15, false},
		{"target unreachable", func(s *schedRig) {
			s.nodes.forward = func(forward.NodeRequest) forward.Result {
				return forward.Result{Err: forward.Unreachable(peer(star, "star"), "connection refused")}
			}
		}, WaitTargetUnusable, 15, false},
		{"target busy", func(s *schedRig) {
			s.nodes.forward = func(forward.NodeRequest) forward.Result {
				return answer(409, models.ErrorResponse{Error: models.ErrorBody{Code: models.CodeReplicationRefused, Message: "busy",
					Details: map[string]any{"reason": models.ReasonBusy}}})
			}
		}, WaitBusy, 60, false},
		{"agent draining", func(s *schedRig) {
			s.agent.err = &models.Error{Code: models.CodeNodeDraining, Message: "maintenance", Details: map[string]any{"reason": "maintenance"}}
		}, WaitDraining, 60, true},
	} {
		s := newSchedRig(t, 60, false)
		s.accepted(-60) // due at 0 by D4
		c.set(s)
		why, fails, tried, submitted := s.waits(0)
		if why != c.why || fails != 0 || !tried || submitted != c.submit {
			t.Errorf("%s: waiting %q, failures %d, tried %v, submitted %v", c.name, why, fails, tried, submitted)
			continue
		}
		if c.name == "maintenance here" && len(s.nodes.sent) != 0 {
			t.Errorf("%s: a node was asked: %v", c.name, s.nodes.sent)
		}
		if _, _, tried, _ := s.waits(c.again - 1); tried {
			t.Errorf("%s: tried again before %d s", c.name, c.again)
		}
		if why, fails, tried, _ := s.waits(c.again); why != c.why || fails != 0 || !tried {
			t.Errorf("%s: at %d s: %q, failures %d, tried %v", c.name, c.again, why, fails, tried)
		}
	}

	// A cancelled run is not a failure: the next is due an interval after
	// its start.
	s := newSchedRig(t, 60, true)
	s.accepted(-60)
	s.at(0)
	s.want("first", "a@0 skep:replication")
	s.finish(guestA, 3, models.TaskCancelled, "")
	s.at(4)
	s.svc.mu.Lock()
	fails := s.svc.plan[guestA].fails()
	s.svc.mu.Unlock()
	s.at(59)
	s.want("a cancel is no failure: not at 60 s after it")
	s.at(60)
	s.want("at the interval", "a@60 skep:replication")
	if fails != 0 {
		t.Fatalf("a cancel counted as %d failures", fails)
	}
	s.finish(guestA, 61, models.TaskSucceeded, "")

	// A guest gone from the answer: no call at all afterwards.
	s.ha.ans.Guests = nil
	s.agent.take()
	s.at(200)
	s.at(400)
	if calls := s.agent.take(); len(calls) != 0 {
		t.Fatalf("calls for a guest gone: %v", calls)
	}
	s.want("gone")

	// A run refused not_owner (a delete within the answer's lifetime) is
	// dropped.
	r := newSchedRig(t, 60, false)
	r.accepted(-60)
	r.agent.err = models.ReplicationRefused(models.ReasonNotFound, "gone", nil)
	if why, _, _, _ := r.waits(0); why != "dropped" {
		t.Fatalf("not found: %q", why)
	}
}

// V9 (D10): a refused clear is submitted again until accepted, and
// dropped when the guest has a setting again or is no longer held; off
// for a guest without a setting submits a clear when replication
// snapshots are held and nothing when none are.
func TestClearAgain(t *testing.T) {
	ctx := asUser(context.Background())
	s := newSchedRig(t, 60, true)
	s.ha.ans.Guests[0].Replication = nil
	s.agent.clearErr = &models.Error{Code: "internal", Message: "no"}
	res, err := s.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{})
	if err != nil || res.Outcome != OutcomeUnchanged || res.TaskID != "" {
		t.Fatalf("off without a setting or snapshots: %+v %v", res, err)
	}
	if calls := s.agent.take(); slices.Contains(calls, "ClearReplication") {
		t.Fatalf("a clear without snapshots: %v", calls)
	}
	s.agent.statusFn = func(req models.ReplicateRequest) (models.ReplicationStatus, error) {
		return models.ReplicationStatus{GuestID: req.GuestID, Snapshots: []string{"skep-repl-4"}, NextMode: "full"}, nil
	}
	res, err = s.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{})
	if err != nil || res.Outcome != OutcomeUnchanged || res.ClearRefused == nil {
		t.Fatalf("off with snapshots, clear refused: %+v %v", res, err)
	}
	s.agent.take()
	s.at(59)
	if calls := s.agent.take(); slices.Contains(calls, "ClearReplication") {
		t.Fatalf("submitted again before 60 s: %v", calls)
	}
	s.at(61)
	if calls := s.agent.take(); !slices.Contains(calls, "ClearReplication") {
		t.Fatalf("not submitted again at 60 s: %v", calls)
	}
	s.agent.mu.Lock()
	s.agent.clearErr = nil
	s.agent.mu.Unlock()
	s.at(122)
	s.at(200)
	if calls := s.agent.take(); strings.Count(strings.Join(calls, ","), "ClearReplication") != 1 {
		t.Fatalf("accepted once, then dropped: %v", calls)
	}
	if res, _ := s.svc.Set(ctx, "container", guestA, models.ReplicationSetRequest{}); res.TaskID != "clear-1" || res.Outcome != OutcomeUnchanged {
		t.Fatalf("off with snapshots: %+v", res)
	}

	// Dropped when the guest has a setting again, and when this node no
	// longer holds it.
	for _, c := range []struct {
		name string
		set  func(a *haapi.Answer)
	}{
		{"a setting again", func(a *haapi.Answer) {
			a.Guests[0].Replication = &clusterstate.Replication{Target: star, IntervalS: 60}
		}},
		{"not held", func(a *haapi.Answer) { a.Guests[0].Owner = lang }},
		{"gone", func(a *haapi.Answer) { a.Guests = nil }},
	} {
		r := newSchedRig(t, 60, true)
		r.ha.ans.Guests[0].Replication = nil
		r.svc.RememberClear("container", guestA)
		c.set(&r.ha.ans)
		r.at(100)
		if calls := r.agent.take(); slices.Contains(calls, "ClearReplication") {
			t.Errorf("%s: submitted: %v", c.name, calls)
		}
		if len(r.svc.clears) != 0 {
			t.Errorf("%s: kept", c.name)
		}
	}
}

// D30 (step 9a-3c): the agent's gate answering resource_busy (another task
// holds the guest, details.task_id) is a 60 s wait with reason busy and
// the gate's words, not a failure.
func TestScheduleWaitsAtTheGate(t *testing.T) {
	s := newSchedRig(t, 60, false)
	s.accepted(-60)
	gate := "the guest is busy with task 4f0c…; try again when it has finished"
	s.agent.err = &models.Error{Code: models.CodeResourceBusy, Message: gate, Details: map[string]any{"task_id": "4f0c"}}
	why, fails, tried, submitted := s.waits(0)
	if why != WaitBusy || fails != 0 || !tried || !submitted {
		t.Fatalf("waiting %q, failures %d, tried %v, submitted %v", why, fails, tried, submitted)
	}
	s.svc.mu.Lock()
	msg := s.svc.plan[guestA].waitMsg
	s.svc.mu.Unlock()
	if msg != gate {
		t.Fatalf("message %q", msg)
	}
	if _, _, tried, _ := s.waits(59); tried {
		t.Fatal("tried again before 60 s")
	}
	if why, fails, tried, _ := s.waits(60); why != WaitBusy || fails != 0 || !tried {
		t.Fatalf("at 60 s: %q, failures %d, tried %v", why, fails, tried)
	}
}
