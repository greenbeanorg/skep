package tasks_test

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/agent"
	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/retention"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

var (
	apiMaintenance = tasks.DrainActor{Actor: models.TaskActor{ID: "skep-api", Name: "skep-api"}, PeerUID: 409, RequestID: "r-9"}
	system         = models.TaskActor{ID: audit.System, Name: audit.System}
)

// brokenStore fails every write while fail is set; before, when set, runs
// at the start of every write.
type brokenStore struct {
	tasks.MaintenanceStore
	fail   bool
	before func()
}

func (b *brokenStore) SetMaintenance(ctx context.Context, on bool, at time.Time, by string) error {
	if b.before != nil {
		b.before()
	}
	if b.fail {
		return errors.New("disk full")
	}
	return b.MaintenanceStore.SetMaintenance(ctx, on, at, by)
}

// maintenanceEngine is an engine over db with the saved mode, as
// cmd/skep-agent builds it, and every type a test names.
func maintenanceEngine(t *testing.T, db *sql.DB, start bool) (*drainFixture, *brokenStore) {
	t.Helper()
	ctx := context.Background()
	store := database.NewMaintenanceStore(db)
	saved, err := store.Maintenance(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b := &brokenStore{MaintenanceStore: store}
	d := &drainFixture{fixture: &fixture{t: t, db: db}, now: time.Date(2026, 12, 1, 12, 0, 0, 123456789, time.UTC)}
	e, err := tasks.New(tasks.Options{Store: database.NewTaskStore(db), Audit: database.NewAuditLog(db), NodeID: localNode(t, db),
		Workers: 1, QueueSize: 32, Maintenance: saved, MaintenanceStore: b, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: d.clock})
	if err != nil {
		t.Fatal(err)
	}
	// test.ok honours d.hold, as in newDrainFixture.
	if err := e.Register(tasks.Definition{Type: "test.ok", Timeout: time.Minute,
		Run: func(context.Context, tasks.Task, tasks.Reporter) (any, error) {
			d.mu.Lock()
			hold := d.hold
			d.mu.Unlock()
			if hold != nil {
				<-hold
			}
			return nil, nil
		}}); err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"vm.stop", "vm.force_stop", "container.stop", "vm.start", "vm.restart", "vm.create", "vm.delete",
		"container.start", "container.restart", "container.create", "container.delete", "vm.snapshot.create", agent.TaskDiscoveryRefresh, retention.TaskType} {
		if err := e.Register(tasks.Definition{Type: typ, Timeout: time.Minute,
			Run: func(context.Context, tasks.Task, tasks.Reporter) (any, error) { return nil, nil }}); err != nil {
			t.Fatal(err)
		}
	}
	d.engine = e
	if start {
		if err := e.Start(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = e.Shutdown(ctx)
		})
	}
	return d, b
}

// V8: the list, named; the housekeeping names are their packages' own.
func TestMaintenanceAllowedList(t *testing.T) {
	want := []string{"vm.stop", "vm.force_stop", "container.stop", "guest.leave.cancel", "guest.activate", "guest.to_replica",
		"guest.ha.set", "guest.ha.clear", agent.TaskDiscoveryRefresh + " (system)", retention.TaskType + " (system)"}
	if got := tasks.MaintenanceAllowed(); !slices.Equal(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
	if models.TaskVMStop != "vm.stop" || models.TaskVMForceStop != "vm.force_stop" || models.TaskContainerStop != "container.stop" ||
		agent.TaskDiscoveryRefresh != "discovery.refresh" || retention.TaskType != "maintenance.retention" {
		t.Fatal("a type was renamed")
	}
}

// ADR 0014 amendment 13: in maintenance HA can be turned off and not on.
func TestMaintenanceRefusesHAOn(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, filepath.Join(t.TempDir(), "agent.db"))
	d, _ := maintenanceEngine(t, db, false)
	if err := d.engine.Register(tasks.Definition{Type: models.TaskGuestHASet, Timeout: time.Minute,
		Run: func(context.Context, tasks.Task, tasks.Reporter) (any, error) { return nil, nil }}); err != nil {
		t.Fatal(err)
	}
	if err := d.engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = d.engine.Shutdown(ctx) }()
	andy := models.TaskActor{ID: "u-1", Name: "andy"}
	if _, err := d.engine.SetMaintenance(ctx, true, tasks.DrainActor{Actor: andy}); err != nil {
		t.Fatal(err)
	}
	for form, ok := range map[string]bool{models.HAFormPending: false, models.HAFormOff: true} {
		_, _, err := d.engine.Submit(ctx, tasks.Request{Type: models.TaskGuestHASet, ResourceType: "vm", ResourceID: "g-" + form, Actor: andy,
			Payload: []byte(`{"form":"` + form + `"}`)})
		if (err == nil) != ok {
			t.Errorf("%s: %v", form, err)
		}
	}
}

// D15: what Submit accepts and refuses in maintenance.
func TestMaintenanceSubmit(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "agent.db"))
	d, _ := maintenanceEngine(t, db, true)
	checkMaintenanceSubmit(t, d, func(tasks.Task) {})
}

// The regression check of the cancel in checkMaintenanceSubmit: the first
// test.ok task is still running when the checks reach the cancel, the
// order that failed once in local CI on 2026-12-05 with not_cancellable
// ("a running test.ok task cannot be cancelled"). It ends three seconds later.
func TestMaintenanceSubmitWithTheFirstTaskRunning(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "agent.db"))
	d, _ := maintenanceEngine(t, db, true)
	hold := make(chan struct{})
	d.mu.Lock()
	d.hold = hold
	d.mu.Unlock()
	checkMaintenanceSubmit(t, d, func(first tasks.Task) {
		d.wait(first.ID, models.TaskRunning)
		time.AfterFunc(3*time.Second, func() { close(hold) })
	})
}

// checkMaintenanceSubmit runs the checks of TestMaintenanceSubmit on d;
// submitted is called with the first task once it is submitted.
func checkMaintenanceSubmit(t *testing.T, d *drainFixture, submitted func(tasks.Task)) {
	t.Helper()
	ctx := context.Background()
	first := d.submit(tasks.Request{Type: "test.ok", IdempotencyKey: "k-1"})
	submitted(first)
	m, err := d.engine.SetMaintenance(ctx, true, apiMaintenance)
	if err != nil || !m.Enabled || m.ChangedBy != "skep-api" || m != d.engine.CurrentMaintenance(ctx) {
		t.Fatalf("%+v %v", m, err)
	}
	for _, typ := range []string{"vm.stop", "vm.force_stop", "container.stop"} {
		for _, actor := range []models.TaskActor{andy, system} {
			if _, created, err := d.engine.Submit(ctx, tasks.Request{Type: typ, Actor: actor, PeerUID: peerUID}); err != nil || !created {
				t.Errorf("%s by %s: %v", typ, actor.ID, err)
			}
		}
	}
	for _, typ := range []string{agent.TaskDiscoveryRefresh, retention.TaskType} {
		if _, created, err := d.engine.Submit(ctx, tasks.Request{Type: typ, Actor: system}); err != nil || !created {
			t.Errorf("%s by system: %v", typ, err)
		}
		// The name alone is not enough: the actor ID decides.
		for _, actor := range []models.TaskActor{andy, {ID: "u-1", Name: audit.System}} {
			_, _, err := d.engine.Submit(ctx, tasks.Request{Type: typ, Actor: actor, PeerUID: peerUID})
			wantCode(t, err, models.CodeNodeDraining)
		}
	}
	before := d.count(`SELECT COUNT(*) FROM tasks`)
	for _, typ := range []string{"test.ok", "vm.start", "vm.restart", "vm.create", "vm.delete", "container.start", "container.restart",
		"container.create", "container.delete", "vm.snapshot.create"} {
		for _, actor := range []models.TaskActor{andy, system} {
			_, _, err := d.engine.Submit(ctx, tasks.Request{Type: typ, Actor: actor, PeerUID: peerUID, IdempotencyKey: "k-2"})
			me := wantCode(t, err, models.CodeNodeDraining)
			if me.Message != "this node is in maintenance mode: only stops, cancellation and reads are served" ||
				me.Details["reason"] != "maintenance" || me.Details["since"] != m.Since || len(me.Details) != 2 {
				t.Fatalf("%s: %+v", typ, me)
			}
		}
	}
	if d.count(`SELECT COUNT(*) FROM tasks`) != before {
		t.Fatal("a refused submission created a task")
	}
	if n := d.count(`SELECT COUNT(*) FROM audit_log WHERE action = 'vm.start' AND phase = 'requested' AND outcome = 'failure'`); n != 2 {
		t.Fatalf("refused submissions audited: %d", n)
	}
	// A replay is answered; another request with the same key is refused.
	if again, created, err := d.engine.Submit(ctx, tasks.Request{Type: "test.ok", IdempotencyKey: "k-1", Actor: andy, PeerUID: peerUID}); err != nil || created || again.ID != first.ID {
		t.Fatalf("replay: %+v %v %v", again, created, err)
	}
	// Cancelling is not affected. test.ok is not cancellable while it
	// runs, and the single worker may be running it at any moment after
	// its submission, so the cancel waits until it has finished.
	if err := cancelAfterItRan(d, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.engine.SetMaintenance(ctx, false, apiMaintenance); err != nil {
		t.Fatal(err)
	}
	d.submit(tasks.Request{Type: "vm.start"})
}

// V4, D17: a drain is wider and wins, for the stops and the housekeeping
// too; it is set and cleared as without maintenance, and maintenance goes
// on after it.
func TestDrainBeforeMaintenance(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "agent.db"))
	d, _ := maintenanceEngine(t, db, true)
	ctx := context.Background()
	if _, err := d.engine.SetMaintenance(ctx, true, apiMaintenance); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{tasks.DrainUpgrade, tasks.DrainJoin} {
		if _, _, err := d.engine.SetDrain(ctx, reason, rootDrain); err != nil {
			t.Fatal(err)
		}
		if _, active, _ := d.engine.CurrentDrain(ctx); !active {
			t.Fatal("no drain")
		}
		for _, req := range []tasks.Request{{Type: "vm.stop", Actor: andy}, {Type: "vm.start", Actor: andy}, {Type: agent.TaskDiscoveryRefresh, Actor: system}} {
			_, _, err := d.engine.Submit(ctx, req)
			if me := wantCode(t, err, models.CodeNodeDraining); me.Details["reason"] != reason {
				t.Fatalf("%s: %+v", req.Type, me.Details)
			}
		}
		if err := d.engine.ClearDrain(ctx, reason, rootDrain); err != nil {
			t.Fatal(err)
		}
	}
	_, _, err := d.engine.Submit(ctx, tasks.Request{Type: "vm.start", Actor: andy})
	if me := wantCode(t, err, models.CodeNodeDraining); me.Details["reason"] != "maintenance" {
		t.Fatalf("%+v", me.Details)
	}
	if cur, active, _ := d.engine.CurrentDrain(ctx); active {
		t.Fatalf("maintenance is reported as a drain: %+v", cur)
	}
}

// D15: audited only on a change, with the actor, the peer and the request;
// a failed store write changes nothing.
func TestMaintenanceAuditAndFailedWrite(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "agent.db"))
	d, b := maintenanceEngine(t, db, true)
	ctx := context.Background()
	if _, err := d.engine.SetMaintenance(ctx, false, apiMaintenance); err != nil {
		t.Fatal(err)
	}
	b.fail = true
	if _, err := d.engine.SetMaintenance(ctx, true, apiMaintenance); err == nil || d.engine.CurrentMaintenance(ctx).Enabled {
		t.Fatalf("a failed write: %v", err)
	}
	d.submit(tasks.Request{Type: "vm.start"})
	if n := d.count(`SELECT COUNT(*) FROM audit_log WHERE action LIKE 'node.maintenance.%'`); n != 0 {
		t.Fatalf("%d audit entries", n)
	}
	b.fail = false
	set, err := d.engine.SetMaintenance(ctx, true, apiMaintenance)
	if err != nil {
		t.Fatal(err)
	}
	d.advance(time.Minute)
	if again, err := d.engine.SetMaintenance(ctx, true, apiMaintenance); err != nil || again != set {
		t.Fatalf("again: %+v %v", again, err)
	}
	b.fail = true
	if _, err := d.engine.SetMaintenance(ctx, false, apiMaintenance); err == nil || !d.engine.CurrentMaintenance(ctx).Enabled {
		t.Fatalf("a failed clear: %v", err)
	}
	b.fail = false
	if m, err := d.engine.SetMaintenance(ctx, false, apiMaintenance); err != nil || m != (tasks.Maintenance{}) {
		t.Fatalf("clear: %+v %v", m, err)
	}
	rows := d.auditRows(`action LIKE 'node.maintenance.%'`)
	if len(rows) != 2 || rows[0].action != tasks.ActionMaintenanceSet || rows[1].action != tasks.ActionMaintenanceCleared {
		t.Fatalf("%+v", rows)
	}
	for _, r := range rows {
		if r.actorName != "skep-api" || r.peerUID != 409 || r.outcome != "success" {
			t.Errorf("%+v", r)
		}
	}
	since := set.Since.Format(time.RFC3339Nano)
	if n := d.count(`SELECT COUNT(*) FROM audit_log WHERE action LIKE 'node.maintenance.%' AND request_id = 'r-9' AND json_extract(details, '$.since') = ?`, since); n != 2 {
		t.Fatalf("%d entries with since %s", n, since)
	}
	if _, err := d.engine.SetMaintenance(ctx, true, tasks.DrainActor{}); !errors.Is(err, audit.ErrActorRequired) {
		t.Fatalf("without an actor: %v", err)
	}
}

// D15, V2: the flag is kept across a restart (a new engine over the same
// database) and holds before Start; the housekeeping is accepted at once.
func TestMaintenanceSurvivesARestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "agent.db")
	db := openDB(t, path)
	d, _ := maintenanceEngine(t, db, true)
	ctx := context.Background()
	set, err := d.engine.SetMaintenance(ctx, true, apiMaintenance)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.engine.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db = openDB(t, path)
	e2, _ := maintenanceEngine(t, db, false)
	if m := e2.engine.CurrentMaintenance(ctx); !m.Enabled || !m.Since.Equal(set.Since) || m.ChangedBy != "skep-api" {
		t.Fatalf("before Start: %+v", m)
	}
	if err := e2.engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e2.engine.Shutdown(ctx) }()
	_, _, err = e2.engine.Submit(ctx, tasks.Request{Type: "vm.start", Actor: andy})
	wantCode(t, err, models.CodeNodeDraining)
	for _, typ := range []string{agent.TaskDiscoveryRefresh, retention.TaskType} {
		if _, created, err := e2.engine.Submit(ctx, tasks.Request{Type: typ, Actor: system}); err != nil || !created {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	// Cleared, it stays cleared.
	if _, err := e2.engine.SetMaintenance(ctx, false, apiMaintenance); err != nil {
		t.Fatal(err)
	}
	if m, err := database.NewMaintenanceStore(db).Maintenance(ctx); err != nil || m != (tasks.Maintenance{}) {
		t.Fatalf("%+v %v", m, err)
	}
}

// V4: maintenance is checked before the queue: with a full queue a refused
// type is node_draining, and an allowed one is queue_full.
func TestMaintenanceBeforeTheQueue(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "agent.db"))
	ctx := context.Background()
	e, err := tasks.New(tasks.Options{Store: database.NewTaskStore(db), Audit: database.NewAuditLog(db), NodeID: localNode(t, db),
		Workers: 1, QueueSize: 1, Maintenance: tasks.Maintenance{Enabled: true, Since: time.Now(), ChangedBy: "skep-api"},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	for _, typ := range []string{"vm.stop", "vm.start"} {
		if err := e.Register(tasks.Definition{Type: typ, Timeout: time.Minute,
			Run: func(context.Context, tasks.Task, tasks.Reporter) (any, error) { return nil, nil }}); err != nil {
			t.Fatal(err)
		}
	}
	held, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	tasks.SetDequeuedHook(e, func(string) { once.Do(func() { close(held); <-release }) })
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { close(release); _ = e.Shutdown(ctx) }()
	stop := func() error {
		_, _, err := e.Submit(ctx, tasks.Request{Type: "vm.stop", Actor: andy, PeerUID: peerUID})
		return err
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	<-held
	if err := stop(); err != nil { // fills the queue
		t.Fatal(err)
	}
	wantCode(t, stop(), models.CodeQueueFull)
	_, _, err = e.Submit(ctx, tasks.Request{Type: "vm.start", Actor: andy, PeerUID: peerUID})
	if me := wantCode(t, err, models.CodeNodeDraining); me.Details["reason"] != "maintenance" {
		t.Fatalf("%+v", me.Details)
	}
}

// F2 of the 8f-2 fix round, V3: a slow agent.db write does not hold up
// Submit or CurrentMaintenance; the value changes only after the write;
// a second SetMaintenance waits for the first.
func TestSetMaintenanceDoesNotHoldTheEngineDuringTheWrite(t *testing.T) {
	db := openDB(t, filepath.Join(t.TempDir(), "agent.db"))
	d, b := maintenanceEngine(t, db, true)
	ctx := context.Background()
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	b.before = func() {
		blocked := false
		once.Do(func() { blocked = true })
		if blocked {
			close(entered)
			<-release
		}
	}
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	type result struct {
		m   tasks.Maintenance
		err error
	}
	first := make(chan result, 1)
	go func() {
		m, err := d.engine.SetMaintenance(ctx, true, apiMaintenance)
		first <- result{m, err}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the store's write was not reached")
	}
	// During the write: Submit returns at once and sees the previous value.
	submitted := make(chan error, 1)
	go func() {
		_, created, err := d.engine.Submit(ctx, tasks.Request{Type: "vm.start", Actor: andy, PeerUID: peerUID})
		if err == nil && !created {
			err = errors.New("not created")
		}
		submitted <- err
	}()
	select {
	case err := <-submitted:
		if err != nil {
			t.Fatalf("Submit during the write: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Submit waited for the maintenance store's write")
	}
	if d.engine.CurrentMaintenance(ctx).Enabled {
		t.Fatal("the value changed before the write ended")
	}
	// A second call waits for the first.
	second := make(chan result, 1)
	go func() {
		m, err := d.engine.SetMaintenance(ctx, false, apiMaintenance)
		second <- result{m, err}
	}()
	select {
	case r := <-second:
		t.Fatalf("a second SetMaintenance returned during the first's write: %+v", r)
	case r := <-first:
		t.Fatalf("the first SetMaintenance returned during its write: %+v", r)
	case <-time.After(100 * time.Millisecond):
	}
	released = true
	close(release)
	r := <-first
	if r.err != nil || !r.m.Enabled {
		t.Fatalf("first: %+v", r)
	}
	r = <-second
	if r.err != nil || r.m.Enabled || d.engine.CurrentMaintenance(ctx).Enabled {
		t.Fatalf("second: %+v", r)
	}
	if n := d.count(`SELECT COUNT(*) FROM audit_log WHERE action LIKE 'node.maintenance.%'`); n != 2 {
		t.Fatalf("maintenance audit entries: %d", n)
	}
}
