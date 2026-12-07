package containers

import (
	"context"
	"sync"
	"testing"

	"github.com/greenbeanorg/skep/pkg/models"
)

// guard stands for a replication of the jail held open: it records who
// asked it to end.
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

func (g *guard) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.calls)
}

// V5 of step 9a-2a: start, stop and restart never wait for a replication
// or ask it to end; a rollback and a delete end it first.
func TestReplicationGuard(t *testing.T) {
	g := &guard{}
	f := newFixture(t, func(o *Options) { o.Replication = g })
	ctx := context.Background()
	c := f.create(models.ContainerCreate{Name: "web1", TemplateID: f.minimal})
	s1 := f.snapshot(c.ID, "before")
	for _, act := range []string{"start", "restart", "stop"} {
		f.succeed(f.svc.Action(ctx, c.ID, models.ContainerAction{Action: act}, f.sub))
	}
	if n := g.count(); n != 0 {
		t.Fatalf("start, restart or stop asked the replication to end: %v", g.calls)
	}
	f.succeed(f.svc.RollbackSnapshot(ctx, c.ID, s1.ID, models.SnapshotRollback{}, f.sub))
	if g.count() != 1 || g.calls[0] != c.ID+" andy" {
		t.Fatalf("rollback: %v", g.calls)
	}
	f.succeed(f.svc.DeleteContainer(ctx, c.ID, f.sub))
	if g.count() != 2 || g.calls[1] != c.ID+" andy" {
		t.Fatalf("delete: %v", g.calls)
	}
}
