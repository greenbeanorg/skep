package replication

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

const mac = "58:9c:fc:00:00:01"

func ownerTop(id string) string { return "tank/skep/jail/" + id }
func replicaTop(id string) string {
	return "tank/skep/replica/" + id
}

func pair(t *testing.T) (*node, *node) {
	a, b := newNode(t, "langrishe"), newNode(t, "star")
	a.addJail(guestA, mac)
	return a, b
}

func result(t *testing.T, raw json.RawMessage) models.ReplicateResult {
	t.Helper()
	var r models.ReplicateResult
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// D8 (a): a full copy, then an increment, each accepted; the owner keeps
// only the new base, held, and so does the replica.
func TestOutcomeAcceptedFullThenIncrement(t *testing.T) {
	a, b := pair(t)
	task := replicate(t, a, b, guestA, newLink())
	if task.Status != models.TaskSucceeded {
		t.Fatalf("full: %s %s %s", task.Status, task.ErrorCode, task.ErrorMessage)
	}
	res := result(t, task.Result)
	if res.Mode != ModeFull || res.Base.Snapshot != "skep-repl-1" || res.Bytes < 3<<20 {
		t.Fatalf("full result = %+v", res)
	}
	rec, ok := b.record(guestA)
	if !ok || rec.State != models.ReplicaReady || !rec.Base.Same(res.Base) || rec.Bytes != res.Bytes {
		t.Fatalf("record = %+v", rec)
	}
	if d, _ := parseDefinition(rec.Definition); d.Container == nil || d.TemplateID != "tpl-1" || !slices.Equal(d.MACAddresses, []string{mac}) {
		t.Fatalf("definition = %s", rec.Definition)
	}
	if got := b.zfs.names("tank/skep/replica/"); !slices.Equal(got, []string{replicaTop(guestA), replicaTop(guestA) + "@skep-repl-1 held"}) {
		t.Fatalf("target after full = %v", got)
	}

	task = replicate(t, a, b, guestA, newLink())
	if task.Status != models.TaskSucceeded {
		t.Fatalf("increment: %s %s", task.ErrorCode, task.ErrorMessage)
	}
	res = result(t, task.Result)
	if res.Mode != ModeIncrement || res.Base.Snapshot != "skep-repl-2" || !slices.Equal(res.Destroyed, []string{"skep-repl-1"}) {
		t.Fatalf("increment result = %+v", res)
	}
	if got := a.zfs.names(ownerTop(guestA)); !slices.Equal(got, []string{ownerTop(guestA), ownerTop(guestA) + "@skep-repl-2 held"}) {
		t.Fatalf("owner after increment = %v", got)
	}
	if got := b.zfs.names("tank/skep/replica/"); !slices.Equal(got, []string{replicaTop(guestA), replicaTop(guestA) + "@skep-repl-2 held"}) {
		t.Fatalf("target after increment = %v", got)
	}
}

// D8 (b): the stream ends before the sender's last message (cut after
// 1 MiB): the owner destroys the new snapshot and keeps the old base and
// its hold; the replica keeps its base; nothing partial is left.
func TestOutcomeCutKeepsOldBase(t *testing.T) {
	a, b := pair(t)
	if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	for _, mode := range []string{"increment", "full"} {
		l := newLink()
		l.cut = 1 << 20
		if mode == "full" {
			// A first copy of another guest, cut.
			a.addJail(guestB, "58:9c:fc:00:00:02")
			task := replicate(t, a, b, guestB, l)
			if task.Status != models.TaskFailed || reason(task) != models.ReasonStreamEnded {
				t.Fatalf("%s: %s %s %v", mode, task.Status, task.ErrorCode, task.ErrorDetails)
			}
			if got := a.zfs.names(ownerTop(guestB)); !slices.Equal(got, []string{ownerTop(guestB)}) {
				t.Fatalf("owner after a cut full copy = %v", got)
			}
			if _, ok := b.record(guestB); ok {
				t.Fatal("a record of a first copy that never arrived")
			}
			continue
		}
		task := replicate(t, a, b, guestA, l)
		if task.Status != models.TaskFailed || task.ErrorCode != models.CodeReplicationFailed || reason(task) != models.ReasonStreamEnded {
			t.Fatalf("%s: %s %s %v", mode, task.Status, task.ErrorCode, task.ErrorDetails)
		}
		if got := a.zfs.names(ownerTop(guestA)); !slices.Equal(got, []string{ownerTop(guestA), ownerTop(guestA) + "@skep-repl-1 held"}) {
			t.Fatalf("owner after a cut increment = %v", got)
		}
		if rec, _ := b.record(guestA); rec.Base.Snapshot != "skep-repl-1" {
			t.Fatalf("record = %+v", rec)
		}
	}
	if got := b.zfs.names("tank/skep/replica/"); !slices.Equal(got, []string{replicaTop(guestA), replicaTop(guestA) + "@skep-repl-1 held"}) {
		t.Fatalf("target after the cuts = %v", got)
	}
	// Then whole: an increment from the kept base. The cut run's number
	// is free again (D4 counts the snapshots that exist).
	task := replicate(t, a, b, guestA, newLink())
	if res := result(t, task.Result); task.Status != models.TaskSucceeded || res.Mode != ModeIncrement || res.Base.Snapshot != "skep-repl-2" {
		t.Fatalf("after the cut: %s %+v", task.ErrorMessage, res)
	}
}

// D8 (b): a refusal. The target's record no longer matches the base the
// owner sends an increment from, so the receiver refuses base_mismatch.
func TestOutcomeRefusedBaseMismatch(t *testing.T) {
	a, b := pair(t)
	if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	rec, _ := b.record(guestA)
	rec.Base.GUIDs[""] = "1"
	if err := b.store.PutReplica(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	req := models.ReplicateRequest{Kind: hostops.OwnerContainer, GuestID: guestA, Base: &models.ReplicaBase{Snapshot: "skep-repl-1"}}
	tree, _ := a.zfs.ReplicationTree(context.Background(), pool, hostops.Owner{Kind: hostops.OwnerContainer, ID: guestA})
	base, _ := baseOf(tree, 1)
	req.Base = &base
	task, err := a.svc.Replicate(context.Background(), who, req)
	if err != nil {
		t.Fatal(err)
	}
	l := newLink()
	var attach func(Conn)
	for attach == nil {
		attach, _ = a.svc.AttachSend(task.ID)
	}
	go attach(l.a)
	b.svc.Receive(context.Background(), l.b, who, guestA)
	task = a.wait(task.ID)
	if task.ErrorCode != models.CodeReplicationRefused || reason(task) != models.ReasonBaseMismatch {
		t.Fatalf("%s %s %v", task.ErrorCode, task.ErrorMessage, task.ErrorDetails)
	}
	if got := a.zfs.names(ownerTop(guestA)); !slices.Equal(got, []string{ownerTop(guestA), ownerTop(guestA) + "@skep-repl-1 held"}) {
		t.Fatalf("owner after a refusal = %v", got)
	}
}

// D8 (c): the verdict never arrives: both snapshots stay, held, and the
// task fails outcome_unknown; the next run's named base decides, and its
// accepted outcome removes every other replication snapshot.
func TestOutcomeUnknownThenNextRun(t *testing.T) {
	a, b := pair(t)
	if task := replicate(t, a, b, guestA, newLink()); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	l := newLink()
	l.dropVerdict = true
	task := replicate(t, a, b, guestA, l)
	if task.ErrorCode != models.CodeReplicationFailed || reason(task) != models.ReasonOutcomeKnown {
		t.Fatalf("%s %s %v", task.ErrorCode, task.ErrorMessage, task.ErrorDetails)
	}
	if got := a.zfs.names(ownerTop(guestA)); !slices.Equal(got, []string{ownerTop(guestA),
		ownerTop(guestA) + "@skep-repl-1 held", ownerTop(guestA) + "@skep-repl-2 held"}) {
		t.Fatalf("owner after an unknown outcome = %v", got)
	}
	// The receiver accepted it: its base is skep-repl-2.
	if rec, _ := b.record(guestA); rec.Base.Snapshot != "skep-repl-2" {
		t.Fatalf("record = %+v", rec)
	}
	task = replicate(t, a, b, guestA, newLink())
	res := result(t, task.Result)
	if task.Status != models.TaskSucceeded || res.Mode != ModeIncrement || res.Base.Snapshot != "skep-repl-3" ||
		!slices.Equal(res.Destroyed, []string{"skep-repl-1", "skep-repl-2"}) {
		t.Fatalf("next run: %s %+v", task.ErrorMessage, res)
	}
	if got := a.zfs.names(ownerTop(guestA)); !slices.Equal(got, []string{ownerTop(guestA), ownerTop(guestA) + "@skep-repl-3 held"}) {
		t.Fatalf("owner after the next run = %v", got)
	}
}

// D12: a flipped bit is refused with checksum, and nothing is received.
func TestReceiveChecksum(t *testing.T) {
	a, b := pair(t)
	l := newLink()
	l.flip = true
	task := replicate(t, a, b, guestA, l)
	if task.ErrorCode != models.CodeReplicationRefused || reason(task) != models.ReasonChecksum {
		t.Fatalf("%s %s %v", task.ErrorCode, task.ErrorMessage, task.ErrorDetails)
	}
	if got := b.zfs.names("tank/skep/replica/"); len(got) > 1 {
		t.Fatalf("target after a checksum refusal = %v", got)
	}
	if _, ok := b.record(guestA); ok {
		t.Fatal("record left")
	}
}

// A checksum refusal while the sender still has datasets to send (a VM's
// disks after its top) reaches the sender as checksum, not as a stream
// that ended: the receiver reads up to last before it answers.
func TestReceiveChecksumMidStream(t *testing.T) {
	a, b := newNode(t, "langrishe"), newNode(t, "star")
	addVM(a, 2)
	l := newLink()
	l.flip = true
	task := replicate(t, a, b, vmC, l)
	if task.ErrorCode != models.CodeReplicationRefused || reason(task) != models.ReasonChecksum {
		t.Fatalf("%s %s %v", task.ErrorCode, task.ErrorMessage, task.ErrorDetails)
	}
	if got := b.zfs.names("tank/skep/replica/"); len(got) > 1 {
		t.Fatalf("target after a checksum refusal = %v", got)
	}
	if _, ok := b.record(vmC); ok {
		t.Fatal("record left")
	}
	if got := a.zfs.names("tank/skep/vm/" + vmC); len(got) != 3 || slices.ContainsFunc(got, func(n string) bool { return strings.Contains(n, "@skep-repl-") }) {
		t.Fatalf("owner kept the refused snapshot: %v", got)
	}
}

// D12: the refusals before go; nothing is written.
func TestReceiveRefusals(t *testing.T) {
	cases := []struct {
		name, reason string
		set          func(a, b *node)
	}{
		{"is_owner", models.ReasonIsOwner, func(a, b *node) { b.store.owned[guestA] = true }},
		{"no_replica_pool", models.ReasonNoReplicaPool, func(a, b *node) { b.opts.Pool = ""; b.restart() }},
		{"mac_in_use", models.ReasonMACInUse, func(a, b *node) { b.store.macs[mac] = true }},
		{"busy", models.ReasonBusy, func(a, b *node) {
			b.svc.receives[guestA] = &receiveSession{cancel: func() {}, done: make(chan struct{})}
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, b := pair(t)
			c.set(a, b)
			task := replicate(t, a, b, guestA, newLink())
			if task.ErrorCode != models.CodeReplicationRefused || reason(task) != c.reason {
				t.Fatalf("%s %s %v", task.ErrorCode, task.ErrorMessage, task.ErrorDetails)
			}
			for _, call := range b.zfs.calls {
				if strings.HasPrefix(call, "receive") || strings.HasPrefix(call, "rename") {
					t.Fatalf("the receiver wrote before go: %v", b.zfs.calls)
				}
			}
			if got := a.zfs.names(ownerTop(guestA)); !slices.Equal(got, []string{ownerTop(guestA)}) {
				t.Fatalf("owner after a refusal = %v", got)
			}
		})
	}
}

// D7: refused before any change.
func TestReplicateRefusedBeforeChange(t *testing.T) {
	a, b := pair(t)
	a.guests.vms[vmC] = models.VM{ID: vmC, Disks: []models.VMDisk{{Slot: 0, Pool: "dir1", PoolType: hostops.PoolKindDirectory}}}
	task := replicate0(t, a, b, hostops.OwnerVM, vmC)
	if task.ErrorCode != models.CodeReplicationRefused || reason(task) != models.ReasonDirectoryPool {
		t.Fatalf("directory pool: %s %v", task.ErrorCode, task.ErrorDetails)
	}
	task = replicate0(t, a, b, hostops.OwnerContainer, guestB)
	if task.Status != models.TaskFailed {
		t.Fatalf("unknown guest: %s", task.Status)
	}
	a.zfs.encryption = "aes-256-gcm"
	task = replicate0(t, a, b, hostops.OwnerContainer, guestA)
	if task.ErrorCode != models.CodeReplicationRefused || reason(task) != models.ReasonEncrypted {
		t.Fatalf("encrypted: %s %v", task.ErrorCode, task.ErrorDetails)
	}
	if len(a.zfs.calls) != 0 {
		t.Fatalf("calls = %v", a.zfs.calls)
	}
}

// replicate0 submits and waits, with no stream.
func replicate0(t *testing.T, a, _ *node, kind, id string) tasks.Task {
	task, err := a.svc.Replicate(context.Background(), who, models.ReplicateRequest{Kind: kind, GuestID: id})
	if err != nil {
		t.Fatal(err)
	}
	return a.wait(task.ID)
}
