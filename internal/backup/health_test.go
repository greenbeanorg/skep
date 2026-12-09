package backup

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/agent"
	"github.com/greenbeanorg/skep/pkg/models"
)

type noDiscoverer struct{}

func (noDiscoverer) Discover(context.Context) (models.Hardware, error) { return models.Hardware{}, nil }

// V1 (review fix J1): the probe handed to the agent as its check
// models.CheckBackup, as skep-agent registers it, is listed in the
// agent's health and not critical: ok when not configured and after a
// passing check, degraded with the check's text after a refused one. It
// makes no file-system call.
func TestAgentHealthListsBackupCheck(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	calls := 0
	o := r.opts
	o.Checker.Owner = func(uint32) bool { calls++; return true }
	health := func(s *Service) models.Health {
		t.Helper()
		a, err := agent.NewService(agent.Options{NodeID: "n1", Discoverer: noDiscoverer{},
			Checks: map[string]models.HealthProbe{models.CheckBackup: s.Probe}})
		if err != nil {
			t.Fatal(err)
		}
		return a.Health(ctx)
	}
	want := func(h models.Health, status, text string) {
		t.Helper()
		c, ok := h.Checks[models.CheckBackup]
		if !ok || c.Critical || c.Status != status || h.Status != status || !strings.Contains(c.Error, text) || (text == "" && c.Error != "") {
			t.Fatalf("health %+v, want %s %q", h, status, text)
		}
	}
	unset := o
	unset.Directory = ""
	want(health(New(unset)), models.HealthOK, "")

	s := New(o)
	os.Chmod(r.dir, 0o777)
	s.Check()
	n := calls
	want(health(s), models.HealthDegraded, "is writable by group or others")
	if calls != n {
		t.Fatalf("the health made %d file-system calls", calls-n)
	}
	os.Chmod(r.dir, 0o700)
	s.Check()
	want(health(s), models.HealthOK, "")
}
