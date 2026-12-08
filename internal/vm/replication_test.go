package vm

import (
	"context"
	"sync"
	"testing"

	"github.com/greenbeanorg/skep/pkg/models"
)

type guard struct {
	mu    sync.Mutex
	calls []string
}

func (g *guard) EndReplication(_ context.Context, id string, actor models.TaskActor) (func(), error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls = append(g.calls, id+" "+actor.Name)
	return func() {}, nil
}

func (g *guard) n() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.calls)
}

// V5 of step 9a-2a: start, stop, restart and force-stop never wait for a
// replication or ask it to end; a rollback and a delete end it first.
func TestReplicationGuard(t *testing.T) {
	f := newFixture(t)
	g := &guard{}
	f.svc.replication = g
	ctx := context.Background()
	vm := f.create(basicVM("web1"))
	s1, _ := f.snapshot(vm.ID, "golden")
	for _, act := range []string{models.VMActionStart, models.VMActionRestart, models.VMActionForceStop, models.VMActionStart, models.VMActionStop} {
		if task, err := f.act(vm.ID, act, nil); err != nil || task.Status != models.TaskSucceeded {
			t.Fatalf("%s: %v %+v", act, err, task)
		}
	}
	if g.n() != 0 {
		t.Fatalf("an action asked the replication to end: %v", g.calls)
	}
	rb, err := f.svc.RollbackSnapshot(ctx, vm.ID, s1.ID, models.SnapshotRollback{}, f.sub)
	if err != nil {
		t.Fatal(err)
	}
	if done := f.wait(rb.ID); done.Status != models.TaskSucceeded || g.n() != 1 || g.calls[0] != vm.ID+" andy" {
		t.Fatalf("rollback: %s, %v", done.Status, g.calls)
	}
	del, err := f.svc.DeleteVM(ctx, vm.ID, f.sub)
	if err != nil {
		t.Fatal(err)
	}
	if done := f.wait(del.ID); done.Status != models.TaskSucceeded || g.n() != 2 {
		t.Fatalf("delete: %s, %v", done.Status, g.calls)
	}
}
