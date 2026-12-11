package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeJobs is the daily backup job's service as the routes see it.
type fakeJobs struct {
	mu    sync.Mutex
	calls []string
	reqs  []models.BackupJobSetRequest
	keep  int
	why   string
	err   error
}

func (f *fakeJobs) rec(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeJobs) View(_ context.Context, kind, id string) (models.BackupJobView, error) {
	f.rec("View " + kind)
	return models.BackupJobView{GuestID: id, DailyHour: 2, Schedule: &models.BackupJobSchedule{}}, f.err
}

func (f *fakeJobs) Set(_ context.Context, kind, id string, req models.BackupJobSetRequest) (models.BackupJobView, error) {
	f.rec("Set " + kind)
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	v := models.BackupJobView{GuestID: id, DailyHour: 2, Outcome: "applied", Schedule: &models.BackupJobSchedule{}}
	if *req.Enabled {
		v.Job = &models.BackupJobSetting{Keep: *req.Keep}
	}
	return v, f.err
}

func (f *fakeJobs) KeepFor(_ context.Context, id string) (int, string) {
	f.rec("KeepFor")
	return f.keep, f.why
}

// V8 (D23, D24): a viewer reads a guest's job and cannot set it; an
// operator cannot set it; an administrator can, with D24's body rules
// checked before the service is asked; the access audit carries the
// guest's ID and name, enabled, keep and the node.
func TestBackupJobRoutes(t *testing.T) {
	e := shared(t)
	agent := newRecAgent(fwSelf)
	jobs := &fakeJobs{}
	h := NewHandler(Options{Backend: agent, BackupJobs: jobs, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access, Logger: quietLog()})
	for _, c := range []struct {
		role, method, path, body string
		code                     int
	}{
		{auth.RoleViewer, http.MethodGet, "/vms/" + fwGuest + "/backup-job", "", 200},
		{auth.RoleViewer, http.MethodGet, "/containers/" + fwGuest + "/backup-job", "", 200},
		{auth.RoleViewer, http.MethodPut, "/vms/" + fwGuest + "/backup-job", `{"enabled":false}`, 403},
		{auth.RoleOperator, http.MethodPut, "/containers/" + fwGuest + "/backup-job", `{"enabled":false}`, 403},
		{auth.RoleAdmin, http.MethodPut, "/vms/" + fwGuest + "/backup-job", `{"enabled":true,"keep":7}`, 200},
		{auth.RoleAdmin, http.MethodPut, "/containers/" + fwGuest + "/backup-job", `{"enabled":false}`, 200},
		{auth.RoleAdmin, http.MethodPut, "/vms/" + fwGuest + "/backup-job", `{"enabled":true}`, 400},
		{auth.RoleAdmin, http.MethodPut, "/vms/" + fwGuest + "/backup-job", `{"enabled":true,"keep":0}`, 400},
		{auth.RoleAdmin, http.MethodPut, "/vms/" + fwGuest + "/backup-job", `{"enabled":true,"keep":366}`, 400},
		{auth.RoleAdmin, http.MethodPut, "/vms/" + fwGuest + "/backup-job", `{"enabled":false,"keep":2}`, 400},
		{auth.RoleAdmin, http.MethodPut, "/vms/" + fwGuest + "/backup-job", `{"keep":2}`, 400},
		{auth.RoleAdmin, http.MethodPut, "/vms/" + fwGuest + "/backup-job", `{"enabled":true,"keep":2,"hour":3}`, 400},
		{auth.RoleAdmin, http.MethodPut, "/vms/" + fwGuest + "/backup-job", `{"enabled":"yes"}`, 400},
	} {
		rec := e.serve(h, request{method: c.method, path: Prefix + c.path, role: c.role, body: c.body})
		if rec.Code != c.code {
			t.Errorf("%s %s %s %s: %d %s", c.role, c.method, c.path, c.body, rec.Code, rec.Body)
		}
	}
	jobs.mu.Lock()
	reqs := jobs.reqs
	jobs.mu.Unlock()
	if len(reqs) != 2 || !*reqs[0].Enabled || *reqs[0].Keep != 7 || *reqs[1].Enabled || reqs[1].Keep != nil {
		t.Fatalf("the service was asked %+v", reqs)
	}
	if n := e.auditCount(t, "action = ? AND resource_id = ? AND details LIKE ? AND details LIKE ? AND details LIKE ? AND details LIKE ?",
		ActionBackupJobSet, fwGuest, "%\"enabled\":true%", "%\"keep\":7%", "%\"node\":\"%", "%\"guest_id\":\""+fwGuest+"\"%"); n < 1 {
		t.Errorf("%d audit entries of the job set", n)
	}
	// Without the service: 404.
	h2 := NewHandler(Options{Backend: agent, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access, Logger: quietLog()})
	if rec := e.serve(h2, request{method: http.MethodGet, path: Prefix + "/vms/" + fwGuest + "/backup-job", role: auth.RoleAdmin}); rec.Code != 404 {
		t.Errorf("without the service: %d", rec.Code)
	}
}

// V10 (D21): a backup by hand asks the agent for keep N when the service
// gives one, and says why not otherwise.
func TestBackupByHandKeep(t *testing.T) {
	e := shared(t)
	agent := newRecAgent(fwSelf)
	jobs := &fakeJobs{keep: 3}
	h := NewHandler(Options{Backend: agent, BackupJobs: jobs, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access, Logger: quietLog()})
	rec := e.serve(h, request{method: http.MethodPost, path: Prefix + "/vms/" + fwGuest + "/backups", role: auth.RoleAdmin, body: "{}"})
	var out models.BackupStarted
	json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 202 || out.Keep != 3 || out.KeepNotApplied != "" || out.ID == "" || agent.backups[0].Keep != 3 {
		t.Fatalf("%d %s %+v", rec.Code, rec.Body, agent.backups)
	}
	jobs.keep, jobs.why = 0, "keep N is not applied: the guest has no backup job"
	rec = e.serve(h, request{method: http.MethodPost, path: Prefix + "/containers/" + fwGuest + "/backups", role: auth.RoleAdmin, body: "{}"})
	out = models.BackupStarted{}
	json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 202 || out.Keep != 0 || out.KeepNotApplied != jobs.why || agent.backups[1].Keep != 0 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
