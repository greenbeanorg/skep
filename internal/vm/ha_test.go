package vm

import (
	"context"
	"errors"
	"testing"

	"github.com/greenbeanorg/skep/pkg/models"
)

func codeOf(err error) string {
	var me *models.Error
	if errors.As(err, &me) {
		return me.Code
	}
	return ""
}

// D9: a start is judged at submit and in its task, before desired_state is
// written; a stop is never judged.
func TestStartIsJudged(t *testing.T) {
	f := newFixture(t)
	vm := f.create(basicVM("web1"))
	f.ha.set(func(string, int) error { return errNoLease })
	if _, err := f.act(vm.ID, models.VMActionStart, nil); codeOf(err) != models.CodeHANoLease {
		t.Fatalf("at submit: %v", err)
	}
	f.ha.set(func(call string, _ int) error {
		if call == "start" {
			return errNoLease
		}
		return nil
	})
	task, err := f.act(vm.ID, models.VMActionStart, nil)
	if err != nil || task.Status != models.TaskFailed || task.Error.Code != models.CodeHANoLease {
		t.Fatalf("in the task: %v %+v", err, task)
	}
	if got := f.observed(vm.ID); got.DesiredState != models.VMStopped || got.Observed.State != models.VMStopped {
		t.Fatalf("after the refusal: %+v", got)
	}
	f.ha.set(nil)
	if task, err := f.act(vm.ID, models.VMActionStart, nil); err != nil || task.Status != models.TaskSucceeded {
		t.Fatalf("start: %v %+v", err, task)
	}
	f.ha.set(func(string, int) error { return errNoLease })
	if task, err := f.act(vm.ID, models.VMActionForceStop, nil); err != nil || task.Status != models.TaskSucceeded {
		t.Fatalf("a stop was judged: %v %+v", err, task)
	}
}

// D21: a restart that is refused leaves the VM running, the same runner
// and desired_state untouched; refused after its stop, the VM is down with
// desired_state running.
func TestRestartIsJudgedBeforeItsStop(t *testing.T) {
	f := newFixture(t)
	vm := f.create(basicVM("web1"))
	if task, err := f.act(vm.ID, models.VMActionStart, nil); err != nil || task.Status != models.TaskSucceeded {
		t.Fatalf("start: %v %+v", err, task)
	}
	before := f.observed(vm.ID)
	for _, at := range []string{"submit", "start"} {
		f.ha.set(func(call string, _ int) error {
			if call == at {
				return errNoLease
			}
			return nil
		})
		task, err := f.act(vm.ID, models.VMActionRestart, nil)
		if err == nil && task.Status == models.TaskFailed {
			err = &models.Error{Code: task.Error.Code}
		}
		if codeOf(err) != models.CodeHANoLease {
			t.Fatalf("%s: %v %+v", at, err, task)
		}
		got := f.observed(vm.ID)
		if got.Observed.State != models.VMRunning || got.DesiredState != models.VMRunning || got.Observed.PID == nil || *got.Observed.PID != *before.Observed.PID {
			t.Fatalf("%s: the refused restart touched the VM: %+v", at, got)
		}
	}
	f.ha.set(func(call string, n int) error {
		if call == "start" && n == 2 {
			return errNoLease
		}
		return nil
	})
	five := 5
	task, err := f.act(vm.ID, models.VMActionRestart, &five)
	if err != nil || task.Status != models.TaskFailed || task.Error.Code != models.CodeHANoLease {
		t.Fatalf("the start half: %v %+v", err, task)
	}
	if got := f.observed(vm.ID); got.Observed.State == models.VMRunning || got.DesiredState != models.VMRunning {
		t.Fatalf("after the start half: %+v", got)
	}
}

// The rule may wait 10 s for the cluster: the memory budget is looked at
// again after it.
func TestMemoryIsCheckedAfterTheWait(t *testing.T) {
	f := newFixture(t)
	big := basicVM("a")
	big.Memory = models.ByteSize(3 * gib)
	a := f.create(big)
	big.Name = "b"
	b := f.create(big)
	f.ha.set(func(call string, _ int) error {
		if call == "start" {
			if _, err := f.db.Exec(`UPDATE virtual_machines SET observed_state = 'running' WHERE id = ?`, a.ID); err != nil {
				t.Error(err)
			}
		}
		return nil
	})
	if task, err := f.act(b.ID, models.VMActionStart, nil); err != nil || task.Status != models.TaskFailed || task.Error.Code != models.CodeInsufficientMemory {
		t.Fatalf("%v %+v", err, task)
	}
	if got := f.observed(b.ID); got.DesiredState != models.VMStopped {
		t.Fatalf("after the refusal: %+v", got)
	}
}

// D13: a delete is refused at submit and in the task while HA is on.
func TestDeleteWhileHAIsOn(t *testing.T) {
	f := newFixture(t)
	vm := f.create(basicVM("web1"))
	ctx := context.Background()
	on := models.HAOn(vm.ID, "it is deleted")
	f.ha.set(func(string, int) error { return on })
	if _, err := f.svc.DeleteVM(ctx, vm.ID, f.sub); codeOf(err) != models.CodeHAOn {
		t.Fatalf("at submit: %v", err)
	}
	f.ha.set(func(call string, n int) error {
		if n == 2 {
			return on
		}
		return nil
	})
	task, err := f.svc.DeleteVM(ctx, vm.ID, f.sub)
	if err != nil {
		t.Fatal(err)
	}
	if done := f.wait(task.ID); done.Status != models.TaskFailed || done.ErrorCode != models.CodeHAOn {
		t.Fatalf("in the task: %+v", done)
	}
	if _, err := f.svc.VM(ctx, vm.ID); err != nil {
		t.Fatalf("the VM is gone: %v", err)
	}
}
