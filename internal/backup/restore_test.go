package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// backedUp backs the VM up and returns the backup's ID and the file's path.
func (r *rig) backedUp(id, name string) (string, string) {
	r.t.Helper()
	r.addVM(id, name)
	vm := r.guests.vms[id]
	r.guests.vms[id] = vm
	task := r.backup("vm", id)
	if task.Status != models.TaskSucceeded {
		r.t.Fatal(task.ErrorMessage)
	}
	var res models.BackupResult
	json.Unmarshal(task.Result, &res)
	return task.ID, filepath.Join(r.dir, res.File)
}

func (r *rig) restore(req models.AgentRestoreRequest) (models.RestoreStarted, error) {
	return r.svc.Restore(context.Background(), who, req)
}

// V7 (D15, D16, D17): a restore receives each part with the new guest's
// IDs, moves it into place, and writes rows with new IDs and MACs, the
// pool, the media dropped and the template fields empty.
func TestRestoreAsNew(t *testing.T) {
	r := newRig(t)
	id, _ := r.backedUp(vmA, "web")
	started, err := r.restore(models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "web-copy", Pool: "zroot"})
	if err != nil {
		t.Fatal(err)
	}
	task := r.wait(started.Task.ID)
	if task.Status != models.TaskSucceeded {
		t.Fatalf("%s %s", task.Status, task.ErrorMessage)
	}
	var res models.RestoreResult
	json.Unmarshal(task.Result, &res)
	if res.GuestID != started.GuestID || res.GuestID == vmA || res.Name != "web-copy" || res.Pool != "zroot" || res.OriginalGuestID != vmA ||
		res.OriginalName != "web" || !slices.Equal(res.MediaDropped, []string{"install.iso"}) || len(res.Datasets) != 3 {
		t.Fatalf("result %+v", res)
	}
	got, err := r.vms.Get(context.Background(), res.GuestID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Provisioned || got.Name != "web-copy" || len(got.Disks) != 2 || got.Disks[0].Pool != "zroot" || len(got.NICs) != 1 ||
		got.NICs[0].MACAddress == "02:00:00:00:00:01" || got.NICs[0].Bridge != "bridge1" || got.ClonedFromSnapshotID != "" {
		t.Fatalf("rows %+v", got)
	}
	placed := r.host.placed[res.GuestID]
	if string(placed["disk0"]) != "disk0 of web" || !bytes.Equal(placed["disk2"], r.host.streams[vmA]["disk2"]) {
		t.Errorf("received %v", placed)
	}
	for _, d := range got.Disks {
		role := "disk" + map[int]string{0: "0", 2: "2"}[d.Slot]
		if want := res.GuestID + " volume " + d.ID; r.host.props[task.ID+"/"+role] != want {
			t.Errorf("%s received as %q, want %q", role, r.host.props[task.ID+"/"+role], want)
		}
	}
	if r.host.props[task.ID+"/root"] != res.GuestID+" filesystem " {
		t.Errorf("root received as %q", r.host.props[task.ID+"/root"])
	}
	calls := r.host.took()
	if slices.Index(calls, "receive root") > slices.Index(calls, "finish") {
		t.Errorf("calls %v", calls)
	}
}

// V7 (D15): a corrupted or short file submits no zfs receive.
func TestRestoreRefusesACorruptedFile(t *testing.T) {
	r := newRig(t)
	id, file := r.backedUp(vmA, "web")
	b, _ := os.ReadFile(file)
	r.host.forbid = true
	for _, c := range []struct {
		name   string
		change func([]byte) []byte
		reason string
	}{
		{"a byte of disk2", func(b []byte) []byte { b = bytes.Clone(b); b[len(b)-500] ^= 1; return b }, models.ReasonChecksum},
		{"cut short", func(b []byte) []byte { return b[:len(b)-10] }, models.ReasonTruncated},
		{"a byte appended", func(b []byte) []byte { return append(bytes.Clone(b), 1) }, models.ReasonChecksum},
	} {
		os.WriteFile(file, c.change(b), 0o600)
		started, err := r.restore(models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "copy", Pool: "tank"})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		task := r.wait(started.Task.ID)
		wantFailed(t, task, models.CodeRestoreRefused, c.reason)
		if _, err := r.vms.Get(context.Background(), started.GuestID); err == nil {
			t.Errorf("%s: the rows stayed", c.name)
		}
	}
	if c := r.host.took(); slices.ContainsFunc(c, func(s string) bool { return strings.HasPrefix(s, "receive") }) {
		t.Errorf("calls %v", c)
	}
}

// V7 (D16): a restore failing after the first part leaves no temporary
// tree and no rows.
func TestRestoreFailureAfterFirstPart(t *testing.T) {
	r := newRig(t)
	id, _ := r.backedUp(vmA, "web")
	r.host.hooks["receive disk0"] = func(context.Context) error { return os.ErrPermission }
	started, err := r.restore(models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "copy", Pool: "tank"})
	if err != nil {
		t.Fatal(err)
	}
	task := r.wait(started.Task.ID)
	if task.Status != models.TaskFailed || !strings.Contains(task.ErrorMessage, "receive disk0") {
		t.Fatalf("%s %s", task.Status, task.ErrorMessage)
	}
	if len(r.host.restoring) != 0 || r.host.placed[started.GuestID] != nil || !slices.Contains(r.host.took(), "destroy restoring") {
		t.Errorf("left %v %v", r.host.restoring, r.host.took())
	}
	if _, err := r.vms.Get(context.Background(), started.GuestID); err == nil {
		t.Error("the rows stayed")
	}
}

// V7 (D14, D15): refusals before anything is submitted.
func TestRestoreRefusals(t *testing.T) {
	r := newRig(t)
	id, file := r.backedUp(vmA, "web")
	r.host.forbid = true
	nic := r.guests.vms[vmA]
	_ = nic
	for _, c := range []struct {
		req            models.AgentRestoreRequest
		code, reason   string
		notFound, text string
	}{
		{req: models.AgentRestoreRequest{BackupID: id, Kind: "container", Name: "c"}, code: models.CodeRestoreRefused, reason: models.ReasonKind},
		{req: models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "c", Pool: "nope"}, code: models.CodeRestoreRefused, reason: models.ReasonNoPool},
		{req: models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "c", Pool: "dirpool"}, code: models.CodeRestoreRefused, reason: models.ReasonDirectoryPool},
	} {
		_, err := r.restore(c.req)
		wantCode(t, err, c.code, c.reason)
	}
	_, err := r.restore(models.AgentRestoreRequest{BackupID: testGuest, Kind: "vm", Name: "c"})
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("an unknown ID: %v", err)
	}
	o := r.opts
	o.Bridges = nil
	_, err = New(o).Restore(context.Background(), who, models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "c"})
	wantCode(t, err, models.CodeRestoreRefused, models.ReasonMissingBridges)
	o = r.opts
	o.Ops.ZFS = fakePools{free: 10}
	_, err = New(o).Restore(context.Background(), who, models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "c"})
	wantCode(t, err, models.CodeRestoreRefused, models.ReasonNoSpace)
	o = r.opts
	o.Ops.Conf.Pools = []string{"zroot"}
	_, err = New(o).Restore(context.Background(), who, models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "c"})
	wantCode(t, err, models.CodeRestoreRefused, models.ReasonNoPool)

	// A copy of the file at the top level: both listed as duplicates, and
	// the restore refused.
	b, _ := os.ReadFile(file)
	os.WriteFile(filepath.Join(r.dir, filepath.Base(file)), b, 0o600)
	list, err := r.svc.List(context.Background())
	if err != nil || len(list.Items) != 2 || !list.Items[0].Duplicate || !list.Items[1].Duplicate {
		t.Fatalf("list %+v %v", list, err)
	}
	_, err = r.restore(models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "c"})
	wantCode(t, err, models.CodeRestoreRefused, models.ReasonDuplicate)
	// A name taken: refused as a create's is, nothing submitted.
	os.Remove(filepath.Join(r.dir, filepath.Base(file)))
	r.host.forbid = false
	first, err := r.restore(models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "taken"})
	if err != nil {
		t.Fatal(err)
	}
	r.wait(first.Task.ID)
	if _, err := r.restore(models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "taken"}); err == nil {
		t.Error("a taken name was accepted")
	}
}

// V6 (D11): a second restore is refused busy while one runs.
func TestRestoreBusy(t *testing.T) {
	r := newRig(t)
	id, _ := r.backedUp(vmA, "web")
	hold := make(chan struct{})
	r.host.hooks["prepare"] = func(ctx context.Context) error {
		select {
		case <-hold:
		case <-ctx.Done():
		}
		return ctx.Err()
	}
	first, err := r.restore(models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "one"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = r.restore(models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "two"})
	wantCode(t, err, models.CodeRestoreRefused, models.ReasonBusy)
	close(hold)
	if task := r.wait(first.Task.ID); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
}

// D12: the list reads headers only; an unparseable file is listed with its
// error and no ID; a .partial is listed apart.
func TestList(t *testing.T) {
	r := newRig(t)
	id, file := r.backedUp(vmA, "web")
	os.WriteFile(filepath.Join(r.dir, "junk.skepbak"), []byte("not a backup"), 0o600)
	os.WriteFile(filepath.Join(r.dir, vmA, "web-20261201T000000Z-"+testBackup+FileSuffix+PartialSuffix), []byte("xx"), 0o600)
	os.Symlink(file, filepath.Join(r.dir, "link.skepbak"))
	list, err := r.svc.List(context.Background())
	if err != nil || !list.Configured || list.Directory == nil || !list.Directory.OK {
		t.Fatalf("%+v %v", list, err)
	}
	if len(list.Items) != 2 || list.Items[0].Path != "aaaaaaaa-2222-4222-8333-444444444444/"+filepath.Base(file) ||
		list.Items[0].BackupID != id || list.Items[0].Name != "web" || list.Items[0].Kind != "vm" || len(list.Items[0].Datasets) != 3 {
		t.Fatalf("items %+v", list.Items)
	}
	if j := list.Items[1]; j.Path != "junk.skepbak" || j.Error == "" || j.BackupID != "" {
		t.Errorf("junk %+v", j)
	}
	if len(list.Unfinished) != 1 || list.Unfinished[0].SizeBytes != 2 {
		t.Errorf("unfinished %+v", list.Unfinished)
	}
	os.Chmod(r.dir, 0o777)
	list, _ = r.svc.List(context.Background())
	if list.Directory.OK || len(list.Items) != 0 {
		t.Errorf("an unsafe directory: %+v", list)
	}
	_ = hostops.OwnerVM
}

// Review fix K1 (amendment 5): a restored guest keeps no backup snapshot:
// a jail, and a VM with one disk.
func TestRestoreLeavesNoBackupSnapshot(t *testing.T) {
	r := newRig(t)
	r.addVM(vmA, "web")
	vm := r.guests.vms[vmA]
	vm.Disks = vm.Disks[:1]
	r.guests.vms[vmA] = vm
	delete(r.host.streams[vmA], "disk2")
	r.guests.containers[jailA] = models.Container{ID: jailA, Name: "j1", Pool: "tank", NICs: []models.ContainerNIC{}}
	r.host.streams[jailA] = map[string][]byte{"root": []byte("root of j1")}
	for _, g := range []struct{ kind, id, name string }{{"vm", vmA, "web-copy"}, {"container", jailA, "j1-copy"}} {
		bk := r.backup(g.kind, g.id)
		if bk.Status != models.TaskSucceeded {
			t.Fatalf("%s: backup %s %s", g.kind, bk.Status, bk.ErrorMessage)
		}
		started, err := r.restore(models.AgentRestoreRequest{BackupID: bk.ID, Kind: g.kind, Name: g.name, Pool: "tank"})
		if err != nil {
			t.Fatalf("%s: %v", g.kind, err)
		}
		if task := r.wait(started.Task.ID); task.Status != models.TaskSucceeded {
			t.Fatalf("%s: restore %s %s", g.kind, task.Status, task.ErrorMessage)
		}
		if p := r.host.placed[started.GuestID]; len(p) != map[string]int{"vm": 2, "container": 1}[g.kind] {
			t.Fatalf("%s: placed %v", g.kind, p)
		}
		if s := r.host.placedSnaps[started.GuestID]; len(s) != 0 {
			t.Errorf("%s: the restored guest keeps snapshots on %v", g.kind, s)
		}
		// After the last receive, before the rename, with the file's backup ID.
		calls := r.host.took()
		drop := slices.Index(calls, "drop restoring snapshots "+bk.ID)
		if drop < 0 || drop < slices.Index(calls, "receive root") || drop > slices.Index(calls, "finish") {
			t.Errorf("%s: calls %v", g.kind, calls)
		}
		r.host.calls = nil
	}
	if len(r.host.rsnaps) != 0 || len(r.host.restoring) != 0 {
		t.Errorf("left %v %v", r.host.rsnaps, r.host.restoring)
	}
}

// Review fix K1: a failure to destroy the received snapshots fails the
// restore; the temporary tree is destroyed and the rows dropped.
func TestRestoreFailsWhenTheSnapshotsStay(t *testing.T) {
	r := newRig(t)
	id, _ := r.backedUp(vmA, "web")
	r.host.hooks["drop restoring snapshots "+id] = func(context.Context) error { return os.ErrPermission }
	started, err := r.restore(models.AgentRestoreRequest{BackupID: id, Kind: "vm", Name: "copy", Pool: "tank"})
	if err != nil {
		t.Fatal(err)
	}
	task := r.wait(started.Task.ID)
	if task.Status != models.TaskFailed || !strings.Contains(task.ErrorMessage, "destroy the received backup snapshots") {
		t.Fatalf("%s %s", task.Status, task.ErrorMessage)
	}
	if len(r.host.restoring) != 0 || len(r.host.rsnaps) != 0 || r.host.placed[started.GuestID] != nil ||
		!slices.Contains(r.host.took(), "destroy restoring") || slices.Contains(r.host.took(), "finish") {
		t.Errorf("left %v %v", r.host.restoring, r.host.took())
	}
	if _, err := r.vms.Get(context.Background(), started.GuestID); err == nil {
		t.Error("the rows stayed")
	}
}
