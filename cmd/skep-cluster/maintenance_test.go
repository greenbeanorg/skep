package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// D20 (step 8f-2): a join on a host in maintenance is refused right after
// the root check, before the admission is read; nothing changes and the
// agent gets no other call.
func TestJoinRefusedInMaintenance(t *testing.T) {
	for _, last := range []string{"", "not-an-admission"} {
		w, e, args := joinWorld(t, stageResult{Outcome: "accepted"})
		w.maintenance = true
		if last != "" {
			args[len(args)-1] = last
		}
		before, _ := os.ReadFile(w.config)
		err := run(context.Background(), args, e)
		want := "this host is in maintenance mode: clear it first (skepctl cluster maintenance off NAME, or the API) and join again"
		var code *exitCodeError
		if err == nil || errors.As(err, &code) || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "nothing was changed") {
			t.Fatalf("%v", err)
		}
		after, _ := os.ReadFile(w.config)
		if w.maintenanceReads != 1 || w.guestReads != 0 || drainCalls(w) != "" || len(w.serviceActions) != 0 || len(w.stages) != 0 ||
			w.out.Len() != 0 || string(before) != string(after) {
			t.Fatalf("something was done: reads %d, guests %d, drain %q, service %v, stages %v, output %q",
				w.maintenanceReads, w.guestReads, drainCalls(w), w.serviceActions, w.stages, w.out.String())
		}
	}
	// Not root: refused before the agent is asked.
	w, _, args := joinWorld(t, stageResult{})
	if err := run(context.Background(), args, w.env(1001)); err == nil || !strings.Contains(err.Error(), "root") || w.maintenanceReads != 0 {
		t.Fatalf("%v, %d reads", err, w.maintenanceReads)
	}
	// The agent does not answer: the refusal names the maintenance read
	// (F3 of the 8f-2 fix round), not the guest list.
	w, e, args := joinWorld(t, stageResult{})
	w.maintenanceErr = errors.New("cannot reach skep-agent")
	if err := run(context.Background(), args, e); err == nil ||
		err.Error() != "refused: join needs to read skep-agent's maintenance mode: cannot reach skep-agent; nothing was changed" ||
		w.guestReads != 0 || drainCalls(w) != "" || len(w.serviceActions) != 0 {
		t.Fatalf("%v", err)
	}
}

// D20: the read is GET /internal/v1/maintenance with the join's actor.
func TestAgentMaintenanceRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	status := http.StatusOK
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Method+" "+r.URL.RequestURI()+" "+r.Header.Get("Skep-Actor-Name"))
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"enabled": true, "since": "2026-12-01T12:00:00Z", "changed_by": "skep-api"})
	})}
	go srv.Serve(ln)
	defer srv.Close()
	m, err := agentMaintenance(context.Background(), path)
	if err != nil || !m.Enabled || m.ChangedBy != "skep-api" {
		t.Fatalf("%+v %v", m, err)
	}
	status = http.StatusNotFound
	if _, err := agentMaintenance(context.Background(), path); err == nil {
		t.Fatal("a 404 was accepted")
	}
	if want := "GET /internal/v1/maintenance skep-cluster-join"; !reflect.DeepEqual(got, []string{want, want}) {
		t.Fatalf("%v", got)
	}
}
