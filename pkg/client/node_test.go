package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/pkg/models"
)

// D14, D24 (step 8e-2a): the calls of Node carry the node parameter, next
// to their own; without a node, and on every guest call, none is sent.
func TestNodeCalls(t *testing.T) {
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+strings.TrimPrefix(r.URL.RequestURI(), Prefix))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c, err := New(Options{Server: srv.URL, Pin: PublicKeyPin(srv.Certificate())})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	n := c.Node("star")
	_, e1 := n.System(ctx)
	_, e2 := n.Tasks(ctx, models.TaskListOptions{Status: "failed", Limit: 2, Cursor: "c"})
	_, e3 := n.Task(ctx, "t1")
	_, e4 := n.VMs(ctx, models.VMListOptions{State: "running", Limit: 2, Cursor: "c"})
	_, e5 := n.CreateVM(ctx, models.VMCreate{})
	_, e6 := c.TaskOn(ctx, "t1", "star")
	_, e7 := c.System(ctx)
	_, e8 := c.Tasks(ctx, models.TaskListOptions{})
	_, e9 := c.Task(ctx, "t1")
	_, e10 := c.VMs(ctx, models.VMListOptions{Limit: 3})
	_, e11 := c.CreateVM(ctx, models.VMCreate{})
	_, e12 := c.VM(ctx, "v1")
	_, e13 := c.DeleteVM(ctx, "v1")
	for i, err := range []error{e1, e2, e3, e4, e5, e6, e7, e8, e9, e10, e11, e12, e13} {
		if err != nil {
			t.Errorf("call %d: %v", i+1, err)
		}
	}
	want := []string{"GET /system?node=star", "GET /tasks?cursor=c&limit=2&node=star&status=failed", "GET /tasks/t1?node=star",
		"GET /vms?cursor=c&limit=2&node=star&state=running", "POST /vms?node=star", "GET /tasks/t1?node=star",
		"GET /system", "GET /tasks", "GET /tasks/t1", "GET /vms?limit=3", "POST /vms", "GET /vms/v1", "DELETE /vms/v1"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("sent:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The jail calls: the node parameter on the node routes only (list and
// create); every call on one jail goes by its ID, with no parameter.
func TestContainerCalls(t *testing.T) {
	var got []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+strings.TrimPrefix(r.URL.RequestURI(), Prefix))
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c, err := New(Options{Server: srv.URL, Pin: PublicKeyPin(srv.Certificate())})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	n := c.Node("star")
	var errs []error
	keep := func(_ any, err error) { errs = append(errs, err) }
	keep(n.Containers(ctx, models.ContainerListOptions{Limit: 2, Cursor: "c"}))
	keep(n.CreateContainer(ctx, models.ContainerCreate{}))
	keep(c.Containers(ctx, models.ContainerListOptions{}))
	keep(c.CreateContainer(ctx, models.ContainerCreate{}))
	keep(c.Container(ctx, "j/1"))
	keep(c.DeleteContainer(ctx, "j1"))
	keep(c.ContainerAction(ctx, "j1", models.ContainerAction{Action: "stop"}))
	keep(c.ContainerConsoleLog(ctx, "j1"))
	keep(c.ContainerSnapshots(ctx, "j1"))
	keep(c.CreateContainerSnapshot(ctx, "j1", models.SnapshotCreate{Name: "s"}))
	keep(c.RollbackContainerSnapshot(ctx, "j1", "s1", models.SnapshotRollback{}))
	keep(c.DeleteContainerSnapshot(ctx, "j1", "s1"))
	keep(c.CloneContainer(ctx, "j1", models.ContainerClone{Name: "j2"}))
	for i, err := range errs {
		if err != nil {
			t.Errorf("call %d: %v", i+1, err)
		}
	}
	want := []string{"GET /containers?cursor=c&limit=2&node=star", "POST /containers?node=star", "GET /containers", "POST /containers",
		"GET /containers/j%2F1", "DELETE /containers/j1", "POST /containers/j1/actions", "GET /containers/j1/console-log",
		"GET /containers/j1/snapshots", "POST /containers/j1/snapshots", "POST /containers/j1/snapshots/s1/rollback",
		"DELETE /containers/j1/snapshots/s1", "POST /containers/j1/clone"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("sent:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
