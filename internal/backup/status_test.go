package backup

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

var daily = Caller{Actor: models.TaskActor{ID: audit.ActorBackup, Name: audit.ActorBackup}, RequestID: "req-d"}

func (r *rig) backupAs(c Caller, id string) {
	r.t.Helper()
	t, err := r.svc.Backup(context.Background(), c, models.BackupRequest{Kind: "vm", GuestID: id})
	if err != nil {
		r.t.Fatal(err)
	}
	r.wait(t.ID)
}

// V4 (step 9a-3c, D9): the status read gives the hour, the directory's last
// check, can_back_up, the last daily backup (a backup by hand is not one)
// and the daily failures in a row since the last succeeded one; a guest the
// node does not hold is not found.
func TestBackupStatus(t *testing.T) {
	r := newRig(t)
	r.addVM(vmA, "web")
	r.opts.DailyHour = 5
	r.svc.o.DailyHour = 5
	r.svc.Check()
	ctx := context.Background()
	st, err := r.svc.Status(ctx, models.BackupStatusRequest{Kind: "vm", GuestID: vmA})
	if err != nil || st.DailyHour != 5 || !st.Configured || st.Directory == nil || !st.Directory.OK || !st.CanBackUp ||
		st.LastDaily != nil || st.DailyFailuresInARow != 0 || st.RunningTaskID != "" {
		t.Fatalf("fresh: %+v %v", st, err)
	}
	r.backupAs(daily, vmA)
	r.host.mu.Lock()
	r.host.hooks["snapshot"] = func(context.Context) error { return errors.New("boom") }
	r.host.mu.Unlock()
	r.backupAs(daily, vmA)
	r.backupAs(daily, vmA)
	r.host.mu.Lock()
	delete(r.host.hooks, "snapshot")
	r.host.mu.Unlock()
	r.backupAs(who, vmA) // by hand: neither the last daily nor a reset
	st, err = r.svc.Status(ctx, models.BackupStatusRequest{Kind: "vm", GuestID: vmA})
	if err != nil || st.LastDaily == nil || st.LastDaily.Status != models.TaskFailed || st.LastDaily.ErrorCode == "" ||
		st.LastDaily.FinishedAt == nil || st.DailyFailuresInARow != 2 {
		t.Fatalf("after failures: %+v %+v %v", st, st.LastDaily, err)
	}
	r.backupAs(daily, vmA)
	st, _ = r.svc.Status(ctx, models.BackupStatusRequest{Kind: "vm", GuestID: vmA})
	if st.LastDaily.Status != models.TaskSucceeded || st.DailyFailuresInARow != 0 {
		t.Fatalf("after success: %+v", st)
	}
	if _, err := r.svc.Status(ctx, models.BackupStatusRequest{Kind: "vm", GuestID: vmB}); !errors.Is(err, models.ErrNotFound) {
		t.Fatalf("a guest not held: %v", err)
	}
	if _, err := r.svc.Status(ctx, models.BackupStatusRequest{Kind: "zone", GuestID: vmA}); err == nil {
		t.Fatal("a bad kind was read")
	}
}

// V4 (D9): without a directory the answer is configured false and
// not_configured, and a refusal the backup's own checks make is the reason.
func TestBackupStatusRefusals(t *testing.T) {
	r := newRig(t)
	r.addVM(vmA, "web")
	r.svc.o.Directory = ""
	st, err := r.svc.Status(context.Background(), models.BackupStatusRequest{Kind: "vm", GuestID: vmA})
	if err != nil || st.Configured || st.CanBackUp || st.Reason != models.ReasonNotConfigured || st.Directory != nil {
		t.Fatalf("%+v %v", st, err)
	}
}

// D32: the status read's answer for a guest with the longest names, through
// the real JSON, stays far under the task engine's 256 KiB limit.
func TestBackupStatusLongestNames(t *testing.T) {
	r := newRig(t)
	r.addVM(vmA, "v"+strings.Repeat("x", 62))
	r.backupAs(daily, vmA)
	st, err := r.svc.Status(context.Background(), models.BackupStatusRequest{Kind: "vm", GuestID: vmA})
	b, _ := json.Marshal(st)
	if err != nil || st.LastDaily == nil || len(b) > 4096 {
		t.Fatalf("%v, %d bytes", err, len(b))
	}
}

// V4 (D9): the status read makes no file-system read (the checker fails
// the test once the first check is done); a cancelled daily backup is not
// the last daily backup and no failure; the failures in a row stop at 10.
func TestBackupStatusNoReadCancelledAndCap(t *testing.T) {
	r := newRig(t)
	r.addVM(vmA, "web")
	r.svc.Check()
	ctx := context.Background()
	read := func() models.BackupStatus {
		t.Helper()
		owner := r.svc.o.Checker.Owner
		r.svc.o.Checker.Owner = func(uint32) bool { t.Error("the status read walked the directory"); return true }
		defer func() { r.svc.o.Checker.Owner = owner }()
		st, err := r.svc.Status(ctx, models.BackupStatusRequest{Kind: "vm", GuestID: vmA})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if st := read(); !st.CanBackUp || st.Directory == nil || !st.Directory.OK {
		t.Fatalf("fresh: %+v", st)
	}
	r.backupAs(daily, vmA)
	ok := read().LastDaily
	// A daily backup cancelled while its snapshot waits.
	started := make(chan struct{})
	r.host.mu.Lock()
	r.host.hooks["snapshot"] = func(ctx context.Context) error { close(started); <-ctx.Done(); return ctx.Err() }
	r.host.mu.Unlock()
	task, err := r.svc.Backup(ctx, daily, models.BackupRequest{Kind: "vm", GuestID: vmA})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if st := read(); st.RunningTaskID != task.ID {
		t.Fatalf("running: %+v", st)
	}
	if _, err := r.engine.Cancel(ctx, task.ID, tasks.CancelRequest{Actor: models.TaskActor{ID: "u-1", Name: "admin"}, RequestID: "c"}); err != nil {
		t.Fatal(err)
	}
	if got := r.wait(task.ID); got.Status != models.TaskCancelled {
		t.Fatalf("the backup ended %s", got.Status)
	}
	if st := read(); st.LastDaily == nil || st.LastDaily.TaskID != ok.TaskID || st.DailyFailuresInARow != 0 || st.RunningTaskID != "" {
		t.Fatalf("after a cancel: %+v %+v", st, st.LastDaily)
	}
	r.host.mu.Lock()
	r.host.hooks["snapshot"] = func(context.Context) error { return errors.New("boom") }
	r.host.mu.Unlock()
	for range models.MaxFailuresCounted + 2 {
		r.backupAs(daily, vmA)
	}
	if st := read(); st.DailyFailuresInARow != models.MaxFailuresCounted || st.LastDaily.Status != models.TaskFailed {
		t.Fatalf("after 12 failures: %+v", st)
	}
}

// The review's F6: an interrupted daily backup, read through the status
// read, is not the last daily backup and no failure.
func TestBackupStatusInterrupted(t *testing.T) {
	r := newRig(t)
	r.addVM(vmA, "web")
	ctx := context.Background()
	r.backupAs(daily, vmA)
	st, err := r.svc.Status(ctx, models.BackupStatusRequest{Kind: "vm", GuestID: vmA})
	if err != nil || st.LastDaily == nil {
		t.Fatalf("%+v %v", st, err)
	}
	ok := st.LastDaily.TaskID
	store := database.NewTaskStore(r.db)
	now := time.Now().UTC()
	task := tasks.Task{ID: "interrupted-daily", NodeID: r.svc.o.NodeID, Type: models.TaskGuestBackup, ResourceType: ResourceBackup, ResourceID: vmA,
		Actor: models.TaskActor{ID: audit.ActorBackup, Name: audit.ActorBackup}, RequestHash: "h", Payload: json.RawMessage(`{}`), CreatedAt: now}
	if _, _, err := store.Create(ctx, task, "", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := store.InterruptAll(ctx, now, "interrupted", "the agent restarted"); err != nil {
		t.Fatal(err)
	}
	st, err = r.svc.Status(ctx, models.BackupStatusRequest{Kind: "vm", GuestID: vmA})
	if err != nil || st.LastDaily == nil || st.LastDaily.TaskID != ok || st.DailyFailuresInARow != 0 || st.RunningTaskID != "" {
		t.Fatalf("after an interrupted daily backup: %+v %+v %v", st, st.LastDaily, err)
	}
}
