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

// healthBackupLine is what upgrade prints when it accepts a health that is
// degraded by the backup check (review fix J2; step 9a-3c, D14: the check
// also covers the last copy of Skep's own state), on the node named star.
const healthBackupLine = "  agent health: degraded by the backup check: accepted; the backup directory or the last copy of " +
	"Skep's own state has a problem (skepctl backup list --node star and the node's health say which)\n"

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
// maintenance check. Review fix J2: the backup check is accepted too.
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
		{"backup alone", func(h *models.Health) {
			h.Record("database", true, "")
			h.Record(models.CheckBackup, false, "the backup directory /var/skep-backup is not safe: owned by uid 65534")
		}, AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{{Name: models.CheckBackup}}}, true},
		{"backup and maintenance", func(h *models.Health) {
			h.Record(models.CheckBackup, false, "not safe")
			h.Record(models.CheckMaintenance, false, "in maintenance mode")
		}, AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{{Name: models.CheckBackup}, {Name: models.CheckMaintenance}}}, true},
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
			if got.DegradedOnlyByAcceptedChecks() != c.only {
				t.Fatalf("DegradedOnlyByAcceptedChecks %v, want %v", !c.only, c.only)
			}
		})
	}
}

// F1, V2: the rule reads names and the critical flag only; review fix
// J2 accepts the backup check beside maintenance.
func TestAgentHealthDegradedOnlyByAcceptedChecks(t *testing.T) {
	m := HealthProblem{Name: models.CheckMaintenance}
	b := HealthProblem{Name: models.CheckBackup}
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
		{AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{b}}, true},
		{AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{b, m}}, true},
		{AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{{Name: models.CheckAuditArchive}, b}}, false},
		{AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{{Name: models.CheckBackup, Critical: true}}}, false},
		{AgentHealth{Status: models.HealthDegraded, Problems: []HealthProblem{{Name: "backup_x"}}}, false},
		{AgentHealth{Status: models.HealthUnavailable, Problems: []HealthProblem{b}}, false},
	} {
		if got := c.h.DegradedOnlyByAcceptedChecks(); got != c.want {
			t.Errorf("%+v: %v, want %v", c.h, got, c.want)
		}
	}
}

// F1 and review fix J2 (V2): an upgrade ends 0 when the agent's health is
// degraded by its maintenance check, its backup check, or both, prints
// one line for each, and runs the steps after the check (the import).
// Any other degraded health stays incomplete (exit 4), as does a critical
// backup check, an unavailable one, or an unknown one.
func TestUpgradeAcceptsHealthDegradedByAcceptedChecks(t *testing.T) {
	run := func(t *testing.T, health string, problems ...HealthProblem) (*upgradeHost, string, error) {
		u, h := newUpgrade(t)
		h.importState, h.importTo = "pending", "done"
		n := 0
		u.Agent = seqAgent{builds: []string{"0.1.0+dd7a8b6", "0.1.1+abc1234"}, n: &n, health: health, problems: problems}
		u.Hostname = func() (string, error) { return "star", nil }
		var out strings.Builder
		u.Out = &out
		err := u.Upgrade(context.Background())
		return h, out.String(), err
	}
	imported := func(h *upgradeHost) bool {
		return slices.ContainsFunc(h.calls, func(c string) bool { return strings.HasPrefix(c, apiBin+" admin import-users") })
	}
	m := HealthProblem{Name: models.CheckMaintenance}
	b := HealthProblem{Name: models.CheckBackup}

	for _, c := range []struct {
		name              string
		problems          []HealthProblem
		maintLine, bkLine int
	}{
		{"maintenance alone", []HealthProblem{m}, 1, 0},
		{"backup alone", []HealthProblem{b}, 0, 1},
		{"backup and maintenance", []HealthProblem{b, m}, 1, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, out, err := run(t, models.HealthDegraded, c.problems...)
			if err != nil {
				t.Fatalf("err %v\n%s", err, out)
			}
			if strings.Count(out, healthMaintenanceLine) != c.maintLine || strings.Count(out, healthBackupLine) != c.bkLine ||
				!strings.Contains(out, "  health: degraded\n") || !strings.Contains(out, "upgraded to 0.1.1+abc1234") {
				t.Fatalf("output:\n%s", out)
			}
			if !imported(h) {
				t.Fatalf("the import did not run: %v", h.calls)
			}
		})
	}
	for _, c := range []struct {
		name     string
		health   string
		problems []HealthProblem
	}{
		{"maintenance and another check", models.HealthDegraded, []HealthProblem{{Name: models.CheckAuditArchive}, m}},
		{"backup and another check", models.HealthDegraded, []HealthProblem{b, {Name: models.CheckDrain}}},
		{"another check alone", models.HealthDegraded, []HealthProblem{{Name: models.CheckAuditArchive}}},
		{"a critical backup check", models.HealthDegraded, []HealthProblem{{Name: models.CheckBackup, Critical: true}}},
		{"unavailable with maintenance", models.HealthUnavailable, []HealthProblem{{Name: "database", Critical: true}, m}},
		{"unavailable with backup", models.HealthUnavailable, []HealthProblem{b, {Name: "database", Critical: true}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h, out, err := run(t, c.health, c.problems...)
			var inc *UpgradeIncomplete
			if !errors.As(err, &inc) || !strings.Contains(err.Error(), "but health is "+c.health) {
				t.Fatalf("err %T %v", err, err)
			}
			if strings.Contains(out, "agent health: degraded") || imported(h) {
				t.Fatalf("accepted or imported:\n%s\n%v", out, h.calls)
			}
		})
	}
	t.Run("ok", func(t *testing.T) {
		h, out, err := run(t, models.HealthOK)
		if err != nil || strings.Contains(out, "agent health: degraded") || !imported(h) {
			t.Fatalf("err %v, imported %v:\n%s", err, imported(h), out)
		}
	})
}

// J2 (step 9a-3a review), the test written first and seen to fail on
// dc3434e: an upgrade whose agent health after the restart is degraded
// by a non-critical backup check alone ends 0 with the accepted line.
func TestUpgradeAcceptsHealthDegradedByBackupAlone(t *testing.T) {
	u, h := newUpgrade(t)
	h.importState, h.importTo = "pending", "done"
	n := 0
	u.Agent = seqAgent{builds: []string{"0.1.0+dd7a8b6", "0.1.1+abc1234"}, n: &n, health: models.HealthDegraded,
		problems: []HealthProblem{{Name: models.CheckBackup}}}
	u.Hostname = func() (string, error) { return "star", nil }
	var out strings.Builder
	u.Out = &out
	if err := u.Upgrade(context.Background()); err != nil {
		t.Fatalf("err %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), healthBackupLine) {
		t.Fatalf("output:\n%s", out.String())
	}
}

// healthSetAsideLine is what upgrade prints when it accepts a health that
// is degraded by the set-aside check (ADR 0014 amendment 6, D16), on star.
const healthSetAsideLine = "  agent health: degraded by the set-aside check: accepted; set-aside copies wait to be discarded " +
	"(skepctl ha set-aside list --node star)\n"

// D16 and V8 (step 9a-3b), written first and seen to fail on 3316b9d: an
// upgrade whose agent health is degraded by set_aside alone, or with
// backup and maintenance, ends 0 with one line each; set_aside with any
// other check, or critical, is exit 4 (UpgradeIncomplete).
func TestUpgradeAcceptsHealthDegradedBySetAside(t *testing.T) {
	run := func(t *testing.T, problems ...HealthProblem) (string, error) {
		u, h := newUpgrade(t)
		h.importState, h.importTo = "pending", "done"
		n := 0
		u.Agent = seqAgent{builds: []string{"0.1.0+dd7a8b6", "0.1.1+abc1234"}, n: &n, health: models.HealthDegraded, problems: problems}
		u.Hostname = func() (string, error) { return "star", nil }
		var out strings.Builder
		u.Out = &out
		err := u.Upgrade(context.Background())
		return out.String(), err
	}
	sa := HealthProblem{Name: models.CheckSetAside}
	for _, c := range []struct {
		name     string
		problems []HealthProblem
		lines    []string
	}{
		{"set_aside alone", []HealthProblem{sa}, []string{healthSetAsideLine}},
		{"set_aside, backup and maintenance", []HealthProblem{{Name: models.CheckBackup}, {Name: models.CheckMaintenance}, sa},
			[]string{healthBackupLine, healthMaintenanceLine, healthSetAsideLine}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := run(t, c.problems...)
			if err != nil {
				t.Fatalf("err %v\n%s", err, out)
			}
			for _, l := range c.lines {
				if strings.Count(out, l) != 1 {
					t.Fatalf("want once %q in:\n%s", l, out)
				}
			}
		})
	}
	for _, c := range []struct {
		name     string
		problems []HealthProblem
	}{
		{"set_aside and another check", []HealthProblem{sa, {Name: models.CheckAuditArchive}}},
		{"a critical set_aside check", []HealthProblem{{Name: models.CheckSetAside, Critical: true}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, err := run(t, c.problems...)
			var inc *UpgradeIncomplete
			if !errors.As(err, &inc) || strings.Contains(out, "agent health: degraded") {
				t.Fatalf("err %T %v:\n%s", err, err, out)
			}
		})
	}
}
