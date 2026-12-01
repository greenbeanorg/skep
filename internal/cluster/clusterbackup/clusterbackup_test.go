package clusterbackup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
)

const (
	node    = "0b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11"
	cluster = "1b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11"
)

func machine(t *testing.T) *clusterstate.Machine {
	t.Helper()
	m := clusterstate.New()
	e, err := clusterstate.NewEntry(clusterstate.TypeClusterInit, "init-1", clusterstate.ActorSystem, node,
		clusterstate.ClusterInit{ClusterID: cluster, Member: clusterstate.Member{ID: node, Name: "smith", Pin: "sha256:" + strings.Repeat("a", 64), State: clusterstate.StateMember}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(e)
	if r := m.Apply(7, raw); r.Err != nil {
		t.Fatal(r.Err)
	}
	return m
}

func TestNewAndParse(t *testing.T) {
	m := machine(t)
	d, err := New(m, node, "smith", time.Date(2026, 12, 1, 7, 0, 0, 0, time.FixedZone("x", -5*3600)))
	if err != nil || d.ClusterID != cluster || d.AppliedIndex != 7 || d.TakenAt != "2026-12-01T12:00:00Z" || d.Format != 1 || d.StateFormat == 0 {
		t.Fatalf("%+v %v", d, err)
	}
	b, _ := json.Marshal(d)
	got, m2, err := Parse(b)
	if err != nil || !reflect.DeepEqual(got, d) || !reflect.DeepEqual(m.View(), m2.View()) {
		t.Fatalf("%+v %v", got, err)
	}
	if det := d.EventDetails(); det["applied_index"] != "7" || det["state_sha256"] != d.StateSHA256 || len(det) != 2 {
		t.Fatalf("%v", det)
	}
}

func TestParseRefuses(t *testing.T) {
	good, err := New(machine(t), node, "smith", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	restate := func(d *Document, state string) {
		d.State = []byte(state)
		sum := sha256.Sum256(d.State)
		d.StateSHA256 = hex.EncodeToString(sum[:])
	}
	for name, f := range map[string]func(*Document){
		"format":        func(d *Document) { d.Format = 2 },
		"cluster id":    func(d *Document) { d.ClusterID = "x" },
		"another id":    func(d *Document) { d.ClusterID = node },
		"node id":       func(d *Document) { d.NodeID = "../x" },
		"node name":     func(d *Document) { d.NodeName = "a\x1bb" },
		"build":         func(d *Document) { d.Build = "a b" },
		"time":          func(d *Document) { d.TakenAt = "2026-12-01T12:00:00+01:00" },
		"index":         func(d *Document) { d.AppliedIndex++ },
		"state format":  func(d *Document) { d.StateFormat++ },
		"sum":           func(d *Document) { d.StateSHA256 = strings.Repeat("0", 64) },
		"state":         func(d *Document) { d.State[0] ^= 1 },
		"no state":      func(d *Document) { restate(d, "") },
		"not a state":   func(d *Document) { restate(d, `{"format":7,"x":1}`) },
		"future format": func(d *Document) { restate(d, `{"format":99}`) },
	} {
		d := good
		d.State = append([]byte(nil), good.State...)
		f(&d)
		b, _ := json.Marshal(d)
		if _, _, err := Parse(b); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	b, _ := json.Marshal(good)
	for name, raw := range map[string]string{"empty": "", "extra field": strings.Replace(string(b), `{"format"`, `{"x":1,"format"`, 1),
		"trailing": string(b) + "{}", "not base64": strings.Replace(string(b), `"state":"`, `"state":"*`, 1), "cut": string(b[:len(b)-5])} {
		if _, _, err := Parse([]byte(raw)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestLimitAndStalled(t *testing.T) {
	m := machine(t)
	snap, _ := m.Snapshot()
	var large *TooLargeError
	if _, err := fromState(snap, node, "smith", time.Now(), len(snap)-1); !errors.As(err, &large) || large.Size != len(snap) {
		t.Fatalf("%v", err)
	}
	if _, err := fromState(snap, node, "smith", time.Now(), len(snap)); err != nil {
		t.Fatal(err)
	}
	m.Apply(8, []byte(`{"type":"test.future","version":1,"op_id":"o","actor":"system","origin":"`+node+`","data":{}}`))
	if _, err := New(m, node, "smith", time.Now()); !errors.Is(err, clusterstate.ErrSnapshotWhileStalled) {
		t.Fatalf("%v", err)
	}
}
