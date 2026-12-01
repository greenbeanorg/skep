package setup

import (
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// maintenanceAgent answers maintenance-get with m or err.
type maintenanceAgent struct {
	Agent
	m   MaintenanceStatus
	err error
}

func (a maintenanceAgent) Maintenance(context.Context) (MaintenanceStatus, error) { return a.m, a.err }

const maintenanceLine = "  this node is in maintenance mode; it stays in maintenance after the upgrade (the flag is kept in agent.db)\n"

// D19 of step 8f-2: one line, on both paths, only while the agent says it
// is on; a 404 (an older agent) and a read error print nothing and change
// nothing.
func TestUpgradeSaysMaintenance(t *testing.T) {
	for _, c := range []struct {
		name  string
		drain bool
		m     MaintenanceStatus
		err   error
		want  bool
	}{
		{"on, drain path", true, MaintenanceStatus{Enabled: true}, nil, true},
		{"on, API-stop path", false, MaintenanceStatus{Enabled: true}, nil, true},
		{"off", true, MaintenanceStatus{}, nil, false},
		{"404", true, MaintenanceStatus{}, &AgentError{Status: 404, Code: "not_found"}, false},
		{"404, API-stop path", false, MaintenanceStatus{}, &AgentError{Status: 404, Code: "not_found"}, false},
		{"unreadable", true, MaintenanceStatus{Enabled: true}, errors.New("timeout"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			u, h := newUpgrade(t)
			if c.drain {
				u, h, _ = newDrainUpgrade(t)
			}
			plain, hp := newUpgrade(t)
			if c.drain {
				plain, hp, _ = newDrainUpgrade(t)
			}
			if err := plain.Upgrade(context.Background()); err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			u.Out = &out
			u.Agent = maintenanceAgent{u.Agent, c.m, c.err}
			if err := u.Upgrade(context.Background()); err != nil {
				t.Fatal(err)
			}
			if got := strings.Count(out.String(), maintenanceLine); (got == 1) != c.want || got > 1 {
				t.Fatalf("%d lines:\n%s", got, out.String())
			}
			if strings.Join(h.calls, "\n") != strings.Join(hp.calls, "\n") {
				t.Fatalf("the upgrade's steps differ:\n%v\n%v", h.calls, hp.calls)
			}
		})
	}
}

func TestMaintenanceStatusText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	body, status := `{"enabled":true,"since":"2026-12-01T12:00:00Z","changed_by":"skep\u001b[2J-api"}`, 200
	var got string
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Method + " " + r.URL.RequestURI()
		w.WriteHeader(status)
		w.Write([]byte(body))
	})}
	go srv.Serve(ln)
	defer srv.Close()
	a, ctx := SocketAgent{Path: path}, context.Background()
	m, err := a.Maintenance(ctx)
	if err != nil || m.String() != "in maintenance mode since 2026-12-01T12:00:00Z (by skep?[2J-api)" || got != "GET /internal/v1/maintenance" {
		t.Fatalf("%q %v %s", m, err, got)
	}
	body = `{"enabled":false}`
	if m, err := a.Maintenance(ctx); err != nil || m.String() != "not in maintenance mode" {
		t.Fatalf("%q %v", m, err)
	}
	status = 404
	if _, err := a.Maintenance(ctx); err == nil {
		t.Fatal("a 404 was accepted")
	}
}
