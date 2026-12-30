package clusterstate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

const levelTwoGolden = "testdata/main-d492fdc"

// levelTwoSession is a log with every entry type feature level 2 had before
// guest.ha: settings, a completed move and an aborted one, a job, replicas,
// a target's change and removal, and refusals.
func levelTwoSession(t *testing.T) [][]byte {
	return [][]byte{
		promotedEntry(t, "prc", nodeC),
		replication(t, "r1", nodeA, guest1, nodeB, 300),
		replicaReady(t, "rr1", nodeB, guest1, true, "skep-repl-1"),
		backupJob(t, "b1", nodeA, guest1, true, 3),
		replication(t, "r2", nodeB, guest1, nodeC, 300), // refused
		moving(t, "s1", nodeA, guest1, move1, nodeB, true),
		replication(t, "r3", nodeA, guest1, "", 0), // refused: moving
		ownerEntry(t, "o1", nodeA, guest1, nodeA, nodeB, move1, "skep-repl-2"),
		activated(t, "a1", nodeB, guest1, move1),
		movingEnded(t, "e1", nodeB, guest1, move1, MoveCompleted, ""),
		replicaReady(t, "rr2", nodeA, guest1, true, "skep-repl-2"),
		moving(t, "s2", nodeB, guest1, move2, nodeA, false),
		movingEnded(t, "e2", nodeB, guest1, move2, MoveAborted, "busy"),
		replication(t, "r4", nodeB, guest1, nodeC, 600),
		replicaReady(t, "rr3", nodeC, guest1, true, "skep-repl-3", "bridge7"),
		replication(t, "r5", nodeB, guest2, nodeC, 60),
		replication(t, "r6", nodeB, guest1, "", 0),
		removingEntry(t, "rmc", nodeC),
		removedEntry(t, "rdc", nodeC),
		backupJob(t, "b2", nodeB, guest1, false, 0),
	}
}

// V3 (D3 changes guest.replication's rule in place): a log with every level
// 2 entry of the build before guest.ha gives, entry by entry, the outcome
// and at the end, byte for byte, the snapshot that build gave.
func TestLevelTwoLogAppliesAsBefore(t *testing.T) {
	m, _ := levelTwoCluster(t)
	var got bytes.Buffer
	seen := map[string]bool{}
	for i, raw := range levelTwoSession(t) {
		var e struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal(raw, &e)
		seen[e.Type] = true
		r := m.Apply(uint64(20+i), raw)
		fmt.Fprintf(&got, "%d %s unchanged=%v %s\n", 20+i, e.Type, r.Unchanged, RefusalCode(r.Err))
	}
	got.Write(mustSnapshot(t, m))
	file := filepath.Join(levelTwoGolden, "outcomes-and-state.txt")
	if out := os.Getenv("SKEP_GOLDEN_OUT"); out != "" {
		if err := os.WriteFile(out, got.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Bytes(), want) {
		t.Fatalf("differs from the build before:\n%s\n%s", got.Bytes(), want)
	}
	for typ := range Levels[1] {
		if _, one := Levels[0][typ]; !one && typ != TypeGuestHA && !seen[typ] {
			t.Errorf("the log has no %s", typ)
		}
	}
}
