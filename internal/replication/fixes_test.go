package replication

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The review fixes of amendment 2 (F1 to F5).

// breakChain drops the owner's base, so that the next run is a full copy
// over the ready replica.
func breakChain(n *node, top string, base int64) {
	n.zfs.mu.Lock()
	n.zfs.drop(top, base)
	n.zfs.mu.Unlock()
}

// V1, F1 (a): a dataset the header does not name, found after a dataset of
// a full copy, refuses it with receive_failed; <G>.next is destroyed, a
// first copy leaves no record, and an old ready replica is untouched.
func TestFullCopyWithAStrayIsRefused(t *testing.T) {
	for _, over := range []bool{false, true} {
		a, b := pair(t)
		top := replicaTop(guestA)
		if over {
			if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
				t.Fatal(task.ErrorMessage)
			}
			breakChain(a, ownerTop(guestA), 1)
		}
		before := b.zfs.names(top)
		b.zfs.onReceive = func(slot hostops.ReplicaSlot, tp, _ string) {
			if slot == hostops.ReplicaNext {
				b.zfs.ds[tp+"/kid"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
			}
		}
		task := replicate(t, a, b, guestA, newLink())
		if task.ErrorCode != models.CodeReplicationRefused || reason(task) != models.ReasonReceiveFailed ||
			!strings.Contains(task.ErrorMessage, top+".next/kid") {
			t.Fatalf("over=%v: %s %s %v", over, task.ErrorCode, task.ErrorMessage, task.ErrorDetails)
		}
		if got := b.zfs.names(top); !slices.Equal(got, before) {
			t.Fatalf("over=%v: replica = %v, want %v", over, got, before)
		}
		rec, ok := b.record(guestA)
		if ok != over || (over && (rec.State != models.ReplicaReady || rec.Base.Snapshot != "skep-repl-1")) {
			t.Fatalf("over=%v: record %v %+v", over, ok, rec)
		}
	}
}

// V1, F1 (a, c): the same after a dataset of an increment: refused, the
// dataset destroyed, <G> back at its base and ready, the next increment
// accepted. A name that looks like a disk is no exception.
func TestIncrementWithAStrayIsRefused(t *testing.T) {
	for _, stray := range []struct{ rel, typ string }{{"kid", "filesystem"}, {"disk7", "volume"}} {
		a, b := pair(t)
		top := replicaTop(guestA)
		if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
			t.Fatal(task.ErrorMessage)
		}
		b.zfs.onReceive = func(slot hostops.ReplicaSlot, tp, _ string) {
			if slot == hostops.ReplicaMain {
				b.zfs.ds[tp+"/"+stray.rel] = &fakeDS{typ: stray.typ, replicaOf: guestA}
				b.zfs.ds[tp+"/"+stray.rel+"/sub"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
				b.zfs.onReceive = nil
			}
		}
		task := replicate(t, a, b, guestA, newLink())
		if task.ErrorCode != models.CodeReplicationRefused || reason(task) != models.ReasonReceiveFailed ||
			!strings.Contains(task.ErrorMessage, top+"/"+stray.rel) {
			t.Fatalf("%s: %s %s %v", stray.rel, task.ErrorCode, task.ErrorMessage, task.ErrorDetails)
		}
		if got := b.zfs.names(top); !slices.Equal(got, []string{top, top + "@skep-repl-1 held"}) {
			t.Fatalf("%s: replica after the refusal = %v", stray.rel, got)
		}
		if !slices.Contains(b.zfs.calls, "destroy-descendant "+stray.rel) {
			t.Fatalf("%s: calls %v", stray.rel, b.zfs.calls)
		}
		if rec, _ := b.record(guestA); rec.State != models.ReplicaReady || rec.Base.Snapshot != "skep-repl-1" {
			t.Fatalf("%s: record %+v", stray.rel, rec)
		}
		task = replicate(t, a, b, guestA, newLink())
		if res := result(t, task.Result); task.Status != models.TaskSucceeded || res.Mode != ModeIncrement {
			t.Fatalf("%s: next increment: %s %+v", stray.rel, task.ErrorMessage, res)
		}
	}
}

// V1, F1 (a): a dataset of the wrong type under the right name refuses
// the copy.
func TestWrongTypeUnderTheRightName(t *testing.T) {
	a, b := newNode(t, "langrishe"), newNode(t, "star")
	addVM(a, 1)
	b.zfs.onReceive = func(slot hostops.ReplicaSlot, tp, rel string) {
		if rel == "disk0" {
			b.zfs.ds[tp+"/disk0"].typ = "filesystem"
		}
	}
	task := replicate(t, a, b, vmC, newLink())
	if reason(task) != models.ReasonReceiveFailed || !strings.Contains(task.ErrorMessage, "is a filesystem, not a volume") {
		t.Fatalf("%s %v", task.ErrorMessage, task.ErrorDetails)
	}
	if got := b.zfs.names("tank/skep/replica/"); len(got) > 1 {
		t.Fatalf("target = %v", got)
	}
	if _, ok := b.record(vmC); ok {
		t.Fatal("record left")
	}
}

// V1, F1 (b, c, d): the sweep and the discard succeed on slots with
// descendants of any name; the sweep keeps <G> and its base and sets the
// parent's mountpoint; a top whose skep:replica_of names another guest is
// refused by the discard.
func TestSweepAndDiscardWithStrays(t *testing.T) {
	ctx := context.Background()
	a, b := pair(t)
	top := replicaTop(guestA)
	if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	b.zfs.mu.Lock()
	b.zfs.ds[top+"/kid"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
	b.zfs.ds[top+"/kid/x"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
	b.zfs.ds[top+".next"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
	b.zfs.ds[top+".next/../x"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
	b.zfs.parentMount = "/skep/replica"
	b.zfs.mu.Unlock()
	b.restart()
	if err := b.svc.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if got := b.zfs.names(top); !slices.Equal(got, []string{top, top + "@skep-repl-1 held"}) {
		t.Fatalf("after the sweep = %v", got)
	}
	if b.zfs.parentMount != "none" || !slices.Contains(b.zfs.calls, "protect-parent") {
		t.Fatalf("parent mountpoint %q", b.zfs.parentMount)
	}
	if rec, _ := b.record(guestA); rec.State != models.ReplicaReady {
		t.Fatalf("record %+v", rec)
	}

	// A slot whose top names another guest is refused by the sweep.
	b.zfs.mu.Lock()
	b.zfs.ds[top+".next"] = &fakeDS{typ: "filesystem", replicaOf: guestB}
	b.zfs.mu.Unlock()
	if err := b.svc.sweep(ctx, guestA); err == nil || !slices.Contains(b.zfs.names(top), top+".next") {
		t.Fatalf("sweep of another guest's slot: %v", err)
	}
	b.zfs.mu.Lock()
	delete(b.zfs.ds, top+".next")
	b.zfs.ds[top+"/disk3"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
	b.zfs.ds[top+".old"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
	b.zfs.ds[top+".old/odd name"] = &fakeDS{typ: "volume", replicaOf: "someone"}
	b.zfs.ds[top].replicaOf = guestB
	b.zfs.mu.Unlock()
	task, err := b.svc.Discard(ctx, who, guestA)
	if err != nil {
		t.Fatal(err)
	}
	if task = b.wait(task.ID); task.Status != models.TaskFailed || !slices.Contains(b.zfs.names(top), top) {
		t.Fatalf("another guest's top: %s %s", task.Status, task.ErrorMessage)
	}
	b.zfs.mu.Lock()
	b.zfs.ds[top].replicaOf = guestA
	b.zfs.mu.Unlock()
	if task, err = b.svc.Discard(ctx, who, guestA); err != nil {
		t.Fatal(err)
	}
	if task = b.wait(task.ID); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	if got := b.zfs.names("tank/skep/replica/"); len(got) != 0 {
		t.Fatalf("after the discard = %v", got)
	}
	if _, ok := b.record(guestA); ok {
		t.Fatal("record left")
	}
}

// V2, F2: the sender waits five minutes for the verdict; its other reads
// keep IdleTimeout.
func TestSenderWaitsForTheVerdict(t *testing.T) {
	a, b := pair(t)
	l := newLink()
	if task := replicate(t, a, b, guestA, l); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if n := len(l.waits); n < 2 || l.waits[n-1] <= IdleTimeout || l.waits[n-1] > VerdictTimeout || l.waits[0] > IdleTimeout {
		t.Fatalf("waits = %v", l.waits)
	}
}

// V2, F3: a disk added, or a removal under way (the row gone, the zvol
// not yet), while the snapshot is taken fails the run with guest_changed
// before the stream; the new snapshot is destroyed, and the next run after
// the change is consistent.
func TestGuestChangedDuringSnapshot(t *testing.T) {
	for _, add := range []bool{true, false} {
		a, b := newNode(t, "langrishe"), newNode(t, "star")
		addVM(a, 2)
		owner := "tank/skep/vm/" + vmC
		a.zfs.onSnapshot = func() {
			vm := a.guests.vms[vmC]
			a.zfs.mu.Lock()
			if add {
				vm.Disks = append(vm.Disks, models.VMDisk{Slot: 2, Pool: pool, PoolType: "zfs"})
				a.zfs.ds[owner+"/disk2"] = &fakeDS{typ: "volume"}
			} else {
				vm.Disks = slices.DeleteFunc(vm.Disks, func(d models.VMDisk) bool { return d.Slot == 1 })
			}
			a.zfs.mu.Unlock()
			a.guests.vms[vmC] = vm
			a.zfs.onSnapshot = nil
		}
		task := replicate0(t, a, b, hostops.OwnerVM, vmC)
		if task.ErrorCode != models.CodeReplicationFailed || reason(task) != models.ReasonGuestChanged {
			t.Fatalf("add=%v: %s %s %v", add, task.ErrorCode, task.ErrorMessage, task.ErrorDetails)
		}
		if slices.ContainsFunc(a.zfs.names(owner), func(n string) bool { return strings.Contains(n, "@skep-repl-") }) {
			t.Fatalf("add=%v: owner kept the snapshot: %v", add, a.zfs.names(owner))
		}
		if !add {
			a.zfs.mu.Lock()
			delete(a.zfs.ds, owner+"/disk1") // the removal finishes
			a.zfs.mu.Unlock()
		}
		task = replicate(t, a, b, vmC, newLink())
		if rec, _ := b.record(vmC); task.Status != models.TaskSucceeded || len(rec.Base.GUIDs) != map[bool]int{true: 4, false: 2}[add] {
			t.Fatalf("add=%v: next run: %s %+v", add, task.ErrorMessage, rec.Base)
		}
	}
}

// recAudit keeps the entries it writes.
type recAudit struct {
	audit.Writer
	mu      sync.Mutex
	entries []audit.Entry
}

func (r *recAudit) Write(ctx context.Context, e audit.Entry) error {
	r.mu.Lock()
	r.entries = append(r.entries, e)
	r.mu.Unlock()
	return r.Writer.Write(ctx, e)
}

// V2, F4: an old copy that cannot be destroyed after "accepted" was sent
// leaves the receive audited as a success with its bytes; the sweep
// destroys the old copy later.
func TestAcceptedCopyIsAuditedAsAccepted(t *testing.T) {
	a, b := pair(t)
	top := replicaTop(guestA)
	if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	breakChain(a, ownerTop(guestA), 1)
	rec := &recAudit{Writer: b.opts.Audit}
	b.opts.Audit = rec
	b.restart()
	b.zfs.fail["destroy .old"] = true
	if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	rec.mu.Lock()
	last := rec.entries[len(rec.entries)-1]
	rec.mu.Unlock()
	if last.Action != "replica.receive" || last.Phase != audit.Finished || last.Outcome != audit.Success ||
		last.Details["bytes"].(int64) <= 0 || last.Details["reason"] != nil {
		t.Fatalf("end entry = %+v", last)
	}
	if !slices.Contains(b.zfs.names(top), top+".old") {
		t.Fatalf("expected the old copy left: %v", b.zfs.names(top))
	}
	if err := b.svc.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := b.zfs.names(top); !slices.Equal(got, []string{top, top + "@skep-repl-2 held"}) {
		t.Fatalf("after the sweep = %v", got)
	}
}

// V2, F5: a VM with disks in two ZFS pools, or with none, gets its own
// reason, before any change.
func TestVMPoolsRefusals(t *testing.T) {
	a, b := pair(t)
	a.guests.vms[vmC] = models.VM{ID: vmC, Disks: []models.VMDisk{{Slot: 0, Pool: "tank", PoolType: "zfs"}, {Slot: 1, Pool: "tank2", PoolType: "zfs"}}}
	task := replicate0(t, a, b, hostops.OwnerVM, vmC)
	if reason(task) != models.ReasonSeveralPools || !strings.Contains(task.ErrorMessage, "(tank, tank2)") {
		t.Fatalf("two pools: %s %v", task.ErrorMessage, task.ErrorDetails)
	}
	a.guests.vms[vmC] = models.VM{ID: vmC, Disks: []models.VMDisk{{Slot: 3, Media: "install.iso"}}}
	task = replicate0(t, a, b, hostops.OwnerVM, vmC)
	if reason(task) != models.ReasonNoZFSDisk || task.ErrorMessage != "the VM has no disk in a ZFS pool" {
		t.Fatalf("no ZFS disk: %s %v", task.ErrorMessage, task.ErrorDetails)
	}
	if len(a.zfs.calls) != 0 {
		t.Fatalf("calls = %v", a.zfs.calls)
	}
}
