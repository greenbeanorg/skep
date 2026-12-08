package api

import (
	"context"
	"net/http"
	"sync"

	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeRepl is a replication service that records its calls.
type fakeRepl struct {
	mu    sync.Mutex
	calls []string
	// authorize is Authorize's reason; "" allows.
	authorize string
	err       error
}

func (f *fakeRepl) rec(s string) {
	f.mu.Lock()
	f.calls = append(f.calls, s)
	f.mu.Unlock()
}

func (f *fakeRepl) Get(_ context.Context, kind, id string) (models.ReplicationView, error) {
	f.rec("Get " + kind)
	return models.ReplicationView{GuestID: id}, f.err
}

func (f *fakeRepl) Set(_ context.Context, kind, id string, req models.ReplicationSetRequest) (models.ReplicationSetResult, error) {
	f.rec("Set " + kind)
	return models.ReplicationSetResult{GuestID: id, Outcome: "applied"}, f.err
}

func (f *fakeRepl) Run(_ context.Context, kind, id string) (models.Task, error) {
	f.rec("Run " + kind)
	return models.Task{ID: "t-1", Status: models.TaskPending}, f.err
}

func (f *fakeRepl) Authorize(_ context.Context, origin, id string) (string, string) {
	f.rec("Authorize " + origin)
	return f.authorize, "refused: " + f.authorize
}

func (f *fakeRepl) Replica(_ context.Context, origin, envelope, id string) (models.TargetReplica, error) {
	f.rec("Replica " + origin)
	return models.TargetReplica{GuestID: id, State: "none", MissingBridges: []string{}}, f.err
}

func (f *fakeRepl) ServeReceive(w http.ResponseWriter, r *http.Request, origin, pin, envelope, id string) {
	f.rec("ServeReceive " + origin)
	httpkit.WriteJSON(w, r, http.StatusOK, map[string]string{"ok": "yes"})
}

func (f *fakeRepl) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

func (f *fakeRepl) setAuthorize(reason string) {
	f.mu.Lock()
	f.authorize = reason
	f.mu.Unlock()
}
