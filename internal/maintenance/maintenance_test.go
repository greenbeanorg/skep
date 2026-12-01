package maintenance_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/cluster/clustertest"
	"github.com/greenbeanorg/skep/internal/cluster/memberapi"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/internal/maintenance"
	"github.com/greenbeanorg/skep/pkg/models"
)

const self = "a1a1a1a1-0000-4000-8000-00000000000a"

// fakePeers is the peers copy.
type fakePeers struct {
	mu    sync.Mutex
	ans   peerapi.PeersAnswer
	fresh bool
	ch    chan struct{}
}

func (p *fakePeers) Current() (peerapi.PeersAnswer, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ans, p.fresh
}

func (p *fakePeers) Changed() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ch == nil {
		p.ch = make(chan struct{})
	}
	return p.ch
}

func (p *fakePeers) set(a peerapi.PeersAnswer, fresh bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ans, p.fresh = a, fresh
	if p.ch != nil {
		close(p.ch)
		p.ch = nil
	}
}

// fakeAgent is the agent's flag.
type fakeAgent struct {
	mu              sync.Mutex
	on              bool
	readErr, setErr error
	reads           int
	sets            []bool
	ids             map[string]bool
	onRead          func()
	actors          map[string]bool
}

func (a *fakeAgent) caller(ctx context.Context) {
	c, _ := agentproto.CallerFrom(ctx)
	if a.ids == nil {
		a.ids, a.actors = map[string]bool{}, map[string]bool{}
	}
	if a.ids[c.RequestID] || c.Validate() != nil {
		a.actors["a repeated or invalid request ID"] = true
	}
	a.ids[c.RequestID], a.actors[c.ActorID+"/"+c.ActorName] = true, true
}

func (a *fakeAgent) Maintenance(ctx context.Context) (agentproto.Maintenance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.caller(ctx)
	a.reads++
	if a.onRead != nil {
		a.onRead()
	}
	return agentproto.Maintenance{Enabled: a.on}, a.readErr
}

func (a *fakeAgent) SetMaintenance(ctx context.Context, on bool) (agentproto.Maintenance, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.caller(ctx)
	a.sets = append(a.sets, on)
	if a.setErr != nil {
		return agentproto.Maintenance{}, a.setErr
	}
	a.on = on
	return agentproto.Maintenance{Enabled: on}, nil
}

func answer(on bool) peerapi.PeersAnswer {
	return peerapi.PeersAnswer{NodeID: self, Current: true, Peers: []peerapi.Peer{
		{NodeID: "other", Name: "other", State: "member", Maintenance: !on},
		{NodeID: self, Name: "smith", State: "member", Maintenance: on, MaintenanceAt: 5}}}
}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// D12, V3: the agent follows this node's own entry, both ways, on an
// answer that may be acted on, and on no other: not current, joining,
// removed, stalled, without this node, not fresh, or none. The health
// check is empty there.
func TestApplierActsOnlyOnAnUsableAnswer(t *testing.T) {
	ctx := context.Background()
	for _, on := range []bool{true, false} {
		p, a := &fakePeers{ans: answer(on), fresh: true}, &fakeAgent{on: !on}
		ap := maintenance.New(p, a, quiet(), nil)
		if err := ap.Step(ctx); err != nil || a.on != on || len(a.sets) != 1 {
			t.Fatalf("%v: %v %+v", on, err, a.sets)
		}
		if err := ap.Step(ctx); err != nil || len(a.sets) != 1 || a.reads != 2 {
			t.Fatalf("an equal flag was set again: %v %d", a.sets, a.reads)
		}
		if len(a.actors) != 1 || !a.actors[agentproto.APIActor+"/"+agentproto.APIActor] || len(a.ids) != 3 {
			t.Fatalf("callers %v, %d request IDs", a.actors, len(a.ids))
		}
	}
	with := func(f func(*peerapi.PeersAnswer)) peerapi.PeersAnswer { x := answer(true); f(&x); return x }
	for name, c := range map[string]struct {
		ans   peerapi.PeersAnswer
		fresh bool
	}{
		"not fresh":         {answer(true), false},
		"none":              {peerapi.PeersAnswer{}, false},
		"not current":       {with(func(x *peerapi.PeersAnswer) { x.Current = false }), true},
		"joining":           {with(func(x *peerapi.PeersAnswer) { x.Joining = true }), true},
		"removed":           {with(func(x *peerapi.PeersAnswer) { x.Removed = true }), true},
		"stalled":           {with(func(x *peerapi.PeersAnswer) { x.Stalled = true }), true},
		"without this node": {with(func(x *peerapi.PeersAnswer) { x.Peers = x.Peers[:1] }), true},
		"no peers":          {with(func(x *peerapi.PeersAnswer) { x.Peers = nil }), true},
		"no node ID":        {with(func(x *peerapi.PeersAnswer) { x.NodeID = "" }), true},
	} {
		for _, agentOn := range []bool{true, false} {
			p, a := &fakePeers{ans: c.ans, fresh: c.fresh}, &fakeAgent{on: agentOn}
			ap := maintenance.New(p, a, quiet(), nil)
			if err := ap.Step(ctx); err != nil || a.on != agentOn || len(a.sets) != 0 || a.reads != 0 {
				t.Errorf("%s: %v, agent %v, %d sets, %d reads", name, err, a.on, len(a.sets), a.reads)
			}
			if h := ap.Health(ctx); h != "" {
				t.Errorf("%s: health %q", name, h)
			}
		}
	}
	// The answer stops being usable while the agent is read: nothing is set.
	p, a := &fakePeers{ans: answer(true), fresh: true}, &fakeAgent{}
	a.onRead = func() { p.set(answer(true), false) }
	if err := maintenance.New(p, a, quiet(), nil).Step(ctx); err != nil || len(a.sets) != 0 {
		t.Fatalf("set on an answer that had become stale: %v %v", err, a.sets)
	}
}

// D13: the health check's texts.
func TestApplierHealth(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	p, a := &fakePeers{ans: answer(true), fresh: true}, &fakeAgent{setErr: errors.New("disk full")}
	ap := maintenance.New(p, a, quiet(), func() time.Time { return now })
	if ap.Step(ctx) == nil {
		t.Fatal("no error")
	}
	now = now.Add(10 * time.Second)
	if ap.Step(ctx) == nil || ap.Health(ctx) != "" {
		t.Fatalf("after 10 s: %q", ap.Health(ctx))
	}
	now = now.Add(time.Second)
	if h, want := ap.Health(ctx), "the cluster puts this node in maintenance ON and its agent is OFF (disk full)"; h != want {
		t.Fatalf("%q", h)
	}
	// No answer to act on: empty; back again: the text.
	p.set(answer(true), false)
	if h := ap.Health(ctx); h != "" {
		t.Fatalf("%q", h)
	}
	p.set(answer(true), true)
	a.setErr = nil
	if err := ap.Step(ctx); err != nil || ap.Health(ctx) != "" {
		t.Fatalf("%v %q", err, ap.Health(ctx))
	}
	a.readErr = &models.Error{Code: models.CodeAgentUnavailable, Message: "the host agent is not reachable"}
	if ap.Step(ctx) == nil {
		t.Fatal("no error")
	}
	if h, want := ap.Health(ctx), "the agent's maintenance flag cannot be read (the host agent is not reachable)"; h != want {
		t.Fatalf("%q", h)
	}
	a.readErr = nil
	p.set(answer(false), true)
	a.setErr = errors.New("x")
	_ = ap.Step(ctx)
	now = now.Add(11 * time.Second)
	if h, want := ap.Health(ctx), "the cluster puts this node in maintenance OFF and its agent is ON (x)"; h != want {
		t.Fatalf("%q", h)
	}
}

// D12: at start, after a new answer, and again after an error (5 s).
func TestApplierRun(t *testing.T) {
	p, a := &fakePeers{ans: answer(true), fresh: true}, &fakeAgent{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); maintenance.New(p, a, quiet(), nil).Run(ctx) }()
	defer func() { cancel(); <-done }()
	is := func(on bool) func() bool {
		return func() bool { a.mu.Lock(); defer a.mu.Unlock(); return a.on == on }
	}
	eventually := func(what string, limit time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(limit); !ok(); time.Sleep(10 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}
	eventually("not applied at start", 5*time.Second, is(true))
	a.mu.Lock()
	a.setErr = errors.New("busy")
	a.mu.Unlock()
	p.set(answer(false), true)
	eventually("not tried after a new answer", 3*time.Second, func() bool { a.mu.Lock(); defer a.mu.Unlock(); return len(a.sets) == 2 })
	a.mu.Lock()
	a.setErr = nil
	a.mu.Unlock()
	eventually("not tried again after an error", 10*time.Second, is(false))
}

// F4 and D12 end to end on a real one-node skep-cluster without a listen
// address: skep-api's own peers copy is current and lists the node, and the
// agent follows a set and a clear through the socket.
func TestApplierOnASingleHost(t *testing.T) {
	n := clustertest.Start(t)
	peers := forward.NewPeers(peerapi.NewClient(n.Socket), quiet(), nil)
	a := &fakeAgent{}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); peers.Run(ctx) }()
	ap := maintenance.New(peers, a, quiet(), nil)
	go func() { defer wg.Done(); ap.Run(ctx) }()
	defer func() { cancel(); wg.Wait() }()
	members := memberapi.NewClient(n.Socket)
	for _, on := range []bool{true, false} {
		// A new leader answers unavailable, and writes nothing, until its
		// barrier has succeeded (about a second after its start).
		var res memberapi.MaintenanceResult
		var err error
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			res, err = members.Maintenance(ctx, memberapi.MaintenanceRequest{Name: "test", On: &on, Actor: "user:andy", RequestID: "r1"})
			var me *memberapi.Error
			if !errors.As(err, &me) || me.Code != "unavailable" || time.Now().After(end) {
				break
			}
		}
		if err != nil || res.Outcome != memberapi.MaintenanceApplied || res.On != on {
			t.Fatalf("%+v %v", res, err)
		}
		start := time.Now()
		for {
			a.mu.Lock()
			got := a.on
			a.mu.Unlock()
			if got == on {
				break
			}
			if time.Since(start) > 10*time.Second {
				t.Fatalf("the agent did not follow %v", on)
			}
			time.Sleep(10 * time.Millisecond)
		}
		v, err := members.Status(ctx)
		if err != nil || len(v.Members) != 1 || v.Members[0].Maintenance != on || (v.Members[0].MaintenanceAt != 0) != on {
			t.Fatalf("status %+v %v", v.Members, err)
		}
		if h := ap.Health(ctx); h != "" {
			t.Fatalf("health %q", h)
		}
	}
	if pa, fresh := peers.Current(); !fresh || pa.ListenAddress != "" {
		t.Fatalf("%+v %v", pa, fresh)
	}
}
