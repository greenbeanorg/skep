package internalapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/greenbeanorg/skep/internal/internalapi"
	"github.com/greenbeanorg/skep/internal/peercred"
	"github.com/greenbeanorg/skep/pkg/models"
)

// statusRepl answers the check and the status read; everything else of
// the backend is never called here.
type statusRepl struct {
	internalapi.ReplicationBackend
	calls int
}

func (f *statusRepl) Check(context.Context, models.ReplicationGuest) (models.ReplicationCheck, error) {
	f.calls++
	return models.ReplicationCheck{Replicable: true}, nil
}

func (f *statusRepl) Status(_ context.Context, req models.ReplicateRequest) (models.ReplicationStatus, error) {
	f.calls++
	return models.ReplicationStatus{GuestID: req.GuestID, Snapshots: []string{}, NextMode: "full"}, nil
}

// V6 (step 9a-2c, D1): the status read is refused for exactly the callers
// the check is refused for, before the backend is reached.
func TestStatusReadCallersAsCheck(t *testing.T) {
	repl := &statusRepl{}
	h := internalapi.NewHandler(&fakeBackend{}, internalapi.Options{Replication: repl, APIUIDs: []uint32{apiUID}, Logger: quiet()})
	guest := `{"kind":"container","guest_id":"4d219062-9fe6-450d-a974-a22286376368"`
	body := guest + `,"base":null}`
	for _, c := range []struct {
		name string
		peer *peercred.Cred
	}{{"root", &peercred.Cred{UID: 0}}, {"skep", &peercred.Cred{UID: apiUID}}, {"another user", &peercred.Cred{UID: 1001}}, {"no peer", nil}} {
		check := callAs(h, http.MethodPost, "/replications/check", c.peer, guest+"}")
		status := callAs(h, http.MethodPost, "/replications/status", c.peer, body)
		if (check.Code == http.StatusForbidden) != (status.Code == http.StatusForbidden) {
			t.Errorf("%s: check %d, status %d", c.name, check.Code, status.Code)
		}
		if status.Code == http.StatusOK {
			var st models.ReplicationStatus
			if json.Unmarshal(status.Body.Bytes(), &st) != nil || st.NextMode != "full" {
				t.Errorf("%s: %s", c.name, status.Body)
			}
		}
	}
	if repl.calls != 4 { // root and skep, each route once
		t.Fatalf("the backend was reached %d times", repl.calls)
	}
}
