package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/joincode"
	"github.com/greenbeanorg/skep/pkg/models"
)

// D28 of step 8c-2 against a real one-node skep-cluster behind the API:
// show; admit refused without a listen address, naming the command;
// remove asks for the cluster ID on the terminal and refuses a wrong one
// before anything is sent; with --cluster-id a wrong one is the server's
// cluster_id_mismatch; the viewer cannot admit.
func TestClusterCommands(t *testing.T) {
	s := newStack(t)
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	out, _, err := skepctl(stateDir, nil, "", "cluster", "show")
	if err != nil || !strings.Contains(out, "Members (1):") || !strings.Contains(out, "voter") || !strings.Contains(out, "Epoch ") || strings.Contains(out, "no leader known") {
		t.Fatalf("show: %v\n%s", err, out)
	}
	// Step 8d-1, D35: the guest inventory of the real one-node cluster.
	if out, _, err := skepctl(stateDir, nil, "", "cluster", "guests"); err != nil || !strings.Contains(out, "guest inventory at index 0 (0 entries)") {
		t.Fatalf("guests: %v\n%s", err, out)
	}
	if out, _, err := skepctl(stateDir, nil, "", "cluster", "guests", "--json"); err != nil || !strings.Contains(out, `"items": []`) {
		t.Fatalf("guests --json: %v\n%s", err, out)
	}
	jout, _, err := skepctl(stateDir, nil, "", "cluster", "show", "--json")
	var c models.Cluster
	if err != nil || json.Unmarshal([]byte(jout), &c) != nil || c.ClusterID == "" {
		t.Fatalf("show --json: %v\n%s", err, jout)
	}
	line, _ := joincode.EncodeRequest(joincode.Request{Node: joincode.Node{NodeID: "2d7a5c74-9b2a-4e7a-9f2d-5b3f8b2c1e33",
		Name: "wu", Address: "192.0.2.9:8444", Pin: "sha256:" + strings.Repeat("ab", 32)}})
	if _, _, err := skepctl(stateDir, nil, "", "cluster", "admit", line); err == nil || !strings.Contains(err.Error(), "skep-cluster listen -address ADDR") ||
		!strings.Contains(err.Error(), "cluster_refused") {
		t.Fatalf("admit: %v", err)
	}
	term := &terminal{lines: []string{"not-the-id"}}
	if out, _, err := skepctl(stateDir, term, "", "cluster", "remove", "test"); err == nil || !strings.Contains(err.Error(), "nothing was sent") ||
		!strings.Contains(out, "Remove test (") {
		t.Fatalf("remove, wrong ID typed: %v\n%s", err, out)
	}
	if _, _, err := skepctl(stateDir, &terminal{}, "", "cluster", "remove", "test"); err == nil || !strings.Contains(err.Error(), "--cluster-id") {
		t.Fatalf("remove without a terminal: %v", err)
	}
	if _, _, err := skepctl(stateDir, nil, "", "cluster", "remove", "test", "--cluster-id", "00000000-0000-4000-8000-000000000009"); err == nil ||
		!strings.Contains(err.Error(), "cluster_id_mismatch") {
		t.Fatalf("remove, wrong --cluster-id: %v", err)
	}
	if _, _, err := skepctl(stateDir, nil, "", "cluster", "remove", "nobody", "--cluster-id", c.ClusterID); err == nil {
		t.Fatal("removed a member that does not exist")
	}
	// Step 8f-2, D11: maintenance on and off, shown while it is on; the
	// argument and the name are checked.
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		// A new leader writes nothing until its barrier has succeeded.
		if _, _, err := skepctl(stateDir, nil, "", "cluster", "maintenance", "off", "test"); err == nil {
			break
		}
	}
	onText := "Maintenance ON for test: its agent refuses every new task except stops; it follows within seconds. Clear it with: skepctl cluster maintenance off test\n"
	offText := "Maintenance OFF for test: its agent accepts new tasks again; it follows within seconds. Set it with: skepctl cluster maintenance on test\n"
	for i, step := range []struct{ arg, want string }{{"on", onText}, {"on", onText}, {"off", offText}} {
		out, _, err := skepctl(stateDir, nil, "", "cluster", "maintenance", step.arg, "test")
		if err != nil || out != step.want {
			t.Fatalf("maintenance step %d: %v\n%s", i, err, out)
		}
		show, _, err := skepctl(stateDir, nil, "", "cluster", "show")
		if err != nil || strings.Contains(show, "      MAINTENANCE since 20") != (step.arg == "on") {
			t.Fatalf("show after %s: %v\n%s", step.arg, err, show)
		}
	}
	mout, _, err := skepctl(stateDir, nil, "", "cluster", "maintenance", "off", "test", "--json")
	var mres models.ClusterMaintenance
	if err != nil || json.Unmarshal([]byte(mout), &mres) != nil || mres.Maintenance || mres.Outcome != "unchanged" || mres.Name != "test" || mres.OpID == "" {
		t.Fatalf("off --json: %v\n%s", err, mout)
	}
	if _, _, err := skepctl(stateDir, nil, "", "cluster", "maintenance", "toggle", "test"); err == nil || !strings.Contains(err.Error(), "needs on or off") {
		t.Fatalf("toggle: %v", err)
	}
	if _, _, err := skepctl(stateDir, nil, "", "cluster", "maintenance", "on"); err == nil {
		t.Fatal("maintenance without a name")
	}
	if _, _, err := skepctl(stateDir, nil, "", "cluster", "maintenance", "on", "nobody"); err == nil || !strings.Contains(err.Error(), "no member named nobody") {
		t.Fatalf("unknown member: %v", err)
	}
	// Step 8g-1, D11: the feature level shown; a raise to 1 unchanged, to 3
	// refused (this build supports up to 2, step 9a-1); the cluster ID confirmed on
	// the terminal or with --cluster-id, nothing sent before.
	if out, _, err := skepctl(stateDir, nil, "", "cluster", "feature-level"); err != nil ||
		!strings.Contains(out, "Cluster "+c.ClusterID+": feature level 1; this node's build (") || !strings.Contains(out, ") supports up to 2.") {
		t.Fatalf("feature-level: %v\n%s", err, out)
	}
	if out, _, err := skepctl(stateDir, &terminal{lines: []string{"not-the-id"}}, "", "cluster", "feature-level", "raise", "2"); err == nil ||
		!strings.Contains(err.Error(), "nothing was sent") || !strings.Contains(out, "Raise cluster "+c.ClusterID+" from feature level 1 to 2.") {
		t.Fatalf("raise, wrong ID typed: %v\n%s", err, out)
	}
	if _, _, err := skepctl(stateDir, nil, "", "cluster", "feature-level", "raise", "2", "--cluster-id", "00000000-0000-4000-8000-000000000009"); err == nil ||
		!strings.Contains(err.Error(), "nothing was sent") {
		t.Fatalf("raise, wrong --cluster-id: %v", err)
	}
	if out, _, err := skepctl(stateDir, &terminal{lines: []string{c.ClusterID}}, "", "cluster", "feature-level", "raise", "1"); err != nil ||
		!strings.HasSuffix(out, "Cluster "+c.ClusterID+" is at feature level 1 already: nothing was written.\n") {
		t.Fatalf("raise 1: %v\n%s", err, out)
	}
	if _, _, err := skepctl(stateDir, nil, "", "cluster", "feature-level", "raise", "3", "--cluster-id", c.ClusterID); err == nil ||
		!strings.Contains(err.Error(), "cluster_refused") || !strings.Contains(err.Error(), "supports feature levels up to 2") {
		t.Fatalf("raise 3: %v", err)
	}
	if _, _, err := skepctl(stateDir, nil, "", "cluster", "feature-level", "raise", "0", "--cluster-id", c.ClusterID); err == nil {
		t.Fatal("raise 0")
	}
	viewer := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, viewer, "vera")
	if _, _, err := skepctl(viewer, nil, "", "cluster", "feature-level", "raise", "1", "--cluster-id", c.ClusterID); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("viewer raise: %v", err)
	}
	if _, _, err := skepctl(viewer, nil, "", "cluster", "show"); err != nil {
		t.Fatalf("viewer show: %v", err)
	}
	if _, _, err := skepctl(viewer, nil, "", "cluster", "maintenance", "on", "test"); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("viewer maintenance: %v", err)
	}
	if _, _, err := skepctl(viewer, nil, "", "cluster", "admit", line); err == nil || !strings.Contains(err.Error(), "HTTP 403") {
		t.Fatalf("viewer admit: %v", err)
	}
}

func TestGuestsPrint(t *testing.T) {
	var b strings.Builder
	printGuests(&b, models.ClusterGuestList{ClusterID: "c", GuestsIndex: 7, Items: []models.ClusterGuest{
		{ID: "id-1", Name: "web1", Kind: "container", State: models.GuestPresent, Owner: models.ClusterGuestOwner{NodeName: "langrishe"}},
		{ID: "id-2", Name: "web1\x1b[2J", Kind: "container", State: models.GuestPresent, Flagged: true, Owner: models.ClusterGuestOwner{NodeName: "star"}},
		{Name: "db1", Kind: "vm", State: models.GuestCreating, Owner: models.ClusterGuestOwner{NodeName: "smith"}},
	}})
	out := b.String()
	if strings.Contains(out, "\x1b") || !strings.Contains(out, "present FLAGGED") || !strings.Contains(out, "creating") || !strings.Contains(out, "(3 entries)") {
		t.Fatalf("%s", out)
	}
}

func TestClusterPrintCleans(t *testing.T) {
	var b strings.Builder
	printCluster(&b, models.Cluster{ClusterID: "c\x1b[2J", NodeName: "n\u202e", Members: []models.ClusterMember{{Name: "a\nb", Maintenance: true}}})
	if strings.ContainsAny(b.String(), "\x1b\u202e") || strings.Contains(b.String(), "a\nb") {
		t.Fatalf("%q", b.String())
	}
}

// Web run W1, D1: show names the leader and prints the epoch.
func TestClusterPrintLeaderAndEpoch(t *testing.T) {
	for _, c := range []struct {
		cluster models.Cluster
		want    string
	}{
		{models.Cluster{LeaderKnown: true, LeaderID: "n2", LeaderName: "star", Epoch: 3, FeatureLevel: 1, MaxFeatureLevel: 1, Build: "0.3.0-dev+x"},
			"leader star, health"},
		{models.Cluster{LeaderKnown: true, LeaderID: "n9", Epoch: 3}, "leader n9 (not in the membership this node knows)"},
		{models.Cluster{Epoch: 3}, "no leader known"},
	} {
		var b strings.Builder
		printCluster(&b, c.cluster)
		if !strings.Contains(b.String(), c.want) || !strings.Contains(b.String(), "Epoch 3, feature level ") {
			t.Errorf("want %q:\n%s", c.want, b.String())
		}
	}
	var b strings.Builder
	printCluster(&b, models.Cluster{LeaderName: "star", Epoch: 2, FeatureLevel: 1, MaxFeatureLevel: 1, Build: "0.3.0-dev+x"})
	if !strings.Contains(b.String(), "Epoch 2, feature level 1 (this node's build supports up to 1), build 0.3.0-dev+x\n") {
		t.Errorf("epoch line:\n%s", b.String())
	}
}
