package replication

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/migrations"
	"github.com/greenbeanorg/skep/pkg/models"
)

const (
	guestA = "4d219062-9fe6-450d-a974-a22286376368"
	guestB = "7b2a1c3d-1111-4222-8333-944455556666"
	vmC    = "0c0ffee0-aaaa-4bbb-8ccc-dddddddddddd"
	pool   = "tank"
)

var who = Caller{Actor: models.TaskActor{ID: "u-1", Name: "andy"}, PeerUID: 0, RequestID: "req-1"}

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// testStore is the real replica store with the two guest-table lookups
// replaced.
type testStore struct {
	*database.ReplicaStore
	mu    sync.Mutex
	owned map[string]bool
	macs  map[string]bool
}

func (s *testStore) GuestExists(_ context.Context, id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.owned[id], nil
}

func (s *testStore) MACHeld(_ context.Context, mac string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.macs[mac] {
		return &models.Error{Code: models.CodeVMMACInUse, Message: "held"}
	}
	return nil
}

type fakeGuests struct {
	containers map[string]models.Container
	vms        map[string]models.VM
}

func (g fakeGuests) VM(_ context.Context, id string) (models.VM, error) {
	if vm, ok := g.vms[id]; ok {
		return vm, nil
	}
	return models.VM{}, models.ErrNotFound
}

func (g fakeGuests) Container(_ context.Context, id string) (models.Container, error) {
	if c, ok := g.containers[id]; ok {
		return c, nil
	}
	return models.Container{}, models.ErrNotFound
}

type node struct {
	t      *testing.T
	engine *tasks.Engine
	zfs    *fakeZFS
	svc    *Service
	store  *testStore
	guests fakeGuests
	opts   Options
}

var conf = hostops.Confinement{Pools: []string{pool}, DatasetRoot: "skep"}

func newNode(t *testing.T, name string) *node {
	t.Helper()
	ctx := context.Background()
	db, err := database.Open(ctx, filepath.Join(t.TempDir(), name+".db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := database.Migrate(ctx, db, migrations.Agent()); err != nil {
		t.Fatal(err)
	}
	nodeID, err := database.EnsureLocalNode(ctx, db, name)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := tasks.New(tasks.Options{Store: database.NewTaskStore(db), Audit: database.NewAuditLog(db), NodeID: nodeID, Logger: quiet()})
	if err != nil {
		t.Fatal(err)
	}
	n := &node{t: t, engine: engine, zfs: newFakeZFS(conf),
		store:  &testStore{ReplicaStore: database.NewReplicaStore(db), owned: map[string]bool{}, macs: map[string]bool{}},
		guests: fakeGuests{containers: map[string]models.Container{}, vms: map[string]models.VM{}}}
	n.opts = Options{Engine: engine, Ops: hostops.Ops{Conf: conf, Repl: n.zfs}, Store: n.store, Guests: n.guests,
		Audit: database.NewAuditLog(db), NodeID: nodeID, Pool: pool, Bridges: []string{"bridge0"}, History: database.NewTaskStore(db), Logger: quiet()}
	n.svc = New(n.opts)
	for _, d := range n.svc.Definitions() {
		if err := engine.Register(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = engine.Shutdown(sctx)
	})
	return n
}

// restart is the agent after a crash: a new service on the same database
// and the same ZFS.
func (n *node) restart() {
	n.svc = New(n.opts)
}

// addJail gives the node a jail it owns, with one NIC.
func (n *node) addJail(id, mac string) {
	n.guests.containers[id] = models.Container{ID: id, Name: "j-" + id[:4], Pool: pool, TemplateID: "tpl-1",
		NICs: []models.ContainerNIC{{Slot: 0, Bridge: "bridge9", MACAddress: mac}}}
	n.zfs.addGuest(pool, hostops.Owner{Kind: hostops.OwnerContainer, ID: id})
	n.store.owned[id] = true
}

func (n *node) wait(id string) tasks.Task {
	n.t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		task, err := n.engine.Get(context.Background(), id)
		if err != nil {
			n.t.Fatal(err)
		}
		if task.Status.Terminal() {
			return task
		}
		time.Sleep(5 * time.Millisecond)
	}
	n.t.Fatalf("task %s did not finish", id)
	return tasks.Task{}
}

func (n *node) record(id string) (database.ReplicaRecord, bool) {
	r, ok, err := n.store.Replica(context.Background(), id)
	if err != nil {
		n.t.Fatal(err)
	}
	return r, ok
}

// link joins a sender and a receiver as their caller would, with the
// relay's three faults of the lab driver: cut after some data bytes, flip
// one bit of the data, drop the verdict.
type link struct {
	mu          sync.Mutex
	a, b        *end
	closed      chan struct{}
	once        sync.Once
	cut         int64 // close after this many data bytes; 0 never
	flip        bool
	dropVerdict bool
	data        int64
	// waits is how long each of the sender's reads may wait (F2).
	waits []time.Duration
}

type msg struct {
	bin  bool
	data []byte
}

type end struct {
	l    *link
	in   chan msg
	peer *end
	// sender is the end the sender holds.
	sender bool
}

func newLink() *link {
	l := &link{closed: make(chan struct{})}
	l.a = &end{l: l, in: make(chan msg, 4), sender: true}
	l.b = &end{l: l, in: make(chan msg, 4)}
	l.a.peer, l.b.peer = l.b, l.a
	return l
}

func (l *link) close() { l.once.Do(func() { close(l.closed) }) }

var errClosed = errors.New("link closed")

func (e *end) Read(ctx context.Context) (bool, []byte, error) {
	if dl, ok := ctx.Deadline(); ok && e.sender {
		e.l.mu.Lock()
		e.l.waits = append(e.l.waits, time.Until(dl))
		e.l.mu.Unlock()
	}
	select {
	case m := <-e.in:
		return m.bin, m.data, nil
	case <-e.l.closed:
		select {
		case m := <-e.in:
			return m.bin, m.data, nil
		default:
		}
		return false, nil, errClosed
	case <-ctx.Done():
		return false, nil, ctx.Err()
	}
}

func (e *end) Write(ctx context.Context, bin bool, data []byte) error {
	l := e.l
	data = append([]byte(nil), data...)
	l.mu.Lock()
	if e.sender && bin {
		if l.flip {
			data[len(data)/2] ^= 0x10
			l.flip = false
		}
		l.data += int64(len(data))
		if l.cut > 0 && l.data > l.cut {
			l.mu.Unlock()
			l.close()
			return errClosed
		}
	}
	if !e.sender && !bin && l.dropVerdict {
		if m, err := decode(data); err == nil && m.Type == msgVerdict {
			l.mu.Unlock()
			l.close()
			return nil
		}
	}
	l.mu.Unlock()
	select {
	case e.peer.in <- msg{bin, data}:
		return nil
	case <-l.closed:
		return errClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (e *end) Close(bool) { e.l.close() }

// replicate runs one replication of a guest from a to b over l: the
// target's base first, as the lab driver does. It returns the task.
func replicate(t *testing.T, a, b *node, id string, l *link) tasks.Task {
	t.Helper()
	ctx := context.Background()
	req := models.ReplicateRequest{Kind: hostops.OwnerContainer, GuestID: id}
	if a.guests.vms[id].ID != "" {
		req.Kind = hostops.OwnerVM
	}
	if r, ok := b.record(id); ok && r.State == models.ReplicaReady {
		req.Base = r.Base
	}
	task, err := a.svc.Replicate(ctx, who, req)
	if err != nil {
		t.Fatal(err)
	}
	var attach func(Conn)
	deadline := time.Now().Add(10 * time.Second)
	for attach == nil {
		if attach, err = a.svc.AttachSend(task.ID); err != nil {
			if time.Now().After(deadline) {
				t.Fatalf("attach: %v (task %+v)", err, a.wait(task.ID))
			}
			time.Sleep(2 * time.Millisecond)
		}
	}
	recv := make(chan struct{})
	go func() { b.svc.Receive(ctx, l.b, who, id); close(recv) }()
	go attach(l.a)
	<-recv
	return a.wait(task.ID)
}

func reason(task tasks.Task) string {
	r, _ := task.ErrorDetails["reason"].(string)
	return r
}
