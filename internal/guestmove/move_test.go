package guestmove

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

const (
	jailID    = "a1b2c3d4-0000-4000-8000-000000000001"
	vmID      = "a1b2c3d4-0000-4000-8000-000000000002"
	moveID    = "e1f2a3b4-0000-4000-8000-0000000000a1"
	clusterID = "c1c2c3c4-0000-4000-8000-0000000000c1"
	jailMAC   = "58:9c:fc:00:00:01"
	vmMAC     = "58:9c:fc:00:00:02"
)

var created = time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)

func guids(rels []string, n string) map[string]string {
	out := map[string]string{}
	for i, r := range rels {
		out[r] = n + "-" + string(rune('a'+i))
	}
	return out
}

func baseOf(rels []string, short, n string) models.ReplicaBase {
	return models.ReplicaBase{Snapshot: short, GUIDs: guids(rels, n)}
}

// addJail gives n a running jail with one NIC, a disk quota, its tree at
// skep-repl-3 (the last copy's base) with skep-repl-2 still there.
func (n *node) addJail() {
	n.guests.cts[jailID] = models.Container{ID: jailID, Name: "web1", Pool: pool, TemplateID: "tpl-1", Provisioned: true,
		State: models.ContainerRunning, CreatedAt: created, Limits: models.ContainerLimits{DiskQuota: 3 << 30},
		NICs: []models.ContainerNIC{{Slot: 0, Bridge: "bridge0", MACAddress: jailMAC}}}
	n.guests.running[jailID] = true
	rels := []string{""}
	n.disk.trees[jailID] = &ftree{place: "guest", rels: rels, owner: true, mounted: true, quota: 3 << 30,
		snaps: []fsnap{{short: "skep-repl-2", guids: guids(rels, "2"), repl: true}, {short: "skep-repl-3", guids: guids(rels, "3"), repl: true, held: true}}}
	n.disk.runDirs[jailID], n.disk.interfaces[jailID] = true, true
}

// addVM gives n a stopped VM with one disk, one NIC, an install medium and
// 540,672 bytes of UEFI variables (D38).
func (n *node) addVM(vars []byte) {
	n.guests.vms[vmID] = models.VM{ID: vmID, Name: "db1", Engine: "bhyve", CPUCount: 1, MemoryBytes: 512 << 20, Firmware: "uefi",
		Provisioned: true, CreatedAt: created, Observed: models.VMObserved{State: models.VMStopped},
		Disks: []models.VMDisk{{ID: "d1d1d1d1-0000-4000-8000-000000000001", Slot: 0, Bus: "virtio-blk", SizeBytes: 1 << 30, Pool: pool, PoolType: "zfs"},
			{ID: "d1d1d1d1-0000-4000-8000-000000000002", Slot: 1, Bus: "ahci-cd", Media: "freebsd.iso"}},
		NICs: []models.VMNIC{{ID: "n1n1n1n1-0000-4000-8000-000000000001", Slot: 0, Model: "virtio-net", Bridge: "bridge0", MACAddress: vmMAC}}}
	rels := []string{"", "disk0"}
	n.disk.trees[vmID] = &ftree{place: "guest", rels: rels, owner: true,
		snaps: []fsnap{{short: "skep-repl-5", guids: guids(rels, "5"), repl: true, held: true}}}
	n.disk.runDirs[vmID] = true
	p, _ := fakeFiles{d: n.disk}.StateFilePath(vmID, hostops.VMVarsFile)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		n.t.Fatal(err)
	}
	if err := os.WriteFile(p, vars, 0o600); err != nil {
		n.t.Fatal(err)
	}
}

// replicaOf gives n a ready replica of the guest at base, as a receive
// leaves it, with the definition the owner sent.
func (n *node) replicaOf(owner *node, kind, id string, base models.ReplicaBase) {
	ctx := context.Background()
	def, _, err := replication.Load(ctx, owner.disk.ops(), owner.guests, kind, id, leaveRefusals)
	if err != nil {
		n.t.Fatal(err)
	}
	raw, _ := json.Marshal(def)
	if err := n.recs.PutReplica(ctx, database.ReplicaRecord{GuestID: id, Kind: kind, State: models.ReplicaReady, Base: &base,
		Definition: raw, MACs: def.MACAddresses, OriginNode: owner.id, ReceivedAt: time.Now()}); err != nil {
		n.t.Fatal(err)
	}
	src := owner.disk.trees[id]
	var snaps []fsnap
	for _, s := range src.snaps {
		if s.short == base.Snapshot {
			s.repl, s.held = false, true // a stream carries no user property
			snaps = append(snaps, s)
		}
	}
	n.disk.trees[id] = &ftree{place: "replica", rels: src.rels, replicaOf: true, protected: true, snaps: snaps}
}

func req(kind, id string) models.GuestMoveRequest {
	return models.GuestMoveRequest{Kind: kind, GuestID: id, MoveID: moveID, ClusterID: clusterID}
}

func task(r models.GuestMoveRequest) tasks.Task {
	b, _ := json.Marshal(r)
	return tasks.Task{Payload: b}
}

func wantRefusal(t *testing.T, err error, code, reason string) {
	t.Helper()
	var me *models.Error
	if !errors.As(err, &me) || me.Code != code || (reason != "" && me.Details["reason"] != reason) {
		t.Fatalf("error %v, want %s %s", err, code, reason)
	}
}

// leave runs guest.leave, a copy's SetBase, the stop and guest.to_replica
// on A, up to the crash named (none: to the end).
func leaveAndConvert(t *testing.T, a *node, kind, id string, base models.ReplicaBase) error {
	t.Helper()
	ctx := context.Background()
	if _, err := a.svc.runLeave(ctx, task(req(kind, id)), nil); err != nil {
		t.Fatal(err)
	}
	if err := a.svc.SetBase(ctx, id, moveID, base); err != nil {
		t.Fatal(err)
	}
	a.guests.running[id] = false
	r := req(kind, id)
	r.Base = base.Snapshot
	_, err := a.svc.runToReplica(ctx, task(r), nil)
	return err
}

// D12, D13: the checks of a move on the old owner; leave writes the row
// and nothing else.
func TestLeaveChecks(t *testing.T) {
	ctx := context.Background()
	a := newNode(t, "smith")
	a.addJail()
	tr := a.disk.trees[jailID]
	tr.snaps = append(tr.snaps, fsnap{short: "skep-u1", guids: guids(tr.rels, "u"), user: true})
	_, err := a.svc.CheckLeave(ctx, req(hostops.OwnerContainer, jailID))
	wantRefusal(t, err, models.CodeMoveRefused, models.ReasonHasSnapshots)
	if !strings.Contains(err.Error(), "@skep-u1") {
		t.Fatalf("the snapshot is not named: %v", err)
	}
	r := req(hostops.OwnerContainer, jailID)
	r.DiscardSnapshots = true
	tr.snaps[2].foreign = "keep"
	_, err = a.svc.CheckLeave(ctx, r)
	wantRefusal(t, err, models.CodeMoveRefused, models.ReasonHeld)
	tr.snaps[2].foreign, tr.snaps[2].clones = "", []string{"tank/skep/jail/x"}
	_, err = a.svc.CheckLeave(ctx, r)
	wantRefusal(t, err, models.CodeMoveRefused, models.ReasonHasClones)
	tr.snaps[2].clones = nil
	check, err := a.svc.CheckLeave(ctx, r)
	if err != nil || check.SnapshotsDiscarded != 1 || !check.Running {
		t.Fatalf("with discard: %+v %v", check, err)
	}
	tr.snaps = tr.snaps[:2]
	tr.next = true
	_, err = a.svc.CheckLeave(ctx, req(hostops.OwnerContainer, jailID))
	wantRefusal(t, err, models.CodeMoveRefused, models.ReasonReplicaPresent)
	tr.next = false
	// Another pool than replication.pool.
	a.svc.o.Pool = "zroot"
	_, err = a.svc.CheckLeave(ctx, req(hostops.OwnerContainer, jailID))
	wantRefusal(t, err, models.CodeMoveRefused, models.ReasonReplicaPool)
	a.svc.o.Pool = pool
	// Quarantined.
	c := a.guests.cts[jailID]
	c.State = models.ContainerFailed
	a.guests.cts[jailID] = c
	_, err = a.svc.CheckLeave(ctx, req(hostops.OwnerContainer, jailID))
	wantRefusal(t, err, models.CodeMoveRefused, models.ReasonQuarantined)
	c.State = models.ContainerRunning
	a.guests.cts[jailID] = c
	// Leave: the row, nothing on disk.
	before := *a.disk.trees[jailID]
	res, err := a.svc.runLeave(ctx, task(req(hostops.OwnerContainer, jailID)), nil)
	if err != nil || !res.(result).WasRunning {
		t.Fatalf("leave: %+v %v", res, err)
	}
	row, ok, _ := a.moves.Get(ctx, jailID)
	if !ok || row.State != models.MoveLeaving || !row.WasRunning || row.ClusterID != clusterID {
		t.Fatalf("row %+v", row)
	}
	if after := *a.disk.trees[jailID]; after.place != before.place || len(after.snaps) != len(before.snaps) || !after.mounted {
		t.Fatalf("leave changed the disk: %+v", after)
	}
	// A repeat is a no-op; another move is busy.
	if _, err := a.svc.runLeave(ctx, task(req(hostops.OwnerContainer, jailID)), nil); err != nil {
		t.Fatalf("repeat: %v", err)
	}
	other := req(hostops.OwnerContainer, jailID)
	other.MoveID = "e1f2a3b4-0000-4000-8000-0000000000a2"
	_, err = a.svc.runLeave(ctx, task(other), nil)
	wantRefusal(t, err, models.CodeResourceBusy, models.ReasonMoving)
}

// D14: the cancel.
func TestCancel(t *testing.T) {
	ctx := context.Background()
	a := newNode(t, "smith")
	a.addJail()
	r := req(hostops.OwnerContainer, jailID)
	if res, err := a.svc.runCancel(ctx, task(r), nil); err != nil || res.(result).Changed {
		t.Fatalf("without a row: %+v %v", res, err)
	}
	if _, err := a.svc.runLeave(ctx, task(r), nil); err != nil {
		t.Fatal(err)
	}
	res, err := a.svc.runCancel(ctx, task(r), nil)
	if err != nil || !res.(result).WasRunning || !res.(result).Changed {
		t.Fatalf("cancel: %+v %v", res, err)
	}
	if _, ok, _ := a.moves.Get(ctx, jailID); ok {
		t.Fatal("the row is left")
	}
	// Converting: refused.
	base := baseOf([]string{""}, "skep-repl-3", "3")
	a.disk.crash = "drop"
	if err := leaveAndConvert(t, a, hostops.OwnerContainer, jailID, base); !errors.Is(err, errCrash) {
		t.Fatalf("crash: %v", err)
	}
	_, err = a.svc.runCancel(ctx, task(r), nil)
	wantRefusal(t, err, models.CodeMoveRefused, models.ReasonConverting)
}

// D16, D19, D38: a whole move of a jail and of a VM with 540,672 bytes of
// UEFI variables, through the agent halves; afterwards A holds a replica at
// the base and B the guest, with nothing destroyed.
func TestMoveJailAndVM(t *testing.T) {
	ctx := context.Background()
	vars := bytes.Repeat([]byte{0xa5, 0x5a, 0x01}, 540672/3)
	for _, kind := range []string{hostops.OwnerContainer, hostops.OwnerVM} {
		t.Run(kind, func(t *testing.T) {
			a, b := newNode(t, "smith"), newNode(t, "langrishe")
			id, base := jailID, baseOf([]string{""}, "skep-repl-3", "3")
			if kind == hostops.OwnerVM {
				id, base = vmID, baseOf([]string{"", "disk0"}, "skep-repl-5", "5")
				a.addVM(vars)
			} else {
				a.addJail()
			}
			b.replicaOf(a, kind, id, base)
			if _, err := b.svc.CheckActivation(ctx, id, base.Snapshot); err != nil {
				t.Fatalf("activation check: %v", err)
			}
			if err := leaveAndConvert(t, a, kind, id, base); err != nil {
				t.Fatalf("to_replica: %v", err)
			}
			r := req(kind, id)
			r.Base = base.Snapshot
			res, err := b.svc.runActivate(ctx, task(r), nil)
			if err != nil {
				t.Fatalf("activate: %v", err)
			}
			// A: a replica at the base, no guest rows, no row.
			rec, ok, _ := a.recs.Replica(ctx, id)
			if !ok || rec.State != models.ReplicaReady || !rec.Base.Same(base) {
				t.Fatalf("A's record %+v", rec)
			}
			if _, err := a.guests.Container(ctx, id); kind == hostops.OwnerContainer && !errors.Is(err, models.ErrNotFound) {
				t.Fatal("A keeps the jail's row")
			}
			at := a.disk.trees[id]
			if at.place != "replica" || !at.replicaOf || at.owner || !at.protected || at.quota != 0 || len(at.snaps) != 1 {
				t.Fatalf("A's tree %+v", at)
			}
			if a.disk.runDirs[id] {
				t.Fatal("A's run directory is left")
			}
			// B: the guest, its ID, name, creation time and MACs; no record.
			if _, ok, _ := b.recs.Replica(ctx, id); ok {
				t.Fatal("B keeps the replica record")
			}
			bt := b.disk.trees[id]
			if bt.place != "guest" || bt.replicaOf || !bt.owner || len(bt.snaps) != 1 || !bt.snaps[0].repl {
				t.Fatalf("B's tree %+v", bt)
			}
			if kind == hostops.OwnerVM {
				v, err := b.guests.VM(ctx, id)
				if err != nil || v.Name != "db1" || !v.CreatedAt.Equal(created) || v.NICs[0].MACAddress != vmMAC || len(v.Disks) != 1 || !v.Provisioned {
					t.Fatalf("B's VM %+v %v", v, err)
				}
				if !bytes.Equal(b.disk.vars[id], vars) {
					t.Fatalf("UEFI variables: %d bytes, want %d", len(b.disk.vars[id]), len(vars))
				}
				if got := res.(result).MediaDropped; len(got) != 1 || got[0] != "freebsd.iso" {
					t.Fatalf("media %v", got)
				}
			} else {
				c, err := b.guests.Container(ctx, id)
				if err != nil || c.Name != "web1" || !c.CreatedAt.Equal(created) || c.NICs[0].MACAddress != jailMAC || c.TemplateID != "" {
					t.Fatalf("B's jail %+v %v", c, err)
				}
				if bt.quota != 3<<30 || !bt.mounted {
					t.Fatalf("B's quota %d mounted %v", bt.quota, bt.mounted)
				}
				if res.(result).TemplateID != "tpl-1" {
					t.Fatalf("result %+v", res)
				}
			}
			for _, n := range []*node{a, b} {
				if rows, _ := n.moves.List(ctx); len(rows) != 0 {
					t.Fatalf("rows left: %+v", rows)
				}
				if len(n.disk.destroyed) != 0 {
					t.Fatalf("destroyed %v", n.disk.destroyed)
				}
			}
			// Both repeated: no change, no error.
			if _, err := b.svc.runActivate(ctx, task(r), nil); err != nil {
				t.Fatalf("activate again: %v", err)
			}
			if _, err := a.svc.runToReplica(ctx, task(r), nil); err != nil {
				t.Fatalf("to_replica again: %v", err)
			}
		})
	}
}

// D19 step 1: the final snapshot must be the last copy's, the guest
// stopped; otherwise nothing changes.
func TestToReplicaRefusals(t *testing.T) {
	ctx := context.Background()
	a := newNode(t, "smith")
	a.addJail()
	base := baseOf([]string{""}, "skep-repl-3", "3")
	if _, err := a.svc.runLeave(ctx, task(req(hostops.OwnerContainer, jailID)), nil); err != nil {
		t.Fatal(err)
	}
	r := req(hostops.OwnerContainer, jailID)
	r.Base = "skep-repl-3"
	_, err := a.svc.runToReplica(ctx, task(r), nil)
	wantRefusal(t, err, models.CodeMoveRefused, models.ReasonRunning)
	a.guests.running[jailID] = false
	_, err = a.svc.runToReplica(ctx, task(r), nil)
	wantRefusal(t, err, models.CodeMoveRefused, models.ReasonWrongBase) // no copy of this move yet
	wrong := base
	wrong.GUIDs = map[string]string{"": "other"}
	if err := a.svc.SetBase(ctx, jailID, moveID, wrong); err != nil {
		t.Fatal(err)
	}
	_, err = a.svc.runToReplica(ctx, task(r), nil)
	wantRefusal(t, err, models.CodeMoveRefused, models.ReasonWrongBase)
	if row, _, _ := a.moves.Get(ctx, jailID); row.State != models.MoveLeaving || a.disk.trees[jailID].place != "guest" {
		t.Fatalf("a refusal changed something: %+v", row)
	}
}

// D17: each clash ends the activation check, and the activation itself.
func TestActivationClashes(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name   string
		prep   func(b *node)
		reason string
	}{
		{"mac", func(b *node) {
			b.guests.cts["f0000000-0000-4000-8000-000000000001"] = models.Container{ID: "f0000000-0000-4000-8000-000000000001", Name: "x",
				NICs: []models.ContainerNIC{{MACAddress: jailMAC}}}
		}, models.ReasonMACInUse},
		{"interface", func(b *node) {
			id := jailID[:8] + "-0000-4000-8000-0000000000ff"
			b.guests.cts[id] = models.Container{ID: id, Name: "y"}
		}, models.ReasonInterfaceInUse},
		{"name", func(b *node) {
			b.guests.cts["f0000000-0000-4000-8000-000000000003"] = models.Container{ID: "f0000000-0000-4000-8000-000000000003", Name: "web1"}
		}, models.ReasonNameInUse},
		{"bridge", func(b *node) { b.svc.o.Bridges = nil }, models.ReasonMissingBridges},
		{"place", func(b *node) {
			b.disk.trees[jailID].place = "guest"
			b.disk.trees[jailID].owner = true
		}, models.ReasonPlaceTaken},
		{"not ready", func(b *node) {
			_ = b.recs.DeleteReplica(ctx, jailID)
		}, models.ReasonNotReady},
	} {
		t.Run(c.name, func(t *testing.T) {
			a, b := newNode(t, "smith"), newNode(t, "langrishe")
			a.addJail()
			base := baseOf([]string{""}, "skep-repl-3", "3")
			b.replicaOf(a, hostops.OwnerContainer, jailID, base)
			c.prep(b)
			_, err := b.svc.CheckActivation(ctx, jailID, "")
			wantRefusal(t, err, models.CodeActivationRefused, c.reason)
			r := req(hostops.OwnerContainer, jailID)
			r.Base = base.Snapshot
			if _, err := b.svc.runActivate(ctx, task(r), nil); err == nil {
				t.Fatal("activated")
			}
			if _, ok, _ := b.moves.Get(ctx, jailID); ok {
				t.Fatal("a refused activation wrote a row")
			}
		})
	}
	// A firmware this node lacks.
	a, b := newNode(t, "smith"), newNode(t, "langrishe")
	a.addVM([]byte("vars"))
	b.replicaOf(a, hostops.OwnerVM, vmID, baseOf([]string{"", "disk0"}, "skep-repl-5", "5"))
	b.svc.o.Firmware = func(context.Context, models.VM) error { return errors.New("no UEFI firmware") }
	_, err := b.svc.CheckActivation(ctx, vmID, "skep-repl-5")
	wantRefusal(t, err, models.CodeActivationRefused, models.ReasonFirmwareMissing)
	_, err = b.svc.CheckActivation(ctx, vmID, "skep-repl-4")
	wantRefusal(t, err, models.CodeActivationRefused, models.ReasonWrongBase)
}
