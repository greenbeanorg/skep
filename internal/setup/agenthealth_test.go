package setup

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/pkg/models"
)

// healthMaintenanceLine is what upgrade prints when it accepts a health that is
// degraded only by maintenance mode (F1 of the 8f-2 fix round).
const healthMaintenanceLine = "  agent health: degraded only by maintenance mode: accepted (the node stays in maintenance)\n"

// serveHealth serves doc as the agent's health document on a Unix socket.
func serveHealth(t *testing.T, doc models.Health) SocketAgent {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "sk")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "a.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != agentproto.Prefix+"/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		json.NewEncoder(w).Encode(doc)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return SocketAgent{Path: path}
}

// F1, V2: the socket client returns the status and the names of the checks
// that report a problem, with their critical flag; a check's text is not
// read, so another check whose text mentions maintenance is not the
// maintenance check.
func TestSocketAgentHealthNamesTheProblems(t *testing.T) {
	for _, c := range []struct {
		name  string
		build func(*models.Health)
		want  AgentHealth
		only  bool
	}{
		{"ok", func(h *models.Health) {
			h.Record("database", true, "")
			h.Record(models.CheckMaintenance, false, "")
		}, AgentHealth{Status: models.HealthOK}, false},
		{"maintenance alone", func(h *models.Health) {
			h.Record("database", true, "")
			h.Record(models.CheckMaintenance, false, "in maintenance mode since 2026-12-01T12:00:00Z")
		}, AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{{Name: models.CheckMaintenance}}}, true},
		{"another check whose text mentions maintenance", func(h *models.Health) {
			h.Record("database", true, "")
			h.Record(models.CheckMaintenance, false, "")
			h.Record(models.CheckAuditArchive, false, "maintenance: the archive is late")
		}, AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{{Name: models.CheckAuditArchive}}}, false},
		{"maintenance and another check", func(h *models.Health) {
			h.Record(models.CheckMaintenance, false, "in maintenance mode")
			h.Record(models.CheckDrain, false, "draining")
		}, AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{{Name: models.CheckDrain}, {Name: models.CheckMaintenance}}}, false},
		{"maintenance and a critical check", func(h *models.Health) {
			h.Record("database", true, "database is not reachable")
			h.Record(models.CheckMaintenance, false, "in maintenance mode")
		}, AgentHealth{Status: models.HealthUnavailable, Problems: []HealthProblem{{Name: "database", Critical: true}, {Name: models.CheckMaintenance}}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			doc := models.Health{Status: models.HealthOK, Version: "0.1.0"}
			c.build(&doc)
			got, err := serveHealth(t, doc).Health(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
			if got.OnlyMaintenance() != c.only {
				t.Fatalf("OnlyMaintenance %v, want %v", !c.only, c.only)
			}
		})
	}
}

// F1, V2: the rule reads names and the critical flag only.
func TestAgentHealthOnlyMaintenance(t *testing.T) {
	m := HealthProblem{Name: models.CheckMaintenance}
	for _, c := range []struct {
		h    AgentHealth
		want bool
	}{
		{AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{m}}, true},
		{AgentHealth{Status: models.HealthOK}, false},
		// A degraded document that names no check is not accepted.
		{AgentHealth{Status: models.HealthDegraded}, false},
		{AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{{Name: "maintenance_x"}}}, false},
		{AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{{Name: models.CheckAuditArchive}, m}}, false},
		{AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{{Name: models.CheckMaintenance, Critical: true}}}, false},
		{AgentHealth{Status: models.HealthUnavailable, Problems: []HealthProblem{m}}, false},
	} {
		if got := c.h.OnlyMaintenance(); got != c.want {
			t.Errorf("%+v: %v, want %v", c.h, got, c.want)
		}
	}
}

// F1: an upgrade of a node in maintenance ends 0 when the agent's health is
// degraded by its maintenance check alone, prints one line for it, and
// runs the steps after the check (the import). Any other degraded health
// stays incomplete (exit 4), as does an unknown one.
func TestUpgradeAcceptsHealthDegradedOnlyByMaintenance(t *testing.T) {
	run := func(t *testing.T, health string, problems ...HealthProblem) (*upgradeHost, string, error) {
		u, h := newUpgrade(t)
		h.importState, h.importTo = "pending", "done"
		n := 0
		u.Agent = seqAgent{builds: []string{"0.1.0+dd7a8b6", "0.1.1+abc1234"}, n: &n, health: health, problems: problems}
		var out strings.Builder
		u.Out = &out
		err := u.Upgrade(context.Background())
		return h, out.String(), err
	}
	imported := func(h *upgradeHost) bool {
		return slices.ContainsFunc(h.calls, func(c string) bool { return strings.HasPrefix(c, apiBin+" admin import-users") })
	}
	m := HealthProblem{Name: models.CheckMaintenance}

	t.Run("maintenance alone", func(t *testing.T) {
		h, out, err := run(t, models.HealthDegraded, m)
		if err != nil {
			t.Fatalf("err %v\n%s", err, out)
		}
		if strings.Count(out, healthMaintenanceLine) != 1 || !strings.Contains(out, "  health: degraded\n") || !strings.Contains(out, "upgraded to 0.1.1+abc1234") {
			t.Fatalf("output:\n%s", out)
		}
		if !imported(h) {
			t.Fatalf("the import did not run: %v", h.calls)
		}
	})
	for _, c := range []struct {
		name     string
		health   string
		problems []HealthProblem
	}{
		{"maintenance and another check", models.HealthDegraded, []HealthProblem{{Name: models.CheckAuditArchive}, m}},
		{"another check alone", models.HealthDegraded, []HealthProblem{{Name: models.CheckAuditArchive}}},
		{"unavailable with maintenance", models.HealthUnavailable, []HealthProblem{{Name: "database", Critical: true}, m}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, out, err := run(t, c.health, c.problems...)
			var inc *UpgradeIncomplete
			if !errors.As(err, &inc) || !strings.Contains(err.Error(), "but health is "+c.health) {
				t.Fatalf("err %T %v", err, err)
			}
			if strings.Contains(out, healthMaintenanceLine) || imported(h) {
				t.Fatalf("accepted or imported:\n%s\n%v", out, h.calls)
			}
		})
	}
	t.Run("ok", func(t *testing.T) {
		h, out, err := run(t, models.HealthOK)
		if err != nil || strings.Contains(out, healthMaintenanceLine) || !imported(h) {
			t.Fatalf("err %v, imported %v:\n%s", err, imported(h), out)
		}
	})
}

// J2 (step 9a-3a review): an upgrade whose agent health after the restart
// is degraded by a non-critical backup check alone ends 0 with the
// accepted line.
func TestUpgradeAcceptsHealthDegradedByBackupAlone(t *testing.T) {
	u, h := newUpgrade(t)
	h.importState, h.importTo = "pending", "done"
	n := 0
	u.Agent = seqAgent{builds: []string{"0.1.0+dd7a8b6", "0.1.1+abc1234"}, n: &n, health: models.HealthDegraded,
		problems: []HealthProblem{{Name: "backup"}}}
	var out strings.Builder
	u.Out = &out
	if err := u.Upgrade(context.Background()); err != nil {
		t.Fatalf("err %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "  agent health: degraded by the backup directory check: accepted; ") {
		t.Fatalf("output:\n%s", out.String())
	}
}
