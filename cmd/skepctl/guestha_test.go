package main

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeHASettings is skep-api's HA setting in these tests.
type fakeHASettings struct {
	mu   sync.Mutex
	on   bool
	left bool
	err  error
	sets []bool
}

func (f *fakeHASettings) Get(_ context.Context, _, id string) (models.HAView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := models.HAView{GuestID: id, On: f.on, NotProtected: []models.HAUnprotected{}}
	if f.on {
		v.NotProtected = append(v.NotProtected, models.HAUnprotected{Reason: models.ReasonReplicaState, Message: "the replica on star is not ready"})
	}
	if f.on || f.left {
		v.Host = &models.HAHostMark{State: models.HAFlagOn, Since: time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)}
	}
	return v, nil
}

func (f *fakeHASettings) Set(ctx context.Context, kind, id string, on bool) (models.HAView, error) {
	f.mu.Lock()
	f.sets = append(f.sets, on)
	err := f.err
	if err == nil {
		f.on = on
	}
	left := f.left
	f.mu.Unlock()
	if err != nil {
		return models.HAView{}, err
	}
	v, _ := f.Get(ctx, kind, id)
	v.Outcome = "applied"
	if left && !on {
		v.MarkLeft = &models.ErrorBody{Code: models.CodeClusterStateUnknown, Message: "no confirmed answer"}
	}
	return v, nil
}

func (f *fakeHASettings) Refuse(context.Context, string, string) error { return nil }

// D19: show, on and off through the public API; on says that a host in a VM
// is unsupported and that this version neither stops nor restarts a guest.
func TestGuestHACommands(t *testing.T) {
	s := newStack(t)
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	if _, _, err := skepctl(stateDir, nil, `{"name":"jail1","template_id":"`+fakeTemplateID+`"}`, "jail", "create", "-f", "-"); err != nil {
		t.Fatal(err)
	}
	do := func(want string, args ...string) (string, string) {
		t.Helper()
		out, errOut, err := skepctl(stateDir, nil, "", args...)
		if err != nil || !strings.Contains(out, want) {
			t.Fatalf("%v: %v\n%s%s", args, err, out, errOut)
		}
		return out, errOut
	}
	do("HA is off for jail1\nits host's mark: none", "jail", "ha", "show", "jail1")
	out, notes := do("HA is on for jail1", "jail", "ha", "on", "jail1")
	for _, want := range []string{"the replica on star is not ready (replica_not_ready)", "its host's mark: on since 2026-12-30T12:00:00Z"} {
		if !strings.Contains(out, want) {
			t.Errorf("on lacks %q:\n%s", want, out)
		}
	}
	for _, want := range []string{"not supported outside a lab", "neither stops nor restarts a guest by itself yet"} {
		if !strings.Contains(notes, want) {
			t.Errorf("on does not say %q:\n%s", want, notes)
		}
	}
	if out, _ := do(`"on": true`, "jail", "ha", "show", "jail1", "--json"); !strings.Contains(out, `"not_protected"`) {
		t.Errorf("json: %s", out)
	}
	s.ha.mu.Lock()
	s.ha.left = true
	s.ha.mu.Unlock()
	do("is removed later: no confirmed answer", "jail", "ha", "off", "jail1")
	s.ha.mu.Lock()
	s.ha.err = models.HARefused(models.ReasonNoWatchdog, "this node's agent does not accept HA without a watchdog", nil)
	s.ha.mu.Unlock()
	if _, _, err := skepctl(stateDir, nil, "", "jail", "ha", "on", "jail1"); err == nil || !strings.Contains(err.Error(), "watchdog") {
		t.Fatalf("a refusal: %v", err)
	}
	for args, want := range map[string]string{"jail ha": "missing jail ha command", "vm ha maybe x": `unknown vm ha command "maybe"`} {
		if _, _, err := skepctl(stateDir, nil, "", strings.Fields(args)...); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", args, err)
		}
	}
	if len(s.ha.sets) != 3 {
		t.Errorf("sets %v", s.ha.sets)
	}
}
