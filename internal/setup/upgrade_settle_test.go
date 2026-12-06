package setup

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// memberOf adds a member to a view.
func memberOf(v *ClusterView, id, name string) {
	v.Members = append(v.Members, struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		State string `json:"state"`
	}{id, name, "member"})
}

// threeView is a settled member of a three-node cluster, health ok.
func threeView() ClusterView {
	v := aloneView("")
	v.Raft.State, v.Raft.LeaderID = "follower", "n2"
	memberOf(&v, "n2", "langrishe")
	memberOf(&v, "n3", "star")
	return v
}

// restartedView is what a follower shows right after its restart, before
// the leader's replication reaches it: a leader, an empty state machine,
// the member list from the membership file, health unavailable.
func restartedView() ClusterView {
	v := threeView()
	v.ClusterID, v.Members, v.AcceptedBy = "", nil, "membership file"
	v.StateMachine.UpToDate = false
	v.Health = models.HealthUnavailable
	v.HealthChecks = map[string]models.HealthCheck{
		"membership": {Status: models.HealthUnavailable, Critical: true, Error: "this node (n1) has no member entry in the replicated state"},
		"raft":       {Status: models.HealthOK, Critical: true},
	}
	return v
}

// afterClusterStart makes each status after skep_cluster's start the next
// view of seq (the last one repeats) and counts those statuses.
func afterClusterStart(h *upgradeHost, seq ...ClusterView) *int {
	n := new(int)
	h.on["service skep_cluster start"] = func() {
		h.onStatus = func() {
			h.view = seq[min(*n, len(seq)-1)]
			*n++
		}
	}
	return n
}

// ranTheRest reports whether the steps after skep_cluster ran: skep_api's
// start by finish (not clusterDown's restart) and the import state.
func ranTheRest(h *upgradeHost) bool {
	return slices.Contains(h.calls, "service skep_api start") &&
		slices.ContainsFunc(h.calls, func(c string) bool { return strings.Contains(c, "admin list --import-state") })
}

func clusterLines(out string) []string {
	var l []string
	for _, s := range strings.Split(out, "\n") {
		if strings.HasPrefix(s, "  skep_cluster: ") {
			l = append(l, s)
		}
	}
	return l
}

// D1: the line waits for a settled status; the restarted follower's
// window is never printed.
func TestUpgradeWaitsForSettledStatus(t *testing.T) {
	u, h := newUpgrade(t)
	r := restartedView()
	half := threeView() // cluster ID and members applied, still catching up
	half.StateMachine.UpToDate, half.AcceptedBy = false, "membership file"
	n := afterClusterStart(h, r, r, half, threeView())
	var out strings.Builder
	u.Out = &out
	if err := u.Upgrade(context.Background()); err != nil {
		t.Fatal(err)
	}
	lines := clusterLines(out.String())
	if len(lines) != 1 || lines[0] != "  skep_cluster: cluster c1, 3 member(s), leader known, health ok" || *n != 4 {
		t.Fatalf("%q after %d statuses\n%s", lines, *n, out.String())
	}
}

// D2: a leader, but no settled status within the time: the line as it is,
// what is missing, the remaining steps, and incomplete.
func TestUpgradeStatusNeverSettles(t *testing.T) {
	u, h := newUpgrade(t)
	u.LeaderWait = 3 * time.Second
	n := afterClusterStart(h, restartedView())
	var out strings.Builder
	u.Out = &out
	err := u.Upgrade(context.Background())
	var inc *UpgradeIncomplete
	if !errors.As(err, &inc) {
		t.Fatalf("%v\n%s", err, out.String())
	}
	lines := clusterLines(out.String())
	want := []string{"  skep_cluster: cluster , 0 member(s), leader known, health unavailable",
		"  skep_cluster: the status did not settle within 3s: no cluster ID yet; the state machine is not up to date; " +
			"the member list comes from the membership file, not yet from the state machine; this node is not in the member list yet"}
	if !slices.Equal(lines, want) || *n != 4 {
		t.Fatalf("%q after %d statuses", lines, *n)
	}
	for _, s := range []string{"incomplete: the services run the new build, but skep-cluster's status had not settled when the wait of 3s ended (no cluster ID yet;",
		"Check: skep-cluster status", "Upgrade need not run again"} {
		if !strings.Contains(err.Error(), s) {
			t.Fatalf("%q not in %v", s, err)
		}
	}
	if strings.Contains(err.Error(), "did not come up") || !ranTheRest(h) {
		t.Fatalf("%v\n%s", err, strings.Join(h.calls, "\n"))
	}
}

// D3: settled, with health unavailable: the failing critical checks by
// name and text, the remaining steps, and incomplete. Degraded is success.
func TestUpgradeSettledHealthUnavailable(t *testing.T) {
	u, h := newUpgrade(t)
	v := threeView()
	v.Health = models.HealthUnavailable
	v.HealthChecks = map[string]models.HealthCheck{
		"raft":  {Status: models.HealthOK, Critical: true},
		"clock": {Status: models.HealthUnavailable, Critical: true, Error: "clock offsets: star's clock is +20.000 s from this node's"},
		"address": {Status: models.HealthUnavailable, Critical: true,
			Error: "10.0.0.9 is not\nan address of this host"},
		"join": {Status: models.HealthDegraded, Error: "x is joining"},
	}
	afterClusterStart(h, v)
	var out strings.Builder
	u.Out = &out
	err := u.Upgrade(context.Background())
	var inc *UpgradeIncomplete
	if !errors.As(err, &inc) {
		t.Fatalf("%v\n%s", err, out.String())
	}
	checks := "address: 10.0.0.9 is not?an address of this host; clock: clock offsets: star's clock is +20.000 s from this node's"
	lines := clusterLines(out.String())
	want := []string{"  skep_cluster: cluster c1, 3 member(s), leader known, health unavailable", "  skep_cluster: health unavailable: " + checks}
	if !slices.Equal(lines, want) {
		t.Fatalf("%q", lines)
	}
	if !strings.Contains(err.Error(), "skep-cluster's health is unavailable ("+checks+")") ||
		!strings.Contains(err.Error(), "skep-cluster status -json gives each check") || !ranTheRest(h) {
		t.Fatalf("%v", err)
	}

	// No check names in the document: said.
	u, h = newUpgrade(t)
	v.HealthChecks = nil
	afterClusterStart(h, v)
	if err := u.Upgrade(context.Background()); err == nil || !strings.Contains(err.Error(), "names no failing check") {
		t.Fatal(err)
	}

	// Degraded: as today.
	u, h = newUpgrade(t)
	v = threeView()
	v.Health = models.HealthDegraded
	afterClusterStart(h, v)
	out.Reset()
	u.Out = &out
	if err := u.Upgrade(context.Background()); err != nil {
		t.Fatal(err)
	}
	if l := clusterLines(out.String()); len(l) != 1 || !strings.HasSuffix(l[0], "health degraded") {
		t.Fatalf("%q", l)
	}
}

// unavailableView is a settled member whose health is unavailable, as in
// the moment of an election right after skep_cluster's start.
func unavailableView(check, text string) ClusterView {
	v := threeView()
	v.Health = models.HealthUnavailable
	v.HealthChecks = map[string]models.HealthCheck{check: {Status: models.HealthUnavailable, Critical: true, Error: text}}
	return v
}

// F1 (review of #144): an unavailable health that does not last is not
// D3. The first settled status with another health is the one printed,
// and the upgrade succeeds; a status that is not settled is passed over.
func TestUpgradeHealthUnavailableOnceIsSettled(t *testing.T) {
	half := threeView()
	half.StateMachine.UpToDate = false
	for _, tc := range []struct {
		name  string
		seq   []ClusterView
		reads int
	}{
		{"ok in the second read", []ClusterView{unavailableView("raft", "no leader known"), threeView()}, 2},
		{"not settled, then ok", []ClusterView{unavailableView("raft", "no leader known"), half, threeView()}, 3},
	} {
		u, h := newUpgrade(t)
		n := afterClusterStart(h, tc.seq...)
		var out strings.Builder
		u.Out = &out
		if err := u.Upgrade(context.Background()); err != nil {
			t.Fatalf("%s: %v\n%s", tc.name, err, out.String())
		}
		lines := clusterLines(out.String())
		if len(lines) != 1 || lines[0] != "  skep_cluster: cluster c1, 3 member(s), leader known, health ok" || *n != tc.reads ||
			strings.Contains(out.String(), "health unavailable") {
			t.Fatalf("%s: %q after %d statuses\n%s", tc.name, lines, *n, out.String())
		}
	}
}

// F1: unavailable throughout is D3 as built, after at most 5 more reads
// (fewer when less of the wait is left, one when less than a second is);
// the checks printed are the last ones a status named.
func TestUpgradeHealthUnavailableLasts(t *testing.T) {
	clock := unavailableView("clock", "clock offsets: star's clock is +20.000 s from this node's")
	noLeader := unavailableView("raft", "no leader known")
	noLeader.Raft.LeaderID = ""
	for _, tc := range []struct {
		name   string
		wait   time.Duration
		seq    []ClusterView
		reads  int
		checks string
	}{
		{"default wait", 0, []ClusterView{clock}, 1 + 5, "clock: clock offsets: star's clock is +20.000 s from this node's"},
		{"3 s wait", 3 * time.Second, []ClusterView{clock}, 1 + 3, "clock: clock offsets: star's clock is +20.000 s from this node's"},
		{"nothing left", 2 * time.Second, []ClusterView{restartedView(), restartedView(), clock}, 3 + 1, "clock: clock offsets: star's clock is +20.000 s from this node's"},
		{"last read without a leader", 0, []ClusterView{clock, clock, clock, clock, clock, noLeader}, 1 + 5, "raft: no leader known"},
	} {
		u, h := newUpgrade(t)
		if tc.wait != 0 {
			u.LeaderWait = tc.wait
		}
		n := afterClusterStart(h, tc.seq...)
		var out strings.Builder
		u.Out = &out
		err := u.Upgrade(context.Background())
		var inc *UpgradeIncomplete
		if !errors.As(err, &inc) || !strings.Contains(err.Error(), "skep-cluster's health is unavailable ("+tc.checks+")") || !ranTheRest(h) {
			t.Fatalf("%s: %v\n%s", tc.name, err, out.String())
		}
		want := []string{"  skep_cluster: cluster c1, 3 member(s), leader known, health unavailable", "  skep_cluster: health unavailable: " + tc.checks}
		if lines := clusterLines(out.String()); !slices.Equal(lines, want) || *n != tc.reads {
			t.Fatalf("%s: %q after %d statuses", tc.name, lines, *n)
		}
	}
}

// D2 with an earlier failure of finish: both are said, finish's first.
func TestUpgradeNotSettledAddsToIncomplete(t *testing.T) {
	u, h := newUpgrade(t)
	u.LeaderWait = time.Second
	_ = h
	afterClusterStart(h, restartedView())
	n := 0
	u.Agent = seqAgent{builds: []string{"0.1.0+dd7a8b6", "0.1.1+abc1234"}, n: &n, health: "degraded"}
	err := u.Upgrade(context.Background())
	var inc *UpgradeIncomplete
	if !errors.As(err, &inc) || !strings.Contains(inc.Problem, "but health is degraded") || !strings.Contains(inc.Problem, "; and skep-cluster's status had not settled") {
		t.Fatalf("%v", err)
	}
}

// D2: no leader within the time stays today's failure, with today's text;
// the steps after skep_cluster do not run. A leader that comes after the
// wait spent on it leaves no time to settle: D2, not a failure.
func TestUpgradeNoLeaderUnchanged(t *testing.T) {
	u, h := newUpgrade(t)
	u.LeaderWait = 2 * time.Second
	nl := threeView()
	nl.Raft.LeaderID = ""
	afterClusterStart(h, nl)
	err := u.Upgrade(context.Background())
	if err == nil || !strings.Contains(err.Error(), "skep_cluster did not come up as it: within 2s: skep-cluster's status shows no leader") ||
		slices.ContainsFunc(h.calls, func(c string) bool { return strings.Contains(c, "admin list --import-state") }) {
		t.Fatalf("%v\n%s", err, strings.Join(h.calls, "\n"))
	}

	u, h = newUpgrade(t)
	u.LeaderWait = 2 * time.Second
	n := afterClusterStart(h, nl, nl, restartedView())
	err = u.Upgrade(context.Background())
	if err == nil || !strings.Contains(err.Error(), "had not settled when the wait of 2s ended") || *n != 3 || !ranTheRest(h) {
		t.Fatalf("%v after %d", err, *n)
	}
}

// D4: a node that is joining, or was removed, keeps today's outcome: a
// joining node's first status with a leader is printed and is success; a
// removed node shows no leader and fails as today.
func TestUpgradeJoiningOrRemovedUnchanged(t *testing.T) {
	notRunning := func(u *Upgrader, h *upgradeHost) {
		os.Remove(hostPath(h.root, clusterPID))
		f := facts()
		f.Running = map[string]bool{"skep_agent": true, "skep_api": true}
		u.Prober = fakeProber{f}
	}
	u, h := newUpgrade(t)
	notRunning(u, h)
	j := restartedView()
	j.Join = &struct {
		Phase     string `json:"phase"`
		ClusterID string `json:"cluster_id"`
	}{"accepted", "c9"}
	n := afterClusterStart(h, j)
	var out strings.Builder
	u.Out = &out
	if err := u.Upgrade(context.Background()); err != nil {
		t.Fatal(err)
	}
	if l := clusterLines(out.String()); len(l) != 1 || l[0] != "  skep_cluster: cluster , 0 member(s), leader known, health unavailable, joining (accepted)" || *n != 1 {
		t.Fatalf("%q after %d", l, *n)
	}

	u, h = newUpgrade(t)
	notRunning(u, h)
	u.LeaderWait = time.Second
	r := ClusterView{NodeID: "n1", NodeName: "smith", ClusterID: "c1", AcceptedBy: "none (removed)", Health: models.HealthUnavailable}
	r.Raft.State = "shutdown"
	r.Removed = &struct {
		ClusterID string `json:"cluster_id"`
	}{"c1"}
	afterClusterStart(h, r)
	err := u.Upgrade(context.Background())
	if err == nil || !strings.Contains(err.Error(), "skep_cluster did not come up as it: within 1s: skep-cluster's status shows no leader") {
		t.Fatal(err)
	}
}

// A cluster of one is settled with its first status with a leader: no
// longer wait than today.
func TestUpgradeAloneDoesNotWait(t *testing.T) {
	u, h := newUpgrade(t)
	n := afterClusterStart(h, aloneView(""))
	slept := 0
	u.Sleep = func(time.Duration) { slept++ }
	if err := u.Upgrade(context.Background()); err != nil {
		t.Fatal(err)
	}
	if *n != 1 {
		t.Fatalf("%d statuses", *n)
	}
	// Before the election: no leader, then the leader with its log applied.
	u, h = newUpgrade(t)
	before := restartedView()
	before.Raft.LeaderID = ""
	n = afterClusterStart(h, before, aloneView(""))
	if err := u.Upgrade(context.Background()); err != nil || *n != 2 {
		t.Fatal(err, *n)
	}
}

func TestNotSettled(t *testing.T) {
	if s := threeView().notSettled(); s != "" {
		t.Fatal(s)
	}
	v := threeView()
	v.AcceptedBy = ""
	v.Members = v.Members[1:]
	if s := v.notSettled(); s != "skep-cluster does not say where the member list comes from; this node is not in the member list yet" {
		t.Fatal(s)
	}
}

// The health document's checks are kept, with their names and texts.
func TestParseClusterStatusKeepsChecks(t *testing.T) {
	v, err := parseClusterStatus(`{"status":{"node_id":"n1"},"health":{"status":"unavailable","checks":{"membership":{"status":"unavailable","critical":true,"error":"no entry"},"raft":{"status":"ok","critical":true}}}}`)
	if err != nil || v.Health != "unavailable" || v.unavailableChecks() != "membership: no entry" || len(v.HealthChecks) != 2 {
		t.Fatal(v, err)
	}
}
