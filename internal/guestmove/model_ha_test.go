package guestmove

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/guestha"
	"github.com/greenbeanorg/skep/internal/ha"
	"github.com/greenbeanorg/skep/internal/hasetting"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// HA for the guest in the model of a move (ADR 0014 amendment 13): the real
// flag, start rule and regular look on each node, over its real database,
// and the real service that turns HA on and off in each node's skep-api.
// The new conditions:
//
//	(i)   no node ever has a finding: every guest here is honest;
//	(ii)  at the end the flag and the state agree, and only the owner has
//	      a flag;
//	(iii) an HA guest starts only on its owner;
//	(iv)  an HA that was turned off, and answered so, does not come back by
//	      itself;
//	(v)   a flag is removed only when the state shows HA off;
//	(vi)  while the state shows HA on, the owner has the flag.

// haNode is HA's part of one node.
type haNode struct {
	store   *database.HAStore
	mu      sync.Mutex // guards svc for the look's loop
	svc     *guestha.Service
	setting *hasetting.Service
	settled chan struct{} // the settling loop has ended
	stop    context.CancelFunc
	guest   chan struct{} // the lock a guest's settings share
}

// quiet is a task's reporter that reports nothing.
type quiet struct{}

func (quiet) Progress(string, any) {}

// regular marks the look's own reads: a real one takes its time.
type regular struct{}

// Read is the agent's read of its node's cluster.
func (mn *mnode) Read(ctx context.Context) (haapi.Answer, error) {
	slow := ctx.Value(regular{}) != nil
	if slow {
		mn.w.dawdle()
	}
	a, err := mn.look()
	if slow {
		mn.w.dawdle()
	}
	return a, err
}

// dawdle is a moment, now and then as long as a whole move.
func (w *world) dawdle() {
	w.mu.Lock()
	d := time.Duration(w.rng.Intn(500)) * time.Microsecond
	if w.faults && w.rng.Float64() < 0.15 {
		d = time.Duration(w.rng.Intn(40)) * time.Millisecond
	}
	w.mu.Unlock()
	time.Sleep(d)
}

// State is the node's lease, as the keeper has it.
func (mn *mnode) State() ha.State {
	w := mn.w
	w.mu.Lock()
	defer w.mu.Unlock()
	if mn.cluster.fault != clOK {
		return ha.State{Reason: "no lease (model)", ClusterID: modelCluster}
	}
	return ha.State{Held: true, RemainingMS: 40000, ClusterID: modelCluster}
}

// startHA is the agent's HA part after a start: a new service on the same
// database, and one look before the socket is served.
func (mn *mnode) startHA() {
	if mn.ha.store == nil {
		mn.ha.store = database.NewHAStore(mn.n.db, mn.n.moves)
	}
	svc, err := guestha.New(guestha.Options{Engine: new(tasks.Engine), Store: mn.ha.store, Cluster: mn, Lease: mn, NodeID: mn.n.id, AllowWithoutWatchdog: true,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: time.Now, AskEvery: 100 * time.Microsecond, AskFor: time.Millisecond})
	if err != nil {
		mn.w.t.Fatal(err)
	}
	mn.ha.mu.Lock()
	mn.ha.svc = svc
	mn.ha.mu.Unlock()
	mn.w.mu.Lock()
	ran := len(mn.cluster.history) > 0
	mn.w.mu.Unlock()
	if ran {
		if err := svc.Look(context.Background()); err != nil {
			mn.w.fail("the first look on %s: %v", mn.name, err)
		}
	}
}

// row puts a guest that the test made by hand into the tables.
func (n *node) row(id, kind string) {
	if _, err := n.db.Exec(`INSERT INTO fake_guests (id, kind) VALUES (?, ?)`, id, kind); err != nil {
		n.t.Fatal(err)
	}
}

func (mn *mnode) flag() *models.HAFlag {
	f, ok, err := mn.ha.store.Flag(context.Background(), mn.w.guest)
	if err != nil {
		mn.w.t.Errorf("reading %s's flag: %v", mn.name, err)
	}
	if !ok {
		return nil
	}
	return &f
}

// mayStart is condition (iii), against the state itself, which no confirmed
// answer is ahead of. The caller holds the agents' lock.
func (mn *mnode) mayStart() {
	w := mn.w
	flagged := mn.flag() != nil
	w.mu.Lock()
	g, _ := w.m.GuestByID(w.guest)
	s, _ := w.m.GuestSettings(w.guest)
	w.mu.Unlock()
	if (flagged || s.HA != nil) && g.Owner != mn.n.id {
		w.fail("%s starts an HA guest that it does not own", mn.name)
	}
}

// lateFor is how long a request may be on its way to the leader.
const lateFor = 6 * time.Millisecond

// late sends the entry over a slow network, now and then: it reaches the
// leader after others that were sent later, or, lateFor after it was sent,
// not at all, whatever has become of its sender.
func (w *world) late(h modelHA, req haapi.WriteRequest, data any) bool {
	delay, ok := w.delayed(0.1)
	if !ok {
		return false
	}
	sent := time.Now()
	go func() {
		defer w.pending.Done()
		time.Sleep(delay * 7 / 20)
		w.mu.Lock()
		if time.Since(sent) >= lateFor {
			w.mu.Unlock()
			return
		}
		before, after := w.haOrderLocked()
		w.mu.Unlock()
		defer after()
		before()
		h.commit(req, data, "late ")
	}()
	return true
}

// haOrder is the leader's log: a guest.ha entry commits after every one
// that reached the leader before it.
func (w *world) haOrder() (before, after func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.haOrderLocked()
}

func (w *world) haOrderLocked() (before, after func()) {
	prev, mine := w.haTail, make(chan struct{})
	w.haTail = mine
	return func() {
		if prev != nil {
			<-prev
		}
	}, func() { close(mine) }
}

// cameBack is condition (iv); the caller holds w.mu.
func (w *world) cameBack(typ string, r clusterstate.Result, err error) {
	if typ != clusterstate.TypeGuestHA || err != nil || r.Duplicate || !w.ackedOff {
		return
	}
	if s, _ := w.m.GuestSettings(w.guest); s.HA != nil {
		w.failed = cmpOr(w.failed, "HA came back on after it was turned off")
	}
}

// HAGuests and SetHA are the agent as the setting's service asks it.
func (a modelAgent) HAGuests(ctx context.Context) (models.AgentHA, error) {
	if a.mn.w.roll(0.05) {
		return models.AgentHA{}, unavailable
	}
	a.mn.lock.Lock()
	defer a.mn.lock.Unlock()
	return a.mn.ha.svc.State(ctx)
}

func (a modelAgent) SetAsides(context.Context) (models.SetAsideList, error) {
	return models.SetAsideList{}, nil
}

func (a modelAgent) SetHA(ctx context.Context, req models.HATask) (models.Task, error) {
	mn, w := a.mn, a.mn.w
	if w.roll(0.05) {
		return models.Task{}, unavailable
	}
	mn.lock.Lock()
	defer mn.lock.Unlock()
	payload := []byte(fmt.Sprintf(`{"kind":%q,"guest_id":%q,"form":%q,"op_id":%q}`, req.Kind, req.GuestID, req.Form, req.OpID))
	if err := mn.n.svc.Gate(ctx, tasks.Request{Type: models.TaskGuestHASet, ResourceType: req.Kind, ResourceID: req.GuestID, Payload: payload}); err != nil {
		return models.Task{}, err
	}
	if err := mn.taken(); err != nil {
		return models.Task{}, err
	}
	had := mn.flag() != nil
	on := func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		s, _ := w.m.GuestSettings(w.guest)
		return s.HA != nil
	}
	before := on()
	_, err := mn.ha.svc.RunSet(context.Background(), tasks.Task{Type: models.TaskGuestHASet, Payload: payload}, quiet{})
	w.note("%s guest.ha.set %s: %v", mn.name, req.Form, err)
	// An off may have been applied while the task asked.
	if req.Form == models.HAFormOff && err == nil && had && before && on() {
		w.fail("%s removed the flag of a guest with HA on", mn.name)
	}
	done := a.finish(models.TaskGuestHASet, err, nil)
	if w.roll(0.05) {
		return models.Task{}, unavailable // done, its answer lost
	}
	return done, nil
}

// LockGuest and TryLockGuest are the replication service's lock.
func (r modelRelay) LockGuest(ctx context.Context, _ string) (func(), error) {
	select {
	case r.mn.ha.guest <- struct{}{}:
		return func() { <-r.mn.ha.guest }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r modelRelay) TryLockGuest(string) (func(), bool) {
	select {
	case r.mn.ha.guest <- struct{}{}:
		return func() { <-r.mn.ha.guest }, true
	default:
		return nil, false
	}
}

func (mn *mnode) peers() (peerapi.PeersAnswer, bool) {
	a := peerapi.PeersAnswer{ClusterID: modelCluster, NodeID: mn.n.id, Current: true}
	for _, id := range []string{mn.w.nodes[0].n.id, mn.w.nodes[1].n.id, thirdID} {
		a.Peers = append(a.Peers, peerapi.Peer{NodeID: id, Name: id[:4], State: "member", RaftServer: true})
	}
	return a, true
}

// startSetting and stopSetting are HA's part of a skep-api process. Its
// settling rounds run from its start.
func (mn *mnode) startSetting() {
	mn.ha.guest = make(chan struct{}, 1)
	s := hasetting.New(hasetting.Options{Agent: modelAgent{mn}, HA: modelHA{mn}, Relay: modelRelay{mn}, Peers: mn.peers,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Times: &hasetting.Times{RepeatFor: 15 * time.Millisecond, AnswerIn: 200 * time.Millisecond, TaskFor: 20 * time.Millisecond,
			ShowFor: 5 * time.Millisecond, Pause: 500 * time.Microsecond, LateFor: lateFor}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	mn.w.mu.Lock()
	mn.ha.setting, mn.ha.stop, mn.ha.settled = s, cancel, done
	mn.w.mu.Unlock()
	go func() {
		defer close(done)
		for {
			s.Settle(ctx)
			if sleepCtx(ctx, 4*time.Millisecond) != nil {
				return
			}
		}
	}()
}

func (mn *mnode) stopSetting() {
	if mn.ha.stop == nil {
		return
	}
	mn.ha.stop()
	mn.ha.setting.Stop()
	<-mn.ha.settled
}

// setHA is an operator's PUT …/ha on the guest's owner, one at a time; it
// ends on its own, or with its skep-api.
func (w *world) setHA(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.haBusy {
		return
	}
	g, _ := w.m.GuestByID(w.guest)
	mn := w.nodes[0]
	if g.Owner != mn.n.id {
		mn = w.nodes[1]
	}
	w.haBusy = true
	if on {
		w.ackedOff = false
	}
	s := mn.ha.setting
	w.haOps.Add(1)
	go func() {
		defer w.haOps.Done()
		_, err := s.Set(moveCtx(context.Background()), w.kind, w.guest, on)
		w.note("%s HA on=%v asked: %v", mn.name, on, err)
		w.mu.Lock()
		defer w.mu.Unlock()
		w.haBusy = false
		if !on && err == nil {
			w.ackedOff = true
		}
	}()
}

// withHA starts the looks of both agents, and turns HA on before the move
// in every second seed. The function it returns ends the looks.
func (w *world) withHA(seed int64) func() {
	ctx, cancel := context.WithCancel(context.WithValue(context.Background(), regular{}, true))
	var wg sync.WaitGroup
	for _, mn := range w.nodes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ctx.Err() == nil {
				mn.ha.mu.Lock()
				svc := mn.ha.svc
				mn.ha.mu.Unlock()
				if err := svc.Look(ctx); err != nil && ctx.Err() == nil {
					w.fail("the look on %s: %v", mn.name, err)
				}
				if e, found, _ := mn.ha.store.Elsewhere(context.Background(), w.guest); found {
					w.fail("an honest guest has a finding on %s: %+v", mn.name, e)
				}
				w.dawdle()
			}
		}()
	}
	if seed%2 == 0 {
		w.setHA(true)
		w.haOps.Wait()
	}
	return func() { w.haOps.Wait(); cancel(); wg.Wait() }
}

// changeHA is an operator who turns HA on and off before the move, with a
// skep-api that is restarted at any moment of it.
func (w *world) changeHA() {
	for range 10 + w.intn(20) {
		w.setHA(w.intn(2) == 0)
		time.Sleep(time.Duration(w.intn(4000)) * time.Microsecond)
		if w.intn(3) == 0 {
			w.nodes[0].stopMover()
			w.nodes[0].startMover()
		}
		if w.intn(3) == 0 {
			w.haOps.Wait()
			w.outOfTurn()
		}
	}
}

// outOfTurn is a skep-api that asks for the end of the flag while HA is on:
// the agent believes the cluster, not the request.
func (w *world) outOfTurn() {
	mn := w.nodes[0]
	a, err := mn.look()
	if err != nil || !a.Confirmed {
		return
	}
	if g, ok := a.Find(w.guest); ok && g.HighlyAvailable() {
		_, _ = modelAgent{mn}.SetHA(context.Background(), models.HATask{Kind: w.kind, GuestID: w.guest, Form: models.HAFormOff})
	}
}

// lockFor is how long haAgrees waits for the lock of a node's guest. A
// settling round holds it for a moment, every 4 ms and with nothing to
// settle too; a change of HA that is under way may hold it for longer.
const lockFor = 250 * time.Millisecond

// haAgrees is condition (ii): "", or how the flags and the state differ. A
// change that was answered "still under way" goes on by itself with the
// guest's lock: when the lock of either node cannot be had in lockFor, a
// change is under way and nothing is compared. A try is not enough: on a
// starved machine the settling rounds hold the lock most of the time, and a
// waiter gets it at its next release. The locks are taken one after the
// other and held while the two are compared. Nobody who holds one waits for
// the other node's, for w.mu held here (it is taken inside them) or for the
// settling loop; lockFor ends the wait in any case.
func (w *world) haAgrees() string {
	for _, mn := range w.nodes {
		ctx, cancel := context.WithTimeout(context.Background(), lockFor)
		release, err := modelRelay{mn}.LockGuest(ctx, w.guest)
		cancel()
		if err != nil {
			return "a change of HA is under way on " + mn.name
		}
		defer release()
	}
	w.mu.Lock()
	g, ok := w.m.GuestByID(w.guest)
	s, _ := w.m.GuestSettings(w.guest)
	busy := w.haBusy
	w.mu.Unlock()
	if busy {
		return "a request is under way"
	}
	for _, mn := range w.nodes {
		f := mn.flag()
		switch owns := ok && g.Owner == mn.n.id; {
		case owns && s.HA != nil && (f == nil || f.State != models.HAFlagOn):
			return fmt.Sprintf("HA is on and %s has the flag %+v", mn.name, f)
		case f != nil && (!owns || s.HA == nil):
			return fmt.Sprintf("%s has the flag %+v, HA %v, owner %v", mn.name, *f, s.HA, owns)
		}
	}
	return ""
}

// The gap of amendment 12, section 4 (amendment 13, D11): the entries of a
// move are written without the agent that has the guest (a skep-api that
// lies). The old node's agent finds it at its next look, names it and
// refuses the start, also when its cluster is gone; without the finding it
// starts the guest again, and the new owner activates its own copy.
func TestGuestGivenAwayWithoutItsAgent(t *testing.T) {
	ctx := context.Background()
	w := scenario(t)
	a, b := w.nodes[0], w.nodes[1]
	id := w.guest
	a.n.guests.set(id, false, "", models.VMStopped)
	base := b.n.recBase(id)
	const move = "abababab-0000-4000-8000-000000000001"
	for _, e := range []struct {
		typ  string
		data any
	}{
		{clusterstate.TypeGuestMoving, clusterstate.GuestMoving{GuestID: id, MoveID: move, Phase: clusterstate.MovePhaseStarted, To: b.n.id}},
		{clusterstate.TypeGuestOwner, clusterstate.GuestOwner{GuestID: id, From: a.n.id, To: b.n.id, Reason: "move", MoveID: move, Base: base}},
	} {
		if _, err := w.apply(e.typ, "lie-"+e.typ, "user:andy", a.n.id, e.data); err != nil {
			t.Fatalf("%s: %v", e.typ, err)
		}
	}
	start := func(when string) {
		t.Helper()
		_, err := (modelAgent{a}).Start(ctx, w.kind, id)
		var me *models.Error
		if !errors.As(err, &me) || me.Code != models.CodeGuestElsewhere {
			t.Fatalf("%s: the start on the old node: %v", when, err)
		}
	}
	if err := a.ha.svc.Look(ctx); err != nil {
		t.Fatal(err)
	}
	start("after a look")
	w.mu.Lock()
	a.lookFault = clStopped
	w.mu.Unlock()
	start("without its cluster")
	a.startHA() // the agent starts again: the finding is a row
	start("after the agent's restart")
	if st, err := a.ha.svc.State(ctx); err != nil || len(st.Elsewhere) != 1 || st.Elsewhere[0].Owner != b.n.id {
		t.Fatalf("the finding: %+v %v", st, err)
	}
	if _, running := (modelAgent{a}).look(id); running {
		t.Fatal("the old node runs the guest")
	}
}
