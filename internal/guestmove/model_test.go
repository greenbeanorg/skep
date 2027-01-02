package guestmove

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/guestmover"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The model of a planned move (D39): the real state machine, two agents'
// real move services over a real database and fake ZFS, and a real mover
// on each node. Entries, answers, tasks and processes are lost, repeated
// or delayed, and either side is restarted, as a seeded random chooses.
// After every change the invariants are checked; at the end, with every
// fault off, the guest must be on exactly one node, startable, with its
// settings, and the inventory must agree.

const modelCluster = "7d1c2a9e-1b0f-4f3e-9a51-2c6b8e0d4f10"

// world is one run of the model.
type world struct {
	t    *testing.T
	seed int64

	mu  sync.Mutex // guards rng, faults and the cluster
	rng *rand.Rand
	// faults turns every fault off when false; breaks names a temporary
	// break of V11.
	faults bool
	breaks string

	m   *clusterstate.Machine
	idx uint64
	// changed is closed and replaced at each applied entry.
	changed chan struct{}

	kind, guest string
	nodes       [2]*mnode
	failed      string
	trace       []string
	outcome     string
	// hook runs after each committed entry (the scenarios' events);
	// lostAfter names an entry type whose answer is lost once after it
	// is applied; notCurrent makes every answer not current.
	hook       func(typ string, data json.RawMessage)
	lostAfter  string
	notCurrent bool
	// stale is an older answer served once to a node, by name;
	// refuseTask refuses that many submissions of a task type.
	stale      map[string]*haapi.Answer
	refuseTask map[string]int
	// pending is the entries delayed in flight.
	pending sync.WaitGroup
	// poll is the movers' PollWait: 10 ms unless a scenario sets it;
	// retry their RetryEvery, 3 ms.
	poll, retry time.Duration
	// stall is their StallAfter, an hour unless set. oldCluster makes
	// ha-read answer for another cluster, whose index is far higher.
	stall      time.Duration
	oldCluster bool

	// The review's additions (F13). stopTakes is how long a stop takes (a
	// scenario's); stops counts the stops under way. startPlan is what the
	// next starts on a node come to, by node name (startKinds); lateStarts
	// is how many more starts fail in the model once the faults are off.
	stopTakes  time.Duration
	stops      sync.WaitGroup
	startPlan  map[string][]string
	lateStarts int
	// stopPlan is what the mover's next graceful stops on A come to before
	// they are accepted (passingStops); the last one is kept when hold is
	// set.
	stopPlan []string
	stopHold bool
	// notCurrentOn makes one node's answers not current. onCheck runs in
	// the target's last activation check.
	notCurrentOn string
	onCheck      func()
	// after is what B's operator does the moment the move completed:
	// "target" (replicate to the third member) or "delete"; afterTaken says
	// that it has begun, so that it is done once; afterDone that it is
	// finished, the guest gone from B's store and disk too.
	after      string
	afterTaken bool
	afterDone  bool
	// outcomeLeft: the guest was left down as F5 says.
	outcomeLeft bool

	// Amendment 10. deaf is a VM on A that ignores ACPI: only a force-stop
	// ends it. slow is a VM on A that was stopping before the move and
	// powers off some time after its leave row is written. stopLimit is how
	// long a VM's stop task waits for the guest before it fails
	// (stop_timeout) and the shutdown goes on. onCopy runs before each copy
	// of the move.
	deaf, slow bool
	stopLimit  time.Duration
	onCopy     func(last bool)
	// afterCancel runs right after a guest.leave.cancel, under the agents'
	// lock, before the mover can see its answer.
	afterCancel func(a modelAgent)

	// Amendment 11, the first entry of a move. startFor is the movers' limit
	// on it, 10 s unless set. behind makes a node's copy of the state stay at
	// an older answer, by name. onWrite, when it returns an error, is the
	// answer of an ha-write; noQuorum is what A's own quorum check says.
	startFor time.Duration
	behind   map[string]*haapi.Answer
	onWrite  func(ctx context.Context, req haapi.WriteRequest) error
	noQuorum bool

	// served: the agents' tasks run in the real engine, outside the agents'
	// lock (engine_test.go), so check cannot read both agents whole.
	served bool

	// HA for the guest (model_ha_test.go, under mu): haTail is the last
	// guest.ha entry on its way, ackedOff that an off was answered and no on
	// asked since, haOps the requests under way.
	haTail   chan struct{}
	ackedOff bool
	haOps    sync.WaitGroup
	haBusy   bool
}

// The breaks of amendment 10 (world.breaks): the mover reads the states as
// it did before it (whatever is not running is stopped), the agent does not
// check the last copy, or both.
const (
	breakMover = "mover"
	breakAgent = "agent"
	breakBoth  = "mover and agent"
	// breakLook is an agent that does not look at the cluster's state: it
	// believes skep-api, as before amendment 12.
	breakLook = "no look"
)

// thirdID is the cluster's third member: it runs nothing here.
const thirdID = "0c0c0c0c-0000-4000-8000-0000000000cc"

func (w *world) note(format string, args ...any) {
	w.mu.Lock()
	w.trace = append(w.trace, time.Now().Format("05.000")+" "+fmt.Sprintf(format, args...))
	w.mu.Unlock()
}

// mnode is one node: its agent's move service and its mover.
type mnode struct {
	w    *world
	n    *node
	peer *mnode
	name string

	// lock is the world's agent lock: every agent operation of either
	// node holds it, so that the invariants read both agents whole.
	lock  *sync.Mutex
	tasks map[string]models.TaskDetail
	tseq  int
	// order is the tasks' IDs, the oldest first; busy the unfinished task
	// on the guest's own resource, or "" (one resource has at most one).
	order []string
	busy  string
	// life counts the guest's runs here: a shutdown begun in one run does
	// not end the next.
	life int
	// askedIn is the run that was asked to shut down: a VM's runner passes
	// one request to the guest, and a second one changes nothing.
	askedIn int
	// moverStops are the mover's own graceful stops of a VM, by task.
	moverStops []string
	// leftBy is the newest task on the guest when skep-api stopped, if it
	// is an interrupted start or another's: a guest with a later task than
	// the cancel is left alone (F5).
	leftBy string

	// last is the answer this node read last (under w.mu).
	last haapi.Answer
	// cluster is this node's skep-cluster as its agent sees it (under w.mu,
	// amendment 12); lookFault holds a scenario's fault there, asked is the
	// request of the task that looks now.
	cluster   modelCl
	lookFault clFault
	asked     *models.GuestMoveRequest
	askedTyp  string
	// judged: the mover has read the agent's rows since it started, and with
	// them has made up its mind which starts it owes (w.mu). An old state
	// before that leaves a guest down: found by this model, not a part of
	// step 9c-1a, in docs/backlog.md. modelHA.Read keeps it out in both
	// places that serve an old answer: this node's last one, and that of a
	// skep-cluster that has just started. Both exceptions go when the mover
	// is corrected.
	judged bool

	mover *guestmover.Mover
	ha    haNode // HA for the guest (model_ha_test.go)
	// agent is what the mover asks when set, not the model's (engine_test.go).
	agent guestmover.Agent
	stop  context.CancelFunc
	done  chan struct{}
}

// roll is true with probability p while faults are on.
func (w *world) roll(p float64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.faults && w.rng.Float64() < p
}

// refused counts down a scenario's refusals of a task type.
func (w *world) refused(typ string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.refuseTask[typ] > 0 {
		w.refuseTask[typ]--
		return true
	}
	return false
}

// intn is the random source under the world's lock.
// delayed rolls p for an entry that commits later and, when it does,
// counts it in pending under the same lock: once faults are off no Add
// can race the settle phase's pending.Wait.
func (w *world) delayed(p float64) (time.Duration, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.faults || w.rng.Float64() >= p {
		return 0, false
	}
	w.pending.Add(1)
	return time.Duration(w.rng.Intn(20)) * time.Millisecond, true
}

func (w *world) pollWait() time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.poll == 0 {
		return 10 * time.Millisecond
	}
	return w.poll
}

func (w *world) intn(n int) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.rng.Intn(n)
}

func (w *world) fail(format string, args ...any) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed == "" {
		w.failed = fmt.Sprintf(format, args...)
		if testing.Verbose() {
			w.failed += "\n\t" + strings.Join(w.trace, "\n\t")
		}
	}
}

// explain adds the end of the trace to a seed's failure, also without -v: a
// red seed in CI can seldom be repeated. Not for the breaks whose seeds are
// expected to fail.
func (w *world) explain() {
	const lines = 120
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed == "" || testing.Verbose() || w.breaks == breakMover || w.breaks == breakBoth || w.breaks == breakLook {
		return // with -v, fail has added the whole trace
	}
	from := max(0, len(w.trace)-lines)
	w.failed += fmt.Sprintf("\n\tthe last %d of %d lines of the trace:\n\t%s", len(w.trace)-from, len(w.trace), strings.Join(w.trace[from:], "\n\t"))
}

// entry encodes and applies one entry; the caller holds w.mu.
func (w *world) apply(typ, op, actor, origin string, data any) (clusterstate.Result, error) {
	e, err := clusterstate.NewEntry(typ, op, actor, origin, data)
	if err != nil {
		return clusterstate.Result{}, err
	}
	b, err := e.Encode()
	if err != nil {
		return clusterstate.Result{}, err
	}
	w.idx++
	r := w.m.Apply(w.idx, b)
	if r.Err == nil && !r.Duplicate {
		for _, mn := range w.nodes {
			mn.cluster.history = append(mn.cluster.history, clState{w.idx, modelHA{mn}.answer()})
		}
		close(w.changed)
		w.changed = make(chan struct{})
	}
	return r, r.Err
}

// setup builds the cluster: both nodes members, the guest owned by the
// first, replicated to the second with its replica ready, level 2.
func (w *world) setup() {
	a, b := w.nodes[0].n.id, w.nodes[1].n.id
	pin := func(c byte) string { return "sha256:" + strings.Repeat(string(c), 64) }
	w.m = clusterstate.New()
	w.changed = make(chan struct{})
	steps := []struct {
		typ  string
		data any
	}{
		{clusterstate.TypeClusterInit, clusterstate.ClusterInit{ClusterID: modelCluster,
			Member: clusterstate.Member{ID: a, Name: "smith", Address: "10.0.0.1:8444", Pin: pin('a'), State: clusterstate.StateMember}}},
		{clusterstate.TypePendingCreate, clusterstate.PendingCreate{NodeID: b, Name: "langrishe", Address: "10.0.0.2:8444", Pin: pin('b'), ExpiresAt: 100}},
		{clusterstate.TypeMemberJoin, clusterstate.MemberJoin{NodeID: b, Pin: pin('b'), At: 10}},
		{clusterstate.TypeMemberPromoted, clusterstate.MemberPromoted{NodeID: b}},
		{clusterstate.TypePendingCreate, clusterstate.PendingCreate{NodeID: thirdID, Name: "star", Address: "10.0.0.3:8444", Pin: pin('c'), ExpiresAt: 100}},
		{clusterstate.TypeMemberJoin, clusterstate.MemberJoin{NodeID: thirdID, Pin: pin('c'), At: 10}},
		{clusterstate.TypeMemberPromoted, clusterstate.MemberPromoted{NodeID: thirdID}},
		{clusterstate.TypeGuestAdd, clusterstate.GuestAdd{ID: w.guest, Kind: map[string]string{hostops.OwnerVM: clusterstate.KindVM,
			hostops.OwnerContainer: clusterstate.KindContainer}[w.kind], Name: "g", TaskID: "a0000000-0000-4000-8000-000000000001", Owner: a, At: 1900000200}},
		{clusterstate.TypeClusterFeatureLevel, clusterstate.ClusterFeatureLevel{Level: 2, At: 77}},
	}
	for i, s := range steps {
		if _, err := w.apply(s.typ, "setup-"+strconv.Itoa(i), clusterstate.ActorSystem, a, s.data); err != nil {
			w.t.Fatalf("setup %d: %v", i, err)
		}
	}
	if _, err := w.apply(clusterstate.TypeGuestReplication, "setup-r", "user:andy", a,
		clusterstate.GuestReplication{GuestID: w.guest, Target: b, IntervalS: 900}); err != nil {
		w.t.Fatal(err)
	}
	base := w.nodes[1].n.recBase(w.guest)
	if _, err := w.apply(clusterstate.TypeGuestReplicaReady, "setup-rr", haapi.ActorReplication, b,
		clusterstate.GuestReplicaReady{GuestID: w.guest, Target: b, Ready: true, Base: base}); err != nil {
		w.t.Fatal(err)
	}
}

func (n *node) recBase(id string) string {
	r, ok, _ := n.recs.Replica(context.Background(), id)
	if !ok || r.Base == nil {
		return ""
	}
	return r.Base.Snapshot
}

// The cluster as one node's skep-api sees it (guestmover.HA).

type modelHA struct{ mn *mnode }

func (h modelHA) answer() haapi.Answer {
	w := h.mn.w
	v := w.m.HA(h.mn.n.id)
	a := haapi.Answer{ClusterID: v.ClusterID, NodeID: h.mn.n.id, FeatureLevel: v.FeatureLevel, Index: v.Index, Applied: v.Applied, Epoch: v.Epoch, Current: true, Guests: []haapi.Guest{}}
	if w.oldCluster {
		a.ClusterID, a.Index = "0dd00000-0000-4000-8000-000000000000", a.Index+1000
	}
	for _, g := range v.Guests {
		a.Guests = append(a.Guests, haapi.Guest{ID: g.Guest.ID, Kind: g.Guest.Kind, Name: g.Guest.Name, Owner: g.Guest.Owner,
			Replication: g.Settings.Replication, ReplicaReady: g.Settings.ReplicaReady, BackupJob: g.Settings.BackupJob,
			Moving: g.Settings.Moving, Activation: g.Settings.Activation, LastMove: g.Settings.LastMove, HA: g.Settings.HA})
	}
	return a
}

func (h modelHA) Read(ctx context.Context, after uint64, wait time.Duration) (haapi.Answer, error) {
	w := h.mn.w
	// skep-cluster's handler takes whole seconds from 0 to haapi.MaxWait
	// and refuses more (D38: the fake refuses what the real peer does).
	if wait < 0 || wait/time.Second*time.Second > haapi.MaxWait {
		w.fail("ha-read was asked to wait %v, more than skep-cluster allows", wait)
		return haapi.Answer{}, &haapi.Error{HTTPStatus: 400, Code: "invalid_request", Message: "wait a number of seconds from 0 to 5"}
	}
	if w.roll(0.03) {
		return haapi.Answer{}, haapi.ErrNoAnswer
	}
	w.mu.Lock()
	if old := w.behind[h.mn.name]; old != nil {
		w.mu.Unlock()
		if wait > 0 && old.Index <= after {
			_ = sleepCtx(ctx, min(wait, 5*time.Millisecond))
		}
		return *old, nil
	}
	if old := w.stale[h.mn.name]; old != nil {
		delete(w.stale, h.mn.name)
		w.mu.Unlock()
		return *old, nil
	}
	h.mn.clusterFault()
	a := h.answer()
	ch := w.changed
	mayBeOld := h.mn.judged || w.breaks == breakLook // see judged
	if w.faults && h.mn.last.Index > 0 && mayBeOld && w.rng.Float64() < 0.1 {
		// This node's copy of the state is behind, and current.
		a = h.mn.last
	}
	if h.mn.cluster.fault == clRestarted && mayBeOld && w.rng.Float64() < 0.5 {
		// skep-cluster has just started: its state is an old one, and says
		// current (R3 of step 9c-1a).
		a = h.mn.cluster.old().answer
	} else if n := len(h.mn.cluster.history); n > 0 && a.Index == h.mn.cluster.history[n-1].answer.Index {
		// One process answers skep-api and the agent: its state never goes
		// back while it runs.
		h.mn.cluster.applied = h.mn.cluster.history[n-1].index
	}
	h.mn.last = a
	a.Confirmed = h.mn.cluster.fault == clOK
	w.mu.Unlock()
	if wait > 0 && a.Index <= after {
		t := time.NewTimer(min(wait, 20*time.Millisecond))
		select {
		case <-ch:
		case <-t.C:
		case <-ctx.Done():
		}
		t.Stop()
		w.mu.Lock()
		a = h.answer()
		w.mu.Unlock()
	}
	w.mu.Lock()
	notCurrent := w.notCurrent || w.notCurrentOn == h.mn.name
	w.mu.Unlock()
	if notCurrent || w.roll(0.05) {
		a.Current, a.Guests = false, nil
	}
	return a, nil
}

func (h modelHA) Write(ctx context.Context, req haapi.WriteRequest) (haapi.WriteResult, error) {
	w, node := h.mn.w, h.mn.n.id
	if !haapi.ValidMoveActor(req.Type, req.Actor, req.Data) {
		w.fail("ha-write refused the actor %s of %s", req.Actor, req.Type)
		return haapi.WriteResult{}, &haapi.Error{HTTPStatus: 400, Code: "invalid_request"}
	}
	w.mu.Lock()
	on := w.onWrite
	w.mu.Unlock()
	if on != nil {
		if err := on(ctx, req); err != nil {
			return haapi.WriteResult{}, err
		}
	}
	if w.roll(0.05) {
		return haapi.WriteResult{}, &haapi.Error{HTTPStatus: 503, Code: "outcome_unknown", Message: "lost before"}
	}
	data, err := haapi.Entry(req.Type, req.Data, node)
	if err != nil {
		return haapi.WriteResult{}, &haapi.Error{HTTPStatus: 400, Code: "invalid_request", Message: err.Error()}
	}
	before, after := func() {}, func() {}
	if req.Type == clusterstate.TypeGuestHA {
		if w.roll(0.03) {
			return haapi.WriteResult{}, &haapi.Error{HTTPStatus: 409, Code: haapi.CodeVoters, Message: "too few voters"}
		}
		if w.late(h, req, data) {
			_ = sleepCtx(ctx, 2*lateFor)
			return haapi.WriteResult{}, &haapi.Error{HTTPStatus: 503, Code: "outcome_unknown", Message: "on its way"}
		}
		before, after = w.haOrder()
	}
	if delay, ok := w.delayed(0.05); ok {
		// The entry is in the leader's log and commits later, after
		// whatever else comes first: the answer is unknown now.
		go func() {
			defer w.pending.Done()
			defer after()
			before()
			time.Sleep(delay)
			h.commit(req, data, "delayed ")
		}()
		return haapi.WriteResult{}, &haapi.Error{HTTPStatus: 503, Code: "outcome_unknown", Message: "in flight"}
	}
	if strings.HasSuffix(req.OpID, ":started") && w.roll(0.05) {
		// The first entry's write never answers; the entry may still commit,
		// after Start has given up (amendment 11).
		if delay, ok := w.delayed(0.5); ok {
			go func() {
				defer w.pending.Done()
				time.Sleep(2 * delay)
				h.commit(req, data, "unanswered ")
			}()
		}
		<-ctx.Done()
		return haapi.WriteResult{}, haapi.ErrNoAnswer
	}
	before()
	r, err := h.commit(req, data, "")
	after()
	w.mu.Lock()
	lost := err == nil && w.lostAfter == req.Type
	if lost {
		w.lostAfter = ""
	}
	hook := w.hook
	w.mu.Unlock()
	if err == nil && hook != nil {
		hook(req.Type, req.Data)
	}
	if lost {
		return haapi.WriteResult{}, &haapi.Error{HTTPStatus: 503, Code: "outcome_unknown", Message: "lost after (scenario)"}
	}
	if w.roll(0.05) {
		return haapi.WriteResult{}, &haapi.Error{HTTPStatus: 503, Code: "outcome_unknown", Message: "lost after"}
	}
	if err != nil {
		return haapi.WriteResult{}, &haapi.Error{HTTPStatus: 409, Code: clusterstate.RefusalCode(err), Message: err.Error()}
	}
	out := haapi.WriteResult{Index: r.Index, ClusterID: modelCluster, Outcome: haapi.WriteApplied}
	if r.Duplicate {
		out.Outcome = haapi.WriteDuplicate
	}
	return out, nil
}

// commit applies one entry and checks the invariants after it.
func (h modelHA) commit(req haapi.WriteRequest, data any, how string) (clusterstate.Result, error) {
	w, node := h.mn.w, h.mn.n.id
	w.mu.Lock()
	r, err := w.apply(req.Type, "ha:"+node+":"+req.OpID, req.Actor, node, data)
	w.cameBack(req.Type, r, err)
	w.mu.Unlock()
	w.note("%s %swrite %s %s: dup=%v err=%v", h.mn.name, how, req.Type, string(req.Data), r.Duplicate, err)
	if err == nil {
		h.mn.lock.Lock()
		w.check("entry " + req.Type)
		h.mn.lock.Unlock()
		w.operatorOnB()
	}
	return r, err
}

// operatorOnB is what B's operator does right after the move: the state
// machine takes it only once the move has completed.
func (w *world) operatorOnB() {
	b := w.nodes[1]
	// A node's lock first, then the world's.
	b.lock.Lock()
	defer b.lock.Unlock()
	w.mu.Lock()
	s, _ := w.m.GuestSettings(w.guest)
	g, ok := w.m.GuestByID(w.guest)
	if w.after == "" || w.afterTaken || !ok || s.Busy() || g.Owner != b.n.id {
		w.mu.Unlock()
		return
	}
	if s.HA != nil || (w.after == "delete" && b.flag() != nil) {
		w.after = "" // refused: HA is on (D3, D13)
		w.mu.Unlock()
		return
	}
	w.afterTaken = true
	if w.after == "target" {
		if _, err := w.apply(clusterstate.TypeGuestReplication, "op-target", "user:andy", b.n.id,
			clusterstate.GuestReplication{GuestID: w.guest, Target: thirdID, IntervalS: 900}); err != nil {
			w.failed = cmpOr(w.failed, "B's operator could not change the target: "+err.Error())
		}
		w.afterDone = true
		w.mu.Unlock()
		return
	}
	if _, err := w.apply(clusterstate.TypeGuestRemove, "op-delete", clusterstate.ActorSystem, b.n.id,
		clusterstate.GuestRemove{ID: w.guest, Owner: b.n.id}); err != nil {
		w.failed = cmpOr(w.failed, "B's operator could not delete the guest: "+err.Error())
	}
	w.mu.Unlock()
	if tx, err := b.n.db.Begin(); err == nil {
		_ = b.n.guests.DeleteGuest(context.Background(), tx, w.kind, w.guest)
		_ = tx.Commit()
	}
	b.n.guests.mu.Lock()
	b.n.guests.running[w.guest], b.n.guests.state[w.guest] = false, ""
	b.n.guests.mu.Unlock()
	b.life++
	b.n.disk.mu.Lock()
	delete(b.n.disk.trees, w.guest)
	b.n.disk.mu.Unlock()
	w.mu.Lock()
	w.afterDone = true
	w.mu.Unlock()
}

// The agent as the mover uses it (guestmover.Agent): each call takes the
// node's lock; a task may crash at a ZFS step, and the agent then starts
// again and sweeps.

type modelAgent struct{ mn *mnode }

var crashSteps = []string{"drop", "protect", "rename", "owner", "rollback", "rundir", "interfaces",
	"a-parent", "a-drop", "a-props", "a-rename", "a-inherit", "a-mount", "a-quota", "a-vars"}

// add records a new task; the caller holds the lock.
func (a modelAgent) add(typ string, status models.TaskStatus, res any) models.TaskDetail {
	mn := a.mn
	mn.tseq++
	id := "t" + strconv.Itoa(mn.tseq)
	d := models.TaskDetail{Task: models.Task{ID: id, Type: typ, Status: status, ResourceType: mn.w.kind, ResourceID: mn.w.guest, Result: res}}
	if typ == models.TaskGuestReplicate {
		d.ResourceType = "replication"
	}
	mn.order = append(mn.order, id)
	mn.tasks[id] = d
	return d
}

// Tasks is the newest first, two a page.
func (a modelAgent) Tasks(_ context.Context, opts models.TaskListOptions) (models.TaskList, error) {
	mn := a.mn
	if mn.w.roll(0.05) {
		return models.TaskList{}, unavailable
	}
	mn.lock.Lock()
	defer mn.lock.Unlock()
	from := len(mn.order)
	if opts.Cursor != "" {
		from, _ = strconv.Atoi(opts.Cursor)
	}
	var out models.TaskList
	for ; from > 0 && len(out.Items) < 2; from-- {
		t := mn.tasks[mn.order[from-1]].Task
		t.Result = nil // the agent's list leaves it out; only Task has it
		out.Items = append(out.Items, t)
	}
	if from > 0 {
		out.NextCursor = strconv.Itoa(from)
	}
	return out, nil
}

var unavailable = &models.Error{Code: models.CodeAgentUnavailable, Message: "the agent does not answer"}

// taken is the refusal of a second task on the guest's resource.
func (mn *mnode) taken() error {
	if mn.busy == "" {
		return nil
	}
	return &models.Error{Code: models.CodeResourceBusy, Message: "another task is already in progress for this resource",
		Details: map[string]any{"task_id": mn.busy}}
}

func (a modelAgent) finish(typ string, err error, res any) models.Task {
	mn := a.mn
	d := a.add(typ, models.TaskSucceeded, res)
	id := d.ID
	if err != nil {
		// What the agent's task API shows, by the engine's own rule.
		d.Status, d.Error = models.TaskFailed, tasks.FailureOf(err).Public()
	}
	mn.tasks[id] = d
	return d.Task
}

func (a modelAgent) SubmitMove(ctx context.Context, typ string, req models.GuestMoveRequest) (models.Task, error) {
	mn := a.mn
	if mn.w.roll(0.05) || mn.w.refused(typ) {
		return models.Task{}, &models.Error{Code: models.CodeAgentUnavailable, Message: "lost"}
	}
	mn.lock.Lock()
	defer mn.lock.Unlock()
	payload, _ := json.Marshal(req)
	if err := mn.n.svc.Gate(ctx, tasks.Request{Type: typ, ResourceType: req.Kind, ResourceID: req.GuestID, Payload: payload}); err != nil {
		return models.Task{}, err
	}
	if err := mn.taken(); err != nil {
		return models.Task{}, err
	}
	run := map[string]func(context.Context, tasks.Task, tasks.Reporter) (any, error){
		models.TaskGuestLeave: mn.n.svc.runLeave, models.TaskGuestLeaveCancel: mn.n.svc.runCancel,
		models.TaskGuestActivate: mn.n.svc.runActivate, models.TaskGuestToReplica: mn.n.svc.runToReplica,
	}[typ]
	crashed := false
	if mn.w.roll(0.15) {
		mn.w.mu.Lock()
		step := crashSteps[mn.w.rng.Intn(len(crashSteps))]
		mn.w.mu.Unlock()
		mn.n.disk.mu.Lock()
		mn.n.disk.crash = step
		mn.n.disk.mu.Unlock()
	}
	// A task is the agent's: it does not end when the asking skep-api
	// stops.
	mn.asked, mn.askedTyp = &req, typ
	res, err := run(context.Background(), tasks.Task{Type: typ, Payload: payload}, nil)
	mn.asked = nil
	mn.w.note("%s task %s base=%s: %v", mn.name, typ, req.Base, err)
	mn.n.disk.mu.Lock()
	mn.n.disk.crash = ""
	mn.n.disk.mu.Unlock()
	if errors.Is(err, errCrash) {
		crashed = true
	}
	mn.w.check("task " + typ)
	if crashed {
		mn.restartAgent()
	}
	done := a.finish(typ, err, res)
	if hook := mn.w.afterCancel; hook != nil && typ == models.TaskGuestLeaveCancel {
		hook(a)
	}
	if mn.w.roll(0.05) {
		return models.Task{}, unavailable // done, its answer lost
	}
	return done, nil
}

func (a modelAgent) CheckMove(ctx context.Context, req models.GuestMoveRequest) (models.MoveCheck, error) {
	a.mn.lock.Lock()
	defer a.mn.lock.Unlock()
	return a.mn.n.svc.CheckLeave(ctx, req)
}

func (a modelAgent) MoveRows(ctx context.Context) ([]models.GuestMoveRow, error) {
	a.mn.lock.Lock()
	defer a.mn.lock.Unlock()
	a.mn.w.mu.Lock()
	a.mn.judged = true
	a.mn.w.mu.Unlock()
	return a.mn.n.svc.Rows(ctx)
}

func (a modelAgent) Task(_ context.Context, id string) (models.TaskDetail, error) {
	a.mn.lock.Lock()
	defer a.mn.lock.Unlock()
	if d, ok := a.mn.tasks[id]; ok {
		return d, nil
	}
	return models.TaskDetail{}, models.ErrNotFound
}

func (a modelAgent) Guest(_ context.Context, _, id string) (bool, string, error) {
	if a.mn.w.roll(0.05) {
		return false, "", unavailable
	}
	if err := a.mn.silent(); err != nil {
		return false, "", err
	}
	g := a.mn.n.guests
	g.mu.Lock()
	defer g.mu.Unlock()
	_, v := g.vms[id]
	_, c := g.cts[id]
	if !v && !c {
		return false, "", nil
	}
	state := g.observed(id)
	if b := a.mn.w.breaks; (b == breakMover || b == breakBoth) && state != models.VMRunning {
		state = models.VMStopped
	}
	return true, state, nil
}

// look is the host's truth for the tests: whether the node has the guest,
// and whether it is active.
func (a modelAgent) look(id string) (exists, active bool) {
	g := a.mn.n.guests
	g.mu.Lock()
	defer g.mu.Unlock()
	_, v := g.vms[id]
	_, c := g.cts[id]
	return v || c, g.running[id]
}

func (a modelAgent) action(ctx context.Context, kind, id, typ string, running bool) (models.Task, error) {
	a.mn.lock.Lock()
	defer a.mn.lock.Unlock()
	return a.act(ctx, kind, id, typ, running)
}

// act is action for a caller that holds the agents' lock.
func (a modelAgent) act(ctx context.Context, kind, id, typ string, running bool) (models.Task, error) {
	mn := a.mn
	g := mn.n.guests
	g.mu.Lock()
	_, v := g.vms[id]
	_, c := g.cts[id]
	active := g.running[id]
	g.mu.Unlock()
	if (v || c) && active == running {
		// The agent's own check of an action, from the host, comes before
		// the submit, which asks the gate and finds a task under way.
		code := map[string]string{"vmtrue": models.CodeVMNotStopped, "vmfalse": models.CodeVMNotRunning,
			"containertrue": models.CodeContainerNotStopped, "containerfalse": models.CodeContainerNotRunning}[kind+strconv.FormatBool(running)]
		return models.Task{}, &models.Error{Code: code, Message: "the guest's state does not allow it"}
	}
	if running && (v || c) {
		if err := mn.ha.svc.AtSubmit(ctx, id); err != nil {
			return models.Task{}, err
		}
	}
	if err := mn.n.svc.Gate(ctx, tasks.Request{Type: typ, ResourceType: kind, ResourceID: id, Payload: []byte(`{}`)}); err != nil {
		return models.Task{}, err
	}
	if err := mn.taken(); err != nil {
		return models.Task{}, err
	}
	lost := false
	if running && (v || c) {
		how := mn.w.startFate(mn.name)
		mn.w.note("%s %s: %s", mn.name, typ, how)
		switch how {
		case "unavailable", "draining", "maintenance", "queue_full", "shutting_down":
			return models.Task{}, refusals[how]
		case "busy":
			// Another task on the guest, for a moment.
			mn.busy = a.add("other", models.TaskRunning, nil).ID
			mn.w.endLater(mn, mn.busy, 5*time.Millisecond, func() {})
			return models.Task{}, mn.taken()
		case "interrupted":
			return a.add(typ, models.TaskInterrupted, nil).Task, nil
		case "failed":
			return a.finish(typ, &models.Error{Code: "container_start_failed", Message: "it does not start"}, nil), nil
		case "lost":
			lost = true
		}
	}
	if !running && (v || c) {
		_, mover := agentproto.CallerFrom(ctx) // an operator's stop here has none
		if mover && typ != models.TaskVMForceStop {
			if how := mn.w.stopFate(); how != "" {
				mn.w.note("%s %s: %s", mn.name, typ, how)
				return models.Task{}, refusals[how]
			}
		}
		return a.stopGuest(kind, id, typ, mover), nil
	}
	if v || c {
		if err := mn.ha.svc.BeforeStart(context.Background(), id); err != nil {
			mn.w.note("%s %s refused: %v", mn.name, typ, err)
			return a.finish(typ, err, nil), nil
		}
		mn.mayStart()
		mn.life++
		g.set(id, true, "", models.VMRunning)
	}
	mn.w.note("%s %s", mn.name, typ)
	mn.w.check(typ)
	if !v && !c {
		return a.finish(typ, models.ErrNotFound, nil), nil
	}
	done := a.finish(typ, nil, nil)
	if lost {
		return models.Task{}, unavailable
	}
	return done, nil
}

// stopGuest is a stop task as the agent runs it. A jail's ends with the jail
// removed. A VM's asks the guest: the shutdown is the guest's and goes on
// when the task gives up (stop_timeout) or the agent dies; the VM stays in
// state stopping until it is over. The caller holds the agents' lock.
func (a modelAgent) stopGuest(kind, id, typ string, mover bool) models.Task {
	mn := a.mn
	w, g := mn.w, mn.n.guests
	vm := kind == hostops.OwnerVM
	takes := w.stopTime()
	deaf := vm && mn == w.nodes[0] && w.deaf
	if typ == models.TaskVMForceStop && mover {
		w.checkForce(mn)
	}
	if typ == models.TaskVMForceStop || (takes == 0 && !deaf) {
		mn.life++
		g.set(id, false, "", models.VMStopped)
		w.note("%s %s", mn.name, typ)
		w.check(typ)
		return a.finish(typ, nil, nil)
	}
	w.note("%s %s, slow", mn.name, typ)
	g.set(id, true, models.VMStopping, models.VMStopped)
	d := a.add(typ, models.TaskRunning, nil)
	mn.busy = d.ID
	if vm && mover {
		mn.moverStops = append(mn.moverStops, d.ID)
	}
	if !vm {
		w.endLater(mn, d.ID, takes, func() { mn.life++; g.set(id, false, "", "") })
		return d.Task
	}
	if !deaf && mn.askedIn != mn.life+1 {
		mn.askedIn = mn.life + 1
		mn.powerOffLater(id, takes)
	}
	w.stops.Add(1)
	go func() {
		defer w.stops.Done()
		time.Sleep(cmp.Or(w.stopLimit, 3*time.Millisecond))
		mn.lock.Lock()
		defer mn.lock.Unlock()
		if t := mn.tasks[d.ID]; t.Status == models.TaskRunning {
			t.Status, t.Error = models.TaskFailed, &models.TaskError{Code: models.CodeStopTimeout, Message: "the guest did not shut down"}
			mn.tasks[d.ID], mn.busy = t, ""
			w.note("%s %s timed out", mn.name, typ)
		}
	}()
	return d.Task
}

// checkForce is the condition of amendment 10's section 5: the move forces a
// VM off only after a graceful stop had its full time, or after the agent's
// restarts interrupted the first request and the three after it. A scenario
// that shortens the step's ten minutes is not judged. The caller holds the
// agents' lock.
func (w *world) checkForce(mn *mnode) {
	interrupted := 0
	for _, id := range mn.moverStops {
		t := mn.tasks[id]
		if t.Status == models.TaskFailed && t.Error.Code == models.CodeStopTimeout {
			return
		}
		if t.Status == models.TaskInterrupted {
			interrupted++
		}
	}
	if interrupted < 4 && w.stall == 0 {
		w.fail("%s: the move forced the VM off before a graceful stop had its full time (%d asked, %d interrupted)", mn.name, len(mn.moverStops), interrupted)
	}
}

// powerOffLater is the guest's own shutdown: it ends the run it was asked
// in, whatever became of the task that asked, and with it the stop task that
// waits for it then.
func (mn *mnode) powerOffLater(id string, takes time.Duration) {
	life := mn.life
	mn.w.stops.Add(1)
	go func() {
		defer mn.w.stops.Done()
		time.Sleep(takes)
		mn.lock.Lock()
		defer mn.lock.Unlock()
		if mn.life != life {
			return
		}
		mn.life++
		mn.n.guests.set(id, false, "", "")
		mn.w.note("%s the guest powered off", mn.name)
		if t, ok := mn.tasks[mn.busy]; ok && t.Type == models.TaskVMStop && t.Status == models.TaskRunning {
			t.Status = models.TaskSucceeded
			mn.tasks[mn.busy], mn.busy = t, ""
		}
		mn.w.check("power-off")
	}()
}

// endLater ends a running task after d, with what it does; not one an
// agent's restart has interrupted. The caller holds the agents' lock.
func (w *world) endLater(mn *mnode, id string, d time.Duration, do func()) {
	w.stops.Add(1)
	go func() {
		defer w.stops.Done()
		time.Sleep(d)
		mn.lock.Lock()
		defer mn.lock.Unlock()
		t := mn.tasks[id]
		if t.Status != models.TaskRunning {
			return
		}
		do()
		t.Status = models.TaskSucceeded
		mn.tasks[id], mn.busy = t, ""
		w.note("%s %s ended", mn.name, t.Type)
		w.check("end of " + t.Type)
	}()
}

// stopTime is how long the next stop takes.
func (w *world) stopTime() time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.faults && w.rng.Float64() < 0.6 {
		return time.Duration(w.rng.Intn(6000)) * time.Microsecond
	}
	return w.stopTakes
}

// passingStarts are the ways a start comes to nothing that pass by
// themselves; the last two were accepted.
var passingStarts = []string{"unavailable", "draining", "queue_full", "shutting_down", "busy", "interrupted", "lost"}

// refusals are an agent's answers to a request it does not take now.
var refusals = map[string]error{
	"unavailable":      unavailable,
	"version_mismatch": &models.Error{Code: models.CodeAgentVersionMismatch, Message: "the agent is of another build"},
	"draining":         &models.Error{Code: models.CodeNodeDraining, Message: "draining", Details: map[string]any{"reason": "upgrade"}},
	"maintenance":      &models.Error{Code: models.CodeNodeDraining, Message: "in maintenance", Details: map[string]any{"reason": "maintenance"}},
	"queue_full":       &models.Error{Code: models.CodeQueueFull, Message: "queue full"},
	"shutting_down":    &models.Error{Code: models.CodeShuttingDown, Message: "shutting down"},
}

// passingStops are the refusals of a stop that pass by themselves.
var passingStops = []string{"unavailable", "version_mismatch", "draining", "queue_full", "shutting_down"}

// stopFate is what the mover's next graceful stop comes to, "" when the
// agent accepts it.
func (w *world) stopFate() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.stopPlan) > 0 {
		how := w.stopPlan[0]
		if !w.stopHold {
			w.stopPlan = w.stopPlan[1:]
		}
		return how
	}
	if w.faults && w.rng.Float64() < 0.2 {
		return passingStops[w.rng.Intn(len(passingStops))]
	}
	return ""
}

// silent is the error of a read on A while the next stop would find no agent,
// or one of another build: such an agent answers nothing at all. The plan is
// a scenario's, for the time after the copy.
func (mn *mnode) silent() error {
	mn.lock.Lock()
	copied := len(mn.order) > 0 && mn.tasks[mn.order[len(mn.order)-1]].Type == models.TaskGuestReplicate
	mn.lock.Unlock()
	mn.w.mu.Lock()
	defer mn.w.mu.Unlock()
	if !copied || mn != mn.w.nodes[0] || len(mn.w.stopPlan) == 0 {
		return nil
	}
	how := mn.w.stopPlan[0]
	if how != "unavailable" && how != "version_mismatch" {
		return nil
	}
	if !mn.w.stopHold {
		mn.w.stopPlan = mn.w.stopPlan[1:]
	}
	return refusals[how]
}

// startFate is what the next start on a node comes to, "" when it starts.
func (w *world) startFate(node string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if plan := w.startPlan[node]; len(plan) > 0 {
		if plan[0] != "hold" {
			w.startPlan[node] = plan[1:]
			return plan[0]
		}
		return "unavailable"
	}
	switch {
	case w.faults && w.rng.Float64() < 0.4:
	case !w.faults && w.lateStarts > 0:
		w.lateStarts--
	default:
		return ""
	}
	return passingStarts[w.rng.Intn(len(passingStarts))]
}

func (a modelAgent) Start(ctx context.Context, kind, id string) (models.Task, error) {
	typ := models.TaskContainerStart
	if kind == hostops.OwnerVM {
		typ = models.TaskVMStart
	}
	return a.action(ctx, kind, id, typ, true)
}

func (a modelAgent) Stop(ctx context.Context, kind, id string, force bool) (models.Task, error) {
	typ := models.TaskContainerStop
	if kind == hostops.OwnerVM {
		typ = models.TaskVMStop
		if force {
			typ = models.TaskVMForceStop
		}
	}
	return a.action(ctx, kind, id, typ, false)
}

func (a modelAgent) NextMode(_ context.Context, _, id string, base *models.ReplicaBase) (string, error) {
	a.mn.lock.Lock()
	defer a.mn.lock.Unlock()
	if t := a.mn.n.disk.trees[id]; t != nil && base != nil && t.place == "guest" {
		for _, s := range t.snaps {
			if s.short == base.Snapshot && s.guids[""] == base.GUIDs[""] {
				return "increment", nil
			}
		}
	}
	return "full", nil
}

// The relay (guestmover.Relay): a copy from this node to its peer, as
// replication makes it, through both agents' locks.

type modelRelay struct{ mn *mnode }

func (r modelRelay) RunMove(ctx context.Context, kind, id, moveID string, last bool) (models.Task, error) {
	src, dst := r.mn, r.mn.peer
	src.w.note("%s copy %s, last %v", src.name, moveID, last)
	if hook := src.w.onCopy; hook != nil {
		hook(last)
	}
	if src.w.roll(0.05) {
		return models.Task{}, models.ReplicationRefused(models.ReasonTargetUnusable, "lost", nil)
	}
	src.lock.Lock()
	defer src.lock.Unlock()
	payload, _ := json.Marshal(map[string]string{"move_id": moveID})
	if err := src.n.svc.Gate(ctx, tasks.Request{Type: models.TaskGuestReplicate, ResourceType: "replication", ResourceID: id, Payload: payload}); err != nil {
		return models.Task{}, err
	}
	if b := src.w.breaks; last && b != breakAgent && b != breakBoth {
		if err := src.n.svc.CheckStopped(ctx, kind, id); err != nil {
			return modelAgent{src}.finish(models.TaskGuestReplicate, err, nil), nil
		}
	}
	// Without both halves of the fix the end must show it, not this.
	if _, active := (modelAgent{src}).look(id); last && active && src.w.breaks != breakBoth {
		src.w.fail("%s made the last copy of an active guest", src.name)
	}
	rec, ok, _ := dst.n.recs.Replica(ctx, id)
	src.n.disk.mu.Lock()
	defer src.n.disk.mu.Unlock()
	dst.n.disk.mu.Lock()
	defer dst.n.disk.mu.Unlock()
	st := src.n.disk.trees[id]
	dt := dst.n.disk.trees[id]
	if !ok || rec.State != models.ReplicaReady || rec.Base == nil || st == nil || st.place != "guest" || dt == nil || dt.place != "replica" {
		return modelAgent{src}.finish(models.TaskGuestReplicate, models.ReplicationRefused(models.ReasonNotReady, "no increment possible", nil), nil), nil
	}
	if moving, _ := dst.n.svc.HasRow(ctx, id); moving {
		return modelAgent{src}.finish(models.TaskGuestReplicate, models.ReplicationRefused(models.ReasonMoving, "the target is moving", nil), nil), nil
	}
	i := slices.IndexFunc(st.snaps, func(s fsnap) bool { return s.short == rec.Base.Snapshot })
	if i < 0 {
		return modelAgent{src}.finish(models.TaskGuestReplicate, models.ReplicationRefused(models.ReasonWrongBase, "no base", nil), nil), nil
	}
	n, _ := hostops.ParseReplicationName(st.snaps[len(st.snaps)-1].short)
	short := fmt.Sprintf("skep-repl-%d", n+1)
	g := guids(st.rels, strconv.FormatInt(n+1, 10)+"-"+src.name)
	var keep []fsnap
	for _, s := range st.snaps {
		if !s.repl {
			keep = append(keep, s)
		}
	}
	st.snaps = append(keep, fsnap{short: short, guids: g, repl: true, held: true})
	dt.snaps = []fsnap{{short: short, guids: g, held: true}}
	base := models.ReplicaBase{Snapshot: short, GUIDs: g}
	rec.Base = &base
	if err := dst.n.recs.PutReplica(ctx, rec); err != nil {
		return models.Task{}, err
	}
	if err := src.n.svc.SetBase(ctx, id, moveID, base); err != nil {
		return modelAgent{src}.finish(models.TaskGuestReplicate, err, nil), nil
	}
	return modelAgent{src}.finish(models.TaskGuestReplicate, nil, models.ReplicateResult{GuestID: id, Mode: "increment", Base: base}), nil
}

func (r modelRelay) Running(string) string { return "" }

func (r modelRelay) TargetReplica(ctx context.Context, _, id string) (models.TargetReplica, error) {
	dst := r.mn.peer
	dst.lock.Lock()
	defer dst.lock.Unlock()
	rec, ok, _ := dst.n.recs.Replica(ctx, id)
	if ok {
		return models.TargetReplica{GuestID: id, State: rec.State, Base: rec.Base, MissingBridges: []string{}, HAAllowed: true}, nil
	}
	return models.TargetReplica{GuestID: id, State: "none", MissingBridges: []string{}, HAAllowed: true}, nil
}

func (r modelRelay) ActivationCheck(ctx context.Context, _, id, base string) (models.MoveCheck, error) {
	dst := r.mn.peer
	dst.lock.Lock()
	c, err := dst.n.svc.CheckActivation(ctx, id, base)
	dst.lock.Unlock()
	if hook := r.mn.w.onCheck; hook != nil && base != "" {
		hook()
	}
	return c, err
}

func (r modelRelay) Peers(string, string) (bool, error) { return false, nil }

// restartAgent is the agent after a crash: a new service on the same
// database and disk, and its start sweep. The caller holds mn.lock.
func (mn *mnode) restartAgent() {
	mn.w.note("%s agent restart", mn.name)
	if t, ok := mn.tasks[mn.busy]; ok {
		// Its running task is interrupted. A jail's stop is finished before
		// the agent serves its socket (completeStop); a VM's shutdown goes
		// on by itself.
		t.Status = models.TaskInterrupted
		t.Error = &models.TaskError{Code: tasks.CodeAgentRestart, Message: "the agent restarted before this task finished; it was not resumed"}
		mn.tasks[mn.busy], mn.busy = t, ""
		if t.Type == models.TaskContainerStop {
			mn.life++
			mn.n.guests.set(mn.w.guest, false, "", "")
		}
	}
	mn.n.restart()
	mn.startHA()
	if err := mn.n.svc.Sweep(context.Background()); err != nil {
		mn.w.fail("sweep on %s: %v", mn.name, err)
	}
	mn.w.check("restart " + mn.name)
}

func (mn *mnode) startMover() {
	mn.w.note("%s mover start", mn.name)
	agent := guestmover.Agent(modelAgent{mn})
	if mn.agent != nil {
		agent = mn.agent
	}
	mn.mover = guestmover.New(guestmover.Options{HA: modelHA{mn}, Agent: agent, Relay: modelRelay{mn},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), RetryEvery: max(mn.w.retry, 3*time.Millisecond), StallAfter: cmp.Or(mn.w.stall, time.Hour),
		PollWait: mn.w.pollWait(), Poll: time.Millisecond, StartFor: mn.w.startFor, Quorum: mn.quorum})
	ctx, cancel := context.WithCancel(context.Background())
	mn.stop, mn.done = cancel, make(chan struct{})
	mn.w.mu.Lock()
	mn.judged = false
	mn.w.mu.Unlock()
	mn.startSetting()
	go func(m *guestmover.Mover, done chan struct{}) { defer close(done); m.Follow(ctx) }(mn.mover, mn.done)
}

// quorum is skep-api's own quorum check on a node.
func (mn *mnode) quorum() bool {
	mn.w.mu.Lock()
	defer mn.w.mu.Unlock()
	return !mn.w.noQuorum || mn != mn.w.nodes[0]
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (mn *mnode) stopMover() {
	mn.stop()
	mn.stopSetting()
	<-mn.done
	mn.mover.Stop()
	mn.lock.Lock()
	defer mn.lock.Unlock()
	if t, ok := mn.newest(); ok && (t.Type == "other" || (strings.HasSuffix(t.Type, ".start") && t.Status == models.TaskInterrupted)) {
		mn.leftBy = t.ID
	}
}

// newest is the newest task on the guest's own resource, as the mover
// counts them (owed).
func (mn *mnode) newest() (models.Task, bool) {
	for i := len(mn.order) - 1; i >= 0; i-- {
		if t := mn.tasks[mn.order[i]]; t.ResourceType == mn.w.kind {
			if t.Type == models.TaskGuestHASet || (strings.HasSuffix(t.Type, ".start") && t.Status == models.TaskFailed && (t.Error.Code == models.CodeHANoLease || t.Error.Code == models.CodeClusterStateUnknown)) {
				continue
			}
			res, known := t.Result.(result)
			if t.Type == models.TaskGuestLeaveCancel && (t.Status == models.TaskFailed || (t.Status == models.TaskSucceeded && known && !res.Changed)) {
				continue // it failed or found no row; the mover passes over it, too
			}
			return t.Task, true
		}
	}
	return models.Task{}, false
}

// check is the invariants after every change (D39): at most one agent
// would start the guest, it is never active on two nodes, nor on the old
// one once the owner has changed (amendment 10), and no dataset was
// destroyed.
func (w *world) check(after string) {
	if w.served {
		return
	}
	ctx := context.Background()
	startable, running := 0, 0
	for _, mn := range w.nodes {
		g := mn.n.guests
		g.mu.Lock()
		_, v := g.vms[w.guest]
		_, c := g.cts[w.guest]
		r := g.running[w.guest]
		g.mu.Unlock()
		row, hasRow, err := mn.n.moves.Get(ctx, w.guest)
		if err != nil {
			w.fail("after %s: reading %s's row: %v", after, mn.name, err)
		}
		if e, found, err := mn.ha.store.Elsewhere(ctx, w.guest); err != nil || found {
			w.fail("after %s: an honest guest has a finding on %s: %+v %v", after, mn.name, e, err)
		}
		if (v || c) && !hasRow {
			startable++
		}
		if r {
			running++
		}
		if r && hasRow && row.State != models.MoveLeaving {
			w.fail("after %s: %s runs the guest with a %s row", after, mn.name, row.State)
		}
		mn.n.disk.mu.Lock()
		destroyed := len(mn.n.disk.destroyed)
		mn.n.disk.mu.Unlock()
		if destroyed > 0 {
			w.fail("after %s: %s destroyed a dataset", after, mn.name)
		}
	}
	w.mu.Lock()
	g, _ := w.m.GuestByID(w.guest)
	s, _ := w.m.GuestSettings(w.guest)
	w.mu.Unlock()
	for _, mn := range w.nodes {
		if here, _ := (modelAgent{mn}).look(w.guest); here && s.HA != nil && g.Owner == mn.n.id && mn.flag() == nil {
			w.fail("after %s: HA is on and its owner %s has no flag", after, mn.name)
		}
	}
	if _, active := (modelAgent{w.nodes[0]}).look(w.guest); active && g.Owner == w.nodes[1].n.id {
		w.fail("after %s: the guest is active on its old owner", after)
	}
	if startable > 1 || running > 1 {
		w.fail("after %s: %d agents would start the guest, %d run it", after, startable, running)
	}
	copies := 0
	for _, mn := range w.nodes {
		mn.n.disk.mu.Lock()
		if t := mn.n.disk.trees[w.guest]; t != nil && t.place != "" && len(t.snaps) > 0 {
			copies++
		}
		mn.n.disk.mu.Unlock()
	}
	if copies == 0 {
		w.fail("after %s: no complete copy is left", after)
	}
}

// dbs are a worker's two databases, wiped for each seed.
type dbs struct{ a, b *sql.DB }

// newWorld is one seed's run on wiped nodes.
func newWorld(t *testing.T, seed int64, breaks string, d dbs) *world {
	w := &world{t: t, seed: seed, rng: rand.New(rand.NewSource(seed)), faults: true, breaks: breaks}
	a, b := nodeOn(t, "smith", d.a), nodeOn(t, "langrishe", d.b)
	agents := &sync.Mutex{}
	w.nodes = [2]*mnode{{w: w, n: a, name: "a", lock: agents, tasks: map[string]models.TaskDetail{}},
		{w: w, n: b, name: "b", lock: agents, tasks: map[string]models.TaskDetail{}}}
	w.nodes[0].peer, w.nodes[1].peer = w.nodes[1], w.nodes[0]
	for _, mn := range w.nodes {
		mn.n.quick, mn.n.look = true, mn.look
		mn.cluster.rng = w.rng
		mn.n.restart()
		mn.startHA()
	}
	if seed%4 == 0 {
		w.kind, w.guest = hostops.OwnerVM, vmID
		a.addVM([]byte("vars"))
		b.replicaOf(a, hostops.OwnerVM, vmID, baseOf([]string{"", "disk0"}, "skep-repl-5", "5"))
		a.guests.running[vmID] = seed%8 == 0
		if seed%8 == 0 {
			// How A's agent shows the running VM when the move begins: as it
			// is; stopping, after a stop that timed out, for good or with the
			// power-off still to come; starting; unknown.
			switch seed / 8 % 5 {
			case 1:
				a.guests.set(vmID, true, models.VMStopping, models.VMStopped)
				w.deaf = true
			case 2:
				a.guests.set(vmID, true, models.VMStopping, models.VMStopped)
				w.slow = true
			case 3:
				a.guests.set(vmID, true, models.VMStarting, models.VMRunning)
			case 4:
				a.guests.set(vmID, true, models.VMUnknown, models.VMRunning)
			}
		}
	} else {
		w.kind, w.guest = hostops.OwnerContainer, jailID
		a.addJail()
		b.replicaOf(a, hostops.OwnerContainer, jailID, baseOf([]string{""}, "skep-repl-3", "3"))
		a.guests.running[jailID] = seed%3 != 0
	}
	if seed%5 == 0 {
		b.disk.parents = map[string]bool{} // B never held a guest
	}
	w.after = map[int64]string{0: "target", 1: "delete"}[seed%7]
	w.lateStarts = int(seed % 6)
	w.setup()
	for _, n := range []*node{a, b} {
		for id := range n.guests.vms {
			n.row(id, hostops.OwnerVM)
		}
		for id := range n.guests.cts {
			n.row(id, hostops.OwnerContainer)
		}
	}
	return w
}

// The limits of the settling loop. Time alone says nothing about Skep: on a
// starved machine ten seconds are a few rounds. A seed has not settled after
// settleFor and settleRounds, or after settleAtMost in any case. With -race
// the loop goes round 276 times in ten seconds on an idle machine (3,500
// without): settleRounds is half of that.
const (
	settleFor    = 10 * time.Second
	settleRounds = 138
	settleAtMost = time.Minute
)

// overdue says whether the settling loop has gone on for long enough.
func overdue(breaks string, d time.Duration, rounds int) bool {
	if breaks == breakMover || breaks == breakBoth {
		return d > time.Second // such a mover leaves guests down
	}
	return d > settleAtMost || (d > settleFor && rounds >= settleRounds)
}

// runSeed is D39 for one seed: the move with faults, then the settling
// with none, then the end checks. It returns the failure, or "".

func runSeedOutcome(t *testing.T, seed int64, breaks string, d dbs) (failure, outcome string) {
	w := newWorld(t, seed, breaks, d)
	w.startFor = time.Duration(10+seed%4*10) * time.Millisecond
	defer func() { outcome = w.outcome }()
	for _, mn := range w.nodes {
		mn.startMover()
	}
	a := w.nodes[0]
	ctx := context.Background()
	endHA := w.withHA(seed)
	if seed%4 == 1 {
		w.changeHA()
	}
	wasRunning := a.n.guests.running[w.guest]
	_, err := a.mover.Start(moveCtx(ctx), w.kind, w.guest, models.MoveRequest{To: w.nodes[1].n.id})
	started := err == nil
	// The faults go on for a while, with restarts and an operator's abort.
	steps := 5 + w.intn(40)
	for i := 0; i < steps; i++ {
		time.Sleep(time.Millisecond)
		w.powerOffSlow()
		switch w.intn(12) {
		case 0:
			mn := w.nodes[w.intn(2)]
			mn.stopMover()
			mn.startMover()
		case 1:
			mn := w.nodes[w.intn(2)]
			mn.lock.Lock()
			mn.restartAgent()
			mn.lock.Unlock()
		case 2:
			if v, err := a.mover.Show(ctx, w.kind, w.guest); err == nil && v.Moving {
				_, _ = a.mover.Abort(moveCtx(ctx), w.kind, w.guest, v.MoveID)
			}
		case 3:
			w.removeWhileBusy()
		case 4:
			w.operatorStops()
		case 5:
			w.runnerDies()
		case 6, 7:
			w.setHA(w.intn(2) == 0)
		}
	}
	w.mu.Lock()
	w.faults = false
	w.mu.Unlock()
	w.pending.Wait()
	// No fault: everything settles.
	begun := time.Now()
	for rounds := 1; ; rounds++ {
		if f := w.failure(); f != "" {
			break
		}
		if w.settled() && w.runsAgain(wasRunning) && w.haAgrees() == "" {
			break
		}
		w.upkeep()
		// Each agent's sweep loop (once a minute on a real agent).
		for _, mn := range w.nodes {
			mn.lock.Lock()
			if err := mn.n.svc.Sweep(context.Background()); err != nil {
				w.fail("sweep on %s: %v", mn.name, err)
			}
			mn.w.check("sweep " + mn.name)
			mn.lock.Unlock()
		}
		if overdue(breaks, time.Since(begun), rounds) {
			w.fail("not settled (ran before: %v; HA: %q): %s", wasRunning, w.haAgrees(), w.describe())
			w.explain()
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	for _, mn := range w.nodes {
		mn.stopMover()
	}
	w.stops.Wait()
	endHA()
	if f := w.failure(); f != "" {
		return f, ""
	}
	if how := w.haAgrees(); how != "" {
		w.fail("at the end: %s", how)
	}
	w.end(started, wasRunning)
	w.explain()
	w.outcome = "refused"
	if w.after == "delete" && w.afterDone {
		w.outcome = "completed/"
	}
	if s, _ := w.m.GuestSettings(w.guest); s.LastMove != nil {
		w.outcome = s.LastMove.Result + "/" + s.LastMove.Detail
		if !started {
			w.outcome += "+appeared after Start gave up"
		}
	}
	if w.afterDone {
		w.outcome += "+" + w.after
	}
	if w.outcomeLeft {
		w.outcome += "+left down"
	}
	if s, _ := w.m.GuestSettings(w.guest); s.HA != nil {
		w.outcome += "+HA"
	}
	return w.failure(), ""
}

// powerOffSlow begins the power-off of a VM that was stopping before the
// move, once its leave row says that it ran.
func (w *world) powerOffSlow() {
	a := w.nodes[0]
	a.lock.Lock()
	defer a.lock.Unlock()
	if _, has, _ := a.n.moves.Get(context.Background(), w.guest); w.slow && has {
		w.slow = false
		a.powerOffLater(w.guest, time.Duration(w.intn(6000))*time.Microsecond)
	}
}

// operatorStops is an operator's stop on the old node while the guest
// leaves, which the gate accepts. One asked after the cancel would leave
// the guest down, as the operator then wants: the row is read and the stop
// submitted in one step.
func (w *world) operatorStops() {
	ctx, a := context.Background(), w.nodes[0]
	a.lock.Lock()
	defer a.lock.Unlock()
	if _, has, _ := a.n.moves.Get(ctx, w.guest); has {
		w.note("an operator's stop")
		_, _ = modelAgent{a}.act(ctx, w.kind, w.guest, w.kind+".stop", false)
	}
}

// runnerDies leaves a leaving VM's instance alive without its runner: the
// agent shows it failed, and only a force-stop ends it.
func (w *world) runnerDies() {
	a := w.nodes[0]
	a.lock.Lock()
	defer a.lock.Unlock()
	_, has, _ := a.n.moves.Get(context.Background(), w.guest)
	if _, active := (modelAgent{a}).look(w.guest); has && active && w.kind == hostops.OwnerVM && a.busy == "" {
		a.life++
		w.deaf = true
		a.n.guests.set(w.guest, true, models.VMFailed, "")
		w.note("a the VM's runner died")
	}
}

// removeWhileBusy is an operator's delete racing the move: guest.remove
// while the state shows the guest moving or its activation pending. The
// state machine must refuse it (D5).
func (w *world) removeWhileBusy() {
	w.mu.Lock()
	defer w.mu.Unlock()
	s, _ := w.m.GuestSettings(w.guest)
	g, ok := w.m.GuestByID(w.guest)
	if !ok || !s.Busy() {
		return
	}
	if _, err := w.apply(clusterstate.TypeGuestRemove, "rm-"+strconv.FormatUint(w.idx, 10), clusterstate.ActorSystem, g.Owner,
		clusterstate.GuestRemove{ID: w.guest, Owner: g.Owner}); err == nil {
		w.failed = cmpOr(w.failed, "guest.remove was applied while the guest moved")
	}
}

// upkeep is the target's replication upkeep: a ready replica record on the
// target the state names, not yet said ready, is said ready.
func (w *world) upkeep() {
	ctx := context.Background()
	w.mu.Lock()
	s, _ := w.m.GuestSettings(w.guest)
	w.mu.Unlock()
	if s.Replication == nil || len(s.ReplicaReady) > 0 {
		return
	}
	for _, mn := range w.nodes {
		if mn.n.id != s.Replication.Target {
			continue
		}
		mn.lock.Lock()
		rec, ok, _ := mn.n.recs.Replica(ctx, w.guest)
		mn.lock.Unlock()
		if !ok || rec.State != models.ReplicaReady || rec.Base == nil {
			return
		}
		raw, _ := json.Marshal(haapi.ReadyData{GuestID: w.guest, Ready: true, Base: rec.Base.Snapshot, MissingBridges: []string{}})
		_, _ = modelHA{mn}.Write(ctx, haapi.WriteRequest{Type: clusterstate.TypeGuestReplicaReady, OpID: "ready-" + rec.Base.Snapshot,
			Actor: haapi.ActorReplication, Data: raw})
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// moveCtx is a user's request, as skep-api's routes carry it.
func moveCtx(ctx context.Context) context.Context {
	return agentproto.WithCaller(ctx, agentproto.Caller{ActorID: "u-1", ActorName: "andy", RequestID: "r1"})
}

func getenv(k string) string { return os.Getenv(k) }

func (w *world) failure() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.failed
}

// settled: no move, no activation, no row, no task of the move running.
func (w *world) settled() bool {
	w.mu.Lock()
	s, _ := w.m.GuestSettings(w.guest)
	w.mu.Unlock()
	if s.Moving != nil || s.Activation != nil || (len(s.ReplicaReady) == 0 && !w.isAfter()) {
		return false
	}
	for _, mn := range w.nodes {
		mn.lock.Lock()
		_, has, _ := mn.n.moves.Get(context.Background(), w.guest)
		mn.lock.Unlock()
		if has {
			return false
		}
	}
	return true
}

func (w *world) isAfter() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.afterDone
}

// deletedOnB: B's operator was to delete the guest, and has. after is read
// under w.mu with afterDone: operatorOnB clears it when HA is on, in
// whatever goroutine the move's entry was written.
func (w *world) deletedOnB() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.after == "delete" && w.afterDone
}

// runsAgain is the review's end condition (F13): a guest that ran before
// runs after, on whichever node owns it, unless the operator deleted it, or
// skep-api stopped when a task later than the cancel was the guest's newest
// (F5 leaves such a guest alone; counted as "left down").
func (w *world) runsAgain(wasRunning bool) bool {
	if !wasRunning || w.deletedOnB() {
		return true
	}
	for _, mn := range w.nodes {
		if exists, running := (modelAgent{mn}).look(w.guest); exists {
			mn.lock.Lock()
			g := mn.n.guests
			g.mu.Lock()
			if g.observed(w.guest) == models.VMStopping && !w.deaf && !w.slow {
				running = false // it is about to be down
			}
			g.mu.Unlock()
			t, _ := mn.newest()
			left := mn.leftBy != "" && mn.leftBy == t.ID && mn == w.nodes[0]
			if left && !running {
				w.outcomeLeft = true
			}
			mn.lock.Unlock()
			return running || left
		}
	}
	return false
}

func (w *world) describe() string {
	w.mu.Lock()
	s, _ := w.m.GuestSettings(w.guest)
	g, _ := w.m.GuestByID(w.guest)
	w.mu.Unlock()
	out := fmt.Sprintf("owner %s repl %+v ready %+v moving %+v activation %+v last %+v;", g.Owner, s.Replication, s.ReplicaReady, s.Moving, s.Activation, s.LastMove)
	for _, mn := range w.nodes {
		row, has, _ := mn.n.moves.Get(context.Background(), w.guest)
		rec, hasRec, _ := mn.n.recs.Replica(context.Background(), w.guest)
		mn.n.disk.mu.Lock()
		tree := fmt.Sprintf("%+v", mn.n.disk.trees[w.guest])
		mn.n.disk.mu.Unlock()
		exists, running := modelAgent{mn}.look(w.guest)
		out += fmt.Sprintf(" %s=%s guest %v running %v row %v %s, record %v %s base %+v, tree %s, health %q;", mn.name, mn.n.id, exists, running,
			has, row.State, hasRec, rec.State, rec.Base, tree, mn.mover.Health(context.Background()))
	}
	return out
}

// end is D39's end: the guest on exactly one node, startable, with its
// settings, and the inventory agrees.
func (w *world) end(started, wasRunning bool) {
	ctx := context.Background()
	g, ok := w.m.GuestByID(w.guest)
	s, _ := w.m.GuestSettings(w.guest)
	if w.after == "delete" && w.afterDone {
		for _, mn := range w.nodes {
			if exists, _ := (modelAgent{mn}).look(w.guest); exists {
				w.fail("%s holds the deleted guest", mn.name)
			}
		}
		if t := w.nodes[0].n.disk.trees[w.guest]; t == nil || t.place != "replica" {
			w.fail("the old copy of the deleted guest is not a replica: %+v", t)
		}
		return
	}
	if !ok {
		w.fail("the inventory lost the guest")
		return
	}
	var holder *mnode
	for _, mn := range w.nodes {
		exists, _ := modelAgent{mn}.look(w.guest)
		if exists {
			if holder != nil {
				w.fail("both nodes hold the guest")
				return
			}
			holder = mn
		}
	}
	if holder == nil {
		w.fail("no node holds the guest")
		return
	}
	if holder.n.id != g.Owner {
		w.fail("the inventory says %s owns the guest, %s holds it", g.Owner, holder.name)
	}
	other := holder.peer
	t := holder.n.disk.trees[w.guest]
	if t == nil || t.place != "guest" || !t.owner || t.replicaOf {
		w.fail("the holder's tree is not startable: %+v", t)
	}
	if w.afterDone {
		if s.Replication == nil || s.Replication.Target != thirdID {
			w.fail("B's operator's target is lost: %+v", s.Replication)
		}
	} else if s.Replication == nil || s.Replication.Target != other.n.id || s.Replication.IntervalS != 900 {
		w.fail("the replication setting does not name the other node: %+v", s.Replication)
	} else if rr := s.ReplicaReady; len(rr) != 1 || rr[0].Target != other.n.id || !rr[0].Ready {
		w.fail("the other node's replica is not said ready: %+v", rr)
	}
	if ot := other.n.disk.trees[w.guest]; ot == nil || ot.place != "replica" {
		w.fail("the other node's copy is not a replica: %+v", ot)
	} else if rec, ok, _ := other.n.recs.Replica(ctx, w.guest); !ok || rec.State != models.ReplicaReady {
		w.fail("the other node has no ready replica record")
	}
	if _, ok, _ := holder.n.recs.Replica(ctx, w.guest); ok {
		w.fail("the holder keeps a replica record")
	}
	if !started && holder != w.nodes[0] {
		w.fail("a move that was refused moved the guest")
	}
	if _, running := (modelAgent{holder}).look(w.guest); running && !wasRunning {
		w.fail("a guest that did not run was started")
	} else if !w.runsAgain(wasRunning) {
		w.fail("the guest ran before and does not run after")
	}
}

// D39 (V11): the model at 2,000 seeds; SKEP_MOVE_SEEDS asks for more.
func TestMoveModel(t *testing.T) {
	seeds := 2000
	if testing.Short() {
		seeds = 200
	}
	if v, err := strconv.Atoi(getenv("SKEP_MOVE_SEEDS")); err == nil && v > 0 {
		seeds = v
	}
	first := int64(1)
	if v, err := strconv.ParseInt(getenv("SKEP_MOVE_SEED_FROM"), 10, 64); err == nil {
		first = v
	}
	runModel(t, first, seeds, "")
}

func runModel(t *testing.T, first int64, seeds int, breaks string) map[int64]string {
	var mu sync.Mutex
	failed := map[int64]string{}
	outcomes := map[string]int{}
	workers := 8
	next := make(chan int64)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		d := dbs{a: newNode(t, "smith").db, b: newNode(t, "langrishe").db}
		go func() {
			defer wg.Done()
			for seed := range next {
				f, o := runSeedOutcome(t, seed, breaks, d)
				mu.Lock()
				outcomes[o]++
				mu.Unlock()
				if f != "" {
					mu.Lock()
					failed[seed] = f
					mu.Unlock()
					if breaks == "" {
						t.Errorf("seed %d: %s", seed, f)
					}
				}
			}
		}()
	}
	for s := first; s < first+int64(seeds); s++ {
		next <- s
	}
	close(next)
	wg.Wait()
	t.Logf("%d seeds from %d: outcomes %v", seeds, first, outcomes)
	return failed
}

// ReplicaBase is this node's replica's base. Only V11's break (c) asks:
// a mover that activates with no activation pending has no base from the
// state.
func (a modelAgent) ReplicaBase(id string) string {
	a.mn.lock.Lock()
	defer a.mn.lock.Unlock()
	return a.mn.n.recBase(id)
}

// scenario is one fixed run with no random fault: a running jail on A,
// replicated to B.
func scenario(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, 1, "", dbs{a: newNode(t, "smith").db, b: newNode(t, "langrishe").db})
	w.faults, w.after, w.lateStarts = false, "", 0
	w.startPlan = map[string][]string{}
	if w.kind != hostops.OwnerContainer || !w.nodes[0].n.guests.running[w.guest] {
		t.Fatal("seed 1 is not a running jail")
	}
	return w
}

// settle waits, with every mover running, for the guest to be at rest.
func (w *world) settle(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !w.settled() {
		if f := w.failure(); f != "" {
			t.Fatal(f)
		}
		if time.Now().After(deadline) {
			w.mu.Lock()
			trace := strings.Join(w.trace, "\n\t")
			w.mu.Unlock()
			t.Fatalf("not settled: %s\n\t%s", w.describe(), trace)
		}
		w.upkeep()
		time.Sleep(2 * time.Millisecond)
	}
	if f := w.failure(); f != "" {
		t.Fatal(f)
	}
}

func (w *world) stopMovers() {
	for _, mn := range w.nodes {
		mn.stopMover()
	}
}

// nameClash gives B another jail of the guest's name (D17).
func (w *world) nameClash() {
	g := w.nodes[1].n.guests
	g.mu.Lock()
	g.cts["f0000000-0000-4000-8000-000000000003"] = models.Container{ID: "f0000000-0000-4000-8000-000000000003", Name: "web1"}
	g.mu.Unlock()
}

// onA is the end state of a move that did not happen: the guest on A,
// running, no row, owner A, the move ended aborted with detail.
func (w *world) onA(t *testing.T, detail string) {
	t.Helper()
	ctx := context.Background()
	a := w.nodes[0]
	// settled is true once the leave row is cancelled; the mover starts
	// the guest right after that, so its start is waited for here.
	deadline := time.Now().Add(5 * time.Second)
	exists, running := modelAgent{a}.look(w.guest)
	for (!exists || !running) && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
		exists, running = modelAgent{a}.look(w.guest)
	}
	w.mu.Lock()
	g, _ := w.m.GuestByID(w.guest)
	s, _ := w.m.GuestSettings(w.guest)
	w.mu.Unlock()
	if !exists || !running || g.Owner != a.n.id {
		t.Fatalf("the guest is not running on A: exists %v running %v owner %s", exists, running, g.Owner)
	}
	if detail == "" {
		if s.LastMove != nil {
			t.Fatalf("a move was recorded: %+v", s.LastMove)
		}
	} else if s.LastMove == nil || s.LastMove.Result != clusterstate.MoveAborted || s.LastMove.Detail != detail {
		t.Fatalf("last move %+v, want aborted %s", s.LastMove, detail)
	}
	for _, mn := range w.nodes {
		if _, has, _ := mn.n.moves.Get(ctx, w.guest); has {
			t.Fatalf("%s keeps a move row", mn.name)
		}
	}
	if rec, ok, _ := w.nodes[1].n.recs.Replica(ctx, w.guest); !ok || rec.State != models.ReplicaReady {
		t.Fatal("B's replica is gone")
	}
}

// V7: a D18 clash on the target ends the move, before guest.moving
// (nothing is written) and after it (the abort), and the guest runs on A.
func TestMoveActivationClash(t *testing.T) {
	ctx := context.Background()
	t.Run("before", func(t *testing.T) {
		w := scenario(t)
		w.nameClash()
		for _, mn := range w.nodes {
			mn.startMover()
		}
		defer w.stopMovers()
		idx := w.idx
		_, err := w.nodes[0].mover.Start(moveCtx(ctx), w.kind, w.guest, models.MoveRequest{To: w.nodes[1].n.id})
		wantRefusal(t, err, models.CodeActivationRefused, models.ReasonNameInUse)
		if w.idx != idx {
			t.Fatal("a refused move wrote an entry")
		}
		w.onA(t, "")
	})
	t.Run("after started", func(t *testing.T) {
		w := scenario(t)
		w.hook = func(typ string, data json.RawMessage) {
			if typ == clusterstate.TypeGuestMoving && strings.Contains(string(data), `"started"`) {
				w.nameClash()
			}
		}
		for _, mn := range w.nodes {
			mn.startMover()
		}
		defer w.stopMovers()
		if _, err := w.nodes[0].mover.Start(moveCtx(ctx), w.kind, w.guest, models.MoveRequest{To: w.nodes[1].n.id}); err != nil {
			t.Fatal(err)
		}
		w.settle(t)
		w.onA(t, "activation_refused")
	})
}

// countingAgent fails the test on any task while armed.
type countingAgent struct {
	modelAgent
	t     *testing.T
	armed *bool
	mu    *sync.Mutex
}

func (c countingAgent) SubmitMove(ctx context.Context, typ string, req models.GuestMoveRequest) (models.Task, error) {
	c.mu.Lock()
	armed := *c.armed
	c.mu.Unlock()
	if armed {
		c.t.Errorf("%s was asked from a state that is not current", typ)
	}
	return c.modelAgent.SubmitMove(ctx, typ, req)
}

func (c countingAgent) Start(ctx context.Context, kind, id string) (models.Task, error) {
	c.mu.Lock()
	armed := *c.armed
	c.mu.Unlock()
	if armed {
		c.t.Errorf("a start was asked from a state that is not current")
	}
	return c.modelAgent.Start(ctx, kind, id)
}

// V8: unknown outcomes and restarts.
func TestMoveUnknownAndRestart(t *testing.T) {
	ctx := context.Background()
	// The owner entry is applied, its answer lost, and A's skep-api stops
	// at once: the new A finds owner B, converts its copy; B activates.
	t.Run("owner answer lost", func(t *testing.T) {
		w := scenario(t)
		w.lostAfter = clusterstate.TypeGuestOwner
		a := w.nodes[0]
		w.hook = func(typ string, _ json.RawMessage) {
			if typ == clusterstate.TypeGuestOwner {
				go func() { a.stopMover(); a.startMover() }()
			}
		}
		for _, mn := range w.nodes {
			mn.startMover()
		}
		defer w.stopMovers()
		if _, err := a.mover.Start(moveCtx(ctx), w.kind, w.guest, models.MoveRequest{To: w.nodes[1].n.id}); err != nil {
			t.Fatal(err)
		}
		w.settle(t)
		w.end(true, true)
		if f := w.failure(); f != "" {
			t.Fatal(f)
		}
		g, _ := w.m.GuestByID(w.guest)
		if g.Owner != w.nodes[1].n.id {
			t.Fatal("the guest did not move")
		}
		if _, running := (modelAgent{w.nodes[1]}).look(w.guest); !running {
			t.Fatal("the guest does not run on B")
		}
	})
	// The started entry's answer is lost and A's skep-api stops before
	// the leave: the new A finds a move it does not run, and aborts it.
	t.Run("started answer lost", func(t *testing.T) {
		w := scenario(t)
		w.lostAfter = clusterstate.TypeGuestMoving
		a := w.nodes[0]
		w.hook = func(typ string, _ json.RawMessage) {
			if typ == clusterstate.TypeGuestMoving {
				w.mu.Lock()
				w.hook = nil
				w.mu.Unlock()
				go func() { a.stopMover(); a.startMover() }()
			}
		}
		for _, mn := range w.nodes {
			mn.startMover()
		}
		defer w.stopMovers()
		_, _ = a.mover.Start(moveCtx(ctx), w.kind, w.guest, models.MoveRequest{To: w.nodes[1].n.id})
		w.settle(t)
		w.onA(t, "restarted")
	})
	// A leave row left by a skep-api that stopped mid-move, and a state
	// that is not current: nothing is cancelled, converted or started
	// until the state is current; then the move aborts and the guest runs
	// on A again.
	t.Run("no cancel from a state not current", func(t *testing.T) {
		w := scenario(t)
		a := w.nodes[0]
		raw, _ := json.Marshal(map[string]any{"guest_id": w.guest, "move_id": "c0000000-0000-4000-8000-0000000000c1", "phase": "started",
			"to": w.nodes[1].n.id, "was_running": true})
		if _, err := (modelHA{a}).Write(moveCtx(ctx), haapi.WriteRequest{Type: clusterstate.TypeGuestMoving, OpID: "s1", Actor: "user:andy", Data: raw}); err != nil {
			t.Fatal(err)
		}
		if _, err := (modelAgent{a}).SubmitMove(ctx, models.TaskGuestLeave, models.GuestMoveRequest{Kind: w.kind, GuestID: w.guest,
			MoveID: "c0000000-0000-4000-8000-0000000000c1", ClusterID: modelCluster}); err != nil {
			t.Fatal(err)
		}
		if _, err := (modelAgent{a}).Stop(ctx, w.kind, w.guest, false); err != nil {
			t.Fatal(err)
		}
		// The last copy: the row has a base, so a converter would act.
		if tk, err := (modelRelay{a}).RunMove(ctx, w.kind, w.guest, "c0000000-0000-4000-8000-0000000000c1", true); err != nil || a.tasks[tk.ID].Status != models.TaskSucceeded {
			t.Fatalf("copy: %v %+v", err, a.tasks[tk.ID])
		}
		if rows, _ := a.n.svc.Rows(ctx); len(rows) != 1 || rows[0].Base == "" {
			t.Fatalf("the row has no base: %+v", rows)
		}
		w.notCurrent = true
		armed, mu := true, &sync.Mutex{}
		a.mover = guestmover.New(guestmover.Options{HA: modelHA{a}, Agent: countingAgent{modelAgent{a}, t, &armed, mu}, Relay: modelRelay{a},
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), RetryEvery: 3 * time.Millisecond, StallAfter: time.Hour,
			PollWait: 10 * time.Millisecond, Poll: time.Millisecond})
		actx, cancel := context.WithCancel(ctx)
		a.stop, a.done = cancel, make(chan struct{})
		go func() { defer close(a.done); a.mover.Follow(actx) }()
		w.nodes[1].startMover()
		defer w.stopMovers()
		time.Sleep(300 * time.Millisecond)
		if _, has, _ := a.n.moves.Get(ctx, w.guest); !has {
			t.Fatal("the leave row went while the state was not current")
		}
		mu.Lock()
		armed = false
		mu.Unlock()
		w.mu.Lock()
		w.notCurrent = false
		w.mu.Unlock()
		w.settle(t)
		w.onA(t, "restarted")
	})
}

// Two reads in flight at once can come back out of order: an answer older
// than one the mover has seen is never acted on. Here A's read right after
// its guest.owner applied answers the state from before the move began
// (owner A, no move): it must not take that for an abort that won.
// The movers with skep-api's own ha-read wait (guestmover.PollWait, and a
// longer one asked, which New brings down to it): the fake refuses a wait
// skep-cluster refuses, so a wait above haapi.MaxWait fails here as it
// did on the lab, where every long-poll read was refused and the move
// stalled at marking.
func TestMoveWithProductionPollWait(t *testing.T) {
	for _, asked := range []time.Duration{guestmover.PollWait, 10 * time.Second} {
		t.Run(asked.String(), func(t *testing.T) {
			ctx := context.Background()
			w := scenario(t)
			w.poll = asked
			for _, mn := range w.nodes {
				mn.startMover()
			}
			defer w.stopMovers()
			if _, err := w.nodes[0].mover.Start(moveCtx(ctx), w.kind, w.guest, models.MoveRequest{To: w.nodes[1].n.id}); err != nil {
				t.Fatal(err)
			}
			w.settle(t)
			w.end(true, true)
			if f := w.failure(); f != "" {
				t.Fatal(f)
			}
			if s, _ := w.m.GuestSettings(w.guest); s.LastMove == nil || s.LastMove.Result != clusterstate.MoveCompleted {
				t.Fatalf("the move did not complete: %+v", s.LastMove)
			}
		})
	}
}

func TestMoveOlderAnswer(t *testing.T) {
	ctx := context.Background()
	w := scenario(t)
	a := w.nodes[0]
	before := modelHA{a}.answer()
	w.stale = map[string]*haapi.Answer{}
	w.hook = func(typ string, _ json.RawMessage) {
		if typ == clusterstate.TypeGuestOwner {
			w.mu.Lock()
			w.stale["a"] = &before
			w.hook = nil
			w.mu.Unlock()
		}
	}
	for _, mn := range w.nodes {
		mn.startMover()
	}
	defer w.stopMovers()
	if _, err := a.mover.Start(moveCtx(ctx), w.kind, w.guest, models.MoveRequest{To: w.nodes[1].n.id}); err != nil {
		t.Fatal(err)
	}
	w.settle(t)
	w.end(true, true)
	if f := w.failure(); f != "" {
		t.Fatal(f)
	}
	if g, _ := w.m.GuestByID(w.guest); g.Owner != w.nodes[1].n.id {
		t.Fatal("the guest did not move")
	}
}

// A's skep-api restarts after B's activation, before A converted, and its
// first answer still shows the move under way: it takes the move up, its
// abort loses to the owner change, and it converts with the base of its
// agent's leave row (the activation that carried the base is gone).
func TestMoveTakenUpAfterTheActivation(t *testing.T) {
	ctx := context.Background()
	w := scenario(t)
	a := w.nodes[0]
	var during haapi.Answer
	w.stale = map[string]*haapi.Answer{}
	w.refuseTask = map[string]int{models.TaskGuestToReplica: 1 << 30}
	w.hook = func(typ string, data json.RawMessage) {
		switch {
		case typ == clusterstate.TypeGuestMoving && strings.Contains(string(data), `"started"`):
			w.mu.Lock()
			during = modelHA{a}.answer()
			w.mu.Unlock()
		case typ == clusterstate.TypeGuestActivated:
			w.mu.Lock()
			w.hook = nil
			w.mu.Unlock()
			go func() {
				a.stopMover()
				w.mu.Lock()
				w.refuseTask = nil
				w.stale["a"] = &during
				w.mu.Unlock()
				a.startMover()
			}()
		}
	}
	for _, mn := range w.nodes {
		mn.startMover()
	}
	defer w.stopMovers()
	if _, err := a.mover.Start(moveCtx(ctx), w.kind, w.guest, models.MoveRequest{To: w.nodes[1].n.id}); err != nil {
		t.Fatal(err)
	}
	w.settle(t)
	w.end(true, true)
	if f := w.failure(); f != "" {
		t.Fatal(f)
	}
}
