package service

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/ids"
)

// D1 of the 2026-12-03 sweep: this node's own member.key_add applies just
// after the rotation step read the state machine. With two reads (View,
// then OpIndex) the step saw no next pin but the add applied, ended the
// rotation as aborted and deleted node.key.next while the member entry
// pinned it. With one read the step sees neither and the rotation goes on.
func TestRotationStepReadsOneView(t *testing.T) {
	h := newHarness(t)
	defer h.stopAll()
	h.cluster("solo")
	n := h.nodes[0]
	// A rotation recorded (steps 1 and 2) whose add was not asked yet; the
	// step loop does not ask it (nextRotate is far away): the hook does.
	r := recordedRotation(t, n)
	opID, newPin := r.OpID, r.NewPin
	var once sync.Once
	fired := make(chan error, 1)
	n.svc.mu.Lock()
	n.svc.nextRotate = time.Now().Add(time.Hour)
	n.svc.afterRotateView = func() {
		once.Do(func() {
			_, err := n.svc.keyAddAsLeader(n.svc.selfPeer(), keyAddRequest{OpID: opID, NextPin: newPin, Actor: "root"})
			fired <- err
		})
	}
	n.svc.mu.Unlock()
	n.svc.setRotation(&r)

	select {
	case err := <-fired:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the rotation step did not run")
	}
	// The step that ran the hook has decided by the time the next one runs.
	h.eventually("a later rotation step", 10*time.Second, func() bool {
		_, next := pinOn(n, n)
		return next == newPin || n.key.Pin() == newPin
	})
	time.Sleep(1500 * time.Millisecond)
	if _, next := pinOn(n, n); next == newPin && n.svc.rotationState() == nil && !fileExists(n.dir, nodekey.NextKeyFile) {
		t.Fatal("the rotation ended as aborted while the member entry pins the new key as next: node.key.next is gone")
	}
	h.rotated(n, newPin, 20*time.Second)
	if n.key.Pin() != newPin {
		t.Fatalf("node key %s, want %s", n.key.Pin(), newPin)
	}
}

// recordedRotation writes steps 1 and 2 of a rotation of n (next key and
// rotate.json in phase rotating) without handing it to the service.
func recordedRotation(t *testing.T, n *tnode) RotateState {
	t.Helper()
	newPin, err := nodekey.CreateNext(n.dir)
	if err != nil {
		t.Fatal(err)
	}
	opID, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	r := RotateState{OldPin: n.key.Pin(), NewPin: newPin, OpID: opID, Started: time.Now().UTC().Format(time.RFC3339), Phase: PhaseRotating}
	if err := writeRotate(n.dir, r); err != nil {
		t.Fatal(err)
	}
	return r
}

// D2 and D4 of the 2026-12-03 sweep: a rotation the member entry ended
// keeping the old pin while rotate.json says rotating (no abort was asked)
// keeps both files and says so in health; and node.key.next is never
// deleted while the applied member entry pins it.
func TestRotationEndedOnlyByItsOwnAbort(t *testing.T) {
	h := newHarness(t)
	defer h.stopAll()
	h.cluster("solo")
	n := h.nodes[0]
	r := recordedRotation(t, n)
	n.svc.mu.Lock()
	n.svc.nextRotate = time.Now().Add(time.Hour)
	n.svc.mu.Unlock()
	req := keyAddRequest{OpID: r.OpID, NextPin: r.NewPin, Actor: "root"}
	if _, err := n.svc.keyAddAsLeader(n.svc.selfPeer(), req); err != nil {
		t.Fatal(err)
	}
	// D4: the entry pins the next key; an abort's ending keeps it.
	n.svc.rotationEnded(r, "aborted")
	if !fileExists(n.dir, nodekey.NextKeyFile) || !fileExists(n.dir, layout.RotateFile) {
		t.Fatal("node.key.next or rotate.json deleted while the member entry pins the next key")
	}
	if _, err := n.svc.keyAbortAsLeader(n.svc.selfPeer(), keyAbortRequest(req)); err != nil {
		t.Fatal(err)
	}
	n.svc.setRotation(&r)
	h.eventually("the health check names the state", 10*time.Second, func() bool {
		return strings.Contains(healthCheck(n, "key_rotation"), "rotate.json is in phase rotating, not aborting")
	})
	if !fileExists(n.dir, nodekey.NextKeyFile) || !fileExists(n.dir, layout.RotateFile) || n.svc.rotationState() == nil {
		t.Fatal("a rotation in phase rotating was ended as aborted")
	}
}
