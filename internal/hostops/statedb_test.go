package hostops

import (
	"context"
	"slices"
	"testing"
	"time"
)

// V5 (step 9a-3c, D12): the three programs run by their absolute paths,
// with skep-setup's environment, 2 minutes and 1 MiB each, into the one
// directory form; another name or part is refused before anything runs;
// "no cluster" is init -check's not-initialised.
func TestStateDBCommands(t *testing.T) {
	s := &script{answers: map[string]any{"skep-cluster init -check": []any{"initialised\n", "not-initialised\n", "what\n"}}}
	h := newHost(Confinement{}, s, nil, nil)
	ctx := context.Background()
	for _, part := range []string{StatePartAgent, StatePartAPI, StatePartCluster} {
		if _, err := h.DBBackup(ctx, part, "daily-20261211T020000Z"); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []string{agentProgram, apiProgram, clusterProgram} {
		c := s.envCmds[i]
		if c.Path != want || !slices.Equal(c.Args, []string{"db", "backup", "-dir", "/var/db/skep/backup/daily-20261211T020000Z", "-keep", "50"}) ||
			!slices.Equal(c.Env, stateEnv) || c.Timeout != 2*time.Minute || c.MaxOutput != 1<<20 {
			t.Errorf("command %d: %+v", i, c)
		}
	}
	for _, bad := range []string{"daily-x", "../daily-20261211T020000Z", "upgrade-20261211T020000Z", "daily-20261211T020000Z/x", ""} {
		if _, err := h.DBBackup(ctx, StatePartAgent, bad); err == nil {
			t.Errorf("name %q accepted", bad)
		}
	}
	if _, err := h.DBBackup(ctx, "skep-setup", "daily-20261211T020000Z"); err == nil {
		t.Error("another program accepted")
	}
	if len(s.envCmds) != 3 {
		t.Fatalf("%d commands ran", len(s.envCmds))
	}
	for _, want := range []bool{true, false} {
		if got, err := h.ClusterInitialised(ctx); err != nil || got != want {
			t.Fatalf("init -check: %v %v", got, err)
		}
	}
	if _, err := h.ClusterInitialised(ctx); err == nil {
		t.Fatal("an unknown answer was taken")
	}
}
