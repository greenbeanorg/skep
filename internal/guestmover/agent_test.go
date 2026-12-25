package guestmover

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/greenbeanorg/skep/internal/agentclient"
	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Amendment 10: the mover sees the agent's own state of a guest, over the
// real client and a socket. A guest that stops, starts, has failed or is
// not known is never answered as stopped.
func TestClientAgentGuest(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "a.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var state atomic.Value
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(agentproto.HeaderAgentVersion, "b")
		w.Header().Set("Content-Type", "application/json")
		s := state.Load().(string)
		switch {
		case s == "":
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(models.ErrorResponse{Error: models.ErrorBody{Code: "not_found", Message: "no such guest"}})
		case strings.Contains(r.URL.Path, "/vms/"):
			_ = json.NewEncoder(w).Encode(models.VM{ID: "x", Observed: models.VMObserved{State: s}})
		default:
			_ = json.NewEncoder(w).Encode(models.Container{ID: "x", State: s})
		}
	})}
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()
	c, err := agentclient.New(agentclient.Options{SocketPath: sock, Build: "b"})
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"vm", "container"} {
		for _, s := range []string{models.VMRunning, models.VMStopping, models.VMStarting, models.VMFailed, models.VMUnknown, models.VMStopped, ""} {
			state.Store(s)
			exists, got, err := ClientAgent{c}.Guest(moveCaller(context.Background()), kind, "00000000-0000-4000-8000-000000000000")
			if err != nil || exists != (s != "") || got != s {
				t.Errorf("%s in state %q: exists %v, state %q, error %v", kind, s, exists, got, err)
			}
		}
	}
}
