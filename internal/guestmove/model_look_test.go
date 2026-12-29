package guestmove

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The agent's own look in the model of a move (ADR 0014 amendment 12, D18):
// each node's skep-cluster over the real state machine's history. It can be
// stopped; just started again, with a state older than what it had, that
// says current; or without a lease. A node that holds a lease has applied
// at least what was committed when it was granted, which is not always the
// newest.

type clState struct {
	index  uint64
	answer haapi.Answer
}

type clFault int

const (
	clOK clFault = iota
	clStopped
	clRestarted
	clNoLease
)

// modelCl is one node's skep-cluster; the world's lock guards it.
type modelCl struct {
	history []clState
	fault   clFault
	// lease is the commit index of the lease the node holds, applied how
	// far the agent has seen it.
	lease, applied uint64
	rng            *rand.Rand
}

// at is a state the node may have that holds everything up to index.
func (c *modelCl) at(index uint64) clState {
	first := 0
	for i, s := range c.history {
		if s.index <= index {
			first = i
		}
	}
	return c.history[first+c.rng.Intn(len(c.history)-first)]
}

// old is any state the node ever had.
func (c *modelCl) old() clState { return c.history[c.rng.Intn(len(c.history))] }

// clusterFault changes the node's fault now and then; the caller holds
// w.mu.
func (mn *mnode) clusterFault() {
	w, c := mn.w, &mn.cluster
	was := c.fault
	switch {
	case mn.lookFault != clOK:
		c.fault = mn.lookFault
	case !w.faults:
		c.fault = clOK
	case w.rng.Float64() < 0.1:
		c.fault = clFault(w.rng.Intn(4))
	}
	if c.fault == clStopped || c.fault == clRestarted {
		c.applied = 0 // a process that starts again knows only its snapshot
	}
	if c.fault == clOK && (was != clOK || !w.faults || w.rng.Float64() < 0.3) {
		// Granted anew: now and then, and always after a time without one, as
		// a lease does not outlive its process or its length.
		c.lease = w.idx
	}
}

// look is the agent's read of its node's cluster.
func (mn *mnode) look() (haapi.Answer, error) {
	w, c := mn.w, &mn.cluster
	w.mu.Lock()
	defer w.mu.Unlock()
	mn.clusterFault()
	if w.breaks == breakLook {
		return mn.believes(), nil
	}
	switch c.fault {
	case clStopped:
		return haapi.Answer{}, errors.New("no answer (model)")
	case clRestarted:
		return c.old().answer, nil
	case clNoLease:
		return c.at(c.applied).answer, nil
	}
	s := c.at(max(c.lease, c.applied))
	c.applied = s.index
	s.answer.Confirmed = true
	return s.answer, nil
}

// believes is what an agent without a look believes: whatever is asked is
// right. A sweep finishes every row it finds.
func (mn *mnode) believes() haapi.Answer {
	a := haapi.Answer{ClusterID: modelCluster, NodeID: mn.n.id, Current: true, Confirmed: true}
	g := haapi.Guest{ID: mn.w.guest, Owner: mn.n.id}
	if r := mn.asked; r != nil {
		switch mn.askedTyp {
		case models.TaskGuestActivate:
			g.Activation = &clusterstate.Activation{MoveID: r.MoveID, Base: r.Base}
		case models.TaskGuestToReplica:
			return a
		}
	} else if row, ok, _ := mn.n.moves.Get(context.Background(), mn.w.guest); !ok || row.State != models.MoveActivating {
		return a
	} else {
		g.Activation = &clusterstate.Activation{MoveID: row.MoveID}
	}
	a.Guests = []haapi.Guest{g}
	return a
}

// The random model without the look: about one seed in 3,000 has the guest
// startable twice (SKEP_MOVE_BREAK_SEEDS=9000). The same fault without
// chance is the next test's.
func TestMoveModelWithoutTheLook(t *testing.T) {
	seeds, err := strconv.Atoi(getenv("SKEP_MOVE_BREAK_SEEDS"))
	if err != nil {
		t.Skip("SKEP_MOVE_BREAK_SEEDS is not set")
	}
	two := 0
	for seed, f := range runModel(t, 1, seeds, breakLook) {
		t.Logf("seed %d: %.120s", seed, f)
		if strings.Contains(f, "agents would start the guest") || strings.Contains(f, "active on its old owner") {
			two++
		}
	}
	t.Logf("without the agent's look: %d of %d seeds have two startable copies", two, seeds)
}

// The owner has changed, and the old owner's skep-api and skep-cluster
// start again: the state there is an older one, of before the move, and
// says current. skep-api finds the agent's leaving row without a move and
// gives the guest back. An agent that believes it has the guest startable
// on both nodes; one that looks waits until the state is confirmed, and the
// old copy becomes the replica.
func TestClusterRestartsAfterTheOwnerChanged(t *testing.T) {
	for _, breaks := range []string{"", breakLook} {
		t.Run(cmpOr(breaks, "look"), func(t *testing.T) {
			w := scenario(t)
			w.breaks = breaks
			a := w.nodes[0]
			before := modelHA{a}.answer()
			w.refuseTask = map[string]int{models.TaskGuestToReplica: 1 << 30}
			changed := make(chan struct{})
			var once sync.Once
			w.hook = func(typ string, _ json.RawMessage) {
				if typ == clusterstate.TypeGuestOwner {
					once.Do(func() { close(changed) })
				}
			}
			for _, mn := range w.nodes {
				mn.startMover()
			}
			if _, err := a.mover.Start(moveCtx(context.Background()), w.kind, w.guest, models.MoveRequest{To: w.nodes[1].n.id}); err != nil {
				t.Fatal(err)
			}
			<-changed
			a.stopMover()
			w.mu.Lock()
			w.behind = map[string]*haapi.Answer{"a": &before}
			a.lookFault = clRestarted
			w.refuseTask = nil
			w.mu.Unlock()
			a.startMover()
			time.Sleep(300 * time.Millisecond)
			f := w.failure()
			if breaks == breakLook {
				w.stopMovers()
				// Which of the two is said first depends on whether the
				// old owner starts the guest before the new one activates it.
				if !strings.Contains(f, "2 agents would start the guest") && !strings.Contains(f, "active on its old owner") {
					t.Errorf("without the look: %.200q", f)
				}
				return
			}
			if f != "" {
				t.Fatal(f)
			}
			a.lock.Lock()
			_, has, _ := a.n.moves.Get(context.Background(), w.guest)
			a.lock.Unlock()
			if !has {
				t.Fatal("the leaving row went on an old state")
			}
			w.mu.Lock()
			w.behind, a.lookFault = nil, clOK
			w.mu.Unlock()
			w.settle(t)
			w.stopMovers()
			w.end(true, true)
			if f := w.failure(); f != "" {
				t.Fatal(f)
			}
		})
	}
}

// The new owner's skep-cluster gives no confirmed state while its host is
// upgraded: stopped, then without a lease beside a leader of an older build
// (amendment 12, D13, D19). The activation waits and says for what, the
// agent's restart changes nothing, and with a lease it finishes by itself.
func TestActivationWaitsForTheCluster(t *testing.T) {
	w := scenario(t)
	a, b := w.nodes[0], w.nodes[1]
	fault := func(f clFault) { w.mu.Lock(); b.lookFault = f; w.mu.Unlock() }
	fault(clStopped)
	for _, mn := range w.nodes {
		mn.startMover()
	}
	defer w.stopMovers()
	if _, err := a.mover.Start(moveCtx(context.Background()), w.kind, w.guest, models.MoveRequest{To: b.n.id}); err != nil {
		t.Fatal(err)
	}
	waits := func(when string) {
		t.Helper()
		const want = "the activation of a moved guest is waiting for the cluster's state"
		for limit := time.Now().Add(5 * time.Second); b.mover.Health(context.Background()) != want; time.Sleep(time.Millisecond) {
			if time.Now().After(limit) {
				t.Fatalf("%s: health says %q", when, b.mover.Health(context.Background()))
			}
		}
		time.Sleep(30 * time.Millisecond)
		if v, err := b.mover.Show(context.Background(), w.kind, w.guest); err != nil || v.Message != "waiting for the cluster's state" {
			t.Errorf("%s: %+v %v", when, v, err)
		}
		for _, mn := range w.nodes {
			if _, active := (modelAgent{mn}).look(w.guest); active {
				t.Errorf("%s: %s runs the guest", when, mn.name)
			}
		}
	}
	waits("stopped")
	b.stopMover()
	b.lock.Lock()
	b.restartAgent()
	b.lock.Unlock()
	b.startMover()
	fault(clNoLease)
	waits("no lease")
	fault(clOK)
	w.settle(t)
	w.end(true, true)
	if f := w.failure(); f != "" {
		t.Fatal(f)
	}
	if h := b.mover.Health(context.Background()); h != "" {
		t.Errorf("health after it: %q", h)
	}
}
