package hostops

import (
	"context"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	backupA = "bbbbbbbb-1111-4222-8333-444444444444"
	taskR   = "eeeeeeee-1111-4222-8333-444444444444"
)

func backupLine(ds string, owner string) string {
	return zline(ds+"@skep-backup-"+backupA, "snapshot", "createtxg", "200", "skep:vm_id", owner, "guid", "55")
}

// V2 (D4, D6, D16): every zfs command a backup and a restore run, with
// the names each takes from OwnerDataset.
//
//	zfs snapshot -r -o skep:backup=<G> <top>@skep-backup-<id>     OwnerDataset, BackupSnapshotName
//	zfs send -n -P <ds>@skep-backup-<id>                          OwnerDataset + childName, a listed backup snapshot
//	zfs send <ds>@skep-backup-<id>                                the same
//	zfs get -H -o value skep:backup <snapshot>, zfs destroy <snapshot>  a listed backup snapshot, children first
//	zfs receive -u -o ... -o skep:vm_id=<G> [-o skep:disk_id=<D>] <top>.restoring-<task>[/disk<n>]
//	zfs set / inherit ... <restoring dataset>, zfs rename <restoring top> <top>
func TestBackupOwnerCommands(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	ds := "skeptest/skep/vm/" + vmA
	h, run, _ := vmTree(t, backupLine(ds, vmA)+backupLine(ds+"/disk0", vmA)+backupLine(ds+"/disk1", vmA))
	snap := "@skep-backup-" + backupA
	run.answers["zfs send -n -P "+ds+"/disk0"+snap] = "full\tx\t4096\nsize\t4096\n"
	for _, d := range []string{ds, ds + "/disk0", ds + "/disk1"} {
		run.answers["zfs get -H -o value skep:backup "+d+snap] = vmA + "\n"
	}
	if err := h.TakeBackupSnapshot(ctx, "skeptest", o, backupA); err != nil {
		t.Fatal(err)
	}
	if n, err := h.BackupSendSize(ctx, "skeptest", o, "disk0", backupA); err != nil || n != 4096 {
		t.Fatalf("size %d %v", n, err)
	}
	if err := h.BackupSend(ctx, "skeptest", o, "", backupA, io.Discard); err != nil {
		t.Fatal(err)
	}
	if err := h.DropBackupSnapshot(ctx, "skeptest", o, backupA); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"zfs snapshot -r -o skep:backup=" + vmA + " " + ds + snap,
		"zfs send -n -P " + ds + "/disk0" + snap,
		"zfs send " + ds + snap,
		"zfs get -H -o value skep:backup " + ds + "/disk1" + snap,
		"zfs destroy " + ds + "/disk1" + snap,
		"zfs get -H -o value skep:backup " + ds + "/disk0" + snap,
		"zfs destroy " + ds + "/disk0" + snap,
		"zfs get -H -o value skep:backup " + ds + snap,
		"zfs destroy " + ds + snap,
	}
	if m := mutations(run.calls); !reflect.DeepEqual(m, want) {
		t.Errorf("commands =\n%s\nwant\n%s", strings.Join(m, "\n"), strings.Join(want, "\n"))
	}
}

// V2: a user snapshot named like a backup snapshot, or one whose
// skep:backup names another guest, is never sent or destroyed.
func TestBackupOwnerRefusals(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	ds := "skeptest/skep/vm/" + vmA
	snap := "@skep-backup-" + backupA
	h, run, _ := vmTree(t, zline(ds+snap, "snapshot", "createtxg", "200", "skep:vm_id", vmA, "skep:snapshot_id", snap1))
	if err := h.BackupSend(ctx, "skeptest", o, "", backupA, io.Discard); err == nil {
		t.Error("a user snapshot was sent")
	}
	if err := h.DropBackupSnapshot(ctx, "skeptest", o, backupA); err == nil {
		t.Error("a user snapshot was destroyed")
	}
	if m := mutations(run.calls); len(m) != 0 {
		t.Errorf("ran %v", m)
	}
	h, run, _ = vmTree(t, backupLine(ds, vmA))
	run.answers["zfs get -H -o value skep:backup "+ds+snap] = vmB + "\n"
	if err := h.DropBackupSnapshot(ctx, "skeptest", o, backupA); err == nil {
		t.Error("a snapshot naming another guest was destroyed")
	}
	if err := h.TakeBackupSnapshot(ctx, "skeptest", o, "x"); err == nil {
		t.Error("a bad backup ID was accepted")
	}
	for _, c := range mutations(run.calls) {
		if !strings.HasPrefix(c, "zfs get") {
			t.Errorf("ran %s", c)
		}
	}
}

// V2 (D16): a restore receives only into the temporary tree, with B7.3's
// properties and the new guest's; then the guest's own properties and the
// rename into place.
func TestRestoreCommands(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	final := "skeptest/skep/vm/" + vmA
	top := final + ".restoring-" + taskR
	list := "zfs list -H -p -t filesystem,volume -o " + listCols + " "
	run := &script{answers: map[string]any{
		list + final:          noSuchDataset(),
		list + top:            noSuchDataset(),
		list + top + "/disk0": noSuchDataset(),
		list + "-r " + top:    fsys(top, vmA, 10),
		"zfs list -H -p -t filesystem,volume -o " + listCols + " -r " + final: fsys(final, vmA, 10),
	}}
	h := testHost(t, run, true)
	if err := h.ReceiveRestoring(ctx, "skeptest", o, taskR, "", "filesystem", "", strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	if err := h.ReceiveRestoring(ctx, "skeptest", o, taskR, "disk0", "volume", diskA, strings.NewReader("")); err != nil {
		t.Fatal(err)
	}
	run.answers[list+"-r "+top] = fsys(top, vmA, 10) + vol(top+"/disk0", vmA, diskA, 11)
	if _, err := h.FinishRestore(ctx, "skeptest", o, taskR); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"zfs receive -u -o canmount=off -o readonly=on -o exec=off -o setuid=off -o devices=off -o skep:vm_id=" + vmA +
			" -x mountpoint -x sharenfs -x sharesmb " + top,
		"zfs receive -u -o readonly=on -o volmode=none -o skep:vm_id=" + vmA + " -o skep:disk_id=" + diskA + " " + top + "/disk0",
		"zfs inherit exec " + top, "zfs inherit setuid " + top, "zfs inherit devices " + top, "zfs inherit readonly " + top,
		"zfs set volmode=dev " + top + "/disk0", "zfs inherit readonly " + top + "/disk0",
		"zfs rename " + top + " " + final,
	}
	if m := mutations(run.calls); !reflect.DeepEqual(m, want) {
		t.Errorf("commands =\n%s\nwant\n%s", strings.Join(m, "\n"), strings.Join(want, "\n"))
	}
	// The replication receive keeps its argument order (B7.3).
	if a, _ := receiveArgs("volume", vmA); strings.Join(a, " ") != "receive -u -o readonly=on -o volmode=none -o skep:replica_of="+vmA {
		t.Errorf("replication's receive changed: %v", a)
	}
}

// V2: nothing is received over a guest that exists, into a tree holding
// another guest's dataset, or with a disk's shape wrong.
func TestRestoreRefusals(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	final := "skeptest/skep/vm/" + vmA
	top := final + ".restoring-" + taskR
	list := "zfs list -H -p -t filesystem,volume -o " + listCols + " "
	run := &script{answers: map[string]any{
		list + final:       fsys(final, vmA, 10),
		list + top:         noSuchDataset(),
		list + "-r " + top: fsys(top, vmB, 10),
	}}
	h := testHost(t, run, true)
	if err := h.ReceiveRestoring(ctx, "skeptest", o, taskR, "", "filesystem", "", strings.NewReader("")); err == nil {
		t.Error("received while the guest exists")
	}
	run.answers[list+final] = noSuchDataset()
	run.answers[list+top+"/disk0"] = noSuchDataset()
	if err := h.ReceiveRestoring(ctx, "skeptest", o, taskR, "disk0", "volume", diskA, strings.NewReader("")); err == nil {
		t.Error("received a disk under another guest's top")
	}
	if err := h.ReceiveRestoring(ctx, "skeptest", o, taskR, "", "volume", "", strings.NewReader("")); err == nil {
		t.Error("received a top that is a volume")
	}
	if err := h.DestroyRestoring(ctx, "skeptest", o, taskR); err == nil {
		t.Error("destroyed a tree holding another guest's dataset")
	}
	if m := mutations(run.calls); len(m) != 0 {
		t.Errorf("ran %v", m)
	}
}

// Review fix K2 (amendment 5): a backup snapshot the sweep must refuse (no
// skep:backup naming its guest, as a restore of an earlier build left one)
// does not stop the sweep of another guest's, which is destroyed; the
// refused one stays.
func TestSweepBackupSnapshotsGoesOnPastARefusal(t *testing.T) {
	ctx := context.Background()
	const backupB = "bbbbbbbb-2222-4222-8333-444444444444"
	a, b := "skeptest/skep/vm/"+vmA, "skeptest/skep/vm/"+vmB
	snapA, snapB := a+"@skep-backup-"+backupA, b+"@skep-backup-"+backupB
	lineA := zline(snapA, "snapshot", "createtxg", "200", "skep:vm_id", vmA, "guid", "55")
	lineB := zline(snapB, "snapshot", "createtxg", "210", "skep:vm_id", vmB, "guid", "56")
	snaps := "zfs list -H -p -t snapshot -o " + listCols + " -r "
	tree := "zfs list -H -p -t filesystem,volume -o " + listCols + " -r "
	run := &script{answers: map[string]any{
		snaps + "skeptest/skep/vm": lineA + lineB,
		tree + a:                   fsys(a, vmA, 10),
		snaps + a:                  lineA,
		tree + b:                   fsys(b, vmB, 11),
		snaps + b:                  lineB,
		"zfs get -H -o value skep:backup " + snapA: "-\n",
		"zfs get -H -o value skep:backup " + snapB: vmB + "\n",
	}}
	h := testHost(t, run, true)
	done, err := h.SweepBackupSnapshots(ctx, "skeptest", func(string) bool { return false })
	if !reflect.DeepEqual(done, []string{snapB}) {
		t.Errorf("destroyed %v, want %s", done, snapB)
	}
	if err == nil || !strings.Contains(err.Error(), snapA) {
		t.Errorf("error %v, want one naming %s", err, snapA)
	}
	for _, c := range mutations(run.calls) {
		if strings.HasPrefix(c, "zfs destroy") && c != "zfs destroy "+snapB {
			t.Errorf("ran %s", c)
		}
	}
	if !slices.Contains(run.calls, "zfs destroy "+snapB) {
		t.Errorf("calls %v", run.calls)
	}
}
