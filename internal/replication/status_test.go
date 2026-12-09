package replication

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// replicateWith is replicate with the base the owner is told given.
func replicateWith(t *testing.T, a, b *node, id string, base *models.ReplicaBase) models.ReplicateResult {
	t.Helper()
	ctx := context.Background()
	task, err := a.svc.Replicate(ctx, who, models.ReplicateRequest{Kind: hostops.OwnerContainer, GuestID: id, Base: base})
	if err != nil {
		t.Fatal(err)
	}
	var attach func(Conn)
	for attach == nil {
		attach, _ = a.svc.AttachSend(task.ID)
	}
	l := newLink()
	recv := make(chan struct{})
	go func() { b.svc.Receive(ctx, l.b, who, id); close(recv) }()
	go attach(l.a)
	<-recv
	done := a.wait(task.ID)
	if done.Status != models.TaskSucceeded {
		t.Fatalf("replicate: %s %s", done.Status, done.ErrorMessage)
	}
	return result(t, done.Result)
}

// status reads the status and checks that the read changed no dataset,
// snapshot or hold on the owner.
func status(t *testing.T, a *node, id string, base *models.ReplicaBase) models.ReplicationStatus {
	t.Helper()
	before := a.zfs.names("")
	st, err := a.svc.Status(context.Background(), models.ReplicateRequest{Kind: hostops.OwnerContainer, GuestID: id, Base: base})
	if err != nil {
		t.Fatal(err)
	}
	if after := a.zfs.names(""); !slices.Equal(before, after) {
		t.Fatalf("the status read changed the listing:\n%v\n%v", before, after)
	}
	return st
}

// V6 (step 9a-2c, D1): next_mode is what guest.replicate then does, for no
// base, an equal base, a base whose snapshot a rollback destroyed and a
// base with another GUID; the read changes nothing; the runs are read
// from the task store.
func TestStatusNextModeIsWhatReplicateDoes(t *testing.T) {
	a, b := pair(t)
	ctx := context.Background()
	if _, err := a.svc.Status(ctx, models.ReplicateRequest{Kind: hostops.OwnerContainer, GuestID: guestB}); !errors.Is(err, models.ErrNotFound) {
		t.Fatalf("a guest not held: %v", err)
	}
	baseOfB := func() *models.ReplicaBase {
		r, ok := b.record(guestA)
		if !ok {
			t.Fatal("no replica")
		}
		return r.Base
	}
	// No base.
	st := status(t, a, guestA, nil)
	if st.NextMode != ModeFull || len(st.Snapshots) != 0 || st.Last != nil || st.LastAccepted != nil {
		t.Fatalf("before any run: %+v", st)
	}
	if r := replicateWith(t, a, b, guestA, nil); r.Mode != st.NextMode {
		t.Fatalf("no base: status %s, run %s", st.NextMode, r.Mode)
	}
	// An equal base.
	base := baseOfB()
	st = status(t, a, guestA, base)
	if st.NextMode != ModeIncrement || !slices.Equal(st.Snapshots, []string{"skep-repl-1"}) {
		t.Fatalf("equal base: %+v", st)
	}
	if st.LastAccepted == nil || st.LastAccepted.Mode != ModeFull || st.LastAccepted.Base != "skep-repl-1" || st.Last.Status != models.TaskSucceeded {
		t.Fatalf("runs after the first copy: %+v %+v", st.Last, st.LastAccepted)
	}
	if r := replicateWith(t, a, b, guestA, base); r.Mode != st.NextMode {
		t.Fatalf("equal base: status %s, run %s", st.NextMode, r.Mode)
	}
	// A base with another GUID.
	base = baseOfB()
	other := &models.ReplicaBase{Snapshot: base.Snapshot, GUIDs: map[string]string{}}
	for k := range base.GUIDs {
		other.GUIDs[k] = "999"
	}
	st = status(t, a, guestA, other)
	if st.NextMode != ModeFull {
		t.Fatalf("another GUID: %+v", st)
	}
	if r := replicateWith(t, a, b, guestA, other); r.Mode != st.NextMode {
		t.Fatalf("another GUID: status %s, run %s", st.NextMode, r.Mode)
	}
	// A rollback destroyed the base's snapshot on the owner.
	base = baseOfB()
	n, _ := hostops.ParseReplicationName(base.Snapshot)
	if err := a.zfs.DropReplication(ctx, pool, hostops.Owner{Kind: hostops.OwnerContainer, ID: guestA}, n); err != nil {
		t.Fatal(err)
	}
	st = status(t, a, guestA, base)
	if st.NextMode != ModeFull || len(st.Snapshots) != 0 {
		t.Fatalf("after the rollback: %+v", st)
	}
	if r := replicateWith(t, a, b, guestA, base); r.Mode != st.NextMode {
		t.Fatalf("after the rollback: status %s, run %s", st.NextMode, r.Mode)
	}
	if st := status(t, a, guestA, nil); st.FailuresInARow != 0 || st.RunningTaskID != "" || st.LastAccepted.Mode != ModeFull {
		t.Fatalf("at the end: %+v", st)
	}
}

// D1: a failed run counts until the next accepted one; a cancelled one is
// not a failure.
func TestStatusCountsFailures(t *testing.T) {
	a, b := pair(t)
	replicateWith(t, a, b, guestA, nil)
	l := newLink()
	l.cut = 1
	if task := replicate(t, a, b, guestA, l); task.Status != models.TaskFailed {
		t.Fatalf("cut run: %s", task.Status)
	}
	st := status(t, a, guestA, nil)
	if st.FailuresInARow != 1 || st.Last == nil || st.Last.Status != models.TaskFailed || st.Last.Reason != models.ReasonStreamEnded ||
		st.Last.ErrorCode != models.CodeReplicationFailed || st.LastAccepted == nil {
		t.Fatalf("after one failure: %+v last %+v", st, st.Last)
	}
	// A run cancelled before its stream: not a failure.
	task, err := a.svc.Replicate(context.Background(), who, models.ReplicateRequest{Kind: hostops.OwnerContainer, GuestID: guestA})
	if err != nil {
		t.Fatal(err)
	}
	// Read without status's listing check: the run takes its snapshot
	// at the same time.
	if st, err := a.svc.Status(context.Background(), models.ReplicateRequest{Kind: hostops.OwnerContainer, GuestID: guestA}); err != nil || st.RunningTaskID != task.ID {
		t.Fatalf("running: %+v %v", st, err)
	}
	for registered := false; !registered; {
		a.svc.mu.Lock()
		registered = a.svc.sends[guestA] != nil
		a.svc.mu.Unlock()
	}
	if _, err := a.svc.EndReplication(context.Background(), guestA, who.Actor); err != nil {
		t.Fatal(err)
	}
	if done := a.wait(task.ID); done.Status != models.TaskCancelled {
		t.Fatalf("cancelled run: %s", done.Status)
	}
	if st := status(t, a, guestA, nil); st.FailuresInARow != 1 || st.Last.Status != models.TaskCancelled {
		t.Fatalf("after the cancel: %+v", st)
	}
}
