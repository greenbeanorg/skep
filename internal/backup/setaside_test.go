package backup

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// overRig is a rig whose VM web (vmA) was backed up, then changed: its
// datasets hold "now" data, its row is in the database, and it has the
// user snapshot s1.
type overRig struct {
	*rig
	backupID string
	file     string
}

func newOverRig(t *testing.T, extra ...tasks.Definition) *overRig {
	t.Helper()
	return overRigOf(newRig(t, extra...))
}

// overRigOf makes r an overRig: vmA backed up, then changed.
func overRigOf(r *rig) *overRig {
	r.t.Helper()
	id, file := r.backedUp(vmA, "web")
	o := &overRig{rig: r, backupID: id, file: file}
	r.host.mu.Lock()
	r.host.streams[vmA] = map[string][]byte{"root": []byte("root now"), "disk0": []byte("disk0 now"), "disk2": []byte("disk2 now")}
	r.host.mu.Unlock()
	vm := r.guests.vms[vmA]
	vm.Disks = vm.Disks[:2] // the medium is the backup's, to be dropped
	vm.NodeID = r.opts.NodeID
	o.inTx(func(tx *sql.Tx) error { return r.vms.ReplaceTx(context.Background(), tx, vm, "skep") })
	o.inTx(func(tx *sql.Tx) error {
		return r.snaps.InsertTx(context.Background(), tx, models.Snapshot{ID: "ffffffff-2222-4222-8333-444444444444", ResourceKind: "vm",
			ResourceID: vmA, Name: "s1", Consistency: "crash_consistent", CreatedAt: time.Now()}, 10)
	})
	r.host.calls = nil
	return o
}

func (o *overRig) inTx(fn func(*sql.Tx) error) {
	o.t.Helper()
	tx, err := o.db.Begin()
	if err != nil {
		o.t.Fatal(err)
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		o.t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		o.t.Fatal(err)
	}
}

func (o *overRig) over() (models.RestoreStarted, error) {
	return o.restore(models.AgentRestoreRequest{BackupID: o.backupID, Kind: "vm", Mode: models.RestoreOver})
}

// rows reads the set_aside table.
func (o *overRig) rows() []models.SetAsideRecord {
	o.t.Helper()
	l, err := o.sa.List(context.Background())
	if err != nil {
		o.t.Fatal(err)
	}
	return l
}

func (o *overRig) present() map[string][]byte {
	o.host.mu.Lock()
	defer o.host.mu.Unlock()
	return o.host.present(vmA)
}

func (o *overRig) copies() int {
	o.host.mu.Lock()
	defer o.host.mu.Unlock()
	return len(o.host.setaside)
}

// V3 (D6), V5 (D8, D9), V6 (D10): a restore over the original runs D6's
// steps in their order and nothing between them; the guest keeps its ID,
// name and MAC; its snapshot rows go and the result names them; the
// medium is dropped; the copy holds the datasets as they were; the next
// replication copy is full because the guest's snapshots went with it
// (the base is not among the new tree's: R7, nothing to change).
func TestRestoreOverOrder(t *testing.T) {
	o := newOverRig(t)
	started, err := o.over()
	if err != nil {
		t.Fatal(err)
	}
	if started.GuestID != vmA || started.Mode != models.RestoreOver || started.SetAsideID != started.Task.ID || started.Name != "web" {
		t.Fatalf("started %+v", started)
	}
	task := o.wait(started.Task.ID)
	if task.Status != models.TaskSucceeded {
		t.Fatalf("%s %s %v", task.Status, task.ErrorMessage, task.ErrorDetails)
	}
	var res models.RestoreResult
	json.Unmarshal(task.Result, &res)
	if res.GuestID != vmA || res.Name != "web" || res.Mode != models.RestoreOver || res.SetAsideID != task.ID ||
		!strings.HasPrefix(res.SetAsideDataset, "tank/skep/setaside/"+vmA+"-") || !slices.Equal(res.SnapshotsSetAside, []string{"s1"}) ||
		!slices.Equal(res.MediaDropped, []string{"install.iso"}) || len(res.Datasets) != 3 || res.Seconds < 0 {
		t.Fatalf("result %+v", res)
	}
	// D6's order, with nothing between the steps but what is written.
	var got []string
	for _, c := range o.host.took() {
		switch {
		case strings.HasPrefix(c, "receive "):
			c = "receive"
		case c == "tree", c == "size root", c == "size disk0", c == "size disk2", c == "set-aside place", c == "guest clones", c == "used":
			continue
		}
		if len(got) == 0 || got[len(got)-1] != c {
			got = append(got, c)
		}
	}
	want := []string{"receive", "drop restoring snapshots " + o.backupID, "intent row", "set aside", "finish", "keep row"}
	if !slices.Equal(got, want) {
		t.Fatalf("calls %v\nwant  %v", got, want)
	}
	if string(o.present()["disk0"]) != "disk0 of web" {
		t.Errorf("the guest holds %q", o.present()["disk0"])
	}
	o.host.mu.Lock()
	cp := o.host.setaside[vmA+"-"+strings.TrimPrefix(res.SetAsideDataset, "tank/skep/setaside/"+vmA+"-")]
	o.host.mu.Unlock()
	if string(cp["disk0"]) != "disk0 now" {
		t.Errorf("the copy holds %q", cp["disk0"])
	}
	vm, err := o.vms.Get(context.Background(), vmA)
	if err != nil {
		t.Fatal(err)
	}
	if vm.Name != "web" || len(vm.NICs) != 1 || vm.NICs[0].MACAddress != "02:00:00:00:00:01" || len(vm.Disks) != 2 || !vm.Provisioned ||
		vm.Disks[0].ID == "d0" {
		t.Errorf("rows %+v", vm)
	}
	if snaps, _ := o.snaps.List(context.Background(), "vm", vmA); len(snaps) != 0 {
		t.Errorf("snapshot rows %+v", snaps)
	}
	rows := o.rows()
	if len(rows) != 1 || rows[0].State != models.SetAsideKept || rows[0].GuestID != vmA || rows[0].BackupID != o.backupID ||
		rows[0].Dataset != res.SetAsideDataset || rows[0].Reason != models.SetAsideRestore || string(rows[0].NewRows) != "{}" {
		t.Errorf("set_aside %+v", rows)
	}
	var def struct {
		VM *models.VM `json:"vm"`
	}
	if json.Unmarshal(rows[0].Definition, &def); def.VM == nil || def.VM.ID != vmA {
		t.Errorf("the row's definition %s", rows[0].Definition)
	}
	if o.guarded != 1 || o.released != 1 {
		t.Errorf("guards %d taken, %d released", o.guarded, o.released)
	}
}

// D6 step 6: the UEFI variables are written before the transaction.
func TestRestoreOverWritesVarsFirst(t *testing.T) {
	o := newOverRig(t)
	vm, err := o.vms.Get(context.Background(), vmA)
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := json.Marshal(overRows{VM: &vm, UEFIVars: []byte("vars")})
	rec := models.SetAsideRecord{ID: "abababab-2222-4222-8333-444444444444", GuestID: vmA, Kind: "vm", GuestName: "web", Pool: "tank",
		Dataset: "tank/skep/setaside/" + vmA + "-20261210T160000Z", Definition: []byte(`{}`), NewRows: rows, Reason: models.SetAsideRestore,
		BackupID: o.backupID, TaskID: "abababab-2222-4222-8333-444444444444", State: models.SetAsidePending, SetAsideAt: time.Now()}
	if err := o.sa.SetAsideStore.InsertPending(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	if err := o.svc.finish(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	if c := o.host.took(); !slices.Equal(c, []string{"vars", "keep row"}) || string(o.host.vars[vmA]) != "vars" {
		t.Errorf("calls %v", c)
	}
}

// V5 (D8): a NIC the guest has today keeps its MAC by position; a NIC
// beyond the present ones gets a new MAC.
func TestRestoreOverMACs(t *testing.T) {
	for _, c := range []struct {
		name string
		nics []models.VMNIC
		want func(string) bool
	}{
		{"kept by position", []models.VMNIC{{ID: "n9", Slot: 0, Model: "virtio-net", MACAddress: "02:00:00:00:00:09", Bridge: "bridge1"}},
			func(mac string) bool { return mac == "02:00:00:00:00:09" }},
		{"beyond the present", nil, func(mac string) bool { return mac != "02:00:00:00:00:01" && mac != "" }},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := newOverRig(t)
			vm := o.guests.vms[vmA]
			vm.NICs = c.nics
			o.guests.vms[vmA] = vm
			started, err := o.over()
			if err != nil {
				t.Fatal(err)
			}
			if task := o.wait(started.Task.ID); task.Status != models.TaskSucceeded {
				t.Fatal(task.ErrorMessage)
			}
			got, _ := o.vms.Get(context.Background(), vmA)
			if len(got.NICs) != 1 || !c.want(got.NICs[0].MACAddress) {
				t.Errorf("NICs %+v", got.NICs)
			}
		})
	}
}

// V1 (D2, D3): each refusal comes before any change: no ZFS call that
// changes something and no set_aside row.
func TestRestoreOverRefusals(t *testing.T) {
	for _, c := range []struct {
		name   string
		setup  func(o *overRig)
		req    func(o *overRig) models.AgentRestoreRequest
		code   string
		reason string
	}{
		{"running", func(o *overRig) { o.running[vmA] = true }, nil, models.CodeRestoreRefused, models.ReasonRunning},
		{"HA is on", func(o *overRig) { o.haOn = true }, nil, models.CodeHAOn, ""},
		{"not found", func(o *overRig) { delete(o.guests.vms, vmA) }, nil, models.CodeRestoreRefused, models.ReasonNotFound},
		{"has clones (rows)", func(o *overRig) {
			o.inTx(func(tx *sql.Tx) error {
				clone := o.guests.vms[vmA]
				clone.ID, clone.Name, clone.ClonedFromSnapshotID = vmB, "web-clone", "ffffffff-2222-4222-8333-444444444444"
				clone.NodeID = o.opts.NodeID
				clone.Disks[0].ID = "c0"
				clone.NICs[0].ID = "cn0"
				clone.NICs[0].MACAddress = "02:00:00:00:00:77"
				clone.Disks = clone.Disks[:1]
				return o.vms.InsertTx(context.Background(), tx, clone, "skep")
			})
		}, nil, models.CodeRestoreRefused, models.ReasonHasClones},
		{"has clones (ZFS)", func(o *overRig) { o.host.guestClones[vmA] = []string{"tank/skep/vm/x/disk0"} }, nil,
			models.CodeRestoreRefused, models.ReasonHasClones},
		{"encrypted", func(o *overRig) { o.host.encrypted[vmA] = true }, nil, models.CodeRestoreRefused, models.ReasonEncrypted},
		{"directory pool", func(o *overRig) {
			vm := o.guests.vms[vmA]
			vm.Disks[0].Pool, vm.Disks[0].PoolType = "dirpool", "directory"
			o.guests.vms[vmA] = vm
		}, nil, models.CodeRestoreRefused, models.ReasonDirectoryPool},
		{"missing bridges", func(o *overRig) { o.svc.o.Bridges = nil }, nil, models.CodeRestoreRefused, models.ReasonMissingBridges},
		{"no space", func(o *overRig) { o.svc.o.Ops.ZFS = fakePools{free: 10} }, nil, models.CodeRestoreRefused, models.ReasonNoSpace},
		{"kind", nil, func(o *overRig) models.AgentRestoreRequest {
			return models.AgentRestoreRequest{BackupID: o.backupID, Kind: "container", Mode: models.RestoreOver}
		}, models.CodeRestoreRefused, models.ReasonKind},
		{"name", nil, func(o *overRig) models.AgentRestoreRequest {
			return models.AgentRestoreRequest{BackupID: o.backupID, Kind: "vm", Mode: models.RestoreOver, Name: "x"}
		}, models.CodeInvalidRequest, ""},
		{"busy: a backup running", func(o *overRig) {
			o.svc.mu.Lock()
			o.svc.sessions[vmA] = &session{taskID: "x"}
			o.svc.mu.Unlock()
		}, nil, models.CodeRestoreRefused, models.ReasonBusy},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := newOverRig(t)
			if c.setup != nil {
				c.setup(o)
			}
			o.host.forbid = true
			req := models.AgentRestoreRequest{BackupID: o.backupID, Kind: "vm", Mode: models.RestoreOver}
			if c.req != nil {
				req = c.req(o)
			}
			_, err := o.restore(req)
			if c.reason == "" {
				var me *models.Error
				if !errors.As(err, &me) || me.Code != c.code {
					t.Fatalf("got %v, want %s", err, c.code)
				}
			} else {
				wantCode(t, err, c.code, c.reason)
			}
			if len(o.rows()) != 0 {
				t.Error("a set_aside row was written")
			}
		})
	}
}

// V1 (D3, D6 step 1): a file that does not verify fails the task before
// any receive or row.
func TestRestoreOverRefusesACorruptedFile(t *testing.T) {
	o := newOverRig(t)
	b, _ := os.ReadFile(o.file)
	b[len(b)-500] ^= 1
	os.WriteFile(o.file, b, 0o600)
	o.host.forbid = true
	started, err := o.over()
	if err != nil {
		t.Fatal(err)
	}
	wantFailed(t, o.wait(started.Task.ID), models.CodeRestoreRefused, models.ReasonChecksum)
	if len(o.rows()) != 0 || string(o.present()["disk0"]) != "disk0 now" {
		t.Error("something changed")
	}
}

// V2 (D5): while a restore over runs, every task on the guest's resource
// (start, stop, delete, snapshot, rollback, a disk change: all tasks on
// "vm" vmA) is refused resource_busy, and a backup is refused busy (the
// guard); both are accepted after it. A second restore over is refused.
func TestRestoreOverIsExclusive(t *testing.T) {
	var extra []tasks.Definition
	for _, typ := range []string{"vm.start", "vm.stop", "vm.delete", "vm.snapshot.create", "vm.snapshot.rollback", "vm.update"} {
		extra = append(extra, tasks.Definition{Type: typ, Timeout: time.Minute,
			Run: func(context.Context, tasks.Task, tasks.Reporter) (any, error) { return nil, nil }})
	}
	o := newOverRig(t, extra...)
	held, release := make(chan struct{}), make(chan struct{})
	o.host.hooks["set aside"] = func(context.Context) error {
		close(held)
		<-release
		return nil
	}
	started, err := o.over()
	if err != nil {
		t.Fatal(err)
	}
	<-held
	submit := func(typ string) error {
		_, _, err := o.engine.Submit(context.Background(), tasks.Request{Type: typ, ResourceType: models.VMResource, ResourceID: vmA,
			Actor: who.Actor})
		return err
	}
	for _, typ := range []string{"vm.start", "vm.stop", "vm.delete", "vm.snapshot.create", "vm.snapshot.rollback", "vm.update"} {
		var me *models.Error
		if err := submit(typ); !errors.As(err, &me) || me.Code != models.CodeResourceBusy {
			t.Errorf("%s during the restore: %v", typ, err)
		}
	}
	if _, err := o.svc.Backup(context.Background(), who, models.BackupRequest{Kind: "vm", GuestID: vmA}); err == nil {
		t.Error("a backup was accepted during the restore")
	}
	if _, err := o.over(); err == nil {
		t.Error("a second restore over was accepted")
	}
	close(release)
	if task := o.wait(started.Task.ID); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	for _, typ := range []string{"vm.start", "vm.stop", "vm.delete"} {
		tk, _, err := o.engine.Submit(context.Background(), tasks.Request{Type: typ, ResourceType: models.VMResource, ResourceID: vmA, Actor: who.Actor})
		if err != nil {
			t.Fatalf("%s after: %v", typ, err)
		}
		o.wait(tk.ID)
	}
	if task := o.backup("vm", vmA); task.Status != models.TaskSucceeded {
		t.Errorf("backup after: %s %s", task.Status, task.ErrorMessage)
	}
}

// crash stops a restore over at a call, as a crash would: the task's own
// cleanup does not run (the engine fails the task after the panic).
func (o *overRig) crashAt(call string) tasks.Task {
	o.t.Helper()
	o.host.hooks[call] = func(context.Context) error { panic("crash at " + call) }
	started, err := o.over()
	if err != nil {
		o.t.Fatal(err)
	}
	task := o.wait(started.Task.ID)
	if task.Status != models.TaskFailed {
		o.t.Fatalf("task %s", task.Status)
	}
	delete(o.host.hooks, call)
	return task
}

// noDestroy fails if a call destroyed anything but the temporary tree.
func (o *overRig) noDestroy() {
	o.t.Helper()
	for _, c := range o.host.took() {
		if c == "discard" || (strings.Contains(c, "destroy") && c != "destroy restoring") {
			o.t.Errorf("the sweep called %q", c)
		}
	}
}

// V4 (D7): one test per crash point; each sweep runs twice; the sweep
// destroys nothing but the temporary tree.
func TestRestoreOverCrashPoints(t *testing.T) {
	ctx := context.Background()
	t.Run("during the receive", func(t *testing.T) {
		o := newOverRig(t)
		o.crashAt("receive disk2")
		if len(o.rows()) != 0 {
			t.Fatal("a row")
		}
		for range 2 {
			o.svc.Sweep(ctx)
		}
		if len(o.host.restoring) != 0 || string(o.present()["disk0"]) != "disk0 now" {
			t.Errorf("restoring %v, guest %q", o.host.restoring, o.present()["disk0"])
		}
		o.noDestroy()
	})
	t.Run("before the rename", func(t *testing.T) {
		o := newOverRig(t)
		o.crashAt("set aside")
		if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsidePending {
			t.Fatalf("rows %+v", r)
		}
		for range 2 {
			o.svc.SweepSetAside(ctx)
		}
		if len(o.rows()) != 0 || len(o.host.restoring) != 0 || o.copies() != 0 || string(o.present()["disk0"]) != "disk0 now" {
			t.Errorf("rows %v restoring %v copies %d guest %q", o.rows(), o.host.restoring, o.copies(), o.present()["disk0"])
		}
		if snaps, _ := o.snaps.List(ctx, "vm", vmA); len(snaps) != 1 {
			t.Error("the snapshot rows changed")
		}
		o.noDestroy()
	})
	t.Run("between the renames", func(t *testing.T) {
		o := newOverRig(t)
		o.crashAt("finish")
		if o.copies() != 1 || o.present() != nil {
			t.Fatalf("copies %d", o.copies())
		}
		for range 2 {
			o.svc.SweepSetAside(ctx)
		}
		if len(o.rows()) != 0 || len(o.host.restoring) != 0 || o.copies() != 0 || string(o.present()["disk0"]) != "disk0 now" {
			t.Errorf("rows %v restoring %v copies %d guest %q", o.rows(), o.host.restoring, o.copies(), o.present()["disk0"])
		}
		vm, _ := o.vms.Get(ctx, vmA)
		if vm.Disks[0].ID != "d0" {
			t.Error("the rows changed")
		}
		o.noDestroy()
	})
	t.Run("after the rename into place", func(t *testing.T) {
		o := newOverRig(t)
		o.crashAt("keep row")
		if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsidePending || o.copies() != 1 {
			t.Fatalf("rows %+v", r)
		}
		for range 2 {
			o.svc.SweepSetAside(ctx)
		}
		r := o.rows()
		if len(r) != 1 || r[0].State != models.SetAsideKept || o.copies() != 1 || string(o.present()["disk0"]) != "disk0 of web" {
			t.Errorf("rows %+v copies %d guest %q", r, o.copies(), o.present()["disk0"])
		}
		vm, _ := o.vms.Get(ctx, vmA)
		if vm.Disks[0].ID == "d0" || vm.NICs[0].MACAddress != "02:00:00:00:00:01" {
			t.Errorf("rows %+v", vm)
		}
		if snaps, _ := o.snaps.List(ctx, "vm", vmA); len(snaps) != 0 {
			t.Error("the snapshot rows stayed")
		}
		o.noDestroy()
	})
	t.Run("a row no rule fits", func(t *testing.T) {
		o := newOverRig(t)
		o.crashAt("set aside")
		o.host.mu.Lock()
		delete(o.host.streams, vmA)
		o.host.mu.Unlock()
		for range 2 {
			o.svc.SweepSetAside(ctx)
		}
		if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsidePending {
			t.Fatalf("rows %+v", r)
		}
		if p := o.svc.SetAsideProbe(ctx); !strings.Contains(p, "an unfinished restore over the original was left as it is") ||
			!strings.Contains(p, "web") {
			t.Errorf("probe %q", p)
		}
		o.noDestroy()
	})
}

// D7: the in-process failure paths use the same rules: a failure between
// the renames puts the guest back and leaves no row; a failure after the
// rename into place finishes.
func TestRestoreOverFailurePaths(t *testing.T) {
	t.Run("between the renames", func(t *testing.T) {
		o := newOverRig(t)
		o.host.hooks["finish"] = func(context.Context) error { return os.ErrPermission }
		started, _ := o.over()
		if task := o.wait(started.Task.ID); task.Status != models.TaskFailed {
			t.Fatal(task.Status)
		}
		if len(o.rows()) != 0 || o.copies() != 0 || string(o.present()["disk0"]) != "disk0 now" || len(o.host.restoring) != 0 {
			t.Errorf("rows %v copies %d guest %q", o.rows(), o.copies(), o.present()["disk0"])
		}
		o.noDestroy()
	})
	t.Run("the transaction", func(t *testing.T) {
		o := newOverRig(t)
		n := 0
		o.host.hooks["keep row"] = func(context.Context) error {
			if n++; n == 1 {
				return os.ErrPermission
			}
			return nil
		}
		started, _ := o.over()
		if task := o.wait(started.Task.ID); task.Status != models.TaskFailed {
			t.Fatal(task.Status)
		}
		if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsideKept || o.copies() != 1 {
			t.Errorf("rows %+v copies %d", r, o.copies())
		}
	})
}

// V8 (D15): the probe reads the table only; it names at most five copies.
func TestSetAsideProbe(t *testing.T) {
	o := newOverRig(t)
	ctx := context.Background()
	if p := o.svc.SetAsideProbe(ctx); p != "" {
		t.Fatalf("probe %q", p)
	}
	for i := range 7 {
		at := time.Date(2026, 12, 10, 16, 0, i, 0, time.UTC)
		name, _ := hostops.SetAsideName(vmA, at)
		id := strings.Replace("abababab-2222-4222-8333-44444444444X", "X", string(rune('0'+i)), 1)
		if err := o.sa.SetAsideStore.InsertPending(ctx, models.SetAsideRecord{ID: id, GuestID: vmA, Kind: "vm", GuestName: "web", Pool: "tank",
			Dataset: "tank/skep/setaside/" + name, Definition: []byte(`{}`), NewRows: []byte(`{}`), Reason: models.SetAsideRestore,
			BackupID: o.backupID, TaskID: id, State: models.SetAsidePending, SetAsideAt: at}); err != nil {
			t.Fatal(err)
		}
		if err := o.sa.SetAsideStore.Keep(ctx, id, func(context.Context, *sql.Tx) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	o.host.forbid = true
	o.host.calls = nil
	p := o.svc.SetAsideProbe(ctx)
	if !strings.HasPrefix(p, "7 set-aside copies wait to be discarded: ") || strings.Count(p, "web (") != 5 || !strings.Contains(p, "and 2 more") {
		t.Errorf("probe %q", p)
	}
	// Review fix F9 (step 9a-4): a copy's time in words, not RFC 3339.
	if !strings.Contains(p, "web (2026-12-10 16:00 UTC)") || strings.Contains(p, "T16:00") || strings.Contains(p, ":00Z") {
		t.Errorf("probe's times %q", p)
	}
	if len(o.host.took()) != 0 {
		t.Errorf("the probe called %v", o.host.took())
	}
}

// V9 (D17, D18): a discard refuses an unknown ID (404), a pending copy
// (busy) and a guest ID that is not the copy's (invalid); a partial
// failure leaves the row and a second discard finishes; the guest's
// delete leaves the copy; a second restore makes a second copy.
func TestDiscardSetAside(t *testing.T) {
	o := newOverRig(t)
	ctx := context.Background()
	started, _ := o.over()
	if task := o.wait(started.Task.ID); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	id := started.SetAsideID
	if _, err := o.svc.DiscardSetAside(ctx, who, "abababab-9999-4222-8333-444444444444", models.SetAsideDiscardRequest{GuestID: vmA}); !errors.Is(err, models.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	var me *models.Error
	if _, err := o.svc.DiscardSetAside(ctx, who, id, models.SetAsideDiscardRequest{GuestID: vmB}); !errors.As(err, &me) || me.Code != models.CodeInvalidRequest {
		t.Errorf("wrong guest: %v", err)
	}
	// A second restore over, a second later: a second copy.
	o.svc.o.Now = func() time.Time { return time.Now().Add(2 * time.Second) }
	second, err := o.over()
	if err != nil {
		t.Fatal(err)
	}
	if task := o.wait(second.Task.ID); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	if o.copies() != 2 || len(o.rows()) != 2 {
		t.Fatalf("copies %d rows %d", o.copies(), len(o.rows()))
	}
	// The guest's delete (its rows) leaves the copies and their rows.
	if err := o.vms.Delete(ctx, vmA); err != nil {
		t.Fatal(err)
	}
	delete(o.guests.vms, vmA)
	if o.copies() != 2 || len(o.rows()) != 2 {
		t.Fatal("the guest's delete took a copy")
	}
	l, _ := o.svc.SetAsides(ctx)
	if len(l.Items) != 2 || l.Items[0].GuestExists || l.Items[0].UsedBytes == nil {
		t.Errorf("list %+v", l)
	}
	// A partial failure: the destroy fails; the row stays; a second
	// discard finishes.
	n := 0
	o.host.hooks["discard"] = func(context.Context) error {
		if n++; n == 1 {
			return os.ErrPermission
		}
		return nil
	}
	t1, err := o.svc.DiscardSetAside(ctx, who, id, models.SetAsideDiscardRequest{GuestID: vmA})
	if err != nil {
		t.Fatal(err)
	}
	if task := o.wait(t1.ID); task.Status != models.TaskFailed {
		t.Fatal(task.Status)
	}
	if len(o.rows()) != 2 {
		t.Fatal("the row went")
	}
	t2, err := o.svc.DiscardSetAside(ctx, who, id, models.SetAsideDiscardRequest{GuestID: vmA})
	if err != nil {
		t.Fatal(err)
	}
	task := o.wait(t2.ID)
	if task.Status != models.TaskSucceeded || len(o.rows()) != 1 || o.copies() != 1 {
		t.Fatalf("%s rows %d copies %d", task.Status, len(o.rows()), o.copies())
	}
	var res models.SetAsideDiscardResult
	json.Unmarshal(task.Result, &res)
	if res.ID != id || res.GuestID != vmA || res.GuestName != "web" || !strings.HasPrefix(res.Dataset, "tank/skep/setaside/") {
		t.Errorf("result %+v", res)
	}
	// The copy already gone (a discard that failed after its destroy):
	// the row goes.
	rest := o.rows()[0]
	o.host.mu.Lock()
	o.host.setaside = map[string]map[string][]byte{}
	o.host.mu.Unlock()
	t3, _ := o.svc.DiscardSetAside(ctx, who, rest.ID, models.SetAsideDiscardRequest{GuestID: vmA})
	if task := o.wait(t3.ID); task.Status != models.TaskSucceeded || len(o.rows()) != 0 {
		t.Fatalf("%s rows %d", task.Status, len(o.rows()))
	}
}

// V9 (D17): a pending copy is refused busy; a copy with clones or a
// foreign hold is refused and kept.
func TestDiscardSetAsideRefusals(t *testing.T) {
	o := newOverRig(t)
	ctx := context.Background()
	o.crashAt("keep row")
	id := o.rows()[0].ID
	if _, err := o.svc.DiscardSetAside(ctx, who, id, models.SetAsideDiscardRequest{GuestID: vmA}); err == nil {
		t.Fatal("a pending copy was accepted")
	} else {
		wantCode(t, err, models.CodeSetAsideRefused, models.ReasonBusy)
	}
	o.svc.SweepSetAside(ctx)
	name := strings.TrimPrefix(o.rows()[0].Dataset, "tank/skep/setaside/")
	for _, c := range []struct {
		name   string
		set    func()
		reason string
	}{
		{"clones", func() { o.host.copyClones[name] = []string{"tank/skep/vm/x"} }, models.ReasonHasClones},
		{"held", func() { delete(o.host.copyClones, name); o.host.foreignHold[name] = "keep" }, models.ReasonHeld},
	} {
		c.set()
		tk, err := o.svc.DiscardSetAside(ctx, who, id, models.SetAsideDiscardRequest{GuestID: vmA})
		if err != nil {
			t.Fatal(err)
		}
		wantFailed(t, o.wait(tk.ID), models.CodeSetAsideRefused, c.reason)
		if len(o.rows()) != 1 || o.copies() != 1 {
			t.Errorf("%s: the copy went", c.name)
		}
	}
}
