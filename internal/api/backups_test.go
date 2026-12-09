package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/pkg/models"
)

// V10 (D13, D14, D20): a viewer lists a node's backup files and can back
// up or restore nothing; an operator can back up or restore nothing; an
// administrator can; restore over the original is refused not_built.
func TestBackupRoutesByRole(t *testing.T) {
	e := shared(t)
	agent := newRecAgent(fwSelf)
	h := NewHandler(Options{Backend: agent, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access, Logger: quietLog()})
	restore := `{"backup_id":"` + fwBackup + `","mode":"new"}`
	for _, c := range []struct {
		role, method, path, body string
		code                     int
	}{
		{auth.RoleViewer, http.MethodGet, "/backups", "", 200},
		{auth.RoleViewer, http.MethodPost, "/vms/" + fwGuest + "/backups", "{}", 403},
		{auth.RoleViewer, http.MethodPost, "/containers/" + fwGuest + "/backups", "{}", 403},
		{auth.RoleViewer, http.MethodPost, "/backups/restore", restore, 403},
		{auth.RoleOperator, http.MethodPost, "/vms/" + fwGuest + "/backups", "{}", 403},
		{auth.RoleOperator, http.MethodPost, "/backups/restore", restore, 403},
		{auth.RoleAdmin, http.MethodPost, "/vms/" + fwGuest + "/backups", "{}", 202},
		{auth.RoleAdmin, http.MethodPost, "/containers/" + fwGuest + "/backups", "{}", 202},
		{auth.RoleAdmin, http.MethodPost, "/backups/restore", restore, 202},
	} {
		agent.take()
		rec := e.serve(h, request{method: c.method, path: Prefix + c.path, role: c.role, body: c.body})
		if rec.Code != c.code {
			t.Errorf("%s %s %s: %d %s", c.role, c.method, c.path, rec.Code, rec.Body)
		}
		calls := agent.take()
		if c.code == 403 && len(calls) != 0 {
			t.Errorf("%s %s %s: the agent was asked: %+v", c.role, c.method, c.path, calls)
		}
	}
	for body, want := range map[string]string{
		`{"backup_id":"` + fwBackup + `","mode":"over"}`:                    `"reason":"not_built"`,
		`{"backup_id":"` + fwBackup + `","mode":"sideways"}`:                models.CodeInvalidRequest,
		`{"backup_id":"x","mode":"new"}`:                                    models.CodeInvalidRequest,
		`{"backup_id":"cccccccc-0000-4000-8000-00000000000c","mode":"new"}`: "not_found",
	} {
		rec := e.serve(h, request{method: http.MethodPost, path: Prefix + "/backups/restore", role: auth.RoleAdmin, body: body})
		if rec.Code < 400 || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
		for _, c := range agent.take() {
			if c.op == "Restore" {
				t.Errorf("%s: the agent was asked to restore", body)
			}
		}
	}
	if n := e.auditCount(t, "action = ? AND details LIKE ?", ActionBackupRestore, "%\"new_name\":\"rb-vm\"%"); n < 1 {
		t.Errorf("%d restore audit entries with the new name", n)
	}
}
