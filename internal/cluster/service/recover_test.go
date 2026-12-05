package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/audit"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/membership"
	"github.com/greenbeanorg/skep/internal/cluster/store"
)

// recoverNode runs what "skep-cluster recover" runs on n (its service
// stopped): the read, the lists, the fingerprint, the audit event and the
// change. It returns the read and the fingerprint.
func recoverNode(t *testing.T, n *tnode, keep, drop []string) (RecoverInfo, string) {
	t.Helper()
	info, plan := recoverPlan(t, n, keep, drop)
	if err := RecoverStarted(n.dir, n.id, plan); err != nil {
		t.Fatalf("recover.started on %s: %v", n.name, err)
	}
	if _, err := Recover(n.dir, n.id, plan, time.Now()); err != nil {
		t.Fatalf("recover on %s: %v", n.name, err)
	}
	return info, plan.Fingerprint
}

func recoverPlan(t *testing.T, n *tnode, keep, drop []string) (RecoverInfo, RecoverPlan) {
	t.Helper()
	info, err := ReadRecoverInfo(n.dir, n.id)
	if err != nil {
		t.Fatalf("recover read on %s: %v", n.name, err)
	}
	k, d, err := info.RecoverLists(keep, drop, n.id)
	if err != nil {
		t.Fatalf("recover lists on %s: %v", n.name, err)
	}
	fp := RecoverFingerprint(info.ClusterID, info.NewEpoch(), info.Position, k, d)
	return info, RecoverPlan{Keep: k, Drop: d, Fingerprint: fp, Operator: "local:0"}
}

func entryRecords(t *testing.T, n *tnode, typ string) []audit.Record {
	t.Helper()
	recs, err := audit.ReadAll(audit.Dir(n.dir))
	if err != nil {
		t.Fatal(err)
	}
	var out []audit.Record
	for _, r := range recs {
		if r.Kind == audit.KindEntry && r.EntryType == typ && r.Outcome == audit.OutcomeApplied {
			out = append(out, r)
		}
	}
	return out
}

func auditOK(t *testing.T, n *tnode) {
	t.Helper()
	rep, err := audit.Verify(audit.Dir(n.dir))
	if err != nil || rep.Break != nil {
		t.Fatalf("audit verify on %s: %v %+v", n.name, err, rep.Break)
	}
}

func healthProblem(n *tnode, check string) string {
	return n.svc.Health(context.Background()).Checks[check].Error
}

// D29 (a), (b), (h): three nodes, two stopped for good, the third
// recovered alone. It commits at epoch 2; membership.json is at epoch 2;
// the dropped member without guests is removed by the leader (actor
// system), the one with a reservation is kept and named by health, and
// started again with its old state it is refused (it is not a server):
// the survivor stays leader in its term. remove --forget-guests removes it.
func TestRecoverOneSurvivor(t *testing.T) {
	h := newHarness(t)
	nodes := h.cluster("smith", "langrishe", "star")
	s, l, x := nodes[0], nodes[1], nodes[2]
	ctx := context.Background()
	if _, err := x.svc.GuestsWrite(ctx, guestReq(clusterstate.TypeGuestReserve, "g-1", `{"kind":"container","name":"g2c","key":"k-1"}`)); err != nil {
		t.Fatal(err)
	}
	h.eventually("the reservation on smith", 20*time.Second, func() bool { _, r := s.svc.machine.GuestsOwnedBy(x.id); return r == 1 })
	h.stop(l)
	h.stop(x)
	h.stop(s)
	info, fp := recoverNode(t, s, []string{"smith"}, []string{"langrishe", x.id})
	if info.Epoch != 1 || info.NewEpoch() != 2 || len(fp) != 19 {
		t.Fatalf("read: %+v %s", info, fp)
	}
	f, err := membership.Read(s.state())
	if err != nil || f.Epoch != 2 {
		t.Fatalf("membership.json after recover: %+v %v", f, err)
	}
	if st, err := os.Stat(filepath.Join(s.state(), membership.FileName)); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("membership.json: %v %v", st, err)
	}
	if ok, _ := layout.Exists(filepath.Join(s.dir, layout.RecoverMarker)); ok {
		t.Fatal("recover.json was left")
	}
	h.start(s)
	h.eventually("smith leads alone at epoch 2 and langrishe is removed", 60*time.Second, func() bool {
		_, still := s.svc.machine.Member(l.id)
		return s.st.IsLeader() && s.svc.machine.View().Epoch == 2 && len(voters(s)) == 1 && !still
	})
	rem := entryRecords(t, s, clusterstate.TypeMemberRemoving)
	if len(rem) != 1 || rem[0].Actor != clusterstate.ActorSystem || rem[0].OpID != "dropped:"+l.id+":2" || rem[0].Epoch != 2 {
		t.Fatalf("member.removing records: %+v", rem)
	}
	if len(entryRecords(t, s, clusterstate.TypeMemberRemoved)) != 1 {
		t.Fatal("no member.removed record")
	}
	if stateOf(s, x.id) != clusterstate.StateMember {
		t.Fatalf("star: %q", stateOf(s, x.id))
	}
	if p := healthProblem(s, "dropped"); !strings.Contains(p, "star") || !strings.Contains(p, "0 guests and 1 name reservations") ||
		!strings.Contains(p, "remove --forget-guests star") {
		t.Fatalf("health dropped: %q", p)
	}
	// (b) star starts with its old state: every Raft RPC of it is refused.
	term := s.st.Term()
	h.start(x)
	time.Sleep(4 * time.Second)
	if !s.st.IsLeader() || s.st.Term() != term {
		t.Fatalf("smith after star's start: leader %v, term %d (was %d)", s.st.IsLeader(), s.st.Term(), term)
	}
	if id, _ := x.st.Leader(); id != "" {
		t.Fatalf("star sees a leader: %s", id)
	}
	h.stop(x)
	if _, err := s.svc.Remove(ctx, localapi.RemoveRequest{Name: "star", ForgetGuests: true, Reservations: 1}, "root"); err != nil {
		t.Fatalf("remove --forget-guests: %v", err)
	}
	h.eventually("star removed", 30*time.Second, func() bool { _, ok := s.svc.machine.Member(x.id); return !ok })
	if p := healthProblem(s, "dropped"); p != "" {
		t.Fatalf("health dropped after the removals: %q", p)
	}
	h.stop(s)
	auditOK(t, s)
	recs, _ := audit.ReadAll(audit.Dir(s.dir))
	marks := 0
	for _, r := range recs {
		if r.Kind == audit.EventRecovered {
			marks++
			if r.Epoch != 2 || r.Index != info.Position.Index || r.Details["fingerprint"] != fp {
				t.Fatalf("node.recovered: %+v", r)
			}
		}
		if r.Kind == audit.KindSnapshot && r.Epoch == 2 {
			t.Fatalf("a snapshot.installed record after the recover: %+v", r)
		}
	}
	if marks != 1 {
		t.Fatalf("%d node.recovered marks", marks)
	}
}

// D29 (c): four nodes, two survivors with the same lists: the same
// fingerprint, and a cluster of two that commits (the leader removes the
// two dropped members). Other lists give another fingerprint.
func TestRecoverTwoOfFour(t *testing.T) {
	h := newHarness(t)
	nodes := h.cluster("smith", "langrishe", "star", "blazanov")
	s, l, x, b := nodes[0], nodes[1], nodes[2], nodes[3]
	h.stop(x)
	h.stop(b)
	h.stop(l)
	h.stop(s)
	keep, drop := []string{"smith", "langrishe"}, []string{"star", "blazanov"}
	_, ps := recoverPlan(t, s, keep, drop)
	il, pl := recoverPlan(t, l, keep, drop)
	if ps.Fingerprint != pl.Fingerprint {
		t.Fatalf("fingerprints differ: %s %s", ps.Fingerprint, pl.Fingerprint)
	}
	k2, d2, err := il.RecoverLists([]string{"langrishe"}, []string{"smith", "star", "blazanov"}, l.id)
	if err != nil {
		t.Fatal(err)
	}
	if RecoverFingerprint(il.ClusterID, il.NewEpoch(), il.Position, k2, d2) == pl.Fingerprint {
		t.Fatal("other lists give the same fingerprint")
	}
	more := il.Position
	more.Index++
	if RecoverFingerprint(il.ClusterID, il.NewEpoch(), more, pl.Keep, pl.Drop) == pl.Fingerprint {
		t.Fatal("one more stored entry gives the same fingerprint")
	}
	_, f1 := recoverNode(t, s, keep, drop)
	_, f2 := recoverNode(t, l, keep, drop)
	if f1 != f2 || f1 != ps.Fingerprint {
		t.Fatalf("fingerprints after the change: %s %s", f1, f2)
	}
	h.start(s)
	h.start(l)
	h.eventually("two voters at epoch 2, star and blazanov removed", 90*time.Second, func() bool {
		ld := h.leader()
		if ld == nil || len(voters(ld)) != 2 || ld.svc.machine.View().Epoch != 2 {
			return false
		}
		for _, n := range []*tnode{s, l} {
			if len(n.svc.machine.View().Members) != 2 {
				return false
			}
		}
		return true
	})
	h.stopAll()
	auditOK(t, s)
	auditOK(t, l)
}

// D29 (d): an entry stored on the survivor and not committed is applied
// after the recover.
func TestRecoverAppliesUncommittedEntry(t *testing.T) {
	h := newHarness(t)
	nodes := h.cluster("smith", "langrishe", "star")
	ld := h.leader()
	var others []*tnode
	for _, n := range nodes {
		if n != ld {
			others = append(others, n)
		}
	}
	h.stop(others[0])
	h.stop(others[1])
	e, err := clusterstate.NewEntry(clusterstate.TypePendingCreate, "uncommitted-1", "root", ld.id,
		clusterstate.PendingCreate{NodeID: newID(t), Name: "late", Address: "127.89.250.250:8444", Pin: pinOf(t), ExpiresAt: time.Now().Unix() + 3600})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ld.st.Apply(e); !errors.Is(err, store.ErrOutcomeUnknown) {
		t.Fatalf("the write without a quorum: %v", err)
	}
	h.stop(ld)
	if _, ok := mustReadMachine(t, ld).OpIndex("uncommitted-1"); !ok {
		t.Fatal("the recover read does not replay the stored entry")
	}
	recoverNode(t, ld, []string{ld.name}, []string{others[0].name, others[1].name})
	h.start(ld)
	h.eventually("the entry applied after the recover", 30*time.Second, func() bool {
		_, ok := ld.svc.machine.OpIndex("uncommitted-1")
		return ok && ld.st.IsLeader()
	})
}

func mustReadMachine(t *testing.T, n *tnode) *clusterstate.Machine {
	t.Helper()
	m, _, _, err := store.ReadRecover(n.state(), n.id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// fixtureMember adds a member entry to n's stopped one-node store with
// pending.create, member.join and (promoted) member.promoted: a member
// that is not a server of the Raft configuration. It returns its ID.
func fixtureMember(t *testing.T, n *tnode, name string, promoted bool) string {
	t.Helper()
	id := newID(t)
	st, err := store.Open(store.Options{Dir: n.state(), NodeID: n.id, Quiet: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := st.WaitLeader(ctx); err != nil {
		t.Fatal(err)
	}
	pin := pinOf(t)
	seq := nextHarnessIP.Add(1)
	addr := fmt.Sprintf("127.89.%d.%d:8444", seq/250, seq%250+1)
	apply := func(typ, op string, data any) {
		e, err := clusterstate.NewEntry(typ, op, clusterstate.ActorSystem, n.id, data)
		if err == nil {
			_, err = st.Apply(e)
		}
		if err != nil {
			t.Fatalf("%s: %v", typ, err)
		}
	}
	now := time.Now().Unix()
	apply(clusterstate.TypePendingCreate, "p-"+id, clusterstate.PendingCreate{NodeID: id, Name: name, Address: addr, Pin: pin, ExpiresAt: now + 3600})
	apply(clusterstate.TypeMemberJoin, "j-"+id, clusterstate.MemberJoin{NodeID: id, Pin: pin, At: now})
	if promoted {
		apply(clusterstate.TypeMemberPromoted, "m-"+id, clusterstate.MemberPromoted{NodeID: id})
	}
	return id
}

// D29 (m) and (e): at epoch 1 the leader never removes a member that is
// not a server; a dropped joining member is member after the transform,
// is never added to the Raft configuration, and is removed.
func TestRecoverDroppedJoiningAndEpochOne(t *testing.T) {
	h := newHarness(t)
	s := h.node("smith")
	other := fixtureMember(t, s, "langrishe", true)
	h.start(s)
	h.eventually("smith leads", 20*time.Second, func() bool { return s.st.IsLeader() })
	time.Sleep(2 * time.Second) // several leader rounds (300 ms)
	if stateOf(s, other) != clusterstate.StateMember || healthProblem(s, "dropped") != "" {
		t.Fatalf("at epoch 1: %q, health %q", stateOf(s, other), healthProblem(s, "dropped"))
	}
	h.stop(s)
	joining := fixtureMember(t, s, "star", false)
	info, err := ReadRecoverInfo(s.dir, s.id)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := info.RecoverLists([]string{"smith", "star"}, []string{"langrishe"}, s.id); err == nil || !strings.Contains(err.Error(), "state joining") {
		t.Fatalf("a kept joining member: %v", err)
	}
	recoverNode(t, s, []string{"smith"}, []string{"langrishe", "star"})
	m := mustReadMachine(t, s)
	if mem, _ := m.Member(joining); mem.State != clusterstate.StateMember {
		t.Fatalf("the joining member after the transform: %q", mem.State)
	}
	h.start(s)
	h.eventually("both dropped members removed", 30*time.Second, func() bool {
		servers, _ := s.st.Servers()
		for _, sv := range servers {
			if sv.ID == joining {
				t.Fatal("the dropped joining member was added to the Raft configuration")
			}
		}
		return len(s.svc.machine.View().Members) == 1
	})
	h.stop(s)
	auditOK(t, s)
}

// treeSum is every path under dir with its mode and content hash.
func treeSum(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		v := info.Mode().String()
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(b)
			v += " " + hex.EncodeToString(sum[:])
		}
		rel, _ := filepath.Rel(dir, p)
		out[rel] = v
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// D29 (f) and (g): recover stopped at each crash point and run again gives
// one result; the service refuses to start meanwhile; other lists are
// refused, changing nothing; the read and the refusals change nothing.
func TestRecoverCrashPoints(t *testing.T) {
	h := newHarness(t)
	s := h.node("smith")
	fixtureMember(t, s, "langrishe", true)
	fixtureMember(t, s, "star", true)
	before := treeSum(t, s.dir)
	if _, err := ReadRecoverInfo(s.dir, s.id); err != nil {
		t.Fatal(err)
	}
	if after := treeSum(t, s.dir); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("the read changed the data directory:\n%v\n%v", before, after)
	}
	_, plan := recoverPlan(t, s, []string{"smith"}, []string{"langrishe", "star"})
	bad := plan
	bad.Fingerprint = "0000-0000-0000-0000"
	if _, err := Recover(s.dir, s.id, bad, time.Now()); err == nil {
		t.Fatal("a wrong fingerprint was accepted")
	}
	if after := treeSum(t, s.dir); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatal("a refused recover changed the data directory")
	}
	result := func(dir string) string {
		m, servers, pos, err := store.ReadRecover(layout.State(dir), s.id)
		if err != nil {
			t.Fatal(err)
		}
		v := m.View()
		f, _ := membership.Read(layout.State(dir))
		return fmt.Sprintf("epoch %d members %d servers %+v position %+v membership %d/%d", v.Epoch, len(v.Members), servers, pos, f.Epoch, f.Index)
	}
	clean := t.TempDir()
	copyTree(t, s.dir, clean)
	if _, err := Recover(clean, s.id, plan, time.Now()); err != nil {
		t.Fatal(err)
	}
	want := result(clean)
	for _, point := range []string{recoverStopAfterMarker, recoverStopAfterRecover, recoverStopAfterMembership, recoverStopAfterMark} {
		dir := t.TempDir()
		copyTree(t, s.dir, dir)
		if _, err := recoverStage(dir, s.id, plan, time.Now(), func(p string) bool { return p == point }); !errors.Is(err, errStopped) {
			t.Fatalf("%s: %v", point, err)
		}
		if err := StartRule(dir, slog.New(slog.NewTextHandler(io.Discard, nil))); err == nil || !strings.Contains(err.Error(), "recover did not finish") {
			t.Fatalf("%s: the start rule: %v", point, err)
		}
		mid := treeSum(t, dir)
		n := &tnode{name: "smith", id: s.id, dir: dir}
		info, other := recoverPlan(t, n, []string{"smith", "langrishe"}, []string{"star"})
		if info.Marker == nil {
			t.Fatalf("%s: no marker in the read", point)
		}
		if _, err := Recover(dir, s.id, other, time.Now()); err == nil || !strings.Contains(err.Error(), "other lists") {
			t.Fatalf("%s: other lists: %v", point, err)
		}
		if fmt.Sprint(treeSum(t, dir)) != fmt.Sprint(mid) {
			t.Fatalf("%s: the refusal changed the data directory", point)
		}
		if _, err := Recover(dir, s.id, plan, time.Now()); err != nil {
			t.Fatalf("%s: run again: %v", point, err)
		}
		if got := result(dir); got != want {
			t.Fatalf("%s: %s, want %s", point, got, want)
		}
		if err := StartRule(dir, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
			t.Fatalf("%s: the start rule after the run: %v", point, err)
		}
		rep, err := audit.Verify(audit.Dir(dir))
		if err != nil || rep.Break != nil {
			t.Fatalf("%s: audit: %v %+v", point, err, rep.Break)
		}
	}
}
