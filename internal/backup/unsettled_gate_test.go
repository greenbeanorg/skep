package backup

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// stubs are the guest's task types the backup rig does not run, each
// doing nothing, so the engine accepts them.
func stubs(types ...string) []tasks.Definition {
	var out []tasks.Definition
	for _, ty := range types {
		out = append(out, tasks.Definition{Type: ty, Timeout: time.Minute,
			Run: func(context.Context, tasks.Task, tasks.Reporter) (any, error) { return nil, nil }})
	}
	return out
}

// G2 (V2): while vmA has a pending row, every request that changes it is
// refused before a task exists, with resource_busy; a stop and a read are
// not; once the row is settled, each is accepted.
func TestUnsettledGuestIsLeftAlone(t *testing.T) {
	ctx := context.Background()
	changes := []string{models.TaskVMStart, models.TaskVMRestart, models.TaskVMDelete, models.TaskVMUpdate, models.TaskVMSnapshotCreate,
		models.TaskVMSnapshotRollback, models.TaskVMSnapshotDelete, models.TaskVMClone}
	o := newOverRig(t, stubs(append(changes, models.TaskVMStop, models.TaskVMForceStop, models.TaskGuestReplicate)...)...)
	o.failKeep(1000)
	failed := o.failedOver()
	if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsidePending {
		t.Fatalf("rows %+v", r)
	}
	submit := func(ty, rtype string) (tasks.Task, error) {
		tk, _, err := o.engine.Submit(ctx, tasks.Request{Type: ty, ResourceType: rtype, ResourceID: vmA, Actor: who.Actor})
		return tk, err
	}
	busy := func(what string, err error) {
		t.Helper()
		var me *models.Error
		if !errors.As(err, &me) || me.Code != models.CodeResourceBusy || !strings.Contains(me.Message, "has not been settled") ||
			me.Details["task_id"] != failed.ID {
			t.Errorf("%s: %v, want resource_busy naming the unsettled restore", what, err)
		}
	}
	for _, ty := range changes {
		_, err := submit(ty, models.VMResource)
		busy(ty, err)
	}
	_, err := submit(models.TaskGuestReplicate, replication.ResourceReplication)
	busy("a replication copy", err)
	_, err = o.svc.Backup(ctx, who, models.BackupRequest{Kind: "vm", GuestID: vmA})
	busy("a backup", err)
	_, err = o.over()
	busy("a second restore over", err)
	if r := o.rows(); len(r) != 1 {
		t.Fatalf("rows %+v", r)
	}
	for _, ty := range []string{models.TaskVMStop, models.TaskVMForceStop} {
		tk, err := submit(ty, models.VMResource)
		if err != nil {
			t.Fatalf("%s refused: %v", ty, err)
		}
		o.wait(tk.ID)
	}
	if l, err := o.svc.SetAsides(ctx); err != nil || len(l.Unfinished) != 1 {
		t.Errorf("the list %+v %v", l, err)
	}

	o.failKeep(0)
	o.svc.SweepSetAside(ctx)
	if r := o.rows(); len(r) != 1 || r[0].State != models.SetAsideKept {
		t.Fatalf("not settled: %+v", r)
	}
	for _, ty := range changes {
		tk, err := submit(ty, models.VMResource)
		if err != nil {
			t.Fatalf("%s after the settle: %v", ty, err)
		}
		o.wait(tk.ID)
	}
	if task := o.backup("vm", vmA); task.Status != models.TaskSucceeded {
		t.Errorf("backup after the settle: %s %s", task.Status, task.ErrorMessage)
	}
}
