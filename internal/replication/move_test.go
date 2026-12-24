package replication

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// moveOver does to the fake ZFS what a planned move does to a guest's
// datasets (ADR 0014 amendment 9): on b, the replica becomes the guest,
// with skep:replication set on the base's snapshot when prop is set
// (D16 step 3); on a, the guest becomes the replica, after a read that
// changed it (atime on star, job 1), rolled back to the base when rollback
// is set (D19 step 5). The records follow.
func moveOver(t *testing.T, a, b *node, id string, prop, rollback bool) {
	t.Helper()
	ctx := context.Background()
	o := hostops.Owner{Kind: hostops.OwnerContainer, ID: id}
	aTop, _ := conf.OwnerDataset(pool, o)
	aRep, _ := conf.ReplicaDataset(pool, id, hostops.ReplicaMain)
	rec, ok := b.record(id)
	if !ok {
		t.Fatal("no replica on b")
	}
	rename := func(z *fakeZFS, from, to, replicaOf string) {
		z.mu.Lock()
		defer z.mu.Unlock()
		for name, d := range z.ds {
			if name == from || strings.HasPrefix(name, from+"/") {
				delete(z.ds, name)
				d.replicaOf = replicaOf
				z.ds[to+strings.TrimPrefix(name, from)] = d
			}
		}
	}
	// b: the replica is the guest.
	rename(b.zfs, aRep, aTop, "")
	if prop {
		b.zfs.mu.Lock()
		for _, s := range b.zfs.ds[aTop].snaps {
			if s.short == rec.Base.Snapshot {
				s.repl = id
			}
		}
		b.zfs.mu.Unlock()
	}
	b.store.mu.Lock()
	b.store.owned[id] = true
	b.store.mu.Unlock()
	b.guests.containers[id] = a.guests.containers[id]
	if err := b.store.DeleteReplica(ctx, id); err != nil {
		t.Fatal(err)
	}
	// a: the guest is a replica, read once after its last snapshot.
	a.zfs.mu.Lock()
	a.zfs.ds[aTop].head = a.zfs.txg()
	a.zfs.mu.Unlock()
	rename(a.zfs, aTop, aRep, id)
	if rollback {
		n, _ := hostops.ParseReplicationName(rec.Base.Snapshot)
		if err := a.zfs.RollbackReplica(ctx, pool, id, "", n); err != nil {
			t.Fatal(err)
		}
	}
	a.store.mu.Lock()
	delete(a.store.owned, id)
	a.store.mu.Unlock()
	delete(a.guests.containers, id)
	rec.OriginNode = "b"
	if err := a.store.PutReplica(ctx, rec); err != nil {
		t.Fatal(err)
	}
}

// V6 (R3, R4; D16 step 3, D19 step 5): after a move the next copy from the
// new owner back to the old one is an increment and is accepted. Without
// skep:replication on the base the new owner sends a full copy; without
// the rollback the old owner refuses the increment.
func TestFirstCopyAfterAMove(t *testing.T) {
	for _, c := range []struct {
		name           string
		prop, rollback bool
		mode           string
		ok             bool
	}{
		{"as built", true, true, ModeIncrement, true},
		{"without the property", false, true, ModeFull, true},
		{"without the rollback", true, false, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, b := pair(t)
			for range 2 {
				if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
					t.Fatalf("copy: %s %s", task.ErrorCode, task.ErrorMessage)
				}
			}
			moveOver(t, a, b, guestA, c.prop, c.rollback)
			task := replicate(t, b, a, guestA, newLink())
			if (task.Status == models.TaskSucceeded) != c.ok {
				t.Fatalf("the first copy back: %s %s %s", task.Status, task.ErrorCode, task.ErrorMessage)
			}
			if c.ok {
				if res := result(t, task.Result); res.Mode != c.mode {
					t.Fatalf("mode %s, want %s", res.Mode, c.mode)
				}
			} else {
				t.Logf("refused: %s %s (%s)", task.ErrorCode, task.ErrorMessage, reason(task))
				if !strings.Contains(task.ErrorMessage, "has been modified") {
					t.Fatal("refused for another reason")
				}
			}
		})
	}
}

// fakeMoves is a node's move rows as replication sees them.
type fakeMoves struct {
	setErr error // SetBase's answer
	active bool  // CheckStopped refuses
	rows   map[string]bool
	bases  map[string]models.ReplicaBase
}

func (f *fakeMoves) HasRow(_ context.Context, id string) (bool, error) { return f.rows[id], nil }
func (f *fakeMoves) CheckStopped(context.Context, string, string) error {
	if f.active {
		return models.MoveRefused(models.ReasonRunning, "the guest runs", nil)
	}
	return nil
}
func (f *fakeMoves) SetBase(_ context.Context, id, move string, b models.ReplicaBase) error {
	f.bases[id+"/"+move] = b
	return f.setErr
}

// The review's fix F10: once the target has accepted a copy, a move row
// that is gone (the move ended meanwhile) does not fail it; another error
// does.
func TestReplicationOutlivesItsMove(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name string
		err  error
		want models.TaskStatus
	}{
		{"row gone", database.ErrMoveConflict, models.TaskSucceeded},
		{"wrapped", fmt.Errorf("set base: %w", database.ErrMoveConflict), models.TaskSucceeded},
		{"another error", errors.New("disk I/O error"), models.TaskFailed},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, b := pair(t)
			a.svc.SetMoves(&fakeMoves{rows: map[string]bool{}, bases: map[string]models.ReplicaBase{}, setErr: c.err})
			if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
				t.Fatalf("full: %s", task.ErrorMessage)
			}
			rec, _ := b.record(guestA)
			task, err := a.svc.Replicate(ctx, who, models.ReplicateRequest{Kind: hostops.OwnerContainer, GuestID: guestA, Base: rec.Base,
				MoveID: "e1f2a3b4-0000-4000-8000-0000000000a1"})
			if err != nil {
				t.Fatal(err)
			}
			attach, err := waitAttach(a, task.ID)
			if err != nil {
				t.Fatal(err)
			}
			l := newLink()
			done := make(chan struct{})
			go func() { b.svc.Receive(ctx, l.b, who, guestA); close(done) }()
			go attach(l.a)
			<-done
			if got := a.wait(task.ID); got.Status != c.want {
				t.Fatalf("the accepted copy ended %s: %s", got.Status, got.ErrorMessage)
			}
		})
	}
}

// Amendment 10: the agent refuses a move's last copy of an active guest by
// itself, before it takes a snapshot, whatever the asking skep-api
// believes; the copy made while the guest runs is not affected.
func TestLastCopyNeedsAStoppedGuest(t *testing.T) {
	ctx := context.Background()
	a, b := pair(t)
	am := &fakeMoves{rows: map[string]bool{}, bases: map[string]models.ReplicaBase{}, active: true}
	a.svc.SetMoves(am)
	if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
		t.Fatalf("full: %s", task.ErrorMessage)
	}
	rec, _ := b.record(guestA)
	copyOf := func(extra string) tasks.Task {
		t.Helper()
		base, _ := json.Marshal(rec.Base)
		var req models.ReplicateRequest
		if err := json.Unmarshal([]byte(`{"kind":"container","guest_id":"`+guestA+`","move_id":"e1f2a3b4-0000-4000-8000-0000000000a1","base":`+
			string(base)+extra+`}`), &req); err != nil {
			t.Fatal(err)
		}
		task, err := a.svc.Replicate(ctx, who, req)
		if err != nil {
			t.Fatal(err)
		}
		return task
	}
	snaps := func() string {
		tree, err := a.svc.opts.Ops.Repl.ReplicationTree(ctx, pool, hostops.Owner{Kind: hostops.OwnerContainer, ID: guestA})
		if err != nil {
			t.Fatal(err)
		}
		return fmt.Sprint(tree.Snapshots)
	}
	before := snaps()
	task := copyOf(`,"last_copy":true`)
	if attach, err := waitAttachOrEnd(a, task.ID); err == nil {
		attach(nil)
		t.Fatal("the last copy of an active guest began: its snapshot is taken")
	}
	got := a.wait(task.ID)
	if got.Status != models.TaskFailed || got.ErrorCode != models.CodeMoveRefused || reason(got) != models.ReasonRunning {
		t.Fatalf("the last copy of an active guest: %s %s %s", got.Status, got.ErrorCode, reason(got))
	}
	if after := snaps(); after != before {
		t.Fatalf("the refused copy changed the snapshots:\n%s\n%s", before, after)
	}
	// The copy while it runs, then the last one of the stopped guest.
	for _, c := range []struct {
		extra  string
		active bool
	}{{"", true}, {`,"last_copy":true`, false}} {
		am.active = c.active
		rec, _ = b.record(guestA)
		task := copyOf(c.extra)
		attach, err := waitAttach(a, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		l := newLink()
		done := make(chan struct{})
		go func() { b.svc.Receive(ctx, l.b, who, guestA); close(done) }()
		go attach(l.a)
		<-done
		if got := a.wait(task.ID); got.Status != models.TaskSucceeded {
			t.Fatalf("copy %q, active %v: %s", c.extra, c.active, got.ErrorMessage)
		}
	}
	// An agent with no move rows cannot say that the guest is stopped.
	a.svc.SetMoves(nil)
	if got := a.wait(copyOf(`,"last_copy":true`).ID); reason(got) != models.ReasonRunning {
		t.Fatalf("without move rows: %s %s", got.Status, got.ErrorCode)
	}
}

// waitAttachOrEnd is waitAttach that gives up when the task has ended.
func waitAttachOrEnd(a *node, id string) (func(Conn), error) {
	for {
		attach, err := a.svc.AttachSend(id)
		if err == nil {
			return attach, nil
		}
		if t, gerr := a.svc.opts.Engine.Get(context.Background(), id); gerr != nil || t.Status.Terminal() {
			return nil, err
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// D15, D20: a copy that carries a move ID records its base in the move
// row; a receive and a discard of a guest with a move row are refused
// moving; the sweep leaves such a replica alone.
func TestReplicationAroundAMove(t *testing.T) {
	ctx := context.Background()
	a, b := pair(t)
	am := &fakeMoves{rows: map[string]bool{}, bases: map[string]models.ReplicaBase{}}
	bm := &fakeMoves{rows: map[string]bool{}, bases: map[string]models.ReplicaBase{}}
	a.svc.SetMoves(am)
	b.svc.SetMoves(bm)
	if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
		t.Fatalf("full: %s", task.ErrorMessage)
	}
	// A copy with a move ID.
	rec, _ := b.record(guestA)
	task, err := a.svc.Replicate(ctx, who, models.ReplicateRequest{Kind: hostops.OwnerContainer, GuestID: guestA, Base: rec.Base,
		MoveID: "e1f2a3b4-0000-4000-8000-0000000000a1"})
	if err != nil {
		t.Fatal(err)
	}
	attach, err := waitAttach(a, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	l := newLink()
	done := make(chan struct{})
	go func() { b.svc.Receive(ctx, l.b, who, guestA); close(done) }()
	go attach(l.a)
	<-done
	if got := a.wait(task.ID); got.Status != models.TaskSucceeded {
		t.Fatalf("move copy: %s", got.ErrorMessage)
	}
	rec, _ = b.record(guestA)
	if base := am.bases[guestA+"/e1f2a3b4-0000-4000-8000-0000000000a1"]; !base.Same(*rec.Base) {
		t.Fatalf("the move row's base %+v, the replica's %+v", base, rec.Base)
	}
	// B has a move row (an activation): receive refused, discard refused.
	bm.rows[guestA] = true
	if got := replicate(t, a, b, guestA, newLink()); got.Status == models.TaskSucceeded || reason(got) != models.ReasonMoving {
		t.Fatalf("a receive while moving: %s %s %s", got.Status, reason(got), got.ErrorMessage)
	}
	dt, err := b.svc.Discard(ctx, who, guestA)
	if err == nil {
		dt = b.wait(dt.ID)
		if dt.Status == models.TaskSucceeded || reason(dt) != models.ReasonMoving {
			t.Fatalf("a discard while moving: %s %s", dt.Status, reason(dt))
		}
	}
	// The sweep leaves the replica, even one it would otherwise replace.
	b.zfs.mu.Lock()
	b.zfs.ds[replicaTop(guestA)+".next"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
	b.zfs.mu.Unlock()
	callsBefore := len(b.zfs.calls)
	if err := b.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	b.zfs.mu.Lock()
	after := b.zfs.calls[callsBefore:]
	b.zfs.mu.Unlock()
	for _, c := range after {
		if !strings.HasPrefix(c, "list") {
			t.Errorf("the sweep changed a moving guest's replica: %s", c)
		}
	}
	if _, ok := b.record(guestA); !ok {
		t.Fatal("the record went")
	}
}

func waitAttach(a *node, id string) (func(Conn), error) {
	var err error
	for range 5000 {
		var attach func(Conn)
		if attach, err = a.svc.AttachSend(id); err == nil {
			return attach, nil
		}
		time.Sleep(2 * time.Millisecond)
	}
	return nil, err
}

// D28: an agent that holds the guest, or a move row of it, and no replica
// record answers converting; one with neither answers not found.
func TestReplicaReadConverting(t *testing.T) {
	ctx := context.Background()
	a, b := pair(t)
	r, err := a.svc.Replica(ctx, guestA)
	if err != nil || r.State != models.ReplicaConverting {
		t.Fatalf("the owner: %+v %v", r, err)
	}
	if _, err := b.svc.Replica(ctx, guestA); !errors.Is(err, models.ErrNotFound) {
		t.Fatalf("no record, no guest: %v", err)
	}
	b.svc.SetMoves(&fakeMoves{rows: map[string]bool{guestA: true}})
	if r, err := b.svc.Replica(ctx, guestA); err != nil || r.State != models.ReplicaConverting {
		t.Fatalf("a move row: %+v %v", r, err)
	}
}
