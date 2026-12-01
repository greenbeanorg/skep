package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/memberapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

const maintenancePath = Prefix + "/cluster/members/wu/maintenance"

// D10 (step 8f-2): cluster:manage only, no body, the name checked, one
// call with the user and the request ID, the answer and the audit entries.
func TestClusterMaintenance(t *testing.T) {
	e := freshEnv(t)
	for _, c := range []struct {
		method, action string
		on             bool
	}{{http.MethodPost, ActionClusterMaintenanceSet, true}, {http.MethodDelete, ActionClusterMaintenanceClear, false}} {
		f := &fakeMembers{}
		h := e.clusterHandler(f)
		for _, role := range []string{auth.RoleOperator, auth.RoleViewer} {
			rec := e.serve(h, request{method: c.method, path: maintenancePath, role: role})
			if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), auth.PermClusterManage) {
				t.Errorf("%s as %s: %d %s", c.method, role, rec.Code, rec.Body)
			}
		}
		if rec := e.serve(h, request{method: c.method, path: maintenancePath}); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session: %d", c.method, rec.Code)
		}
		for _, body := range []string{"{}", `{"on":true}`, " "} {
			rec := e.serve(h, request{method: c.method, path: maintenancePath, role: auth.RoleAdmin, body: body})
			if eb := errorOf(t, rec.Body.Bytes()); rec.Code != http.StatusBadRequest || eb.Code != "invalid_request" {
				t.Errorf("%s with the body %q: %d %s", c.method, body, rec.Code, rec.Body)
			}
		}
		if rec := e.serve(h, request{method: c.method, path: Prefix + "/cluster/members/bad%20name/maintenance", role: auth.RoleAdmin}); rec.Code != http.StatusBadRequest {
			t.Errorf("%s of a bad name: %d", c.method, rec.Code)
		}
		if f.actor != "" {
			t.Fatalf("a refused request reached skep-cluster as %q", f.actor)
		}
		rec := e.serve(h, request{method: c.method, path: maintenancePath, role: auth.RoleAdmin})
		var got models.ClusterMaintenance
		want := models.ClusterMaintenance{NodeID: "n9", Name: "wu", Maintenance: c.on, ClusterID: "c9", OpID: "op4", Outcome: "applied"}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got != want || !strings.Contains(rec.Body.String(), `"maintenance":`) {
			t.Fatalf("%s: %d %s", c.method, rec.Code, rec.Body)
		}
		if f.maintenance.Name != "wu" || f.maintenance.On == nil || *f.maintenance.On != c.on || !memberapi.ValidUserActor(f.actor) || !memberapi.ValidRequestID(f.request) {
			t.Fatalf("sent %+v", f.maintenance)
		}
		en := lastAudit(t, e, c.action)
		if en.Outcome != "success" || en.ResourceType != "cluster_member" || en.ResourceID != "n9" || en.Details["node_name"] != "wu" ||
			en.Details["node_id"] != "n9" || en.Details["op_id"] != "op4" || en.Details["outcome"] != "applied" {
			t.Fatalf("audit: %+v", en)
		}
		// Failures: the guard, an unknown name, a member that is joining.
		for _, x := range []struct {
			status  int
			code    string
			want    int
			wantC   string
			outcome string
		}{
			{503, "unavailable", 503, auth.CodeNoQuorum, "not_written"},
			{404, "not_found", 404, "not_found", ""},
			{409, "invalid", 409, CodeClusterRefused, ""},
			{503, "removed", 503, auth.CodeNoQuorum, "not_written"},
			{503, "outcome_unknown", 503, auth.CodeNoQuorum, "unknown"},
		} {
			msg := "not every member can apply member.maintenance: star (id): its build; nothing was written"
			rec := e.serve(e.clusterHandler(&fakeMembers{err: &memberapi.Error{HTTPStatus: x.status, Code: x.code, Message: msg}}),
				request{method: c.method, path: maintenancePath, role: auth.RoleAdmin})
			eb := errorOf(t, rec.Body.Bytes())
			if rec.Code != x.want || eb.Code != x.wantC || !strings.Contains(eb.Message, "star (id)") || (x.outcome != "" && eb.Details["outcome"] != x.outcome) {
				t.Errorf("%s %s: %d %s", c.method, x.code, rec.Code, rec.Body)
			}
			if en := lastAudit(t, e, c.action); en.Outcome != "failure" || en.Details["error_code"] != x.wantC || en.Details["node_name"] != "wu" {
				t.Errorf("%s %s audit: %+v", c.method, x.code, en)
			}
		}
	}
}

// D10, D11 against a real one-node skep-cluster: set, unchanged, shown,
// cleared; without quorum refused by the gate.
func TestClusterMaintenanceThroughARealSocket(t *testing.T) {
	e := freshEnv(t)
	h := e.clusterHandler(memberapi.NewClient(e.node.Socket))
	path := Prefix + "/cluster/members/test/maintenance"
	// A new leader writes nothing until its barrier has succeeded.
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if rec := e.serve(h, request{method: http.MethodDelete, path: path, role: auth.RoleAdmin}); rec.Code == http.StatusOK {
			break
		}
	}
	for _, c := range []struct {
		method, outcome string
		on              bool
	}{{http.MethodPost, "applied", true}, {http.MethodPost, "unchanged", true}, {http.MethodDelete, "applied", false}, {http.MethodDelete, "unchanged", false}} {
		rec := e.serve(h, request{method: c.method, path: path, role: auth.RoleAdmin})
		var got models.ClusterMaintenance
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || got.Outcome != c.outcome || got.Maintenance != c.on ||
			!strings.HasPrefix(got.OpID, "maintenance:"+got.NodeID+":") {
			t.Fatalf("%s: %d %s", c.method, rec.Code, rec.Body)
		}
		rec = e.serve(h, request{method: http.MethodGet, path: Prefix + "/cluster", role: auth.RoleViewer})
		var view models.Cluster
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &view) != nil || len(view.Members) != 1 || view.Members[0].Maintenance != c.on ||
			(view.Members[0].MaintenanceSince != nil) != c.on {
			t.Fatalf("view: %s", rec.Body)
		}
		if !c.on && strings.Contains(rec.Body.String(), "maintenance_since") {
			t.Fatalf("maintenance_since while off: %s", rec.Body)
		}
	}
	if rec := e.serve(h, request{method: http.MethodPost, path: Prefix + "/cluster/members/nobody/maintenance", role: auth.RoleAdmin}); rec.Code != 404 {
		t.Fatalf("unknown: %d %s", rec.Code, rec.Body)
	}
}
