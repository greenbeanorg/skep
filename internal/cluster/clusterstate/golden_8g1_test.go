package clusterstate_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/cluster/audit"
	cs "github.com/greenbeanorg/skep/internal/cluster/clusterstate"
)

// sessionSteps are the entries testdata/main-c6032aa/golden_gen_test.go.txt
// wrote with main's code, built here with this build's constructors.
func sessionSteps() []struct {
	typ, op string
	data    any
} {
	const (
		cid  = "c1c1c1c1-0000-4000-8000-000000000001"
		a    = "a1a1a1a1-0000-4000-8000-00000000000a"
		b    = "b1b1b1b1-0000-4000-8000-00000000000b"
		g1   = "11111111-0000-4000-8000-000000000001"
		u1   = "00000000-0000-4000-8000-00000000a001"
		hash = "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaDE"
	)
	pin := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	return []struct {
		typ, op string
		data    any
	}{
		{cs.TypeClusterInit, "init", cs.ClusterInit{ClusterID: cid, Member: cs.Member{ID: a, Name: "smith", Address: "10.0.0.1:8444", Pin: pin("a"), State: cs.StateMember}}},
		{cs.TypePendingCreate, "p-b", cs.PendingCreate{NodeID: b, Name: "langrishe", Address: "10.0.0.2:8444", Pin: pin("b"), ExpiresAt: 2000}},
		{cs.TypeMemberJoin, "join:b", cs.MemberJoin{NodeID: b, Pin: pin("b"), At: 1000}},
		{cs.TypeMemberPromoted, "promote:b", cs.MemberPromoted{NodeID: b}},
		{cs.TypeUserCreate, "u-1", cs.UserCreate{ID: u1, Username: "andy", PasswordHash: hash, RoleID: cs.RoleAdmin, At: 1001}},
		{cs.TypeGuestReserve, "g-r1", cs.GuestReserve{Kind: "container", Name: "web1", Key: "k1", Owner: b, At: 1002}},
		{cs.TypeGuestAdd, "g-a1", cs.GuestAdd{ID: g1, Kind: "container", Name: "web1", Owner: b, At: 1003}},
		{cs.TypeMemberMaintenance, "maintenance:b:1", cs.MemberMaintenance{NodeID: b, On: true, At: 1004}},
		{cs.TypeMemberMaintenance, "maintenance:b:2", cs.MemberMaintenance{NodeID: b, On: false, At: 1005}},
		{cs.TypeMemberAPIKey, "apikey:a:1", cs.MemberAPIKey{NodeID: a, APIPin: pin("e"), At: 1006}},
	}
}

// V4, D21 (step 8g-1): a short session main wrote (testdata/main-c6032aa)
// applies with this build to main's state bytes (the same snapshot format)
// and main's audit records; this build, at level 1, allows every entry of
// it (MayWrite) and its constructors write the same log bytes.
func TestMainSessionAppliesAsBefore(t *testing.T) {
	const gdir = "testdata/main-c6032aa"
	logBytes, err := os.ReadFile(filepath.Join(gdir, "log.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	wantState, _ := os.ReadFile(filepath.Join(gdir, "state.json"))
	dir := t.TempDir()
	l, err := audit.Open(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	m := cs.New()
	m.SetAuditWriter(l)
	steps := sessionSteps()
	var mine bytes.Buffer
	lines := bytes.Split(bytes.TrimSpace(logBytes), []byte("\n"))
	if len(lines) != len(steps) {
		t.Fatalf("%d lines, %d steps", len(lines), len(steps))
	}
	for i, line := range lines {
		var rec struct {
			Index uint64          `json:"index"`
			Entry json.RawMessage `json:"entry"`
		}
		if err := json.Unmarshal(line, &rec); err != nil {
			t.Fatal(err)
		}
		e, err := cs.NewEntry(steps[i].typ, steps[i].op, "root", "a1a1a1a1-0000-4000-8000-00000000000a", steps[i].data)
		if err != nil {
			t.Fatal(err)
		}
		if !m.MayWrite(e.Type, e.Version) {
			t.Fatalf("%s is not allowed at level %d", e.Type, m.View().FeatureLevel)
		}
		if r := m.Apply(rec.Index, rec.Entry); r.Err != nil {
			t.Fatalf("%s: %v", steps[i].op, r.Err)
		}
		rec.Entry, _ = e.Encode()
		b, _ := json.Marshal(rec)
		mine.Write(append(b, '\n'))
	}
	if !bytes.Equal(mine.Bytes(), logBytes) {
		t.Fatalf("this build writes another log:\n%s", mine.String())
	}
	if got, err := m.Snapshot(); err != nil || !bytes.Equal(got, wantState) {
		t.Fatalf("state differs from main's: %v\n%s\n%s", err, got, wantState)
	}
	if m.View().FeatureLevel != 1 {
		t.Fatalf("level %d", m.View().FeatureLevel)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	src, _ := os.ReadFile(filepath.Join(gdir, audit.SegmentName(1)))
	if err := os.MkdirAll(audit.Dir(root), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(audit.Dir(root), audit.SegmentName(1)), src, 0o600); err != nil {
		t.Fatal(err)
	}
	if rep, err := audit.Verify(audit.Dir(root)); err != nil || rep.Break != nil || rep.Records != 10 {
		t.Fatalf("main's segment: %+v %v", rep, err)
	}
	mainRecs, err := audit.ReadAll(audit.Dir(root))
	if err != nil {
		t.Fatal(err)
	}
	ourRecs, err := audit.ReadAll(audit.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if a, b := normalized(t, ourRecs), normalized(t, mainRecs); !bytes.Equal(a, b) {
		t.Fatalf("the audit records differ from main's:\n%s\n%s", a, b)
	}
}

// D14 (step 8g-1): main's segment still verifies, and a cluster.feature_level
// record appended to it verifies with its feature_level field, a number.
func TestMainAuditTakesAFeatureLevel(t *testing.T) {
	dir := goldenAuditDir(t)
	l, err := audit.Open(filepath.Dir(dir), goldenNow)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.AuditEntry(cs.AuditEntry{Epoch: 1, Index: 19, Type: cs.TypeClusterFeatureLevel, Version: 1, OpID: "featurelevel:2:x",
		Actor: "root", Origin: "a", Outcome: audit.OutcomeApplied, FeatureLevel: 2, At: 5}); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if rep, err := audit.Verify(dir); err != nil || rep.Break != nil || rep.Records != 19 {
		t.Fatalf("%+v %v", rep, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, audit.SegmentName(1)))
	src, _ := os.ReadFile(filepath.Join(goldenDir, audit.SegmentName(1)))
	if !bytes.Contains(b, []byte(`"feature_level":2,`)) || !bytes.HasPrefix(b, src) || bytes.Contains(src, []byte("feature_level")) {
		t.Fatalf("%s", b)
	}
}
