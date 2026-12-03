package service

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/audit"
	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/joinstate"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
)

// listing is every path in dir with its mode, size and, for a file, its
// modification time.
func listing(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, strings.Join([]string{p, info.Mode().String(), info.ModTime().String(), fmt.Sprint(info.Size())}, " "))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// D11, D24: a follower's copy and the leader's at the same index restore
// to equal states; the copy holds every user's hash and no private key;
// the event is in the cluster audit; state/ is as it was.
func TestBackupOnAThreeNodeCluster(t *testing.T) {
	h := newHarness(t)
	h.cluster("smith", "langrishe", "star")
	ctx := context.Background()
	l, f := h.leader(), follower(h)
	for i, name := range []string{"andy", "bob"} {
		if _, err := f.svc.UsersWrite(ctx, createReq("op-b"+name, []string{userID1, userID2}[i], name, "admin")); err != nil {
			t.Fatal(err)
		}
	}
	// The joins' own writes (removed standalone states, snapshots) are
	// over once every node shows the same index for a second.
	last, since := uint64(0), time.Now()
	h.eventually("every node has applied the same index for a second", 30*time.Second, func() bool {
		i, _ := l.svc.machine.AppliedIndex()
		for _, n := range h.running() {
			if j, _ := n.svc.machine.AppliedIndex(); j != i {
				since = time.Now()
				return false
			}
		}
		if i != last {
			last, since = i, time.Now()
		}
		return time.Since(since) > time.Second
	})
	docs := map[*tnode]clusterbackup.Document{}
	for _, n := range []*tnode{l, f} {
		before := listing(t, n.state())
		d, err := n.svc.Backup(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if after := listing(t, n.state()); !reflect.DeepEqual(before, after) {
			t.Errorf("%s: state/ changed:\n%s\n%s", n.name, strings.Join(before, "\n"), strings.Join(after, "\n"))
		}
		if d.NodeID != n.id || d.NodeName != n.name || d.ClusterID != n.svc.machine.View().ClusterID {
			t.Errorf("%+v", d)
		}
		docs[n] = d
	}
	if docs[l].AppliedIndex != docs[f].AppliedIndex {
		t.Fatalf("leader at %d, follower at %d", docs[l].AppliedIndex, docs[f].AppliedIndex)
	}
	var restored []*clusterstate.Machine
	for n, d := range docs {
		b, err := json.Marshal(d)
		if err != nil {
			t.Fatal(err)
		}
		_, m, err := clusterbackup.Parse(b)
		if err != nil {
			t.Fatal(err)
		}
		restored = append(restored, m)
		if u := m.Users().Users; len(u) != 2 || u[0].PasswordHash != testHash || u[1].PasswordHash != testHash || len(m.View().Members) != 3 {
			t.Errorf("users %d, members %d", len(u), len(m.View().Members))
		}
		// No private key of any node, in any encoding.
		for _, k := range h.nodes {
			keyPEM, err := os.ReadFile(filepath.Join(k.dir, nodekey.KeyFile))
			if err != nil {
				t.Fatal(err)
			}
			block, _ := pem.Decode(keyPEM)
			if block == nil || !strings.Contains(block.Type, "PRIVATE KEY") {
				t.Fatal("node.key is not what this test looks for")
			}
			der := block.Bytes
			for what, hay := range map[string][]byte{"document": b, "state": d.State} {
				for enc, needle := range map[string][]byte{"DER": der, "base64": []byte(base64.StdEncoding.EncodeToString(der)), "PEM": []byte("PRIVATE KEY")} {
					if bytes.Contains(hay, needle) {
						t.Errorf("%s's copy: the %s holds %s of %s's key", n.name, what, enc, k.name)
					}
				}
			}
		}
		recs, err := audit.ReadAll(audit.Dir(n.dir))
		if err != nil {
			t.Fatal(err)
		}
		var taken []audit.Record
		for _, r := range recs {
			if r.Kind == clusterbackup.EventTaken {
				taken = append(taken, r)
			}
		}
		if len(taken) != 1 || !reflect.DeepEqual(taken[0].Details, d.EventDetails()) {
			t.Errorf("%s: audit %+v", n.name, taken)
		}
		if rep, err := audit.Verify(audit.Dir(n.dir)); err != nil || rep.Break != nil {
			t.Errorf("%s: %+v %v", n.name, rep.Break, err)
		}
	}
	a, b := restored[0], restored[1]
	if !reflect.DeepEqual(a.View(), b.View()) || !reflect.DeepEqual(a.Users(), b.Users()) || !reflect.DeepEqual(a.Guests(), b.Guests()) {
		t.Errorf("the copies differ:\n%+v\n%+v", a.View(), b.View())
	}
}

// D11: the refusals.
func TestBackupRefusals(t *testing.T) {
	h := newHarness(t)
	n := h.node("smith")
	ctx := context.Background()
	want := func(s *Service, code, text string) {
		t.Helper()
		_, err := s.Backup(ctx)
		var oe *localapi.OpError
		if !errors.As(err, &oe) || oe.HTTPStatus != http.StatusConflict || oe.Code != code || !strings.Contains(oe.Message, text) {
			t.Errorf("%s: %v", code, err)
		}
	}
	want(New(Options{Config: n.cfg, Key: n.key, DataDir: n.dir, Removed: &RemovedRecord{ClusterID: "c"}}), "removed", "removed")
	want(New(Options{Config: n.cfg, Key: n.key, DataDir: n.dir, Join: &joinstate.State{}}), "joining", "joining")
	m := clusterstate.New()
	m.Apply(9, []byte(`{"type":"test.future","version":1,"op_id":"o","actor":"system","origin":"`+n.id+`","data":{}}`))
	want(New(Options{Config: n.cfg, Key: n.key, DataDir: n.dir, Machine: m}), "stalled", "its state machine is stopped at index 9")

	// A machine that has applied nothing: no copy and no event.
	alog, err := audit.Open(n.dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := New(Options{Config: n.cfg, Key: n.key, DataDir: n.dir, Audit: alog}).Backup(ctx); err == nil || !strings.Contains(err.Error(), "applied nothing") || !alog.Empty() {
		t.Errorf("an empty machine: %v", err)
	}
	// A failed audit write blocks nothing.
	alog.Close()
	h.start(n)
	// Leading is not enough: the backup reads the machine, which applies
	// the cluster's first entry only after the election.
	h.eventually("smith leads and has applied its first entry", 20*time.Second, func() bool {
		return n.st.IsLeader() && n.svc.machine.View().ClusterID != ""
	})
	s := New(Options{Config: n.cfg, Key: n.key, DataDir: n.dir, Machine: n.svc.machine, Audit: alog})
	if d, err := s.Backup(ctx); err != nil || d.ClusterID == "" {
		t.Errorf("a failed audit write refused the backup: %v", err)
	}
}

// Found on the lab: a backup asked for right after the start, before the
// stored log is replayed, waits for it instead of copying an empty state,
// or the state of an old Raft snapshot.
func TestBackupRightAfterAStart(t *testing.T) {
	h := newHarness(t)
	h.cluster("smith", "langrishe")
	ctx := context.Background()
	for _, withSnapshot := range []bool{false, true} {
		x := follower(h)
		if withSnapshot { // entries after the snapshot are replayed later
			if err := x.st.Snapshot(); err != nil {
				t.Fatal(err)
			}
			if _, err := h.leader().svc.UsersWrite(ctx, createReq("op-after", userID1, "andy", "admin")); err != nil {
				t.Fatal(err)
			}
			h.eventually("the user is on the follower", 10*time.Second, func() bool { return len(x.svc.machine.Users().Users) == 1 })
		}
		want, _ := x.svc.machine.AppliedIndex()
		h.stop(x)
		h.start(x)
		d, err := x.svc.Backup(ctx)
		if err != nil || d.AppliedIndex < want || d.ClusterID == "" {
			t.Fatalf("with a snapshot %v: index %d, want %d: %v", withSnapshot, d.AppliedIndex, want, err)
		}
	}
	// Without quorum it ends, with what the machine has.
	x := follower(h)
	h.stop(h.leader())
	s := time.Now()
	x.svc.waitApplied(ctx, 200*time.Millisecond)
	if took := time.Since(s); took > 2*time.Second {
		t.Fatalf("waited %s", took)
	}
	if d, err := x.svc.Backup(ctx); err != nil || d.ClusterID == "" {
		t.Fatalf("without quorum: %v", err)
	}
	// A member that starts without quorum has nothing to copy.
	h.stop(x)
	h.start(x)
	cctx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if d, err := x.svc.Backup(cctx); d.ClusterID != "" && d.AppliedIndex == 0 || err == nil && d.ClusterID == "" {
		t.Fatalf("started without quorum: %+v %v", d, err)
	}
}
