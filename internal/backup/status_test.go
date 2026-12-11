package backup

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/audit"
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
