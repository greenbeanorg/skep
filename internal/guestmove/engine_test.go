package guestmove

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/agent"
	"github.com/greenbeanorg/skep/internal/agentclient"
	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/containers"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/guestmover"
	"github.com/greenbeanorg/skep/internal/hardware"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/internalapi"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// What a move's tasks say, read as the mover reads it: this package's four
// tasks in the real task engine, behind the agent's own HTTP API on a
// socket, asked by the mover's client. The lab found that the codes of their
// refusals were lost on that way (ADR 0014 amendment 12, section 7); every
// other test here calls the tasks directly.

// noHost is a host without discovery.
type noHost struct{}

func (noHost) Discover(context.Context) (models.Hardware, error) { return models.Hardware{}, nil }

var _ hardware.Discoverer = noHost{}

// jailActions is the agent's jail service as far as a mover uses it: a
// jail's state, its start and its stop, as tasks of the same engine.
type jailActions struct {
	internalapi.ContainerBackend
	n      *node
	engine *tasks.Engine
}

func (j jailActions) Container(ctx context.Context, id string) (models.Container, error) {
	return j.n.guests.Container(ctx, id)
}

func (j jailActions) Action(ctx context.Context, id string, act models.ContainerAction, sub containers.Submission) (models.Task, error) {
	typ := models.TaskContainerStart
	if act.Action == models.ContainerActionStop {
		typ = models.TaskContainerStop
	}
	t, _, err := j.engine.Submit(ctx, tasks.Request{Type: typ, ResourceType: models.ContainerResource, ResourceID: id, Actor: sub.Actor,
		PeerUID: sub.PeerUID, RequestID: sub.RequestID})
	return t.Public(), err
}

// serve runs n's agent and returns the client the mover asks it with.
func (n *node) serve(t *testing.T) guestmover.ClientAgent {
	t.Helper()
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := tasks.New(tasks.Options{Store: database.NewTaskStore(n.db), Audit: database.NewAuditLog(n.db), NodeID: n.id, Logger: quiet,
		Gate: func(ctx context.Context, r tasks.Request) error { return n.svc.Gate(ctx, r) }})
	if err != nil {
		t.Fatal(err)
	}
	n.opts.Engine = engine
	n.restart()
	if err := n.svc.Register(); err != nil {
		t.Fatal(err)
	}
	for typ, runs := range map[string]bool{models.TaskContainerStart: true, models.TaskContainerStop: false} {
		if err := engine.Register(tasks.Definition{Type: typ, Timeout: time.Minute, Run: func(_ context.Context, task tasks.Task, _ tasks.Reporter) (any, error) {
			n.guests.set(task.ResourceID, runs, "", map[bool]string{true: models.ContainerRunning, false: models.ContainerStopped}[runs])
			return nil, nil
		}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	backend, err := agent.NewService(agent.Options{NodeID: n.id, Discoverer: noHost{}, Tasks: engine, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp("", "skep-gm") // short: a socket's path is limited
	if err != nil {
		t.Fatal(err)
	}
	me := []uint32{uint32(os.Geteuid())}
	ln, err := internalapi.Listen(internalapi.ListenOptions{Path: filepath.Join(dir, "a.sock"), Mode: 0o600, GID: -1, AllowedUIDs: me,
		MaxConnections: 32, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	srv := internalapi.NewServer(internalapi.NewHandler(backend, internalapi.Options{Moves: n.svc, Containers: jailActions{n: n, engine: engine},
		APIUIDs: me, RequestTimeout: 5 * time.Second, Logger: quiet}), 5*time.Second, quiet)
	go func() { _ = srv.Serve(ln) }()
	c, err := agentclient.New(agentclient.Options{SocketPath: filepath.Join(dir, "a.sock")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Close()
		_ = srv.Close()
		_ = ln.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := engine.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		_ = os.RemoveAll(dir)
	})
	return guestmover.ClientAgent{Client: c}
}

func moverCtx() context.Context {
	return agentproto.WithCaller(context.Background(), agentproto.Caller{ActorID: haapi.ActorMove, ActorName: haapi.ActorMove, RequestID: "r-1"})
}

// asked submits one of the four tasks and waits for its end.
func asked(t *testing.T, c guestmover.ClientAgent, typ string, r models.GuestMoveRequest) models.TaskDetail {
	t.Helper()
	task, err := c.SubmitMove(moverCtx(), typ, r)
	if err != nil {
		t.Fatal(err)
	}
	var d models.TaskDetail
	within(t, typ+" ends", func() bool {
		if d, err = c.Task(moverCtx(), task.ID); err != nil {
			t.Fatal(err)
		}
		return d.Status.Terminal()
	})
	return d
}

// Every refusal of D11's table, the unknown state, a clash of an activation,
// a guest that runs at its conversion and a refused leave.
func TestRefusalsReachTheMover(t *testing.T) {
	const base = "skep-repl-3"
	at := baseOf([]string{""}, base, "3")
	me, other := "", "another-node" // me is set to the node under test
	guest := func(g haapi.Guest) func() []haapi.Guest {
		return func() []haapi.Guest {
			g.ID, g.Kind = jailID, hostops.OwnerContainer
			if g.Owner == "" {
				g.Owner = me
			}
			return []haapi.Guest{g}
		}
	}
	pending := func(move, snap string) *clusterstate.Activation {
		return &clusterstate.Activation{MoveID: move, Base: snap}
	}
	none := func() []haapi.Guest { return nil }
	const (
		activate = models.TaskGuestActivate
		cancel   = models.TaskGuestLeaveCancel
		convert  = models.TaskGuestToReplica
		leave    = models.TaskGuestLeave
	)
	for _, c := range []struct {
		name, typ    string
		sees         func() []haapi.Guest
		unconfirmed  bool
		first        func(n *node)
		code, reason string
		says         string
	}{
		{name: "none pending", typ: activate, sees: guest(haapi.Guest{}), code: "activation_refused", reason: "not_pending", says: "no activation of this move pending"},
		{name: "another base", typ: activate, sees: guest(haapi.Guest{Activation: pending(moveID, "skep-repl-9")}), code: "activation_refused", reason: "not_pending"},
		{name: "another move", typ: activate, sees: guest(haapi.Guest{Activation: pending(otherMove, base)}), code: "activation_refused", reason: "not_pending"},
		{name: "another owner", typ: activate, sees: guest(haapi.Guest{Owner: other, Activation: pending(moveID, base)}), code: "activation_refused", reason: "not_pending"},
		{name: "unknown guest", typ: activate, sees: none, code: "activation_refused", reason: "not_pending"},
		{name: "unknown state", typ: activate, sees: none, unconfirmed: true, code: "cluster_state_unknown", reason: "not_confirmed", says: "it holds no lease"},
		{name: "a clash", typ: activate, sees: guest(haapi.Guest{Activation: pending(moveID, base)}), first: func(n *node) {
			n.guests.cts["f0000000-0000-4000-8000-000000000003"] = models.Container{ID: "f0000000-0000-4000-8000-000000000003", Name: "web1"}
		}, code: "activation_refused", reason: "name_in_use", says: "a container named web1 exists on this node"},

		{name: "open", typ: cancel, sees: guest(haapi.Guest{Moving: &clusterstate.Moving{MoveID: moveID}}), code: "move_refused", reason: "move_open", says: "this move under way"},
		{name: "another owner", typ: cancel, sees: guest(haapi.Guest{Owner: other}), code: "move_refused", reason: "move_open"},
		{name: "an activation pending", typ: cancel, sees: guest(haapi.Guest{Activation: pending(otherMove, base)}), code: "move_refused", reason: "move_open"},
		{name: "unknown guest", typ: cancel, sees: none, code: "move_refused", reason: "move_open"},
		{name: "unknown state", typ: cancel, sees: none, unconfirmed: true, code: "cluster_state_unknown", reason: "not_confirmed"},

		{name: "this node owns it", typ: convert, sees: guest(haapi.Guest{}), code: "move_refused", reason: "still_owner", says: "this node owns the guest"},
		{name: "unknown state", typ: convert, sees: none, unconfirmed: true, code: "cluster_state_unknown", reason: "not_confirmed"},
		{name: "it runs", typ: convert, sees: guest(haapi.Guest{Owner: other}), first: func(n *node) { n.guests.running[jailID] = true },
			code: "move_refused", reason: "running", says: "the guest runs"},

		{name: "its own snapshots", typ: leave, sees: none, first: func(n *node) {
			tr := n.disk.trees[jailID]
			tr.snaps = append(tr.snaps, fsnap{short: "mine", guids: guids(tr.rels, "9"), user: true})
		}, code: "move_refused", reason: "has_snapshots", says: "@mine"},
	} {
		t.Run(strings.TrimPrefix(c.typ, "guest.")+"/"+c.name, func(t *testing.T) {
			ctx := context.Background()
			n := newNode(t, "smith")
			me = n.id
			agent := n.serve(t)
			r := req(hostops.OwnerContainer, jailID)
			switch c.typ {
			case activate:
				src := newNode(t, "langrishe")
				src.addJail()
				n.replicaOf(src, hostops.OwnerContainer, jailID, at)
				r.Base = base
			case leave:
				n.addJail()
			default:
				leaving(t, n)
				if err := n.svc.SetBase(ctx, jailID, moveID, at); err != nil {
					t.Fatal(err)
				}
				n.guests.running[jailID] = false
				if c.typ == convert {
					r.Base = base
				}
			}
			if c.first != nil {
				c.first(n)
			}
			seen(n, c.sees()...)
			if c.unconfirmed {
				unconfirmed(n)
			}
			_, rowBefore, _ := n.moves.Get(ctx, jailID)

			d := asked(t, agent, c.typ, r)
			if d.Status != models.TaskFailed || d.Error == nil {
				t.Fatalf("the task %s: %+v", d.Status, d.Error)
			}
			if d.Error.Code != c.code || d.Error.Details["reason"] != c.reason || !strings.Contains(d.Error.Message, c.says) {
				t.Errorf("the mover reads %s %v %q, want %s %s %q", d.Error.Code, d.Error.Details, d.Error.Message, c.code, c.reason, c.says)
			}
			if len(d.Error.Details) > 1 {
				t.Errorf("the API shows more than the reason: %v", d.Error.Details)
			}
			// Nothing has changed.
			want := map[bool]string{true: "replica", false: "guest"}[c.typ == activate]
			if _, row, _ := n.moves.Get(ctx, jailID); row != rowBefore || n.disk.trees[jailID].place != want {
				t.Errorf("row before %v, after %v; its datasets are the %s's", rowBefore, row, n.disk.trees[jailID].place)
			}
		})
	}
}

// realAgent is a node's agent as its mover asks it: the served one, and the
// tasks of the model's relay, which makes the copies.
type realAgent struct {
	guestmover.ClientAgent
	mn *mnode
}

func (a realAgent) SubmitMove(ctx context.Context, typ string, r models.GuestMoveRequest) (models.Task, error) {
	if a.mn.w.refused(typ) {
		return models.Task{}, unavailable
	}
	return a.ClientAgent.SubmitMove(ctx, typ, r)
}

// NextMode is replication's word, which this agent does not serve.
func (a realAgent) NextMode(ctx context.Context, kind, id string, base *models.ReplicaBase) (string, error) {
	return modelAgent{a.mn}.NextMode(ctx, kind, id, base)
}

func (a realAgent) Task(ctx context.Context, id string) (models.TaskDetail, error) {
	if d, err := (modelAgent{a.mn}).Task(ctx, id); err == nil {
		return d, nil
	}
	return a.ClientAgent.Task(ctx, id)
}

// realScenario is scenario with both agents served for real. Two startable
// or running copies at any time fail it.
func realScenario(t *testing.T) *world {
	t.Helper()
	w := scenario(t)
	w.served = true
	for _, mn := range w.nodes {
		mn.agent = realAgent{mn.n.serve(t), mn}
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		before := false
		for {
			// The nodes are read one after the other: two readings in a row.
			now := w.twice()
			if now && before {
				w.fail("two agents would start the guest, or run it")
			}
			before = now
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		<-done
		if f := w.failure(); f != "" {
			t.Error(f)
		}
	})
	return w
}

// twice says that both nodes would start the guest, or run it. The row is
// read before the guest: an agent takes both away in one transaction.
func (w *world) twice() bool {
	startable, running := 0, 0
	for _, mn := range w.nodes {
		_, row, err := mn.n.moves.Get(context.Background(), w.guest)
		exists, active := (modelAgent{mn}).look(w.guest)
		if err == nil && exists && !row {
			startable++
		}
		if active {
			running++
		}
	}
	return startable > 1 || running > 1
}

// ended is the agent's ended tasks of a type on the guest, the oldest first.
func (mn *mnode) ended(t *testing.T, typ string) []models.Task {
	t.Helper()
	l, err := mn.agent.Tasks(moverCtx(), models.TaskListOptions{Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var out []models.Task
	for i := len(l.Items) - 1; i >= 0; i-- {
		if x := l.Items[i]; x.Type == typ && x.ResourceID == mn.w.guest && x.Status.Terminal() {
			out = append(out, x)
		}
	}
	return out
}

func (w *world) lookFaults(mn *mnode, f clFault) {
	w.mu.Lock()
	mn.lookFault = f
	w.mu.Unlock()
}

// says waits until a node's GET …/move and health both name what it waits
// for.
func (mn *mnode) says(t *testing.T, message, health string) {
	t.Helper()
	var v models.MoveView
	var h string
	defer func() {
		if t.Failed() {
			t.Logf("%s says %q, its health %q", mn.name, v.Message, h)
		}
	}()
	within(t, mn.name+" says "+message, func() bool {
		v, _ = mn.mover.Show(context.Background(), mn.w.kind, mn.w.guest)
		h = mn.mover.Health(context.Background())
		return strings.Contains(v.Message, message) && strings.Contains(h, health)
	})
}

// A task refused only because its agent does not know the cluster's state is
// asked again after 5 s, not after 30, and the step and health say for what
// the move waits.
func TestStepsWaitForTheClusterState(t *testing.T) {
	const waits = "waiting for the cluster's state"
	t.Run("activation, after 5 s", func(t *testing.T) {
		w := realScenario(t)
		w.retry = time.Minute
		b := w.nodes[1]
		w.lookFaults(b, clStopped)
		w.startMovers(t)
		w.move(t)
		b.says(t, waits, "the activation of a moved guest is "+waits)
		w.lookFaults(b, clOK)
		w.movedToB(t)
		l := b.ended(t, models.TaskGuestActivate)
		if len(l) != 2 {
			t.Fatalf("%d activations", len(l))
		}
		if gap := l[1].CreatedAt.Sub(*l[0].FinishedAt); gap < 4900*time.Millisecond || gap > 9*time.Second {
			t.Errorf("asked again after %v, want 5 s", gap)
		}
		if h := b.mover.Health(context.Background()); h != "" {
			t.Errorf("health after it: %q", h)
		}
	})
	t.Run("conversion", func(t *testing.T) {
		w := realScenario(t)
		a := w.nodes[0]
		w.lookFaults(a, clNoLease)
		w.startMovers(t)
		w.move(t)
		a.says(t, waits, "the old copy of a moved guest is not a replica yet: "+waits)
		w.lookFaults(a, clOK)
		w.movedToB(t)
	})
	t.Run("cancel", func(t *testing.T) {
		w := realScenario(t)
		a := w.nodes[0]
		w.lookFaults(a, clNoLease)
		w.clashOnStart()
		w.startMovers(t)
		w.move(t)
		a.says(t, waits, "an aborted move's guest is not given back yet: "+waits)
		if w.runs(a) || w.runs(w.nodes[1]) {
			t.Error("the guest runs before the state is known")
		}
		w.lookFaults(a, clOK)
		w.settle(t)
		w.onA(t, "activation_refused")
	})
}

// skep-api judged an agent's leaving row from an old state, and the agent
// saw in a confirmed one that it was wrong. The row is judged again from the
// state as it is then: the guest ends converted, or given back and started,
// by itself, not asked the same for ever.
func TestWrongJudgementIsMadeAgain(t *testing.T) {
	t.Run("move_open, then converted", func(t *testing.T) {
		w := realScenario(t)
		a := w.nodes[0]
		before := modelHA{a}.answer() // of before the move: it looks like after an abort
		w.refuseTask = map[string]int{models.TaskGuestToReplica: 1 << 30}
		changed := make(chan struct{})
		var once sync.Once
		w.hook = func(typ string, _ json.RawMessage) {
			if typ == clusterstate.TypeGuestOwner {
				once.Do(func() { close(changed) })
			}
		}
		w.startMovers(t)
		w.move(t)
		<-changed
		w.wronglyJudged(t, a, before, models.TaskGuestLeaveCancel, models.ReasonMoveOpen)
		w.movedToB(t)
	})
	t.Run("still_owner, then given back", func(t *testing.T) {
		w := realScenario(t)
		a := w.nodes[0]
		w.refuseTask = map[string]int{models.TaskGuestLeaveCancel: 1 << 30}
		w.clashOnStart()
		w.startMovers(t)
		w.move(t)
		within(t, "the move is aborted", func() bool { _, l := w.last(); return l.Result == clusterstate.MoveAborted })
		w.mu.Lock()
		old := modelHA{a}.answer() // as if the guest had once been the other node's
		w.mu.Unlock()
		old.Guests[0].Owner = w.nodes[1].n.id
		w.wronglyJudged(t, a, old, models.TaskGuestToReplica, models.ReasonStillOwner)
		w.settle(t)
		w.onA(t, "activation_refused")
	})
}

// wronglyJudged starts a's skep-api again on an old state until its agent has
// refused the task that follows from it, and then lets it see the new one.
func (w *world) wronglyJudged(t *testing.T, a *mnode, old haapi.Answer, typ, reason string) {
	t.Helper()
	a.stopMover()
	w.mu.Lock()
	w.behind, w.refuseTask = map[string]*haapi.Answer{a.name: &old}, nil
	w.mu.Unlock()
	a.startMover()
	within(t, "the agent refuses "+typ, func() bool { return len(a.ended(t, typ)) > 0 })
	if _, row, _ := a.n.moves.Get(context.Background(), w.guest); !row || w.runs(a) {
		t.Fatal("the agent acted on the old state")
	}
	if e := a.ended(t, typ)[0].Error; e == nil || e.Details["reason"] != reason {
		t.Errorf("the refusal: %+v, want %s", e, reason)
	}
	w.mu.Lock()
	w.behind = nil
	w.mu.Unlock()
}

// An activation that the target refuses is asked again every RetryEvery, 30 s,
// with its reason in health and in the step.
func TestRefusedActivationSaysWhy(t *testing.T) {
	if guestmover.RetryEvery != 30*time.Second {
		t.Errorf("RetryEvery is %v", guestmover.RetryEvery)
	}
	w := realScenario(t)
	w.retry = 300 * time.Millisecond
	b := w.nodes[1]
	w.onCheck = w.nameClash // after the last check has passed
	w.startMovers(t)
	w.move(t)
	const why = "a container named web1 exists on this node"
	b.says(t, "the activation failed; trying again: "+why, "it is tried again every 30 seconds: "+why)
	within(t, "a second try", func() bool { return len(b.ended(t, models.TaskGuestActivate)) > 1 })
	l := b.ended(t, models.TaskGuestActivate)
	if gap := l[1].CreatedAt.Sub(*l[0].FinishedAt); gap < w.retry {
		t.Errorf("asked again after %v, want %v", gap, w.retry)
	}
	g := b.n.guests
	g.mu.Lock()
	delete(g.cts, "f0000000-0000-4000-8000-000000000003")
	g.mu.Unlock()
	w.movedToB(t)
	if h := b.mover.Health(context.Background()); h != "" {
		t.Errorf("health after it: %q", h)
	}
}
