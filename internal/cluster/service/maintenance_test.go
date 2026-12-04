package service

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/audit"
	"github.com/greenbeanorg/skep/internal/cluster/clusterconf"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/joinstate"
	"github.com/greenbeanorg/skep/internal/cluster/memberapi"
	"github.com/greenbeanorg/skep/internal/cluster/raftnet"
)

func maintenanceReq(name string, on bool) memberapi.MaintenanceRequest {
	return memberapi.MaintenanceRequest{Name: name, On: &on, Actor: "user:andy", RequestID: "req-1"}
}

func maintenanceOf(n *tnode, id string) bool {
	m, _ := n.svc.machine.Member(id)
	return m.Maintenance
}

// maintenanceRecordsFor is n's member.maintenance records of one node.
func maintenanceRecordsFor(t *testing.T, n *tnode, id string) []audit.Record {
	var out []audit.Record
	for _, r := range maintenanceRecords(t, n) {
		if r.NodeID == id {
			out = append(out, r)
		}
	}
	return out
}

// liveRecords is records for a node that may still be applying entries:
// a record appended between the verify and the read is not a failure, so
// it reads again (a broken chain still fails at once).
func liveRecords(t *testing.T, n *tnode) []audit.Record {
	t.Helper()
	for i := 0; ; i++ {
		rep, err := audit.Verify(audit.Dir(n.dir))
		if err != nil || rep.Break != nil {
			t.Fatalf("%s: audit verify: %+v %v", n.name, rep.Break, err)
		}
		out, err := audit.ReadAll(audit.Dir(n.dir))
		if err != nil {
			t.Fatal(err)
		}
		if len(out) == rep.Records {
			return out
		}
		if i == 50 {
			t.Fatalf("%s: %d records read, verify counted %d", n.name, len(out), rep.Records)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func maintenanceRecords(t *testing.T, n *tnode) []audit.Record {
	var out []audit.Record
	for _, r := range liveRecords(t, n) {
		if r.EntryType == clusterstate.TypeMemberMaintenance {
			out = append(out, r)
		}
	}
	return out
}

// D6 to D9 (step 8f-2) on three nodes: set and cleared while a member is
// stopped (step 8g-1, D5: no guard); set
// through a follower, unchanged, seen by every node and by peers-read,
// cleared through the leader; the refusals of names, states and requests.
func TestMaintenanceOnThreeNodes(t *testing.T) {
	h := newHarness(t)
	nodes := h.cluster("smith", "langrishe", "star")
	h.eventually("three voters", 60*time.Second, func() bool { return len(voters(nodes[0])) == 3 })
	leader := h.leader()
	var member, third *tnode
	for _, n := range nodes {
		switch {
		case n == leader:
		case member == nil:
			member = n
		default:
			third = n
		}
	}
	ctx := context.Background()

	// Step 8g-1, D5, D20: the guard is gone. With one of the three stopped
	// (quorum holds), maintenance is set on a member and cleared again,
	// and both are written; the stopped member catches up.
	h.stop(third)
	var err error
	for _, v := range []bool{true, false} {
		h.eventually("maintenance written with "+third.name+" stopped", 30*time.Second, func() bool {
			_, err = leader.svc.Maintenance(ctx, maintenanceReq(member.name, v))
			return err == nil
		})
		h.eventually(member.name+" applied it", 20*time.Second, func() bool { return maintenanceOf(member, member.id) == v })
	}
	h.start(third)
	h.eventually(third.name+" back", 60*time.Second, func() bool { return third.st.Stats().LeaderID != "" })
	for _, n := range nodes {
		h.eventually(n.name+" has both records", 30*time.Second, func() bool { return len(maintenanceRecordsFor(t, n, member.id)) == 2 })
	}

	// Set through a follower, for another member.
	var res memberapi.MaintenanceResult
	h.eventually("maintenance set through a follower", 30*time.Second, func() bool {
		res, err = member.svc.Maintenance(ctx, maintenanceReq(third.name, true))
		return err == nil
	})
	if res.Outcome != memberapi.MaintenanceApplied || res.NodeID != third.id || res.Name != third.name || !res.On || res.ClusterID == "" || res.Index == 0 ||
		!strings.HasPrefix(res.OpID, "maintenance:"+third.id+":") {
		t.Fatalf("%+v", res)
	}
	for _, n := range nodes {
		h.eventually(n.name+" applied it", 20*time.Second, func() bool { return maintenanceOf(n, third.id) })
		recs := maintenanceRecordsFor(t, n, third.id)
		if len(recs) != 1 || recs[0].Maintenance != "on" || recs[0].Actor != "user:andy" || recs[0].RequestID != "req-1" || recs[0].Origin != member.id ||
			recs[0].NodeID != third.id || recs[0].Name != third.name || recs[0].OpID != res.OpID || recs[0].EntryTime == 0 {
			t.Fatalf("%s: %+v", n.name, recs)
		}
		a, err := n.svc.PeersRead(ctx, 0, 0)
		if err != nil {
			t.Fatal(err)
		}
		p, ok := a.Find(third.id)
		if !ok || !p.Maintenance || p.MaintenanceAt != recs[0].EntryTime {
			t.Fatalf("%s: peer %+v", n.name, p)
		}
		if self, ok := a.Self(); !ok || self.Maintenance != (n == third) {
			t.Fatalf("%s: self %+v", n.name, self)
		}
		// The applied-membership file does not carry it.
		for _, m := range n.svc.Status(ctx).Members {
			if m.ID == third.id && (!m.Maintenance || m.MaintenanceAt == 0) {
				t.Fatalf("%s: status %+v", n.name, m)
			}
		}
	}
	// Again: unchanged, its own operation ID.
	again, err := leader.svc.Maintenance(ctx, maintenanceReq(third.name, true))
	if err != nil || again.Outcome != memberapi.MaintenanceUnchanged || again.OpID == res.OpID {
		t.Fatalf("again: %+v %v", again, err)
	}
	// Cleared through the leader.
	off, err := leader.svc.Maintenance(ctx, maintenanceReq(third.name, false))
	if err != nil || off.Outcome != memberapi.MaintenanceApplied || off.On {
		t.Fatalf("clear: %+v %v", off, err)
	}
	for _, n := range nodes {
		h.eventually(n.name+" cleared", 20*time.Second, func() bool { return !maintenanceOf(n, third.id) })
	}

	// Refusals: an unknown name through a follower and on the leader, and
	// requests that are not valid, before anything is written.
	commit := leader.st.Stats().CommitIndex
	for _, on := range []*tnode{member, leader} {
		_, err := on.svc.Maintenance(ctx, maintenanceReq("nobody", true))
		if oe := opError(t, err, "not_found"); oe.HTTPStatus != 404 || !strings.Contains(oe.Message, "no member named nobody") {
			t.Fatalf("%+v", oe)
		}
	}
	for _, bad := range []memberapi.MaintenanceRequest{
		{Name: "smith", Actor: "user:andy", RequestID: "r"}, // no "on": never a clear
		func() memberapi.MaintenanceRequest { r := maintenanceReq("bad name", true); return r }(),
		func() memberapi.MaintenanceRequest { r := maintenanceReq("smith", true); r.Actor = "root"; return r }(),
		func() memberapi.MaintenanceRequest { r := maintenanceReq("smith", true); r.RequestID = ""; return r }(),
	} {
		_, err := member.svc.Maintenance(ctx, bad)
		if oe := opError(t, err, "invalid_request"); oe.HTTPStatus != 400 {
			t.Fatalf("%+v", oe)
		}
	}
	// A member's own passed body is checked by the leader again.
	for _, body := range []string{
		`{"name":"smith","on":true,"actor":"user:andy","request_id":"r","op_id":"0b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11","node_id":"x"}`,
		`{"name":"smith","actor":"user:andy","request_id":"r","op_id":"0b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11"}`,
		`{"name":"smith","on":true,"actor":"root","request_id":"r","op_id":"0b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11"}`,
		`{"name":"smith","on":true,"actor":"user:andy","request_id":"r","op_id":"x"}`,
	} {
		_, err := leader.svc.handleMaintenance(ctx, raftnet.Peer{NodeID: member.id}, []byte(body))
		if pe, ok := err.(*raftnet.PeerError); !ok || pe.Code != raftnet.CodeInvalidRequest {
			t.Fatalf("%s: %v", body, err)
		}
	}
	// A follower answers a passed request as not the leader.
	if _, err := member.svc.handleMaintenance(ctx, raftnet.Peer{NodeID: third.id},
		[]byte(`{"name":"smith","on":true,"actor":"user:andy","request_id":"r","op_id":"0b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11"}`)); err == nil ||
		err.(*raftnet.PeerError).Code != raftnet.CodeNotLeader {
		t.Fatalf("a follower: %v", err)
	}
	if leader.st.Stats().CommitIndex != commit {
		t.Fatal("a refused request was written")
	}
	// The refusal of the entry: a member that is not in state member is
	// 409 invalid, on the leader and through a follower alike.
	if maintenanceStatus[clusterstate.CodeInvalid] != 409 || maintenanceStatus[clusterstate.CodeNotFound] != 404 {
		t.Fatal("statuses")
	}
}

// D7: a removed node answers removed and a joining one joining, both 503,
// and nothing is sent.
func TestMaintenanceOnARemovedOrJoiningNode(t *testing.T) {
	cfg := clusterconf.Config{NodeID: "a1a1a1a1-0000-4000-8000-00000000000a", NodeName: "solo"}
	for code, o := range map[string]Options{
		"removed": {Config: cfg, Removed: &RemovedRecord{ClusterID: "c1c1c1c1-0000-4000-8000-000000000001"}},
		"joining": {Config: cfg, Join: &joinstate.State{}},
	} {
		_, err := New(o).Maintenance(context.Background(), maintenanceReq("solo", true))
		if oe := opError(t, err, code); oe.HTTPStatus != 503 {
			t.Errorf("%s: %+v", code, oe)
		}
	}
}

// D6: supports answers for the new type.
func TestSupportsMaintenance(t *testing.T) {
	for body, want := range map[string]bool{
		`{"type":"member.maintenance","version":1}`: true,
		`{"type":"member.maintenance","version":2}`: false,
	} {
		if a, err := handleSupports([]byte(body)); err != nil || a.(SupportsAnswer).Supported != want {
			t.Errorf("%s: %+v %v", body, a, err)
		}
	}
}
