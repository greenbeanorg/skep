package hostops

import (
	"context"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// RunStream makes the test runner a StreamRunner: the call is recorded
// and answered like Run; nothing is read or written.
func (s *script) RunStream(ctx context.Context, _ io.Reader, _ io.Writer, path string, args ...string) error {
	_, err := s.Run(ctx, path, args...)
	return err
}

const guestR = "4d219062-9fe6-450d-a974-a22286376368"

// replLine is a replication snapshot of the VM vmA: skep:replication set,
// the owner property inherited, a GUID, and its holds.
func replLine(dataset string, n int, txg string, refs string) string {
	return zline(dataset+"@skep-repl-"+string(rune('0'+n)), "snapshot", "createtxg", txg, "skep:vm_id", vmA,
		"skep:replication", vmA, "guid", "9"+txg, "userrefs", refs)
}

func replTree(ds string, n int, txg string, refs string) string {
	return replLine(ds, n, txg, refs) + replLine(ds+"/disk0", n, txg, refs) + replLine(ds+"/disk1", n, txg, refs)
}

// V1 of step 9a-2a: every zfs command replication runs, and the
// confinement function that builds each name.
//
//	command                                              names from
//	zfs snapshot -r -o skep:replication=<G> <top>@skep-repl-<n>   OwnerDataset, ReplicationSnapshotName
//	zfs send -n -P [-i @skep-repl-<m>] <ds>@skep-repl-<n>         OwnerDataset + childName, ReplicationSnapshotName
//	zfs send [-i @skep-repl-<m>] <ds>@skep-repl-<n>              the same
//	zfs hold skep-repl <snapshot>                                 a listed snapshot of the tree (owner or replica)
//	zfs release skep-repl <snapshot>                              the same
//	zfs destroy <snapshot>                                        the same
//	zfs create -o canmount=off <pool>/<root>/replica              ReplicaParent (ensureUnlockedDataset)
//	zfs receive -u -o ... [-x ...] <replica>[/disk<slot>]         ReplicaDataset + childName
//	zfs rename <replica slot> <replica slot>                      ReplicaDataset (both)
//	zfs rollback -r <replica>[/disk<slot>]@skep-repl-<n>          ReplicaDataset + childName, ReplicationSnapshotName
//	zfs destroy -r <replica slot>                                 ReplicaDataset
func TestReplicationOwnerCommands(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	h, run, ds := vmTree(t, replTree("skeptest/skep/vm/"+vmA, 1, "100", "1")+replTree("skeptest/skep/vm/"+vmA, 2, "110", "0"))
	run.answers["zfs send -n -P -i @skep-repl-1 "+ds+"/disk0@skep-repl-2"] = "incremental\tskep-repl-1\tx@skep-repl-2\t624\nsize\t624\n"
	if err := h.TakeReplicationSnapshot(ctx, "skeptest", o, 3); err != nil {
		t.Fatal(err)
	}
	if n, err := h.SendSize(ctx, "skeptest", o, "disk0", 1, 2); err != nil || n != 624 {
		t.Fatalf("size = %d, %v", n, err)
	}
	if err := h.Send(ctx, "skeptest", o, "", 0, 2, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := h.HoldReplication(ctx, "skeptest", o, 2); err != nil {
		t.Fatal(err)
	}
	if err := h.DropReplication(ctx, "skeptest", o, 1); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"zfs snapshot -r -o skep:replication=" + vmA + " " + ds + "@skep-repl-3",
		"zfs send -n -P -i @skep-repl-1 " + ds + "/disk0@skep-repl-2",
		"zfs send " + ds + "@skep-repl-2",
		"zfs hold skep-repl " + ds + "@skep-repl-2",
		"zfs hold skep-repl " + ds + "/disk0@skep-repl-2",
		"zfs hold skep-repl " + ds + "/disk1@skep-repl-2",
		"zfs release skep-repl " + ds + "@skep-repl-1",
		"zfs release skep-repl " + ds + "/disk0@skep-repl-1",
		"zfs release skep-repl " + ds + "/disk1@skep-repl-1",
		"zfs destroy " + ds + "/disk1@skep-repl-1",
		"zfs destroy " + ds + "/disk0@skep-repl-1",
		"zfs destroy " + ds + "@skep-repl-1",
	}
	if m := mutations(run.calls); !reflect.DeepEqual(m, want) {
		t.Errorf("mutations =\n%s\nwant\n%s", strings.Join(m, "\n"), strings.Join(want, "\n"))
	}
}

// Owner operations refuse a tree with a dataset of another owner, a user
// snapshot named like a replication snapshot, a bad name or number.
func TestReplicationOwnerRefusals(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	ds := "skeptest/skep/vm/" + vmA
	h, run, _ := vmTree(t, replTree(ds, 1, "100", "0")+
		zline(ds+"@skep-repl-2", "snapshot", "createtxg", "120", "skep:vm_id", vmA)+
		zline(ds+"/disk0@skep-repl-2", "snapshot", "createtxg", "120", "skep:vm_id", vmA))
	if err := h.Send(ctx, "skeptest", o, "", 0, 2, io.Discard); err == nil {
		t.Error("a snapshot without skep:replication was sent")
	}
	if err := h.DropReplication(ctx, "skeptest", o, 2); err == nil {
		t.Error("a snapshot without skep:replication was destroyed")
	}
	for _, rel := range []string{"../x", "disk0/x", "disk", "disk01", "x"} {
		if err := h.Send(ctx, "skeptest", o, rel, 0, 1, io.Discard); err == nil {
			t.Errorf("rel %q sent", rel)
		}
	}
	if err := h.TakeReplicationSnapshot(ctx, "skeptest", o, 0); err == nil {
		t.Error("number 0 accepted")
	}
	// A dataset of another VM in the tree: nothing runs.
	run.answers["zfs list -H -p -t filesystem,volume -o "+listCols+" -r "+ds] = fsys(ds, vmA, 10) + vol(ds+"/disk0", vmB, diskA, 11)
	if err := h.TakeReplicationSnapshot(ctx, "skeptest", o, 3); err == nil {
		t.Error("a tree with another VM's dataset was snapshotted")
	}
	if err := h.HoldReplication(ctx, "skeptest", o, 1); err == nil {
		t.Error("held in a tree with another VM's dataset")
	}
	if m := mutations(run.calls); len(m) != 0 {
		t.Errorf("commands ran: %v", m)
	}
}

// replicaHost answers the listings of the replica of guestR.
func replicaHost(t *testing.T, replicaOf string) (*host, *script, string) {
	t.Helper()
	top := "skeptest/skep/replica/" + guestR
	run := &script{answers: map[string]any{
		"zfs list -H -p -t filesystem,volume -o " + listCols + " -r " + top: zline(top, "filesystem", "skep:replica_of", replicaOf) +
			zline(top+"/disk0", "volume", "skep:replica_of", replicaOf),
		"zfs list -H -p -t snapshot -o " + listCols + " -r " + top: zline(top+"@skep-repl-1", "snapshot", "createtxg", "5", "guid", "77", "userrefs", "1") +
			zline(top+"/disk0@skep-repl-1", "snapshot", "createtxg", "5", "guid", "78", "userrefs", "1") +
			zline(top+"/disk0@hand", "snapshot", "createtxg", "6", "guid", "79"),
		"zfs list -H -p -t filesystem,volume -o " + listCols + " -r " + top + ".next": noSuchDataset(),
		"zfs list -H -p -t filesystem,volume -o " + listCols + " " + top + ".old":     noSuchDataset(),
		"zfs list -H -p -t filesystem,volume -o " + listCols + " " + top:              zline(top, "filesystem", "skep:replica_of", replicaOf),
		"zfs get -H -o value,source skep:replica_of " + top:                           replicaOf + "\tlocal\n",
		"zfs get -H -o value mountpoint skeptest/skep/replica":                        "none\n",
	}}
	return testHost(t, run, true), run, top
}

func TestReplicaCommands(t *testing.T) {
	ctx := context.Background()
	h, run, top := replicaHost(t, guestR)
	run.answers["zfs list -H -p -t filesystem,volume -o "+listCols+" skeptest/skep"] = fsys("skeptest/skep", "", 1)
	run.answers["zfs list -H -p -t filesystem,volume -o "+listCols+" skeptest/skep/replica"] = noSuchDataset()
	if err := h.EnsureReplicaParent(ctx, "skeptest"); err != nil {
		t.Fatal(err)
	}
	if err := h.Receive(ctx, "skeptest", guestR, ReplicaNext, "", "filesystem", strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if err := h.Receive(ctx, "skeptest", guestR, ReplicaMain, "disk0", "volume", strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if err := h.RollbackReplica(ctx, "skeptest", guestR, "disk0", 1); err != nil {
		t.Fatal(err)
	}
	if err := h.RenameReplica(ctx, "skeptest", guestR, ReplicaMain, ReplicaOld); err != nil {
		t.Fatal(err)
	}
	if err := h.DestroyReplica(ctx, "skeptest", guestR, ReplicaMain); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"zfs create -o canmount=off -o mountpoint=none skeptest/skep/replica",
		"zfs receive -u -o canmount=off -o readonly=on -o exec=off -o setuid=off -o devices=off -o skep:replica_of=" + guestR +
			" -x mountpoint -x sharenfs -x sharesmb " + top + ".next",
		"zfs receive -u -o readonly=on -o volmode=none -o skep:replica_of=" + guestR + " " + top + "/disk0",
		"zfs rollback -r " + top + "/disk0@skep-repl-1",
		"zfs rename " + top + " " + top + ".old",
		// In the listing's order: "/" sorts before "@".
		"zfs release skep-repl " + top + "/disk0@skep-repl-1",
		"zfs release skep-repl " + top + "@skep-repl-1",
		"zfs destroy -r " + top,
	}
	m := slices.DeleteFunc(mutations(run.calls), func(c string) bool { return strings.HasPrefix(c, "zfs get") })
	if !reflect.DeepEqual(m, want) {
		t.Errorf("mutations =\n%s\nwant\n%s", strings.Join(m, "\n"), strings.Join(want, "\n"))
	}
}

// Review fix G1: a rollback releases Skep's holds on the dataset's newer
// snapshots first, and only those; then zfs rollback -r (never -R).
func TestRollbackReplicaReleasesNewer(t *testing.T) {
	ctx := context.Background()
	h, run, top := replicaHost(t, guestR)
	run.answers["zfs list -H -p -t snapshot -o "+listCols+" -r "+top] = zline(top+"@skep-repl-1", "snapshot", "createtxg", "5", "guid", "77", "userrefs", "1") +
		zline(top+"@skep-repl-2", "snapshot", "createtxg", "7", "guid", "80", "userrefs", "1") +
		zline(top+"/disk0@skep-repl-1", "snapshot", "createtxg", "5", "guid", "78", "userrefs", "1") +
		zline(top+"/disk0@hand", "snapshot", "createtxg", "6", "guid", "79") +
		zline(top+"/disk0@skep-repl-2", "snapshot", "createtxg", "7", "guid", "81", "userrefs", "1")
	if err := h.RollbackReplica(ctx, "skeptest", guestR, "disk0", 1); err != nil {
		t.Fatal(err)
	}
	want := []string{"zfs release skep-repl " + top + "/disk0@skep-repl-2", "zfs rollback -r " + top + "/disk0@skep-repl-1"}
	if m := mutations(run.calls); !reflect.DeepEqual(m, want) {
		t.Errorf("mutations =\n%s\nwant\n%s", strings.Join(m, "\n"), strings.Join(want, "\n"))
	}
}

// V1: the receiver's operations, the discard's destroy and the replica's
// rollback refuse a bad guest ID or dataset name before running anything,
// and a replica whose skep:replica_of names another guest.
func TestReplicaRefusals(t *testing.T) {
	ctx := context.Background()
	h, run, _ := replicaHost(t, guestR)
	bad := []string{"abc", guestR + "/x", "..", guestR + "@x", guestR + ".next", "vm/" + guestR, "jail/" + guestR, strings.ToUpper(guestR), ""}
	for _, id := range bad {
		run.calls = nil
		errs := []error{
			func() error { _, err := h.ReplicaTree(ctx, "skeptest", id, ReplicaMain); return err }(),
			h.Receive(ctx, "skeptest", id, ReplicaNext, "", "filesystem", strings.NewReader("")),
			h.RenameReplica(ctx, "skeptest", id, ReplicaNext, ReplicaMain),
			h.HoldReplica(ctx, "skeptest", id, ReplicaMain, 1),
			h.DropReplicaSnapshot(ctx, "skeptest", id, ReplicaMain, 1),
			h.RollbackReplica(ctx, "skeptest", id, "", 1),
			h.DestroyReplica(ctx, "skeptest", id, ReplicaMain),
		}
		for i, err := range errs {
			if err == nil {
				t.Errorf("id %q: operation %d accepted", id, i)
			}
		}
		if len(run.calls) != 0 {
			t.Errorf("id %q: commands ran: %v", id, run.calls)
		}
	}
	for _, rel := range []string{"../x", "disk0/x", "disk", "x", "disk999999"} {
		run.calls = nil
		if err := h.Receive(ctx, "skeptest", guestR, ReplicaMain, rel, "volume", strings.NewReader("")); err == nil {
			t.Errorf("rel %q received", rel)
		}
		if err := h.RollbackReplica(ctx, "skeptest", guestR, rel, 1); err == nil {
			t.Errorf("rel %q rolled back", rel)
		}
		if m := mutations(run.calls); len(m) != 0 {
			t.Errorf("rel %q: commands ran: %v", rel, m)
		}
	}
	if err := h.Receive(ctx, "skeptest", guestR, ReplicaSlot("/x"), "", "filesystem", strings.NewReader("")); err == nil {
		t.Error("a bad slot was accepted")
	}
	if err := h.Receive(ctx, "skeptest", guestR, ReplicaMain, "", "volume", strings.NewReader("")); err == nil {
		t.Error("a volume as the replica's top was accepted")
	}
	// Another guest's replica_of: nothing is held, rolled back or destroyed.
	h, run, _ = replicaHost(t, "11111111-2222-4333-8444-555555555555")
	for i, err := range []error{
		h.HoldReplica(ctx, "skeptest", guestR, ReplicaMain, 1),
		h.RollbackReplica(ctx, "skeptest", guestR, "disk0", 1),
		h.DestroyReplica(ctx, "skeptest", guestR, ReplicaMain),
		h.RenameReplica(ctx, "skeptest", guestR, ReplicaMain, ReplicaOld),
	} {
		if err == nil {
			t.Errorf("operation %d accepted on another guest's replica", i)
		}
	}
	if m := slices.DeleteFunc(mutations(run.calls), func(c string) bool { return strings.HasPrefix(c, "zfs get") }); len(m) != 0 {
		t.Errorf("commands ran: %v", m)
	}
}

// V4: a held replication snapshot of the guest present.
func TestHeldReplicationSnapshotPresent(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	ds := "skeptest/skep/vm/" + vmA

	t.Run("rollback to the latest user snapshot, a newer replication snapshot", func(t *testing.T) {
		h, run, _ := vmTree(t, threeSnaps(ds, "")+replTree(ds, 1, "200", "1"))
		destroyed, err := h.Rollback(ctx, "skeptest", o, snap3, false)
		if err != nil || len(destroyed) != 3 {
			t.Fatalf("rollback = %d, %v; no destroy_newer is needed for replication snapshots", len(destroyed), err)
		}
		want := []string{
			"zfs release skep-repl " + ds + "/disk0@skep-repl-1", "zfs release skep-repl " + ds + "/disk1@skep-repl-1",
			"zfs release skep-repl " + ds + "@skep-repl-1",
			"zfs rollback -r " + ds + "@skep-" + snap3, "zfs rollback -r " + ds + "/disk0@skep-" + snap3,
			"zfs rollback -r " + ds + "/disk1@skep-" + snap3,
		}
		if m := mutations(run.calls); !reflect.DeepEqual(m, want) {
			t.Errorf("mutations =\n%s", strings.Join(m, "\n"))
		}
	})
	t.Run("rollback to an older one without destroy_newer is still refused", func(t *testing.T) {
		h, run, _ := vmTree(t, threeSnaps(ds, "")+replTree(ds, 1, "200", "1"))
		if _, err := h.Rollback(ctx, "skeptest", o, snap1, false); err == nil {
			t.Fatal("accepted")
		}
		if m := mutations(run.calls); len(m) != 0 {
			t.Errorf("commands ran: %v", m)
		}
	})
	t.Run("rollback with destroy_newer", func(t *testing.T) {
		h, run, _ := vmTree(t, threeSnaps(ds, "")+replTree(ds, 1, "200", "1"))
		destroyed, err := h.Rollback(ctx, "skeptest", o, snap1, true)
		if err != nil || len(destroyed) != 9 {
			t.Fatalf("rollback = %d, %v", len(destroyed), err)
		}
		if m := mutations(run.calls); len(m) != 6 || !strings.HasPrefix(m[0], "zfs release") || m[3] != "zfs rollback -r "+ds+"@skep-"+snap1 {
			t.Errorf("mutations = %v", m)
		}
	})
	t.Run("an older replication snapshot is left alone", func(t *testing.T) {
		h, run, _ := vmTree(t, replTree(ds, 1, "90", "1")+threeSnaps(ds, ""))
		if _, err := h.Rollback(ctx, "skeptest", o, snap3, false); err != nil {
			t.Fatal(err)
		}
		for _, c := range mutations(run.calls) {
			if strings.Contains(c, "skep-repl") || strings.Contains(c, " -r ") {
				t.Errorf("touched: %q", c)
			}
		}
	})
	t.Run("delete of a VM", func(t *testing.T) {
		h, run, _ := vmTree(t, replTree(ds, 1, "200", "1"))
		if _, err := h.DestroyVM(ctx, "skeptest", vmA); err != nil {
			t.Fatal(err)
		}
		m := mutations(run.calls)
		if len(m) != 4 || !strings.HasPrefix(m[0], "zfs release skep-repl ") || m[3] != "zfs destroy -r "+ds {
			t.Errorf("mutations = %v", m)
		}
	})
	t.Run("delete of a VM with another hold", func(t *testing.T) {
		// A hold under another tag stays; the destroy fails as ZFS says.
		h, run, _ := vmTree(t, replTree(ds, 1, "200", "1"))
		run.answers["zfs release skep-repl "+ds+"@skep-repl-1"] = &CommandError{Name: "zfs", ExitCode: 1, Stderr: "cannot release hold from snapshot: no such tag on this dataset"}
		run.answers["zfs destroy -r "+ds] = &CommandError{Name: "zfs", ExitCode: 1, Stderr: "it's being held"}
		if _, err := h.DestroyVM(ctx, "skeptest", vmA); err == nil {
			t.Fatal("destroyed")
		}
	})
	t.Run("a removed disk's volume", func(t *testing.T) {
		vds := ds + "/disk1"
		run := &script{answers: map[string]any{
			"zfs list -H -p -t filesystem,volume -o " + listCols + " " + vds: vol(vds, vmA, diskA1, 12),
			"zfs list -H -p -t snapshot -o " + listCols + " -d 1 " + vds:     replLine(vds, 1, "200", "1"),
		}}
		h := testHost(t, run, true)
		if _, err := h.DestroyVolume(ctx, VolumeSpec{Pool: "skeptest", VMID: vmA, DiskID: diskA1, Slot: 1}); err != nil {
			t.Fatal(err)
		}
		want := []string{"zfs release skep-repl " + vds + "@skep-repl-1", "zfs destroy " + vds + "@skep-repl-1", "zfs destroy " + vds}
		if m := mutations(run.calls); !reflect.DeepEqual(m, want) {
			t.Errorf("mutations = %v", m)
		}
	})
	t.Run("a clone of a user snapshot", func(t *testing.T) {
		h, run, _ := vmTree(t, threeSnaps(ds, "")+replTree(ds, 1, "200", "1"))
		run.answers["zfs list -H -p -t filesystem,volume -o "+listCols+" -r skeptest/skep/vm/"+vmB] = noSuchDataset()
		run.answers["zfs list -H -p -t filesystem,volume -o "+listCols+" skeptest/skep/vm/"+vmB] = noSuchDataset()
		_, _ = h.CloneVM(ctx, CloneSpec{Pool: "skeptest", SourceVMID: vmA, SnapshotID: snap2, TargetVMID: vmB,
			Disks: map[int]string{0: diskA, 1: diskA1}})
		if !slices.ContainsFunc(run.calls, func(c string) bool { return strings.HasPrefix(c, "zfs clone") }) {
			t.Fatalf("no clone ran: %v", run.calls)
		}
		for _, c := range mutations(run.calls) {
			if strings.Contains(c, "skep-repl") || strings.HasPrefix(c, "zfs release") || strings.HasPrefix(c, "zfs destroy") {
				t.Errorf("a clone touched a replication snapshot: %q", c)
			}
		}
	})
	t.Run("delete of a jail", func(t *testing.T) {
		jds := "skeptest/skep/jail/" + ctrA
		h, run, _ := jailHost(t)
		h.sys.(fakeSystem).oids[sysctlNCPU] = 4
		jailNotRunning(run)
		h.mounts = &fakeMounts{run: run}
		run.answers["zfs list -H -p -t filesystem,volume -o "+listCols+" -r "+jds] = zline(jds, "filesystem", "skep:container_id", ctrA)
		run.answers["zfs list -H -p -t snapshot -o "+listCols+" -d 1 "+jds] = zline(jds+"@skep-repl-4", "snapshot", "createtxg", "5",
			"skep:container_id", ctrA, "skep:replication", ctrA, "guid", "1", "userrefs", "1")
		if _, err := h.DestroyJailRoot(ctx, "skeptest", ctrA); err != nil {
			t.Fatal(err)
		}
		r := slices.Index(run.calls, "zfs release skep-repl "+jds+"@skep-repl-4")
		d := slices.Index(run.calls, "zfs destroy -r "+jds)
		if r < 0 || d < 0 || r > d {
			t.Fatalf("want the release before the destroy: %v", run.calls)
		}
	})
}

// V1 of the review fixes, F1 (b, c, d): a slot is destroyed whatever its
// top holds, after only its top was checked; one descendant of the ready
// replica is destroyed by its own name; the replicas' parent never has a
// mount point.
func TestReplicaDestroyWithDescendants(t *testing.T) {
	ctx := context.Background()
	top := "skeptest/skep/replica/" + guestR
	list := "zfs list -H -p -t filesystem,volume -o " + listCols + " "
	snaps := "zfs list -H -p -t snapshot -o " + listCols + " -r "
	host := func(replicaOf, source string) (*host, *script) {
		run := &script{answers: map[string]any{
			list + top:              zline(top, "filesystem", "skep:replica_of", replicaOf),
			list + top + "/odd/kid": zline(top+"/odd/kid", "filesystem", "skep:replica_of", replicaOf),
			list + "-r " + top: zline(top, "filesystem", "skep:replica_of", replicaOf) +
				zline(top+"/odd", "filesystem", "skep:replica_of", replicaOf) + zline(top+"/odd/kid", "volume", "skep:replica_of", replicaOf),
			"zfs get -H -o value,source skep:replica_of " + top: replicaOf + "\t" + source + "\n",
			snaps + top: zline(top+"@skep-repl-1", "snapshot", "createtxg", "5", "userrefs", "1") +
				zline(top+"/odd/kid@x", "snapshot", "createtxg", "6", "userrefs", "1"),
			snaps + top + "/odd/kid": zline(top+"/odd/kid@x", "snapshot", "createtxg", "6", "userrefs", "1"),
		}}
		return testHost(t, run, true), run
	}
	h, run := host(guestR, "local")
	if c, err := h.ReplicaContents(ctx, "skeptest", guestR, ReplicaMain); err != nil || len(c.Datasets) != 3 || len(c.Snapshots) != 2 {
		t.Fatalf("contents = %+v, %v", c, err)
	}
	if _, err := h.ReplicaTree(ctx, "skeptest", guestR, ReplicaMain); err == nil {
		t.Fatal("ReplicaTree accepted a dataset that is not the top or a disk")
	}
	if err := h.DestroyReplica(ctx, "skeptest", guestR, ReplicaMain); err != nil {
		t.Fatal(err)
	}
	if err := h.DestroyReplicaDescendant(ctx, "skeptest", guestR, top+"/odd/kid"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"zfs release skep-repl " + top + "@skep-repl-1", "zfs release skep-repl " + top + "/odd/kid@x", "zfs destroy -r " + top,
		"zfs release skep-repl " + top + "/odd/kid@x", "zfs destroy -r " + top + "/odd/kid",
	}
	if m := slices.DeleteFunc(mutations(run.calls), func(c string) bool { return strings.HasPrefix(c, "zfs get") }); !reflect.DeepEqual(m, want) {
		t.Errorf("mutations =\n%s\nwant\n%s", strings.Join(m, "\n"), strings.Join(want, "\n"))
	}
	run.calls = nil
	for _, name := range []string{top, top + "x/kid", "skeptest/skep/replica/11111111-2222-4333-8444-555555555555/kid", top + "/kid@x", ""} {
		if err := h.DestroyReplicaDescendant(ctx, "skeptest", guestR, name); err == nil {
			t.Errorf("descendant %q destroyed", name)
		}
	}
	// A top whose skep:replica_of names another guest, or only inherits it.
	for _, c := range [][2]string{{"11111111-2222-4333-8444-555555555555", "local"}, {guestR, "inherited from skeptest/skep/replica"}} {
		h, r := host(c[0], c[1])
		if h.DestroyReplica(ctx, "skeptest", guestR, ReplicaMain) == nil || h.DestroyReplicaDescendant(ctx, "skeptest", guestR, top+"/odd/kid") == nil {
			t.Errorf("%v: accepted", c)
		}
		run.calls = append(run.calls, r.calls...)
	}
	if m := slices.DeleteFunc(mutations(run.calls), func(c string) bool { return strings.HasPrefix(c, "zfs get") }); len(m) != 0 {
		t.Errorf("commands ran: %v", m)
	}
}

// F1 (d): the parent is created with mountpoint=none, and an existing one
// with another value is set to none; a missing one is left missing.
func TestProtectReplicaParent(t *testing.T) {
	ctx := context.Background()
	parent := "skeptest/skep/replica"
	for _, c := range []struct {
		exists bool
		value  string
		want   []string
	}{
		{true, "/skep/replica\n", []string{"zfs set mountpoint=none " + parent}},
		{true, "none\n", nil},
		{false, "", nil},
	} {
		run := &script{answers: map[string]any{"zfs get -H -o value mountpoint " + parent: c.value}}
		if c.exists {
			run.answers["zfs list -H -p -t filesystem,volume -o "+listCols+" "+parent] = fsys(parent, "", 1)
		} else {
			run.answers["zfs list -H -p -t filesystem,volume -o "+listCols+" "+parent] = noSuchDataset()
		}
		if err := testHost(t, run, true).ProtectReplicaParent(ctx, "skeptest"); err != nil {
			t.Fatal(err)
		}
		if m := slices.DeleteFunc(mutations(run.calls), func(c string) bool { return strings.HasPrefix(c, "zfs get") }); !slices.Equal(m, c.want) {
			t.Errorf("%+v: mutations = %v", c, m)
		}
	}
}
