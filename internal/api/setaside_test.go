package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/guestapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// listInventory is a guest inventory that answers List from a fixed set
// and fails any write: a restore over the original writes nothing to it.
type listInventory struct {
	guests []guestapi.GuestInfo
	err    error
	writes int
}

func (l *listInventory) Reserve(context.Context, string, string, string, string, string) (guestapi.WriteResult, error) {
	l.writes++
	return guestapi.WriteResult{}, errors.New("no writes")
}

func (l *listInventory) Release(context.Context, string, string, string, string, string) (guestapi.WriteResult, error) {
	l.writes++
	return guestapi.WriteResult{}, errors.New("no writes")
}

func (l *listInventory) Add(context.Context, string, string, string, string, string, string) (guestapi.WriteResult, error) {
	l.writes++
	return guestapi.WriteResult{}, errors.New("no writes")
}

func (l *listInventory) List(context.Context) (guestapi.GuestsAnswer, error) {
	return guestapi.GuestsAnswer{Guests: l.guests, LeaderKnown: true}, l.err
}

func (l *listInventory) Watch(string) {}

func guestOn(kind, owner, ownerName string) guestapi.GuestInfo {
	return guestapi.GuestInfo{Guest: clusterstate.Guest{ID: fwGuest, Kind: kind, Name: "rb-vm", Owner: owner}, OwnerName: ownerName}
}

// V10 (D1, D2): restore over the original. Name or pool with over is
// invalid; the API refuses not_found, not_owner (naming the owner) and
// kind before the agent is asked; the owner gets the agent's restore with
// mode over and no name, nothing is reserved, and the access audit names
// the backup, the guest, over and the node.
func TestRestoreOverRoutes(t *testing.T) {
	e := shared(t)
	over := `{"backup_id":"` + fwBackup + `","mode":"over"}`
	for _, c := range []struct {
		name   string
		inv    *listInventory
		body   string
		role   string
		code   int
		want   string
		asked  bool
		reason string
	}{
		{"HA is on", &listInventory{guests: []guestapi.GuestInfo{guestOn("vm", fwSelf, "smith")}}, over, auth.RoleAdmin, 409, models.CodeHAOn, false, ""},
		{"name with over", &listInventory{guests: []guestapi.GuestInfo{guestOn("vm", fwSelf, "smith")}},
			`{"backup_id":"` + fwBackup + `","mode":"over","name":"x"}`, auth.RoleAdmin, 400, models.CodeInvalidRequest, false, ""},
		{"pool with over", &listInventory{guests: []guestapi.GuestInfo{guestOn("vm", fwSelf, "smith")}},
			`{"backup_id":"` + fwBackup + `","mode":"over","pool":"tank"}`, auth.RoleAdmin, 400, models.CodeInvalidRequest, false, ""},
		{"not found", &listInventory{}, over, auth.RoleAdmin, 409, "no longer exists; restore it as a new guest", false, models.ReasonNotFound},
		{"not owner", &listInventory{guests: []guestapi.GuestInfo{guestOn("vm", fwStar, "star")}}, over, auth.RoleAdmin, 409,
			"ask with --node star", false, models.ReasonNotOwner},
		{"kind", &listInventory{guests: []guestapi.GuestInfo{guestOn("container", fwSelf, "smith")}}, over, auth.RoleAdmin, 409,
			"is a container", false, models.ReasonKind},
		{"inventory unreadable", &listInventory{err: errors.New("down")}, over, auth.RoleAdmin, 503, auth.CodeNoQuorum, false, ""},
		{"operator", &listInventory{guests: []guestapi.GuestInfo{guestOn("vm", fwSelf, "smith")}}, over, auth.RoleOperator, 403, "", false, ""},
		{"owner", &listInventory{guests: []guestapi.GuestInfo{guestOn("vm", fwSelf, "smith")}}, over, auth.RoleAdmin, 202, `"mode":"over"`, true, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			agent := newRecAgent(fwSelf)
			h := NewHandler(Options{Backend: agent, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access, Logger: quietLog(),
				Guests: c.inv, HA: &fakeHA{on: c.name == "HA is on"}})
			rec := e.serve(h, request{method: http.MethodPost, path: Prefix + "/backups/restore", role: c.role, body: c.body})
			if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) ||
				(c.reason != "" && !strings.Contains(rec.Body.String(), `"reason":"`+c.reason+`"`)) {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			asked := false
			for _, call := range agent.take() {
				asked = asked || call.op == "Restore"
			}
			if asked != c.asked || c.inv.writes != 0 {
				t.Fatalf("agent asked %v, inventory writes %d", asked, c.inv.writes)
			}
		})
	}
	if n := e.auditCount(t, "action = ? AND details LIKE ? AND details LIKE ? AND details LIKE ? AND details LIKE ?", ActionBackupRestore,
		"%\"mode\":\"over\"%", "%\"guest_id\":\""+fwGuest+"\"%", "%\"node\":\""+fwSelf+"\"%", "%\"set_aside_id\"%"); n != 1 {
		t.Errorf("%d restore-over audit entries naming the guest, the node and the copy", n)
	}
	if n := e.auditCount(t, "action = ? AND details LIKE ? AND details LIKE ?", ActionBackupRestore, "%\"mode\":\"over\"%",
		"%\"reason\":\"not_owner\"%"); n < 1 {
		t.Errorf("%d refused restore-over audit entries", n)
	}
}

// V10 (D14, D17): a viewer lists set-aside copies and discards none; an
// operator discards none; an administrator discards with the guest ID;
// the access audit names the copy, its guest and the node (the agent's
// task audit names the rest); a bad ID is invalid before the agent is
// asked.
func TestSetAsideRoutesByRole(t *testing.T) {
	e := shared(t)
	agent := newRecAgent(fwSelf)
	h := NewHandler(Options{Backend: agent, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access, Logger: quietLog()})
	discard := "/ha/set-aside/" + fwSetAside + "/discard"
	body := `{"guest_id":"` + fwGuest + `"}`
	for _, c := range []struct {
		role, method, path, body string
		code                     int
	}{
		{auth.RoleViewer, http.MethodGet, "/ha/set-aside", "", 200},
		{auth.RoleOperator, http.MethodGet, "/ha/set-aside", "", 200},
		{auth.RoleViewer, http.MethodPost, discard, body, 403},
		{auth.RoleOperator, http.MethodPost, discard, body, 403},
		{auth.RoleAdmin, http.MethodPost, "/ha/set-aside/x/discard", body, 400},
		{auth.RoleAdmin, http.MethodPost, discard, `{"guest_id":1}`, 400},
		{auth.RoleAdmin, http.MethodPost, discard, body, 202},
	} {
		agent.take()
		rec := e.serve(h, request{method: c.method, path: Prefix + c.path, role: c.role, body: c.body})
		if rec.Code != c.code {
			t.Errorf("%s %s %s: %d %s", c.role, c.method, c.path, rec.Code, rec.Body)
		}
		calls := agent.take()
		for _, call := range calls {
			if call.op == "DiscardSetAside" && c.code != 202 {
				t.Errorf("%s %s %s: the agent was asked to discard", c.role, c.method, c.path)
			}
		}
	}
	if n := e.auditCount(t, "action = ? AND resource_id = ? AND details LIKE ? AND details LIKE ? AND details LIKE ?", ActionSetAsideDiscard,
		fwSetAside, "%\"guest_id\":\""+fwGuest+"\"%", "%\"node\":\""+fwSelf+"\"%", "%\"task_id\"%"); n != 1 {
		t.Errorf("%d discard audit entries naming the copy", n)
	}
}
