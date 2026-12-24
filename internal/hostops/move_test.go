package hostops

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/pkg/models"
)

// moveHost is a host whose VM vmA is in its own place with the replication
// snapshots 2 and 3 (3 held) and extra snapshot lines; after the rename
// into replica/<id> the lists answer from there.
func moveHost(t *testing.T, extra string) (*host, *script, string, string) {
	t.Helper()
	ds := "skeptest/skep/vm/" + vmA
	rep := "skeptest/skep/replica/" + vmA
	dsList := "zfs list -H -p -t filesystem,volume -o " + listCols + " "
	snList := "zfs list -H -p -t snapshot -o " + listCols + " -r "
	repLines := func(owner string) string {
		var b strings.Builder
		for _, c := range []struct{ name, typ string }{{rep, "filesystem"}, {rep + "/disk0", "volume"}, {rep + "/disk1", "volume"}} {
			kv := []string{"createtxg", "10", "skep:replica_of", vmA}
			if owner != "" {
				kv = append(kv, "skep:vm_id", owner)
			}
			b.WriteString(zline(c.name, c.typ, kv...))
		}
		return b.String()
	}
	run := &script{answers: map[string]any{
		dsList + "-r " + ds:              fsys(ds, vmA, 10) + vol(ds+"/disk0", vmA, diskA, 11) + vol(ds+"/disk1", vmA, diskA1, 12),
		dsList + ds:                      fsys(ds, vmA, 10),
		snList + ds:                      replTree(ds, 2, "100", "0") + replTree(ds, 3, "110", "1") + extra,
		dsList + rep:                     noSuchDataset(),
		dsList + rep + ".next":           noSuchDataset(),
		dsList + rep + ".old":            noSuchDataset(),
		dsList + "skeptest/skep":         fsys("skeptest/skep", "", 1),
		dsList + "skeptest/skep/replica": fsys("skeptest/skep/replica", "", 2),
		"zfs get -H -o value mountpoint skeptest/skep/replica": "none\n",
	}}
	h := testHost(t, run, true)
	run.onRun = func(call string) {
		if call == "zfs rename "+ds+" "+rep {
			run.answers[dsList+"-r "+ds] = noSuchDataset()
			run.answers[dsList+ds] = noSuchDataset()
			run.answers[dsList+rep] = repLines(vmA)[:strings.Index(repLines(vmA), "\n")+1]
			run.answers[dsList+"-r "+rep] = repLines(vmA)
			run.answers[snList+rep] = zline(rep+"@skep-repl-3", "snapshot", "createtxg", "110", "guid", "9110", "userrefs", "1") +
				zline(rep+"/disk0@skep-repl-3", "snapshot", "createtxg", "110", "guid", "9110", "userrefs", "1") +
				zline(rep+"/disk1@skep-repl-3", "snapshot", "createtxg", "110", "guid", "9110", "userrefs", "1")
		}
	}
	return h, run, ds, rep
}

// D19 steps 3 to 5, D21 (V5, V12): a VM's tree becomes a replica: Skep's
// older replication snapshot destroyed by name, a replica's protection,
// skep:replica_of on the top, the rename into the empty replica place, the
// owner properties removed and each dataset rolled back to the base. No
// dataset is destroyed; never -R, -f or receive -F.
func TestGuestToReplicaCommands(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	h, run, ds, rep := moveHost(t, "")
	if err := h.GuestToReplica(ctx, "skeptest", o, 3, false); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"zfs destroy " + ds + "/disk1@skep-repl-2", "zfs destroy " + ds + "/disk0@skep-repl-2", "zfs destroy " + ds + "@skep-repl-2",
		"zfs set canmount=off " + ds, "zfs set readonly=on " + ds, "zfs set exec=off " + ds, "zfs set setuid=off " + ds, "zfs set devices=off " + ds,
		"zfs set readonly=on " + ds + "/disk0", "zfs set volmode=none " + ds + "/disk0",
		"zfs set readonly=on " + ds + "/disk1", "zfs set volmode=none " + ds + "/disk1",
		"zfs set skep:replica_of=" + vmA + " " + ds,
		"zfs rename " + ds + " " + rep,
		"zfs inherit skep:vm_id " + rep, "zfs inherit skep:disk_id " + rep,
		"zfs inherit skep:vm_id " + rep + "/disk0", "zfs inherit skep:disk_id " + rep + "/disk0",
		"zfs inherit skep:vm_id " + rep + "/disk1", "zfs inherit skep:disk_id " + rep + "/disk1",
		"zfs rollback -r " + rep + "@skep-repl-3", "zfs rollback -r " + rep + "/disk0@skep-repl-3", "zfs rollback -r " + rep + "/disk1@skep-repl-3",
	}
	m := mutations(run.calls)
	var noGet []string
	for _, c := range m {
		if !strings.HasPrefix(c, "zfs get ") {
			noGet = append(noGet, c)
		}
	}
	// The three destroys are of different datasets: their order is free.
	if len(noGet) > 3 {
		slices.Sort(noGet[:3])
		slices.Sort(want[:3])
	}
	if !reflect.DeepEqual(noGet, want) {
		t.Errorf("commands =\n%s\nwant\n%s", strings.Join(noGet, "\n"), strings.Join(want, "\n"))
	}
	for _, c := range m {
		if strings.Contains(c, " -R") || strings.Contains(c, " -f") || strings.Contains(c, "receive") ||
			(strings.HasPrefix(c, "zfs destroy") && !strings.Contains(c, "@")) {
			t.Errorf("a forbidden command: %s", c)
		}
	}
	// Repeated after the rename: only what is left (the inherits and the
	// rollback), never a second rename.
	run.calls = nil
	if err := h.GuestToReplica(ctx, "skeptest", o, 3, false); err != nil {
		t.Fatal(err)
	}
	for _, c := range mutations(run.calls) {
		if strings.HasPrefix(c, "zfs rename") || strings.HasPrefix(c, "zfs destroy") || strings.HasPrefix(c, "zfs set") {
			t.Errorf("the repeat ran %s", c)
		}
	}
}

// D12: a snapshot of the guest's own is refused without discard; with it,
// a hold under another tag is refused; neither changes anything.
func TestGuestToReplicaSnapshotRefusals(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	ds := "skeptest/skep/vm/" + vmA
	hand := zline(ds+"@hand", "snapshot", "createtxg", "105", "skep:vm_id", vmA, "skep:snapshot_id", diskA, "guid", "9105", "userrefs", "1")
	h, run, _, _ := moveHost(t, hand)
	err := h.GuestToReplica(ctx, "skeptest", o, 3, false)
	var me *models.Error
	if !errors.As(err, &me) || me.Code != models.CodeMoveRefused || me.Details["reason"] != models.ReasonHasSnapshots {
		t.Fatalf("without discard: %v", err)
	}
	run.answers["zfs holds -H "+ds+"@hand"] = ds + "@hand\tbackup-keep\tThu Dec 18 10:00 2026\n"
	err = h.GuestToReplica(ctx, "skeptest", o, 3, true)
	if !errors.As(err, &me) || me.Details["reason"] != models.ReasonHeld || me.Details["tag"] != "backup-keep" {
		t.Fatalf("a foreign hold: %v", err)
	}
	for _, c := range mutations(run.calls) {
		if !strings.HasPrefix(c, "zfs get ") && !strings.HasPrefix(c, "zfs holds ") {
			t.Errorf("a refusal ran %s", c)
		}
	}
	// Skep's own hold only: the snapshot goes, by its name.
	run.calls = nil
	run.answers["zfs holds -H "+ds+"@hand"] = ds + "@hand\tskep-repl\tThu Dec 18 10:00 2026\n"
	if err := h.GuestToReplica(ctx, "skeptest", o, 3, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(run.calls, "\n"), "zfs destroy "+ds+"@hand") {
		t.Error("the snapshot was not destroyed by name")
	}
	// Both places taken: refused before any change.
	h, run, _, rep := moveHost(t, "")
	run.answers["zfs list -H -p -t filesystem,volume -o "+listCols+" "+rep] = fsys(rep, "", 1)
	if err := h.GuestToReplica(ctx, "skeptest", o, 3, false); err == nil {
		t.Error("converted with both places taken")
	}
	if m := mutations(run.calls); len(m) != 0 {
		t.Errorf("ran %v", m)
	}
}

// D16 steps 3 to 5 (V5, V12): a replica becomes the VM: the older
// replication snapshot dropped by name, the guest's own properties and its
// owner properties with the disk IDs, skep:replication on the base, the
// rename into the empty place and skep:replica_of removed.
func TestReplicaToGuestCommands(t *testing.T) {
	ctx := context.Background()
	o := Owner{Kind: OwnerVM, ID: vmA}
	ds := "skeptest/skep/vm/" + vmA
	rep := "skeptest/skep/replica/" + vmA
	dsList := "zfs list -H -p -t filesystem,volume -o " + listCols + " "
	snList := "zfs list -H -p -t snapshot -o " + listCols + " -r "
	lines := func(top string, owner bool) string {
		var b strings.Builder
		for _, c := range []struct{ rel, typ, disk string }{{"", "filesystem", ""}, {"/disk0", "volume", diskA}, {"/disk1", "volume", diskA1}} {
			kv := []string{"createtxg", "10", "skep:replica_of", vmA}
			if owner {
				kv = append(kv, "skep:vm_id", vmA)
				if c.disk != "" {
					kv = append(kv, "skep:disk_id", c.disk)
				}
			}
			b.WriteString(zline(top+c.rel, c.typ, kv...))
		}
		return b.String()
	}
	snaps := func(top string, ns ...string) string {
		var b strings.Builder
		for _, n := range ns {
			for _, rel := range []string{"", "/disk0", "/disk1"} {
				b.WriteString(zline(top+rel+"@skep-repl-"+n, "snapshot", "createtxg", "10"+n, "guid", "9"+n, "userrefs", "1"))
			}
		}
		return b.String()
	}
	run := &script{answers: map[string]any{
		dsList + "-r " + rep:   lines(rep, false),
		dsList + rep:           lines(rep, false)[:strings.Index(lines(rep, false), "\n")+1],
		snList + rep:           snaps(rep, "2", "3"),
		dsList + rep + ".next": noSuchDataset(),
		dsList + rep + ".old":  noSuchDataset(),
		dsList + ds:            noSuchDataset(),
	}}
	run.onRun = func(call string) {
		if call == "zfs rename "+rep+" "+ds {
			run.answers[dsList+"-r "+rep], run.answers[dsList+rep] = noSuchDataset(), noSuchDataset()
			run.answers[dsList+ds] = lines(ds, true)[:strings.Index(lines(ds, true), "\n")+1]
			run.answers[dsList+"-r "+ds] = lines(ds, true)
			run.answers[snList+ds] = snaps(ds, "3")
		}
		if call == "zfs inherit skep:replica_of "+ds {
			run.answers[dsList+ds] = fsys(ds, vmA, 10)
			run.answers[dsList+"-r "+ds] = fsys(ds, vmA, 10) + vol(ds+"/disk0", vmA, diskA, 11) + vol(ds+"/disk1", vmA, diskA1, 12)
		}
	}
	h := testHost(t, run, true)
	disks := map[string]string{"disk0": diskA, "disk1": diskA1}
	if err := h.ReplicaToGuest(ctx, "skeptest", o, 3, disks); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range mutations(run.calls) {
		if !strings.HasPrefix(c, "zfs get ") {
			got = append(got, c)
		}
	}
	joined := strings.Join(got, "\n")
	for _, want := range []string{
		"zfs release skep-repl " + rep + "@skep-repl-2", "zfs destroy " + rep + "/disk1@skep-repl-2",
		"zfs set skep:vm_id=" + vmA + " " + rep, "zfs set skep:disk_id=" + diskA + " " + rep + "/disk0",
		"zfs set skep:disk_id=" + diskA1 + " " + rep + "/disk1",
		"zfs set skep:replication=" + vmA + " " + rep + "@skep-repl-3", "zfs set skep:replication=" + vmA + " " + rep + "/disk1@skep-repl-3",
		"zfs rename " + rep + " " + ds, "zfs inherit skep:replica_of " + ds,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
	if strings.Index(joined, "zfs rename") > strings.Index(joined, "zfs inherit skep:replica_of") {
		t.Error("skep:replica_of removed before the rename")
	}
	for _, c := range got {
		if strings.Contains(c, "@skep-repl-3") && (strings.HasPrefix(c, "zfs destroy") || strings.HasPrefix(c, "zfs release")) {
			t.Errorf("the base was touched: %s", c)
		}
		if strings.Contains(c, " -R") || strings.Contains(c, " -f") || (strings.HasPrefix(c, "zfs destroy") && !strings.Contains(c, "@")) {
			t.Errorf("a forbidden command: %s", c)
		}
	}
	// A disk without its new ID: refused before the owner properties.
	run.calls = nil
	run.answers[dsList+"-r "+rep], run.answers[dsList+rep] = lines(rep, false), lines(rep, false)[:strings.Index(lines(rep, false), "\n")+1]
	run.answers[dsList+ds] = noSuchDataset()
	run.answers[snList+rep] = snaps(rep, "3")
	if err := h.ReplicaToGuest(ctx, "skeptest", o, 3, map[string]string{"disk0": diskA}); err == nil {
		t.Error("activated without a disk ID")
	}
	if strings.Contains(strings.Join(run.calls, "\n"), "zfs rename") {
		t.Error("renamed without a disk ID")
	}
}

// The review's fix F1: a dataset the guest would go under that is missing
// is no refusal; one whose key is not loaded, that is encrypted while the
// replica is not, or that is not the private jails directory, is refused
// parent_unusable. Nothing is changed.
func TestCheckGuestParent(t *testing.T) {
	ctx := context.Background()
	root, rep := "skeptest/skep", "skeptest/skep/replica/"+vmA
	dsList := "zfs list -H -p -t filesystem,volume -o " + listCols + " "
	ds := func(name, enc, key string) string {
		return zline(name, "filesystem", "encryption", enc, "keystatus", key)
	}
	mount := func(run *script, name, mounted, mp string) {
		run.answers["zfs get -H -p -o value mounted,mountpoint "+name] = mounted + "\n" + mp + "\n"
	}
	dir := t.TempDir() // 0755 and not root's: not a private directory
	for _, c := range []struct {
		name, kind string
		prep       func(run *script)
		refused    string // the dataset or directory named, "" when accepted
	}{
		{"no root", OwnerVM, func(run *script) { run.answers[dsList+root] = noSuchDataset() }, ""},
		{"no vm", OwnerVM, func(run *script) { run.answers[dsList+root+"/vm"] = noSuchDataset() }, ""},
		{"no jail", OwnerContainer, func(run *script) { run.answers[dsList+root+"/jail"] = noSuchDataset() }, ""},
		{"vm", OwnerVM, func(*script) {}, ""},
		{"root locked", OwnerVM, func(run *script) { run.answers[dsList+root] = ds(root, "aes-256-gcm", "unavailable") }, root},
		{"vm locked", OwnerVM, func(run *script) { run.answers[dsList+root+"/vm"] = ds(root+"/vm", "aes-256-gcm", "unavailable") }, root + "/vm"},
		{"vm encrypted", OwnerVM, func(run *script) { run.answers[dsList+root+"/vm"] = ds(root+"/vm", "aes-256-gcm", "available") }, root + "/vm"},
		{"both encrypted", OwnerVM, func(run *script) {
			run.answers[dsList+root+"/vm"] = ds(root+"/vm", "aes-256-gcm", "available")
			run.answers[dsList+rep] = ds(rep, "aes-256-gcm", "available")
		}, ""},
		{"jail not mounted", OwnerContainer, func(run *script) { mount(run, root+"/jail", "no", dir) }, root + "/jail"},
		{"jail not private", OwnerContainer, func(run *script) { mount(run, root+"/jail", "yes", dir) }, dir},
	} {
		t.Run(c.name, func(t *testing.T) {
			run := &script{answers: map[string]any{
				dsList + rep: ds(rep, "off", "-"), dsList + root: ds(root, "off", "-"),
				dsList + root + "/vm": ds(root+"/vm", "off", "-"), dsList + root + "/jail": ds(root+"/jail", "off", "-"),
			}}
			c.prep(run)
			err := testHost(t, run, true).CheckGuestParent(ctx, "skeptest", Owner{Kind: c.kind, ID: vmA})
			for _, call := range run.calls {
				if !strings.HasPrefix(call, "zfs list ") && !strings.HasPrefix(call, "zfs get ") {
					t.Errorf("a check ran %s", call)
				}
			}
			if c.refused == "" {
				if err != nil {
					t.Fatalf("refused: %v\n%s", err, strings.Join(run.calls, "\n"))
				}
				return
			}
			var me *models.Error
			if !errors.As(err, &me) || me.Code != models.CodeActivationRefused || me.Details["reason"] != models.ReasonParentUnusable ||
				!strings.Contains(me.Message, c.refused) {
				t.Fatalf("error %v, want parent_unusable naming %s\n%s", err, c.refused, strings.Join(run.calls, "\n"))
			}
		})
	}
}
