package replication

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// TestCrashTable: one case per row of the table in sweep.go. A crash is a
// failure injected at the step after the row's point, then a new service
// on the same database and ZFS (the agent restarted) and its start sweep.
func TestCrashTable(t *testing.T) {
	ctx := context.Background()
	top := replicaTop(guestA)
	ready2 := []string{top, top + "@skep-repl-2 held"}

	t.Run("receiving a first copy", func(t *testing.T) {
		_, b := pair(t)
		_ = b.store.PutReplica(ctx, database.ReplicaRecord{GuestID: guestA, Kind: "container", State: models.ReplicaReceiving})
		b.zfs.ds[top+".next"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
		b.restart()
		if err := b.svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if _, ok := b.record(guestA); ok || len(b.zfs.names(top)) != 0 {
			t.Fatalf("left: %v", b.zfs.names(top))
		}
	})

	t.Run("receiving over a ready replica", func(t *testing.T) {
		a, b := pair(t)
		replicate(t, a, b, guestA, newLink())
		b.zfs.ds[top+".next"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
		b.restart()
		if err := b.svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if rec, _ := b.record(guestA); rec.State != models.ReplicaReady || rec.Base.Snapshot != "skep-repl-1" {
			t.Fatalf("record = %+v", rec)
		}
		if got := b.zfs.names(top); !slices.Equal(got, []string{top, top + "@skep-repl-1 held"}) {
			t.Fatalf("left: %v", got)
		}
	})

	// The replacing rows: a ready copy of skep-repl-1, the owner's chain
	// broken by hand (case H), so the next run is a full copy into .next;
	// a failure at the step named stops it there.
	// The receive's own sweep holds the old base first, so R4's hold is
	// the second call.
	for _, row := range []struct {
		name, fail string
		at         int
	}{
		{"after R1", "rename >" + string(hostops.ReplicaOld), 1},
		{"after R2", "rename " + string(hostops.ReplicaNext) + ">", 1},
		{"after R3", "hold-replica", 2},
		{"after R4", "destroy " + string(hostops.ReplicaOld), 1},
	} {
		t.Run(row.name, func(t *testing.T) {
			a, b := pair(t)
			replicate(t, a, b, guestA, newLink())
			a.zfs.drop(ownerTop(guestA), 1)
			b.zfs.failAt[row.fail] = row.at
			task := replicate(t, a, b, guestA, newLink())
			rec, _ := b.record(guestA)
			if row.name == "after R4" {
				// The verdict went out after R4: the sender succeeded.
				if task.Status != models.TaskSucceeded || rec.State != models.ReplicaReady || rec.Base.Snapshot != "skep-repl-2" {
					t.Fatalf("%s: task %s, record %+v", row.name, task.Status, rec)
				}
			} else {
				if task.Status != models.TaskFailed || reason(task) != models.ReasonOutcomeKnown {
					t.Fatalf("%s: task %s %v", row.name, task.Status, task.ErrorDetails)
				}
				// Until R4 the record still describes the old copy.
				if rec.State != models.ReplicaReplacing || rec.Base.Snapshot != "skep-repl-1" || rec.Pending.Base.Snapshot != "skep-repl-2" {
					t.Fatalf("%s: record %+v", row.name, rec)
				}
			}
			b.restart()
			if err := b.svc.Sweep(ctx); err != nil {
				t.Fatal(err)
			}
			if rec, _ := b.record(guestA); rec.State != models.ReplicaReady || rec.Base.Snapshot != "skep-repl-2" || rec.Pending != nil {
				t.Fatalf("after the sweep: %+v", rec)
			}
			if got := b.zfs.names(top); !slices.Equal(got, ready2) {
				t.Fatalf("after the sweep: %v", got)
			}
			// And the chain goes on from the new copy.
			task = replicate(t, a, b, guestA, newLink())
			if res := result(t, task.Result); task.Status != models.TaskSucceeded || res.Mode != ModeIncrement {
				t.Fatalf("next run: %s %+v", task.ErrorMessage, res)
			}
		})
	}

	t.Run("after R5", func(t *testing.T) {
		a, b := pair(t)
		replicate(t, a, b, guestA, newLink())
		a.zfs.drop(ownerTop(guestA), 1)
		replicate(t, a, b, guestA, newLink())
		b.restart()
		calls := len(b.zfs.calls)
		if err := b.svc.Sweep(ctx); err != nil {
			t.Fatal(err)
		}
		if got := b.zfs.names(top); !slices.Equal(got, ready2) || len(b.zfs.calls) != calls+1 {
			t.Fatalf("left %v, calls %v", got, b.zfs.calls[calls:])
		}
	})
}

func addVM(n *node, disks int) {
	vm := models.VM{ID: vmC, Name: "v1", NICs: []models.VMNIC{{Slot: 0, MACAddress: "58:9c:fc:00:00:0c", Bridge: "bridge0"}}}
	var rels []string
	for i := range disks {
		vm.Disks = append(vm.Disks, models.VMDisk{Slot: i, Pool: pool, PoolType: "zfs"})
		rels = append(rels, "disk"+string(rune('0'+i)))
	}
	vm.Disks = append(vm.Disks, models.VMDisk{Slot: 3, Media: "install.iso", ReadOnly: true})
	n.guests.vms[vmC] = vm
	n.zfs.addGuest(pool, hostops.Owner{Kind: hostops.OwnerVM, ID: vmC}, rels...)
	n.store.owned[vmC] = true
}

// A VM: its top and its disks, parents first; a hand snapshot on a
// replica disk is rolled back before the increment (D14); an increment
// cut after the top dataset is cleared at once: the replica is back at its
// base (review fix F1 c), and the next increment is accepted.
func TestVMReplication(t *testing.T) {
	ctx := context.Background()
	a, b := newNode(t, "langrishe"), newNode(t, "star")
	addVM(a, 2)
	top := "tank/skep/replica/" + vmC
	task := replicate(t, a, b, vmC, newLink())
	if task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	rec, _ := b.record(vmC)
	d, _ := parseDefinition(rec.Definition)
	if rec.Kind != "vm" || len(rec.Base.GUIDs) != 3 || !slices.Equal(d.Media, []string{"install.iso"}) || !slices.Equal(d.Bridges, []string{"bridge0"}) {
		t.Fatalf("record %+v, definition %+v", rec, d)
	}
	if v, _ := b.svc.Replica(ctx, vmC); !slices.Equal(v.MissingBridges, []string{}) {
		t.Fatalf("missing bridges = %v", v.MissingBridges)
	}
	b.zfs.mu.Lock()
	b.zfs.ds[top+"/disk0"].snaps = append(b.zfs.ds[top+"/disk0"].snaps, &fakeSnap{short: "hand", guid: "42", txg: 9999})
	b.zfs.mu.Unlock()
	task = replicate(t, a, b, vmC, newLink())
	if task.Status != models.TaskSucceeded || !slices.Contains(b.zfs.calls, "rollback disk0") {
		t.Fatalf("%s; calls %v", task.ErrorMessage, b.zfs.calls)
	}
	for _, n := range b.zfs.names(top) {
		if n == top+"/disk0@hand" {
			t.Fatal("the hand snapshot survived")
		}
	}
	l := newLink()
	l.cut = 4 << 20 // after the top's 3 MiB, inside disk0
	task = replicate(t, a, b, vmC, l)
	if reason(task) != models.ReasonStreamEnded {
		t.Fatalf("cut: %v", task.ErrorDetails)
	}
	atBase := []string{top, top + "/disk0", top + "/disk0@skep-repl-2 held", top + "/disk1", top + "/disk1@skep-repl-2 held", top + "@skep-repl-2 held"}
	if got := b.zfs.names(top); !slices.Equal(got, atBase) {
		t.Fatalf("after the cut, replica = %v", got)
	}
	task = replicate(t, a, b, vmC, newLink())
	if res := result(t, task.Result); task.Status != models.TaskSucceeded || res.Base.Snapshot != "skep-repl-3" {
		t.Fatalf("after the cut: %s %+v", task.ErrorMessage, res)
	}
	want := []string{top, top + "/disk0", top + "/disk0@skep-repl-3 held", top + "/disk1", top + "/disk1@skep-repl-3 held", top + "@skep-repl-3 held"}
	if got := b.zfs.names(top); !slices.Equal(got, want) {
		t.Fatalf("replica = %v", got)
	}
}

// D16: discard ends an open receive, destroys every slot, deletes the
// record; refused while a guest row with the ID exists.
func TestDiscard(t *testing.T) {
	a, b := pair(t)
	replicate(t, a, b, guestA, newLink())
	b.zfs.ds[replicaTop(guestA)+".old"] = &fakeDS{typ: "filesystem", replicaOf: guestA}
	b.store.owned[guestA] = true
	task, err := b.svc.Discard(context.Background(), who, guestA)
	if err != nil {
		t.Fatal(err)
	}
	if task = b.wait(task.ID); reason(task) != models.ReasonIsOwner {
		t.Fatalf("owner: %s %v", task.Status, task.ErrorDetails)
	}
	b.store.owned[guestA] = false
	// An open receive is ended first.
	ended := make(chan struct{})
	b.svc.receives[guestA] = &receiveSession{cancel: func() {
		b.svc.mu.Lock()
		s := b.svc.receives[guestA]
		delete(b.svc.receives, guestA)
		b.svc.mu.Unlock()
		close(s.done)
		close(ended)
	}, done: make(chan struct{})}
	task, _ = b.svc.Discard(context.Background(), who, guestA)
	if task = b.wait(task.ID); task.Status != models.TaskSucceeded {
		t.Fatalf("%s %s", task.ErrorCode, task.ErrorMessage)
	}
	<-ended
	if got := b.zfs.names("tank/skep/replica/"); len(got) != 0 {
		t.Fatalf("left %v", got)
	}
	if _, ok := b.record(guestA); ok {
		t.Fatal("record left")
	}
}

// D10: at most two replications; a third is refused at once with busy.
// EndReplication cancels a running one (here waiting for its stream),
// which destroys its snapshot, and none starts until released.
func TestLimitsAndGuard(t *testing.T) {
	ctx := context.Background()
	a, _ := pair(t)
	a.addJail(guestB, "58:9c:fc:00:00:02")
	third := "11111111-2222-4333-8444-555555555555"
	a.addJail(third, "58:9c:fc:00:00:03")
	t1, err := a.svc.Replicate(ctx, who, models.ReplicateRequest{Kind: "container", GuestID: guestA})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.svc.Replicate(ctx, who, models.ReplicateRequest{Kind: "container", GuestID: guestB}); err != nil {
		t.Fatal(err)
	}
	_, err = a.svc.Replicate(ctx, who, models.ReplicateRequest{Kind: "container", GuestID: third})
	var me *models.Error
	if !errors.As(err, &me) || me.Code != models.CodeReplicationRefused || me.Details["reason"] != models.ReasonBusy {
		t.Fatalf("third: %v", err)
	}
	// Wait until t1 waits for its stream (its snapshot exists).
	for !slices.Contains(a.zfs.names(ownerTop(guestA)), ownerTop(guestA)+"@skep-repl-1") {
		time.Sleep(2 * time.Millisecond)
	}
	release, err := a.svc.EndReplication(ctx, guestA, models.TaskActor{ID: "u-2", Name: "deleter"})
	if err != nil {
		t.Fatal(err)
	}
	if task := a.wait(t1.ID); task.Status != models.TaskCancelled {
		t.Fatalf("t1 = %s %s", task.Status, task.ErrorCode)
	}
	if got := a.zfs.names(ownerTop(guestA)); !slices.Equal(got, []string{ownerTop(guestA)}) {
		t.Fatalf("after the cancel: %v", got)
	}
	t4, err := a.svc.Replicate(ctx, who, models.ReplicateRequest{Kind: "container", GuestID: guestA})
	if err != nil {
		t.Fatal(err)
	}
	if task := a.wait(t4.ID); reason(task) != models.ReasonBusy {
		t.Fatalf("during the guard: %s %v", task.Status, task.ErrorDetails)
	}
	release()
}

// The header checks refuse a stream that names datasets outside a
// guest's tree (V1: the receiver's names come from ReplicaDataset only).
func TestCheckHeaderRefusesBadNames(t *testing.T) {
	good := func() Message {
		return Message{Type: msgHeader, GuestID: guestA, Kind: "container", Mode: ModeFull,
			Base:     &models.ReplicaBase{Snapshot: "skep-repl-1", GUIDs: map[string]string{"": "1"}},
			Datasets: []StreamDataset{{Rel: "", Kind: "filesystem"}}}
	}
	if err := checkHeader(good()); err != nil {
		t.Fatal(err)
	}
	for name, mod := range map[string]func(*Message){
		"not a UUID":   func(m *Message) { m.GuestID = "abc" },
		"slash":        func(m *Message) { m.GuestID = guestA + "/x" },
		"dot dot":      func(m *Message) { m.GuestID = ".." },
		"at":           func(m *Message) { m.GuestID = guestA + "@x" },
		".next suffix": func(m *Message) { m.GuestID = guestA + ".next" },
		"vm/ name":     func(m *Message) { m.GuestID = "vm/" + guestA },
		"jail/ name":   func(m *Message) { m.GuestID = "jail/" + guestA },
		"rel with slash": func(m *Message) {
			m.Kind = "vm"
			m.Datasets = append(m.Datasets, StreamDataset{Rel: "disk0/x", Kind: "volume"})
			m.Base.GUIDs["disk0/x"] = "2"
		},
		"rel dot dot": func(m *Message) {
			m.Kind = "vm"
			m.Datasets = append(m.Datasets, StreamDataset{Rel: "..", Kind: "volume"})
			m.Base.GUIDs[".."] = "2"
		},
		"snapshot name": func(m *Message) { m.Base.Snapshot = "skep-repl-01" },
		"user snapshot": func(m *Message) { m.Base.Snapshot = "skep-1" },
		"kind":          func(m *Message) { m.Kind = "template" },
		"top a volume":  func(m *Message) { m.Datasets[0].Kind = "volume" },
	} {
		m := good()
		mod(&m)
		var r *refusal
		if err := checkHeader(m); !errors.As(err, &r) || r.reason != models.ReasonInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
}
