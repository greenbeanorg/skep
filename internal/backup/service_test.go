package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// files lists the regular files under the directory, relative to it.
func (r *rig) files() []string {
	var out []string
	filepath.Walk(r.dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			rel, _ := filepath.Rel(r.dir, p)
			out = append(out, rel)
		}
		return nil
	})
	return out
}

// V4 (D8, D9): a backup writes one file, 0600 in a 0700 subdirectory,
// whose header and streams read back; the snapshot is destroyed after the
// rename.
func TestBackupWritesTheFile(t *testing.T) {
	r := newRig(t)
	r.addVM(vmA, "web")
	r.host.hooks["drop"] = func(context.Context) error {
		if fs := r.files(); len(fs) != 1 || !strings.HasSuffix(fs[0], FileSuffix) {
			t.Errorf("at the snapshot's destroy the directory holds %v", fs)
		}
		return nil
	}
	task := r.backup("vm", vmA)
	if task.Status != models.TaskSucceeded {
		t.Fatalf("%s %s", task.Status, task.ErrorMessage)
	}
	var res models.BackupResult
	json.Unmarshal(task.Result, &res)
	fs := r.files()
	if len(fs) != 1 || fs[0] != res.File || res.BackupID != task.ID || !strings.HasPrefix(fs[0], vmA+"/web-") ||
		!strings.HasSuffix(fs[0], "-"+task.ID+FileSuffix) || len(res.Datasets) != 3 || res.Datasets[2].Bytes != MaxChunk+100 {
		t.Fatalf("files %v, result %+v", fs, res)
	}
	st, _ := os.Stat(filepath.Join(r.dir, fs[0]))
	sd, _ := os.Stat(filepath.Join(r.dir, vmA))
	if st.Mode().Perm() != 0o600 || sd.Mode().Perm() != 0o700 || st.Size() != res.SizeBytes {
		t.Errorf("modes %v %v, size %d", st.Mode(), sd.Mode(), st.Size())
	}
	b, _ := os.ReadFile(filepath.Join(r.dir, fs[0]))
	h, streams, err := readAll(b)
	if err != nil || h.GuestID != vmA || h.Name != "web" || h.NodeName != "smith" || h.Snapshot != "skep-backup-"+task.ID ||
		len(streams) != 3 || string(streams[1]) != "disk0 of web" || !bytes.Equal(streams[2], r.host.streams[vmA]["disk2"]) {
		t.Fatalf("read back %+v, %v", h, err)
	}
	if len(r.host.snaps) != 0 {
		t.Errorf("snapshots left: %v", r.host.snaps)
	}
	calls := r.host.took()
	if i, j := slices.Index(calls, "send disk2"), slices.Index(calls, "drop"); i < 0 || j < i {
		t.Errorf("calls %v", calls)
	}
}

// V4 (D8): each refusal submits nothing to ZFS.
func TestBackupRefusals(t *testing.T) {
	r := newRig(t)
	r.addVM(vmA, "web")
	r.host.forbid = true
	ctx := context.Background()
	vmDir := r.guests.vms[vmA]
	vmDir.ID, vmDir.Disks = vmB, append(slices.Clone(vmDir.Disks), models.VMDisk{Slot: 4, Pool: "dirpool", PoolType: "directory"})
	r.guests.vms[vmB] = vmDir
	vmTwo := r.guests.vms[vmA]
	vmTwo.ID, vmTwo.Disks = vmC, append(slices.Clone(vmTwo.Disks), models.VMDisk{Slot: 5, Pool: "zroot", PoolType: "zfs"})
	r.guests.vms[vmC] = vmTwo
	r.guests.vms[jailA] = models.VM{ID: jailA, Name: "nodisk", Disks: []models.VMDisk{{Slot: 3, Media: "x.iso"}}}
	for _, c := range []struct {
		id, reason string
	}{{vmB, models.ReasonDirectoryPool}, {vmC, models.ReasonSeveralPools}, {jailA, models.ReasonNoZFSDisk}} {
		_, err := r.svc.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: c.id})
		wantCode(t, err, models.CodeBackupRefused, c.reason)
	}
	r.host.encrypted[vmA] = true
	_, err := r.svc.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: vmA})
	wantCode(t, err, models.CodeBackupRefused, models.ReasonEncrypted)
	if err == nil || !strings.Contains(err.Error(), "encrypted guests cannot be backed up in this version") {
		t.Errorf("text: %v", err)
	}
	r.host.encrypted[vmA] = false

	os.Chmod(r.dir, 0o770)
	_, err = r.svc.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: vmA})
	wantCode(t, err, models.CodeBackupRefused, models.ReasonDirectoryUnsafe)
	if err == nil || !strings.Contains(err.Error(), "is writable by group or others") {
		t.Errorf("text: %v", err)
	}
	os.Chmod(r.dir, 0o700)

	o := r.opts
	o.Directory = ""
	none := New(o)
	_, err = none.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: vmA})
	wantCode(t, err, models.CodeBackupRefused, models.ReasonNotConfigured)
	if me := (*models.Error)(nil); !errors.As(err, &me) || me.Message != "this node has no backup directory: set backup.directory in agent.json and restart skep_agent" {
		t.Errorf("text: %v", err)
	}
	if fs := r.files(); len(fs) != 0 {
		t.Errorf("files %v", fs)
	}
}

// V4 (D8): no_space is measured from the backup snapshot's streams; the
// snapshot is destroyed and no file is left.
func TestBackupNoSpace(t *testing.T) {
	r := newRig(t)
	r.addVM(vmA, "web")
	r.host.sizeOver = 1 << 60
	task := r.backup("vm", vmA)
	wantFailed(t, task, models.CodeBackupRefused, models.ReasonNoSpace)
	if task.ErrorDetails["needed_bytes"] == nil || task.ErrorDetails["free_bytes"] == nil {
		t.Errorf("details %v", task.ErrorDetails)
	}
	if fs := r.files(); len(fs) != 0 || len(r.host.snaps) != 0 {
		t.Errorf("left %v %v", fs, r.host.snaps)
	}
	if slices.Contains(r.host.took(), "send root") {
		t.Error("a stream was sent")
	}
}

// V4 (D9): a failure in the middle leaves no .partial and no backup
// snapshot, and names the step; a .partial an earlier run left is
// removed by the next backup.
func TestBackupFailureInTheMiddle(t *testing.T) {
	r := newRig(t)
	r.addVM(vmA, "web")
	r.host.hooks["send disk2"] = func(context.Context) error { return errors.New("zfs send: broken pipe") }
	task := r.backup("vm", vmA)
	if task.Status != models.TaskFailed || !strings.Contains(task.ErrorMessage, "write disk2") {
		t.Fatalf("%s %s", task.Status, task.ErrorMessage)
	}
	if fs := r.files(); len(fs) != 0 || len(r.host.snaps) != 0 {
		t.Errorf("left %v %v", fs, r.host.snaps)
	}
	left := filepath.Join(r.dir, vmA, "web-20261201T000000Z-"+testBackup+FileSuffix+PartialSuffix)
	other := filepath.Join(r.dir, vmA, "notes.partial")
	os.WriteFile(left, []byte("x"), 0o600)
	os.WriteFile(other, []byte("x"), 0o600)
	delete(r.host.hooks, "send disk2")
	if task := r.backup("vm", vmA); task.Status != models.TaskSucceeded {
		t.Fatal(task.ErrorMessage)
	}
	if _, err := os.Stat(left); err == nil {
		t.Error("the earlier .partial is still there")
	}
	if _, err := os.Stat(other); err != nil {
		t.Error("a file the agent did not write was removed")
	}
}

// blockSend makes the guest's root send wait until its task is cancelled.
func (r *rig) blockSend(started chan<- string) {
	r.host.hooks["send root"] = func(ctx context.Context) error {
		started <- "x"
		<-ctx.Done()
		return ctx.Err()
	}
}

// V6 (D11): a third backup is refused busy; a delete, a rollback or a
// disk change (EndBackup) cancels a running backup and keeps others from
// starting until it is done.
func TestBackupConcurrency(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	for _, id := range []string{vmA, vmB, vmC} {
		r.addVM(id, "g-"+id[:4])
	}
	started := make(chan string, 3)
	r.blockSend(started)
	t1, err := r.svc.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: vmA})
	if err != nil {
		t.Fatal(err)
	}
	t2, err := r.svc.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: vmB})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	<-started
	_, err = r.svc.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: vmC})
	wantCode(t, err, models.CodeBackupRefused, models.ReasonBusy)

	release, err := r.svc.EndBackup(ctx, vmA, who.Actor)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.wait(t1.ID); got.Status != models.TaskCancelled {
		t.Errorf("the backup is %s", got.Status)
	}
	_, err = r.svc.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: vmA})
	wantCode(t, err, models.CodeBackupRefused, models.ReasonBusy)
	release()
	r.svc.EndBackup(ctx, vmB, who.Actor)
	r.wait(t2.ID)
	if fs := r.files(); len(fs) != 0 || len(r.host.snaps) != 0 {
		t.Errorf("left %v %v", fs, r.host.snaps)
	}
}

// V5 (D10): the start sweep destroys the backup snapshots and temporary
// trees of tasks that are not running, nothing of a running task, and no
// file.
func TestSweep(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.addVM(vmA, "web")
	started := make(chan string, 1)
	r.blockSend(started)
	running, err := r.svc.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: vmA})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	r.host.mu.Lock()
	r.host.snaps[vmB+"@"+testBackup] = true
	r.host.restoring[testGuest] = map[string][]byte{"root": nil}
	r.host.restoring[running.ID] = map[string][]byte{"root": nil}
	r.host.mu.Unlock()
	partial := filepath.Join(r.dir, "web-20261201T000000Z-"+testBackup+FileSuffix+PartialSuffix)
	os.WriteFile(partial, []byte("x"), 0o600)
	r.svc.Sweep(ctx)
	r.host.mu.Lock()
	snaps, trees := len(r.host.snaps), len(r.host.restoring)
	_, keptSnap := r.host.snaps[vmA+"@"+running.ID]
	_, keptTree := r.host.restoring[running.ID]
	r.host.mu.Unlock()
	if snaps != 1 || trees != 1 || !keptSnap || !keptTree {
		t.Errorf("after the sweep: %v %v", r.host.snaps, r.host.restoring)
	}
	if _, err := os.Stat(partial); err != nil {
		t.Error("the sweep removed a file")
	}
	r.svc.EndBackup(ctx, vmA, who.Actor)
	r.wait(running.ID)
}

// V9 (D19): the probe reads the last outcome only; ok when not
// configured, the check's text after a refused check, ok after a passing
// one.
func TestProbe(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	calls := 0
	o := r.opts
	o.Checker.Owner = func(uint32) bool { calls++; return true }
	s := New(o)
	if got := s.Probe(ctx); got != "" || calls != 0 {
		t.Fatalf("before any check: %q, %d file-system calls", got, calls)
	}
	os.Chmod(r.dir, 0o777)
	s.Check()
	n := calls
	if got := s.Probe(ctx); !strings.Contains(got, "is writable by group or others") || calls != n {
		t.Fatalf("after a refused check: %q (%d calls)", got, calls-n)
	}
	os.Chmod(r.dir, 0o700)
	s.Check()
	if got := s.Probe(ctx); got != "" {
		t.Fatalf("after a passing check: %q", got)
	}
	o.Directory = ""
	if got := New(o).Probe(ctx); got != "" {
		t.Fatalf("not configured: %q", got)
	}
	_ = tasks.Task{}
	_ = io.EOF
}
