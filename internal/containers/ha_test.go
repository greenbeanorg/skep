package containers

import (
	"context"
	"testing"

	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

func (f *fixture) act(id, action string) (tasks.Task, error) {
	f.t.Helper()
	task, err := f.svc.Action(context.Background(), id, models.ContainerAction{Action: action}, f.sub)
	if err != nil {
		return tasks.Task{}, err
	}
	return f.wait(task.ID), nil
}

func (f *fixture) read(id string) models.Container {
	f.t.Helper()
	c, err := f.svc.Container(context.Background(), id)
	if err != nil {
		f.t.Fatal(err)
	}
	return c
}

func only(call string, n int, err error) func(string, int) error {
	return func(c string, i int) error {
		if c == call && (n == 0 || i == n) {
			return err
		}
		return nil
	}
}

// D9, D21: a start and a restart are judged at submit and in the task; a
// refused restart leaves the jail running with its JID and desired state;
// refused after its stop, the jail is down with desired state running; a
// stop is never judged.
func TestJailStartsAreJudged(t *testing.T) {
	f := newFixture(t)
	c := f.create(models.ContainerCreate{Name: "web1", TemplateID: f.minimal})
	f.ha.set(only("submit", 0, errNoLease))
	_, err := f.act(c.ID, "start")
	wantCode(t, err, models.CodeHANoLease)
	f.ha.set(only("start", 0, errNoLease))
	if done, err := f.act(c.ID, "start"); err != nil || done.ErrorCode != models.CodeHANoLease {
		t.Fatalf("start in the task: %v %+v", err, done)
	}
	if got := f.read(c.ID); got.State != models.ContainerStopped || got.DesiredState != models.ContainerStopped || got.StartedOnce {
		t.Fatalf("after the refused start: %+v", got)
	}
	f.ha.set(nil)
	if done, err := f.act(c.ID, "start"); err != nil || done.Status != models.TaskSucceeded {
		t.Fatalf("start: %v %+v", err, done)
	}
	before := f.read(c.ID)
	f.ha.set(only("submit", 0, errNoLease))
	_, err = f.act(c.ID, "restart")
	wantCode(t, err, models.CodeHANoLease)
	f.ha.set(only("start", 0, errNoLease))
	if done, err := f.act(c.ID, "restart"); err != nil || done.ErrorCode != models.CodeHANoLease {
		t.Fatalf("restart in the task: %v %+v", err, done)
	}
	got := f.read(c.ID)
	if got.State != models.ContainerRunning || got.DesiredState != models.ContainerRunning || got.JID == nil || *got.JID != *before.JID {
		t.Fatalf("the refused restart touched the jail: %+v", got)
	}
	f.ha.set(only("start", 2, errNoLease))
	if done, err := f.act(c.ID, "restart"); err != nil || done.ErrorCode != models.CodeHANoLease {
		t.Fatalf("the start half: %v %+v", err, done)
	}
	if got := f.read(c.ID); got.State != models.ContainerStopped || got.DesiredState != models.ContainerRunning {
		t.Fatalf("after the start half: %+v", got)
	}
	f.ha.set(nil)
	if done, err := f.act(c.ID, "start"); err != nil || done.Status != models.TaskSucceeded {
		t.Fatalf("start again: %v %+v", err, done)
	}
	f.ha.set(func(string, int) error { return errNoLease })
	if done, err := f.act(c.ID, "stop"); err != nil || done.Status != models.TaskSucceeded {
		t.Fatalf("a stop was judged: %v %+v", err, done)
	}
}

// D13: a delete is refused at submit and in the task while HA is on.
func TestJailDeleteWhileHAIsOn(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	c := f.create(models.ContainerCreate{Name: "web1", TemplateID: f.minimal})
	on := models.HAOn(c.ID, "it is deleted")
	f.ha.set(only("not_on", 0, on))
	_, err := f.svc.DeleteContainer(ctx, c.ID, f.sub)
	wantCode(t, err, models.CodeHAOn)
	f.ha.set(only("not_on", 2, on))
	task, err := f.svc.DeleteContainer(ctx, c.ID, f.sub)
	if err != nil {
		t.Fatal(err)
	}
	if done := f.wait(task.ID); done.ErrorCode != models.CodeHAOn {
		t.Fatalf("in the task: %+v", done)
	}
	f.read(c.ID)
}
