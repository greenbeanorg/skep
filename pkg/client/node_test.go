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
