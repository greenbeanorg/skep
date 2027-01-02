package guestha

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/ha"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/migrations"
	"github.com/greenbeanorg/skep/pkg/models"
)

const (
	guest1 = "a1b2c3d4-0000-4000-8000-000000000001"
	op1    = "gha-0123456789abcdef01234567" // as skep-api makes them
	clus   = "7d1c2a9e-1b0f-4f3e-9a51-2c6b8e0d4f10"
	other  = "11111111-0000-4000-8000-000000000002"
)

type rig struct {
	t      *testing.T
	svc    *Service
	store  *database.HAStore
	vms    *database.VMStore
	db     *sql.DB
	engine *tasks.Engine
	node   string

	mu    sync.Mutex
	left  time.Duration // of the lease
	reads int
	// answer gives the n-th read, from 1.
	answer func(n int) (haapi.Answer, error)
	now    time.Time
	// said is the message of the last task that failed.
	said string
}

func (r *rig) State() ha.State {
	r.mu.Lock()
	defer r.mu.Unlock()
	return ha.State{Held: r.left > 0, RemainingMS: r.left.Milliseconds(), Reason: map[bool]string{true: "", false: "no_quorum"}[r.left > 0], ClusterID: clus}
}

func (r *rig) Read(context.Context) (haapi.Answer, error) {
	r.mu.Lock()
	r.reads++
	n, f := r.reads, r.answer
	r.mu.Unlock()
	return f(n)
}

func (r *rig) set(f func(n int) (haapi.Answer, error)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reads, r.answer = 0, f
}

func (r *rig) lease(d time.Duration) { r.mu.Lock(); defer r.mu.Unlock(); r.left = d }

// state is a confirmed answer: guest1 of owner, with HA on or off.
func (r *rig) state(owner string, on bool) haapi.Answer {
	g := haapi.Guest{ID: guest1, Kind: "vm", Owner: owner}
	if on {
		g.HA = &clusterstate.HASetting{On: true}
	}
	return haapi.Answer{NodeID: r.node, ClusterID: clus, Epoch: 1, FeatureLevel: 2, Current: true, Confirmed: true, Guests: []haapi.Guest{g}}
}

func (r *rig) shows(a haapi.Answer) {
	r.set(func(int) (haapi.Answer, error) { return a, nil })
}

func newRig(t *testing.T, allow bool) *rig {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := database.Migrate(ctx, db, migrations.Agent()); err != nil {
		t.Fatal(err)
	}
	node, err := database.EnsureLocalNode(ctx, db, "n")
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	engine, err := tasks.New(tasks.Options{Store: database.NewTaskStore(db), Audit: database.NewAuditLog(db), NodeID: node, Logger: quiet})
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{t: t, db: db, engine: engine, node: node, left: 30 * time.Second, now: time.Unix(1900000000, 0), vms: database.NewVMStore(db),
		store: database.NewHAStore(db, database.NewMoveStore(db))}
	r.svc, err = New(Options{Engine: engine, Store: r.store, Cluster: r, Lease: r, NodeID: node, AllowWithoutWatchdog: allow, Logger: quiet,
		Now: func() time.Time { r.mu.Lock(); defer r.mu.Unlock(); return r.now }})
	if err != nil {
		t.Fatal(err)
	}
	r.svc.askEvery, r.svc.askFor = 2*time.Millisecond, 60*time.Millisecond
	if err := r.svc.Register(); err != nil {
		t.Fatal(err)
	}
	if err := engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = engine.Shutdown(sctx)
	})
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.vms.InsertTx(ctx, tx, models.VM{ID: guest1, NodeID: node, Name: "web1", Engine: models.EngineBhyve, CPUCount: 1, MemoryBytes: 256 << 20,
		Firmware: models.FirmwareUEFI, CreatedAt: time.Unix(1900000000, 0)}, "skep"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	r.shows(r.state(node, false))
	return r
}

func (r *rig) look() {
	r.t.Helper()
	if err := r.svc.Look(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) flag() string {
	r.t.Helper()
	f, ok, err := r.store.Flag(context.Background(), guest1)
	if err != nil {
		r.t.Fatal(err)
	}
	if !ok {
		return ""
	}
	return f.State
}

func (r *rig) finding() string {
	r.t.Helper()
	e, found, err := r.store.Elsewhere(context.Background(), guest1)
	if err != nil {
		r.t.Fatal(err)
	}
	if found && e.Owner == "" {
		return "a finding without an owner"
	}
	return e.Owner
}

// run submits a task and answers its error's code and reason, "" for none.
func (r *rig) run(submit func(context.Context, replication.Caller, models.HATask) (tasks.Task, error), req models.HATask) string {
	r.t.Helper()
	ctx := context.Background()
	req.Kind, req.GuestID = "vm", guest1
	task, err := submit(ctx, replication.Caller{Actor: models.TaskActor{ID: "u-1", Name: "andy"}, PeerUID: 409, RequestID: "req-1"}, req)
	if err != nil {
		r.t.Fatal(err)
	}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if task, err = r.engine.Get(ctx, task.ID); err != nil {
			r.t.Fatal(err)
		}
		if task.Status.Terminal() {
			if task.Status == models.TaskSucceeded {
				return ""
			}
			r.said = task.ErrorMessage
			return task.ErrorCode
		}
	}
	r.t.Fatal("the task did not end")
	return ""
}

func code(err error) string {
	var me *models.Error
	if errors.As(err, &me) {
		return me.Code
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func (r *rig) pending() {
	r.t.Helper()
	if c := r.run(r.svc.Set, models.HATask{Form: models.HAFormPending, OpID: op1}); c != "" {
		r.t.Fatalf("pending: %s", c)
	}
}

// D8: pending needs the exception and more than 15 s of a lease.
func TestPending(t *testing.T) {
	r := newRig(t, false)
	if c := r.run(r.svc.Set, models.HATask{Form: models.HAFormPending, OpID: op1}); c != models.CodeHARefused || r.flag() != "" {
		t.Fatalf("without the exception: %q %q", c, r.flag())
	}
	r = newRig(t, true)
	for _, left := range []time.Duration{0, 15 * time.Second} {
		r.lease(left)
		if c := r.run(r.svc.Set, models.HATask{Form: models.HAFormPending, OpID: op1}); c != models.CodeHARefused || r.flag() != "" {
			t.Fatalf("with %s left: %q %q", left, c, r.flag())
		}
	}
	r.lease(16 * time.Second)
	r.pending()
	if r.flag() != models.HAFlagPending {
		t.Fatalf("flag %q", r.flag())
	}
}

// D8, D21 (R1): off waits for an answer that shows HA off and this node as
// the owner; an answer that lags is asked again, never believed.
func TestOffWaitsForTheState(t *testing.T) {
	r := newRig(t, true)
	if c := r.run(r.svc.Set, models.HATask{Form: models.HAFormOff}); c != "" {
		t.Fatalf("off without a flag: %q", c)
	}
	r.pending()
	r.set(func(n int) (haapi.Answer, error) { return r.state(r.node, n < 5), nil })
	if c := r.run(r.svc.Set, models.HATask{Form: models.HAFormOff}); c != "" || r.flag() != "" {
		t.Fatalf("a lagging answer: %q, flag %q", c, r.flag())
	}
	if r.mu.Lock(); r.reads < 5 {
		t.Fatalf("%d reads", r.reads)
	}
	r.mu.Unlock()
	r.pending()
	unconfirmed := r.state(r.node, false)
	unconfirmed.Confirmed = false
	wrong := r.state(r.node, false)
	wrong.ClusterID = other
	for name, c := range map[string]struct {
		a    haapi.Answer
		want string
	}{
		"HA still on":     {r.state(r.node, true), models.CodeHAOn},
		"not confirmed":   {unconfirmed, models.CodeClusterStateUnknown},
		"another owner":   {r.state(other, false), models.CodeClusterStateUnknown},
		"another cluster": {wrong, models.CodeClusterStateUnknown},
	} {
		r.shows(c.a)
		if got := r.run(r.svc.Set, models.HATask{Form: models.HAFormOff}); got != c.want || r.flag() == "" {
			t.Errorf("%s: %q, flag %q", name, got, r.flag())
		}
	}
}

// D9: the start rule of a guest with a flag, and that a guest without one
// asks the cluster nothing.
func TestStartRule(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, true)
	r.lease(0)
	r.set(func(int) (haapi.Answer, error) { t.Error("the cluster was asked"); return haapi.Answer{}, nil })
	if err := errors.Join(r.svc.AtSubmit(ctx, guest1), r.svc.BeforeStart(ctx, guest1), r.svc.NotOn(ctx, guest1, "x")); err != nil {
		t.Fatalf("a guest without a flag: %v", err)
	}
	r.lease(30 * time.Second)
	r.pending()
	if err := r.svc.AtSubmit(ctx, guest1); err != nil {
		t.Fatalf("at submit: %v", err)
	}
	if c := code(r.svc.NotOn(ctx, guest1, "x")); c != models.CodeHAOn {
		t.Fatalf("not on: %q", c)
	}
	absent := r.state(r.node, true)
	absent.Guests = nil
	stale := r.state(r.node, true)
	stale.Confirmed = false
	moved := r.state(r.node, true)
	moved.ClusterID = other
	for name, c := range map[string]struct {
		a    haapi.Answer
		want string
	}{
		"owner":           {r.state(r.node, true), ""},
		"owner, HA off":   {r.state(r.node, false), ""},
		"another owner":   {r.state(other, true), models.CodeHANotOwner},
		"absent":          {absent, models.CodeHANotOwner},
		"not confirmed":   {stale, models.CodeClusterStateUnknown},
		"another cluster": {moved, models.CodeClusterStateUnknown},
	} {
		r.shows(c.a)
		if got := code(r.svc.BeforeStart(ctx, guest1)); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	// The lease that ends while the cluster is asked is seen at the end.
	r.set(func(int) (haapi.Answer, error) { r.lease(10 * time.Second); return r.state(r.node, true), nil })
	if got := code(r.svc.BeforeStart(ctx, guest1)); got != models.CodeHANoLease {
		t.Fatalf("a lease that ended meanwhile: %q", got)
	}
	r.lease(15 * time.Second)
	if a, b := code(r.svc.AtSubmit(ctx, guest1)), code(r.svc.BeforeStart(ctx, guest1)); a != models.CodeHANoLease || b != models.CodeHANoLease {
		t.Fatalf("15 s left: %q %q", a, b)
	}
}

// D10, D11: what a look writes, and what it never does.
func TestLook(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, true)
	gone := r.state(other, true)
	gone.Guests = nil
	for name, a := range map[string]haapi.Answer{
		"removed": {NodeID: r.node, ClusterID: clus, Removed: true}, "joining": {NodeID: r.node, ClusterID: other, Joining: true}, "absent": gone,
		"another node": func() haapi.Answer { x := r.state(other, true); x.NodeID = other; return x }(),
		"unconfirmed":  func() haapi.Answer { x := r.state(other, true); x.Confirmed = false; return x }(),
		"not current":  func() haapi.Answer { x := r.state(other, true); x.Current = false; return x }(),
		"stalled":      func() haapi.Answer { x := r.state(other, true); x.Stalled = true; return x }(),
	} {
		r.shows(a)
		r.look()
		if r.flag() != "" || r.finding() != "" {
			t.Fatalf("%s: flag %q finding %q", name, r.flag(), r.finding())
		}
	}
	r.set(func(int) (haapi.Answer, error) { return haapi.Answer{}, errors.New("no socket") })
	r.look()
	// HA on here: the flag comes by itself, and never goes by itself.
	r.shows(r.state(r.node, true))
	r.look()
	if r.flag() != models.HAFlagOn {
		t.Fatalf("flag %q", r.flag())
	}
	r.shows(r.state(r.node, false))
	r.look()
	if r.flag() != models.HAFlagOn {
		t.Fatal("a look removed the flag")
	}
	// Another owner: the finding, which refuses the start without quorum.
	r.shows(r.state(other, false))
	r.look()
	if r.finding() != other {
		t.Fatal("no finding")
	}
	r.lease(0)
	r.set(func(int) (haapi.Answer, error) { return haapi.Answer{}, errors.New("no socket") })
	if a, b := code(r.svc.AtSubmit(ctx, guest1)), code(r.svc.BeforeStart(ctx, guest1)); a != models.CodeGuestElsewhere || b != models.CodeGuestElsewhere {
		t.Fatalf("the finding refuses: %q %q", a, b)
	}
	if p := r.svc.ElsewhereProbe(ctx); !strings.Contains(p, guest1) || !strings.Contains(p, "not started here") {
		t.Fatalf("health: %q", p)
	}
	// The owner again: it goes.
	r.shows(r.state(r.node, false))
	r.look()
	if r.finding() != "" || r.svc.ElsewhereProbe(ctx) != "" {
		t.Fatal("the finding stayed")
	}
}

// D11: another cluster's finding says nothing; in a recovered cluster it is
// named and refuses nothing, and a guest with a flag is still judged.
func TestFindingAfterARecovery(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, true)
	a := r.state(other, false)
	a.Epoch = 2
	r.shows(a)
	r.look()
	if err := r.svc.AtSubmit(ctx, guest1); err != nil {
		t.Fatalf("epoch 2: %v", err)
	}
	if p := r.svc.ElsewhereProbe(ctx); !strings.Contains(p, "recovered or restored") || !strings.Contains(p, guest1) {
		t.Fatalf("epoch 2: health %q", p)
	}
	// A removed node's answer has no epoch; it does not bring it back to 1.
	r.shows(haapi.Answer{NodeID: r.node, ClusterID: clus, Removed: true})
	r.look()
	if err := r.svc.AtSubmit(ctx, guest1); err != nil {
		t.Fatalf("after the removal: %v", err)
	}
	r = newRig(t, true)
	r.shows(r.state(other, false))
	r.look()
	if c := code(r.svc.AtSubmit(ctx, guest1)); c != models.CodeGuestElsewhere {
		t.Fatalf("epoch 1: %q", c)
	}
	wiped := haapi.Answer{NodeID: r.node, ClusterID: other, Epoch: 1, FeatureLevel: 1, Current: true}
	r.shows(wiped)
	r.look()
	if err := r.svc.AtSubmit(ctx, guest1); err != nil || r.svc.ElsewhereProbe(ctx) != "" {
		t.Fatalf("another cluster: %v %q", err, r.svc.ElsewhereProbe(ctx))
	}
}

// D18: health names a flag that stands for 2 minutes against the state.
func TestFlagProbe(t *testing.T) {
	ctx := context.Background()
	r := newRig(t, true)
	if r.svc.WatchdogProbe(ctx) == "" || newRig(t, false).svc.WatchdogProbe(ctx) != "" {
		t.Fatal("ha_watchdog")
	}
	r.shows(r.state(r.node, true))
	r.look()
	pass := func(d time.Duration) { r.mu.Lock(); r.now = r.now.Add(d); r.mu.Unlock() }
	for name, a := range map[string]haapi.Answer{
		"HA is off":       r.state(r.node, false),
		"was removed":     {NodeID: r.node, ClusterID: clus, Removed: true},
		"another cluster": {NodeID: r.node, ClusterID: other, Epoch: 1, FeatureLevel: 1, Current: true},
	} {
		r.shows(r.state(r.node, true))
		r.look()
		r.shows(a)
		r.look()
		pass(119 * time.Second)
		// No answer in between does not start the time anew.
		r.set(func(int) (haapi.Answer, error) { return haapi.Answer{}, errors.New("no socket") })
		r.look()
		if p := r.svc.FlagProbe(ctx); p != "" {
			t.Fatalf("%s: too early: %q", name, p)
		}
		pass(time.Second)
		if p := r.svc.FlagProbe(ctx); !strings.Contains(p, name) || !strings.Contains(p, guest1) || !strings.Contains(p, "skep-agent ha clear") {
			t.Fatalf("%s: %q", name, p)
		}
	}
	r.shows(r.state(r.node, true))
	r.look()
	if p := r.svc.FlagProbe(ctx); p != "" {
		t.Fatalf("agrees again: %q", p)
	}
}

// D15, as step 9c-1b1's review changed it (F1): root's clear goes on only
// when it is known that the row's cluster says nothing of the guest any more,
// or says something else than "here, with HA on".
func TestClear(t *testing.T) {
	r := newRig(t, true)
	with := func(change func(*haapi.Answer)) haapi.Answer {
		a := r.state(r.node, true)
		change(&a)
		return a
	}
	unconfirmed := func(a *haapi.Answer) { a.Confirmed, a.Guests = false, nil }
	for _, c := range []struct {
		name string
		a    haapi.Answer
		err  error
		want string
	}{
		// This node was removed from its cluster.
		{name: "removed", a: haapi.Answer{NodeID: r.node, ClusterID: clus, Removed: true}},
		{name: "removed, the store is gone", a: haapi.Answer{NodeID: r.node, Removed: true}},
		// Another cluster than the row's.
		{name: "wiped, at level 1", a: haapi.Answer{NodeID: r.node, ClusterID: other, Epoch: 1, FeatureLevel: 1, Current: true}},
		{name: "another cluster, confirmed", a: with(func(a *haapi.Answer) { a.ClusterID = other })},
		// A confirmed answer of the row's cluster.
		{name: "HA on here", a: r.state(r.node, true), want: models.CodeHARefused},
		{name: "another owner", a: r.state(other, true)},
		{name: "absent", a: with(func(a *haapi.Answer) { a.Guests = nil })},
		{name: "HA off", a: r.state(r.node, false)},
		// Everything else: not known now.
		{name: "no confirmed answer", a: with(unconfirmed), want: models.CodeClusterStateUnknown},
		{name: "not current", a: with(func(a *haapi.Answer) { a.Current = false }), want: models.CodeClusterStateUnknown},
		{name: "joining", a: haapi.Answer{NodeID: r.node, ClusterID: other, Joining: true}, want: models.CodeClusterStateUnknown},
		{name: "stalled", a: with(func(a *haapi.Answer) { a.Stalled = true }), want: models.CodeClusterStateUnknown},
		{name: "no cluster ID yet", a: haapi.Answer{NodeID: r.node}, want: models.CodeClusterStateUnknown},
		{name: "of another node", a: with(func(a *haapi.Answer) { a.NodeID, a.ClusterID = other, other }), want: models.CodeClusterStateUnknown},
		{name: "skep-cluster does not answer", err: errors.New("no socket"), want: models.CodeClusterStateUnknown},
	} {
		r.pending()
		r.said = ""
		r.set(func(int) (haapi.Answer, error) { return c.a, c.err })
		if got := r.run(r.svc.Clear, models.HATask{}); got != c.want || (r.flag() == "") != (c.want == "") {
			t.Errorf("%s: %q, want %q; flag %q", c.name, got, c.want, r.flag())
		}
		if c.want != models.CodeClusterStateUnknown {
			continue
		}
		for _, w := range []string{"start skep_cluster", "wait until this node reaches the cluster", "skep-cluster recover"} {
			if !strings.Contains(r.said, w) {
				t.Errorf("%s: %q does not say %q", c.name, r.said, w)
			}
		}
	}
	// It is asked again, and an answer that comes later counts.
	r.pending()
	r.set(func(n int) (haapi.Answer, error) {
		if n < 4 {
			return with(unconfirmed), nil
		}
		return r.state(r.node, true), nil
	})
	if got := r.run(r.svc.Clear, models.HATask{}); got != models.CodeHARefused || r.flag() == "" {
		t.Errorf("confirmed at the fourth read: %q, flag %q", got, r.flag())
	}
}
