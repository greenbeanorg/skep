package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/audit"
	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/membership"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/cluster/store"
)

// restoreFixture is a stopped one-node store of smith with langrishe (a
// member), star (joining) and a pending admission, and its backup.
func restoreFixture(t *testing.T, h *harness) (*tnode, []byte, clusterbackup.Document, map[string]string) {
	t.Helper()
	s := h.node("smith")
	ids := map[string]string{"langrishe": fixtureMember(t, s, "langrishe", true), "star": fixtureMember(t, s, "star", false)}
	// A pending admission: pending.create of a fixture member without its join.
	m := mustReadMachine(t, s)
	if len(m.View().Pendings) != 0 {
		t.Fatal("unexpected pending")
	}
	st, err := store.Open(store.Options{Dir: s.state(), NodeID: s.id, Quiet: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := st.WaitLeader(ctx); err != nil {
		t.Fatal(err)
	}
	e, _ := clusterstate.NewEntry(clusterstate.TypePendingCreate, "before-backup", "root", s.id,
		clusterstate.PendingCreate{NodeID: newID(t), Name: "ghost", Address: "127.89.250.251:8444", Pin: pinOf(t), ExpiresAt: time.Now().Unix() + 3600})
	if _, err := st.Apply(e); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	machine, _, err := store.ReadMachine(s.state(), s.id)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := clusterbackup.New(machine, s.id, "smith", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return s, raw, doc, ids
}

// replaceKey gives n a new node key (its pin is not the backup's).
func replaceKey(t *testing.T, n *tnode) {
	t.Helper()
	for _, f := range []string{nodekey.KeyFile, nodekey.CertFile} {
		if err := os.Remove(filepath.Join(n.dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	k, err := nodekey.Create(n.dir, n.id, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	n.key = k
}

func replacedDirs(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), layout.ReplacedPrefix) {
			out = append(out, e.Name())
		}
	}
	return out
}

// D29 (i), (h): the restored state is the backup's with a new cluster ID,
// the epoch one higher, this host's present pin, no pending entry and the
// applied index kept; the new store elects this node; nothing at or below
// the applied index is written again; an operation ID from before the
// backup is still a duplicate; the leader removes the members that own
// nothing; the audit verifies with one node.restored mark.
func TestRestoreState(t *testing.T) {
	h := newHarness(t)
	s, raw, doc, ids := restoreFixture(t, h)
	replaceKey(t, s)
	m, err := Restore(s.dir, s.cfg, raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if m.NewClusterID == doc.ClusterID || m.AppliedIndex != doc.AppliedIndex {
		t.Fatalf("marker: %+v", m)
	}
	for _, f := range []string{layout.RestoreMarker, layout.RestoreDir} {
		if ok, _ := layout.Exists(filepath.Join(s.dir, f)); ok {
			t.Fatalf("%s was left", f)
		}
	}
	rep := replacedDirs(t, s.dir)
	if len(rep) != 1 || rep[0] != m.Replaced {
		t.Fatalf("replaced: %v", rep)
	}
	if st, err := os.Stat(filepath.Join(s.dir, rep[0])); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("replaced mode: %v %v", st, err)
	}
	x := mustReadMachine(t, s)
	v := x.View()
	self, _ := x.Member(s.id)
	star, _ := x.Member(ids["star"])
	if v.ClusterID != m.NewClusterID || v.Epoch != 2 || len(v.Pendings) != 0 || v.AppliedIndex != doc.AppliedIndex || len(v.Members) != 3 ||
		self.Pin != s.key.Pin() || self.NextPin != "" || self.Address != s.cfg.PeerAddress() || star.State != clusterstate.StateMember {
		t.Fatalf("restored view: %+v self %+v star %+v", v, self, star)
	}
	if f, err := membership.Read(s.state()); err != nil || f.ClusterID != m.NewClusterID || f.Epoch != 2 {
		t.Fatalf("membership.json: %+v %v", f, err)
	}
	if _, ok := x.OpIndex("before-backup"); !ok {
		t.Fatal("the operation IDs were not kept")
	}
	h.start(s)
	h.eventually("smith leads the restored cluster", 20*time.Second, func() bool { _, nr := s.svc.notLeader(); return s.st.IsLeader() && !nr })
	if st := s.st.Stats(); st.LastIndex <= doc.AppliedIndex {
		t.Fatalf("the first entry is at %d, the backup's applied index is %d", st.LastIndex, doc.AppliedIndex)
	}
	again, _ := clusterstate.NewEntry(clusterstate.TypePendingCreate, "before-backup", "root", s.id,
		clusterstate.PendingCreate{NodeID: newID(t), Name: "ghost2", Address: "127.89.250.252:8444", Pin: pinOf(t), ExpiresAt: time.Now().Unix() + 3600})
	if res, err := s.st.Apply(again); err != nil || !res.Duplicate || res.Index <= doc.AppliedIndex {
		t.Fatalf("an operation ID from before the backup: %+v %v", res, err)
	}
	h.eventually("langrishe and star removed by the leader", 30*time.Second, func() bool { return len(s.svc.machine.View().Members) == 1 })
	h.stop(s)
	auditOK(t, s)
	recs, _ := audit.ReadAll(audit.Dir(s.dir))
	marks := 0
	for _, r := range recs {
		if r.Kind == audit.EventRestored {
			marks++
			if r.Epoch != 2 || r.Index != doc.AppliedIndex || r.Details["new_cluster_id"] != m.NewClusterID {
				t.Fatalf("node.restored: %+v", r)
			}
		}
	}
	if marks != 1 {
		t.Fatalf("%d node.restored marks", marks)
	}
}

// D29 (j), (g): restore stopped at each crash point and run again gives
// one result; the service refuses to start while the marker exists; the
// refusals change nothing; replaced.* is there afterwards and after a
// wipe.
func TestRestoreCrashPoints(t *testing.T) {
	h := newHarness(t)
	s, raw, doc, _ := restoreFixture(t, h)
	before := treeSum(t, s.dir)
	// Refusals that change nothing: a backup this node is not a member
	// of, a tampered state, rotate.json, recover.json, no state/.
	other := restoreFixtureOther(t, h)
	tampered := strings.Replace(string(raw), `"state_sha256":"`, `"state_sha256":"0`, 1)
	for name, try := range map[string]func() error{
		"not a member": func() error { _, err := Restore(s.dir, s.cfg, other, time.Now()); return err },
		"tampered":     func() error { _, err := Restore(s.dir, s.cfg, []byte(tampered), time.Now()); return err },
		"rotate.json": func() error {
			return withFile(t, filepath.Join(s.dir, layout.RotateFile), func() error { _, err := Restore(s.dir, s.cfg, raw, time.Now()); return err })
		},
		"recover.json": func() error {
			return withFile(t, filepath.Join(s.dir, layout.RecoverMarker), func() error { _, err := Restore(s.dir, s.cfg, raw, time.Now()); return err })
		},
		"no file": func() error { _, err := Restore(s.dir, s.cfg, nil, time.Now()); return err },
	} {
		if err := try(); err == nil {
			t.Fatalf("%s: accepted", name)
		}
		if fmt.Sprint(treeSum(t, s.dir)) != fmt.Sprint(before) {
			t.Fatalf("%s: the refusal changed the data directory", name)
		}
	}
	noState := t.TempDir()
	copyTree(t, s.dir, noState)
	os.RemoveAll(layout.State(noState))
	if _, err := Restore(noState, s.cfg, raw, time.Now()); err == nil || !strings.Contains(err.Error(), "skep-cluster init") {
		t.Fatalf("no state/: %v", err)
	}
	result := func(dir, clusterID string) string {
		x, servers, pos, err := store.ReadRecover(layout.State(dir), s.id)
		if err != nil {
			t.Fatal(err)
		}
		v := x.View()
		return fmt.Sprintf("%v epoch %d members %d applied %d servers %+v position %+v replaced %d",
			v.ClusterID == clusterID, v.Epoch, len(v.Members), v.AppliedIndex, servers, pos, len(replacedDirs(t, dir)))
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, point := range []string{restoreStopAfterBuild, restoreStopAfterMarker, restoreStopAfterAside, restoreStopAfterSwap, restoreStopAfterMark} {
		dir := t.TempDir()
		copyTree(t, s.dir, dir)
		m, err := restoreStage(dir, s.cfg, raw, time.Now(), func(p string) bool { return p == point })
		if !errors.Is(err, errStopped) {
			t.Fatalf("%s: %v", point, err)
		}
		err = StartRule(dir, quiet)
		if point == restoreStopAfterBuild {
			// No marker yet: state/ is still the old store.
			if err != nil {
				t.Fatalf("%s: the start rule: %v", point, err)
			}
			if m2, err := Restore(dir, s.cfg, raw, time.Now()); err != nil {
				t.Fatalf("%s: run again: %v", point, err)
			} else {
				m = m2
			}
		} else {
			if err == nil || !strings.Contains(err.Error(), "restore did not finish") {
				t.Fatalf("%s: the start rule: %v", point, err)
			}
			if _, err := Restore(dir, s.cfg, other, time.Now()); err == nil {
				t.Fatalf("%s: another backup was accepted", point)
			}
			if _, err := Restore(dir, s.cfg, nil, time.Now()); err != nil {
				t.Fatalf("%s: run again without FILE: %v", point, err)
			}
		}
		if got, want := result(dir, m.NewClusterID), fmt.Sprintf("true epoch 2 members 3 applied %d", doc.AppliedIndex); !strings.HasPrefix(got, want) || !strings.HasSuffix(got, "replaced 1") {
			t.Fatalf("%s: %s", point, got)
		}
		if err := StartRule(dir, quiet); err != nil {
			t.Fatalf("%s: the start rule after the run: %v", point, err)
		}
		rep, err := audit.Verify(audit.Dir(dir))
		if err != nil || rep.Break != nil {
			t.Fatalf("%s: audit: %v %+v", point, err, rep.Break)
		}
		// replaced.* survives a wipe.
		if point == restoreStopAfterMark {
			if _, err := WipeBegin(dir, s.id, time.Now()); err != nil {
				t.Fatal(err)
			}
			if _, _, err := WipeFinish(context.Background(), dir, s.cfg, time.Now()); err != nil {
				t.Fatal(err)
			}
			if len(replacedDirs(t, dir)) != 1 {
				t.Fatal("the wipe removed replaced.*")
			}
		}
	}
}

// restoreFixtureOther is the backup of another one-node cluster.
func restoreFixtureOther(t *testing.T, h *harness) []byte {
	t.Helper()
	o := h.node("other")
	machine, _, err := store.ReadMachine(o.state(), o.id)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := clusterbackup.New(machine, o.id, "other", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(doc)
	return raw
}

// withFile runs fn while path exists (an empty file).
func withFile(t *testing.T, path string, fn func() error) error {
	t.Helper()
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	return fn()
}
