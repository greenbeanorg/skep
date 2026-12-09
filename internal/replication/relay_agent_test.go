package replication

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// replicateAs is replicate with the receiver's caller given: skep-api
// names the node envelope's origin (step 9a-2b, D9).
func replicateAs(t *testing.T, a, b *node, id string, recvWho Caller) {
	t.Helper()
	ctx := context.Background()
	task, err := a.svc.Replicate(ctx, who, models.ReplicateRequest{Kind: hostops.OwnerContainer, GuestID: id})
	if err != nil {
		t.Fatal(err)
	}
	var attach func(Conn)
	for attach == nil {
		if attach, err = a.svc.AttachSend(task.ID); err != nil {
			time.Sleep(2 * time.Millisecond)
		}
	}
	l := newLink()
	recv := make(chan struct{})
	go func() { b.svc.Receive(ctx, l.b, recvWho, id); close(recv) }()
	go attach(l.a)
	<-recv
	if task := a.wait(task.ID); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
}

// V5 (step 9a-2b, D9): the receiver records the caller's origin and
// envelope, not the header's; without one (root), the header's.
func TestReceiveRecordsCallersOrigin(t *testing.T) {
	a, b := pair(t)
	rec := &recAudit{Writer: b.opts.Audit}
	b.opts.Audit = rec
	b.restart()
	const origin = "0b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11"
	replicateAs(t, a, b, guestA, Caller{Actor: models.TaskActor{ID: "skep:replication", Name: "skep:replication"}, RequestID: "req-r",
		OriginNode: origin, Envelope: "v1.payload.sig"})
	r, ok := b.record(guestA)
	if !ok || r.OriginNode != origin || r.OriginNode == a.opts.NodeID {
		t.Fatalf("record origin = %q (sender %q)", r.OriginNode, a.opts.NodeID)
	}
	rec.mu.Lock()
	var opened audit.Entry
	for _, e := range rec.entries {
		if e.Action == "replica.receive" && e.Phase == audit.Requested {
			opened = e
		}
	}
	rec.mu.Unlock()
	if opened.Details["origin_node"] != origin || opened.Details["envelope"] != "v1.payload.sig" || opened.ActorID != "skep:replication" {
		t.Fatalf("opening entry = %+v", opened)
	}
	// Root, with no origin: the header's.
	a.addJail(guestB, "58:9c:fc:00:00:02")
	replicateAs(t, a, b, guestB, who)
	if r, _ := b.record(guestB); r.OriginNode != a.opts.NodeID {
		t.Fatalf("root's record origin = %q", r.OriginNode)
	}
}

// D16 (step 9a-2b): the check answers from guest.replicate's own code and
// changes nothing.
func TestReplicationCheck(t *testing.T) {
	ctx := context.Background()
	a, _ := pair(t)
	before := a.zfs.names(ownerTop(guestA))
	if c, err := a.svc.Check(ctx, models.ReplicationGuest{Kind: "container", GuestID: guestA}); err != nil || !c.Replicable || c.Reason != "" {
		t.Fatalf("a replicable jail: %+v %v", c, err)
	}
	if c, err := a.svc.Check(ctx, models.ReplicationGuest{Kind: "container", GuestID: guestB}); err != nil || c.Replicable || c.Reason != models.ReasonNotFound {
		t.Fatalf("an unknown jail: %+v %v", c, err)
	}
	addVM(a, 0)
	if c, err := a.svc.Check(ctx, models.ReplicationGuest{Kind: "vm", GuestID: vmC}); err != nil || c.Replicable || c.Reason != models.ReasonNoZFSDisk {
		t.Fatalf("a VM without a ZFS disk: %+v %v", c, err)
	}
	a.zfs.mu.Lock()
	a.zfs.encryption = "aes-256-gcm"
	a.zfs.mu.Unlock()
	if c, err := a.svc.Check(ctx, models.ReplicationGuest{Kind: "container", GuestID: guestA}); err != nil || c.Replicable || c.Reason != models.ReasonEncrypted {
		t.Fatalf("an encrypted jail: %+v %v", c, err)
	}
	if _, err := a.svc.Check(ctx, models.ReplicationGuest{Kind: "pod", GuestID: guestA}); err == nil {
		t.Fatal("a bad kind was answered")
	}
	if after := a.zfs.names(ownerTop(guestA)); !slices.Equal(before, after) {
		t.Fatalf("the check changed ZFS: %v -> %v", before, after)
	}
}

// D15 (step 9a-2b): guest.replication.clear ends a running replication,
// releases the holds, destroys the guest's replication snapshots and names
// them; a guest the agent does not hold is refused before a task.
func TestReplicationClear(t *testing.T) {
	ctx := context.Background()
	a, b := pair(t)
	replicateAs(t, a, b, guestA, who)
	replicateAs(t, a, b, guestA, who)
	if !slices.Contains(a.zfs.names(ownerTop(guestA)), ownerTop(guestA)+"@skep-repl-2 held") {
		t.Fatalf("before: %v", a.zfs.names(ownerTop(guestA)))
	}
	// A replication waiting for its stream is ended by the clear.
	running, err := a.svc.Replicate(ctx, who, models.ReplicateRequest{Kind: "container", GuestID: guestA})
	if err != nil {
		t.Fatal(err)
	}
	for !slices.Contains(a.zfs.names(ownerTop(guestA)), ownerTop(guestA)+"@skep-repl-3") {
		time.Sleep(2 * time.Millisecond)
	}
	task, err := a.svc.Clear(ctx, who, models.ReplicationGuest{Kind: "container", GuestID: guestA})
	if err != nil {
		t.Fatal(err)
	}
	if r := a.wait(running.ID); r.Status != models.TaskCancelled {
		t.Fatalf("the running replication = %s", r.Status)
	}
	done := a.wait(task.ID)
	if done.Status != models.TaskSucceeded {
		t.Fatalf("clear = %s %s", done.Status, done.ErrorMessage)
	}
	var res models.ReplicationClearResult
	if err := json.Unmarshal(done.Result, &res); err != nil || res.GuestID != guestA || !slices.Equal(res.Destroyed, []string{"skep-repl-2"}) {
		t.Fatalf("result = %s", done.Result)
	}
	if got := a.zfs.names(ownerTop(guestA)); !slices.Equal(got, []string{ownerTop(guestA)}) {
		t.Fatalf("after the clear: %v", got)
	}
	// Again: nothing to destroy.
	task, _ = a.svc.Clear(ctx, who, models.ReplicationGuest{Kind: "container", GuestID: guestA})
	if done := a.wait(task.ID); done.Status != models.TaskSucceeded || !strings.Contains(string(done.Result), `"replication_snapshots_destroyed":[]`) {
		t.Fatalf("second clear = %s %s", done.Status, done.Result)
	}
	if _, err := a.svc.Clear(ctx, who, models.ReplicationGuest{Kind: "container", GuestID: guestB}); !errors.Is(err, models.ErrNotFound) {
		t.Fatalf("an unknown guest: %v", err)
	}
}

// recConn records each message with the time it was written.
type recConn struct {
	mu   sync.Mutex
	msgs [][]byte
	at   []time.Time
}

func (c *recConn) Read(ctx context.Context) (bool, []byte, error) {
	<-ctx.Done()
	return false, nil, ctx.Err()
}
func (c *recConn) Write(_ context.Context, _ bool, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.msgs = append(c.msgs, append([]byte(nil), data...))
	c.at = append(c.at, time.Now())
	return nil
}
func (c *recConn) Close(bool) {}

// D21 (step 9a-2b): a part-full chunk goes out FlushAfter after the last
// message, so a send yielding far less than a chunk over many FlushAfter
// periods keeps the receiver from going silent, and completes with every
// byte counted and hashed once. FlushAfter is scaled down here: 50 ms for
// 10 s, a trickle over 30 periods for 60 s.
func TestChunkWriterFlushesAPartChunk(t *testing.T) {
	const after = 50 * time.Millisecond
	c := &recConn{}
	w := newChunkWriterAfter(context.Background(), c, func() {}, after)
	start := time.Now()
	var all []byte
	for i := 0; time.Since(start) < 30*after; i++ {
		p := []byte{byte(i), byte(i >> 8)}
		if _, err := w.Write(p); err != nil {
			t.Fatal(err)
		}
		all = append(all, p...)
		time.Sleep(after / 5)
	}
	if err := w.flush(); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.msgs) < 10 {
		t.Fatalf("%d messages for %d bytes over %v", len(c.msgs), len(all), 30*after)
	}
	prev := start
	var got []byte
	for i, at := range c.at {
		if gap := at.Sub(prev); gap > 3*after {
			t.Fatalf("message %d came %v after the last", i, gap)
		}
		prev = at
		got = append(got, c.msgs[i]...)
	}
	sum := sha256.Sum256(all)
	if n, _ := w.counts(); n != int64(len(all)) || string(got) != string(all) || w.digest() != hex.EncodeToString(sum[:]) {
		t.Fatalf("counted %d of %d bytes", n, len(all))
	}
	// Nothing is sent after flush.
	sent := len(c.msgs)
	c.mu.Unlock()
	_, _ = w.Write([]byte{1})
	time.Sleep(3 * after)
	c.mu.Lock()
	if len(c.msgs) != sent {
		t.Fatal("a chunk was sent after flush")
	}
}
