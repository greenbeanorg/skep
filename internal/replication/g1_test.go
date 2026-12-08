package replication

import (
	"context"
	"slices"
	"testing"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Review fix G1: a replica dataset that holds anything newer than its base
// is rolled back to it, never cleared by destroying the newer snapshot.

// vmAtBase is a VM replica of two datasets (its top and disk0) at base n.
func vmAtBase(top string, n string) []string {
	return []string{top, top + "/disk0", top + "/disk0@skep-repl-" + n + " held", top + "@skep-repl-" + n + " held"}
}

// V1: an increment whose first dataset is received and whose second is
// cut; the next increment is accepted.
func TestCutIncrementOfTwoDatasets(t *testing.T) {
	a, b := newNode(t, "langrishe"), newNode(t, "star")
	addVM(a, 1)
	top := "tank/skep/replica/" + vmC
	if task := replicate(t, a, b, vmC, newLink()); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	l := newLink()
	l.cut = 4 << 20 // after the top's 3 MiB, inside disk0
	if task := replicate(t, a, b, vmC, l); reason(task) != models.ReasonStreamEnded {
		t.Fatalf("cut: %v", task.ErrorDetails)
	}
	if got := b.zfs.names(top); !slices.Equal(got, vmAtBase(top, "1")) {
		t.Fatalf("after the cut, replica = %v", got)
	}
	task := replicate(t, a, b, vmC, newLink())
	if task.Status != models.TaskSucceeded {
		t.Fatalf("next increment: %s %v", task.ErrorMessage, task.ErrorDetails)
	}
	if res := result(t, task.Result); res.Mode != ModeIncrement || res.Base.Snapshot != "skep-repl-2" {
		t.Fatalf("next increment: %+v", res)
	}
	if !slices.Contains(b.zfs.calls, "rollback ") {
		t.Fatalf("the top was not rolled back: %v", b.zfs.calls)
	}
	if got := b.zfs.names(top); !slices.Equal(got, vmAtBase(top, "2")) {
		t.Fatalf("replica = %v", got)
	}
}

// V1: the same state found at the agent's start (the clearing after the
// cut failed): the sweep rolls the top back, and the next increment is
// accepted.
func TestSweepRollsBackACutIncrement(t *testing.T) {
	a, b := newNode(t, "langrishe"), newNode(t, "star")
	addVM(a, 1)
	top := "tank/skep/replica/" + vmC
	if task := replicate(t, a, b, vmC, newLink()); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	b.zfs.onReceive = func(slot hostops.ReplicaSlot, _, rel string) {
		if slot == hostops.ReplicaMain && rel == "" {
			b.zfs.fail["hold-replica"] = true // the clearing after the cut stops at once
			b.zfs.onReceive = nil
		}
	}
	l := newLink()
	l.cut = 4 << 20
	if task := replicate(t, a, b, vmC, l); reason(task) != models.ReasonStreamEnded {
		t.Fatalf("cut: %v", task.ErrorDetails)
	}
	left := []string{top, top + "/disk0", top + "/disk0@skep-repl-1 held", top + "@skep-repl-1 held", top + "@skep-repl-2"}
	if got := b.zfs.names(top); !slices.Equal(got, left) {
		t.Fatalf("after the cut, replica = %v", got)
	}
	b.restart()
	b.zfs.calls = nil
	if err := b.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := b.zfs.names(top); !slices.Equal(got, vmAtBase(top, "1")) || !slices.Contains(b.zfs.calls, "rollback ") ||
		slices.Contains(b.zfs.calls, "drop-replica 2") {
		t.Fatalf("after the sweep, replica = %v; calls %v", got, b.zfs.calls)
	}
	task := replicate(t, a, b, vmC, newLink())
	if task.Status != models.TaskSucceeded || result(t, task.Result).Mode != ModeIncrement {
		t.Fatalf("next increment: %s %v", task.ErrorMessage, task.ErrorDetails)
	}
}

// V1: a replication snapshot older than the base is still released and
// destroyed, and nothing is rolled back.
func TestSweepDropsAnOlderSnapshot(t *testing.T) {
	a, b := pair(t)
	top := replicaTop(guestA)
	for range 2 {
		if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
			t.Fatal(task.ErrorMessage)
		}
	}
	b.zfs.mu.Lock()
	b.zfs.ds[top].snaps = append(b.zfs.ds[top].snaps, &fakeSnap{short: "skep-repl-1", guid: "41", txg: 1, refs: 1})
	b.zfs.mu.Unlock()
	b.restart()
	b.zfs.calls = nil
	if err := b.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := b.zfs.names(top); !slices.Equal(got, []string{top, top + "@skep-repl-2 held"}) ||
		!slices.Contains(b.zfs.calls, "drop-replica 1") || slices.ContainsFunc(b.zfs.calls, func(c string) bool { return len(c) >= 8 && c[:8] == "rollback" }) {
		t.Fatalf("replica = %v; calls %v", got, b.zfs.calls)
	}
}
