package api

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeHA is the HA setting; on makes it refuse a delete and a restore over.
type fakeHA struct {
	mu   sync.Mutex
	on   bool
	sets []bool
	left bool
}

func (f *fakeHA) Get(_ context.Context, _, id string) (models.HAView, error) {
	return models.HAView{GuestID: id, NotProtected: []models.HAUnprotected{}}, nil
}

func (f *fakeHA) Set(_ context.Context, _, id string, on bool) (models.HAView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sets = append(f.sets, on)
	v := models.HAView{GuestID: id, On: on, Outcome: "applied", NotProtected: []models.HAUnprotected{}}
	if f.left {
		v.MarkLeft = &models.ErrorBody{Code: models.CodeClusterStateUnknown, Message: "x"}
	}
	return v, nil
}

func (f *fakeHA) Refuse(_ context.Context, id, what string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.on {
		return models.HAOn(id, what)
	}
	return nil
}

// D16: a viewer reads HA; only ha:manage turns it on or off; the body is
// {"on": bool} alone; the change is audited with the guest and the node.
func TestHARoutes(t *testing.T) {
	e := shared(t)
	agent := newRecAgent(fwSelf)
	ha := &fakeHA{left: true}
	opts := Options{Backend: agent, HA: ha, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access, Logger: quietLog()}
	h := NewHandler(opts)
	for _, kind := range []string{"/vms/", "/containers/"} {
		path := Prefix + kind + fwGuest + "/ha"
		for _, c := range []struct {
			role, method, body string
			code               int
		}{
			{auth.RoleViewer, http.MethodGet, "", 200},
			{auth.RoleViewer, http.MethodPut, `{"on":true}`, 403},
			{auth.RoleOperator, http.MethodPut, `{"on":true}`, 403},
			{auth.RoleAdmin, http.MethodPut, `{"on":true}`, 200},
			{auth.RoleAdmin, http.MethodPut, `{"on":false}`, 200},
			{auth.RoleAdmin, http.MethodPut, `{}`, 400},
			{auth.RoleAdmin, http.MethodPut, `{"on":null}`, 400},
			{auth.RoleAdmin, http.MethodPut, `{"on":"yes"}`, 400},
			{auth.RoleAdmin, http.MethodPut, `{"on":true,"force":true}`, 400},
		} {
			if rec := e.serve(h, request{method: c.method, path: path, role: c.role, body: c.body}); rec.Code != c.code {
				t.Errorf("%s %s %s %s: %d %s", c.role, c.method, kind, c.body, rec.Code, rec.Body)
			}
		}
	}
	if !slices.Equal(ha.sets, []bool{true, false, true, false}) {
		t.Fatalf("sets %v", ha.sets)
	}
	if n := e.auditCount(t, "action = ? AND resource_id = ? AND details LIKE ? AND details LIKE ? AND details LIKE ?",
		ActionHASet, fwGuest, "%\"on\":false%", "%\"node\":\"%", "%\"mark_left\":\"cluster_state_unknown\"%"); n != 2 {
		t.Errorf("%d audit entries", n)
	}
	opts.HA = nil
	if rec := e.serve(NewHandler(opts), request{method: http.MethodGet, path: Prefix + "/vms/" + fwGuest + "/ha", role: auth.RoleAdmin}); rec.Code != 404 {
		t.Errorf("without the service: %d", rec.Code)
	}
}

// D13: with HA on, a delete is refused before the agent is asked.
func TestDeleteRefusedWhileHA(t *testing.T) {
	e := shared(t)
	for _, on := range []bool{true, false} {
		for path, op := range map[string]string{"/vms/": "DeleteVM", "/containers/": "DeleteContainer"} {
			agent := newRecAgent(fwSelf)
			h := NewHandler(Options{Backend: agent, HA: &fakeHA{on: on}, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access, Logger: quietLog()})
			rec := e.serve(h, request{method: http.MethodDelete, path: Prefix + path + fwGuest, role: auth.RoleAdmin})
			calls := agent.take()
			asked := slices.ContainsFunc(calls, func(c agentCall) bool { return c.op == op })
			if on != (rec.Code == http.StatusConflict) || on == asked {
				t.Errorf("%s, HA on %v: %d %s, asked %v", path, on, rec.Code, rec.Body, calls)
			}
		}
	}
}
