package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

const cliMoveID = "6f9a1c2e-3b4d-4e5f-8a9b-0c1d2e3f4a5b"

// fakeMoves is skep-api's mover in these tests. Each read of a move under
// way gives the next of script; a read with fail set answers that error
// (the owner changing, skep-api restarting) and clears it.
type fakeMoves struct {
	mu      sync.Mutex
	started []models.MoveRequest
	aborts  []string
	script  []models.MoveView
	reads   int
	fail    []error
	refuse  error
	current models.MoveView
}

func (f *fakeMoves) Start(_ context.Context, kind, id string, req models.MoveRequest) (models.MoveStarted, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuse != nil {
		return models.MoveStarted{}, f.refuse
	}
	f.started = append(f.started, req)
	return models.MoveStarted{MoveID: cliMoveID, GuestID: id, From: "n-a", To: "n-b", WasRunning: true, MediaDropped: []string{}}, nil
}

func (f *fakeMoves) Show(_ context.Context, kind, id string) (models.MoveView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if len(f.fail) > 0 {
		err := f.fail[0]
		f.fail = f.fail[1:]
		return models.MoveView{}, err
	}
	if len(f.script) > 0 {
		f.current = f.script[0]
		f.script = f.script[1:]
	}
	v := f.current
	v.GuestID = id
	return v, nil
}

func (f *fakeMoves) Abort(_ context.Context, kind, id, moveID string) (models.MoveAbortStarted, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aborts = append(f.aborts, moveID)
	return models.MoveAbortStarted{MoveID: moveID, GuestID: id}, nil
}

func (f *fakeMoves) Activating(context.Context, string) bool { return false }

func moving(step string) models.MoveView {
	return models.MoveView{Moving: true, MoveID: cliMoveID, From: "n-a", To: "n-b", Step: step, Message: step + " now"}
}

func ended(result, detail string) models.MoveView {
	return models.MoveView{LastMove: &models.LastMove{MoveID: cliMoveID, From: "n-a", To: "n-b", Result: result, Detail: detail},
		StartFailed: result == "completed" && detail == models.MoveDetailStartFailed}
}

// V10 (D32): skepctl jail move, show and abort through the public API;
// --wait prints each step once, waits through the owner change, and ends
// 0 only for a completed move whose guest started; --discard-snapshots asks
// for the name typed back.
func TestJailMoveCommands(t *testing.T) {
	s := newStack(t)
	movePoll, moveQuiet = time.Millisecond, 2*time.Second
	t.Cleanup(func() { movePoll, moveQuiet = time.Second, 3*time.Minute })
	stateDir := filepath.Join(t.TempDir(), "skepctl")
	login(t, s, stateDir, "andy")
	if _, _, err := skepctl(stateDir, nil, `{"name":"jail1","template_id":"`+fakeTemplateID+`"}`, "jail", "create", "-f", "-"); err != nil {
		t.Fatal(err)
	}

	// Without --wait: the answer of the start.
	out, errOut, err := skepctl(stateDir, nil, "", "jail", "move", "jail1", "--to", "star")
	if err != nil || !strings.Contains(out, "moving jail1 from n-a to n-b: move "+cliMoveID) {
		t.Fatalf("move: %v\n%s%s", err, out, errOut)
	}
	if r := s.moves.started[0]; r.To != "star" || r.DiscardSnapshots {
		t.Fatalf("request %+v", r)
	}

	// --wait: each step once, an error while the owner changes, then the
	// new owner's steps and the end.
	unavailable := &models.Error{Code: models.CodeAgentUnavailable, Message: "the owner changes"}
	s.moves.script = []models.MoveView{moving("marking"), moving("copying"), moving("copying"), moving("stopping"),
		moving("last_copy"), moving("confirming"), moving("changing_owner"),
		{ActivationPending: true, Step: "activating", Message: "activating here"},
		{Moving: true, MoveID: cliMoveID, Step: "starting", Message: "starting"}, ended("completed", "")}
	s.moves.fail = nil
	go func() {
		// The owner change: two failed reads once the owner entry is in.
		for {
			s.moves.mu.Lock()
			if s.moves.current.Step == "changing_owner" {
				s.moves.fail = []error{unavailable, unavailable}
				s.moves.mu.Unlock()
				return
			}
			s.moves.mu.Unlock()
			time.Sleep(time.Millisecond)
		}
	}()
	out, errOut, err = skepctl(stateDir, nil, "", "jail", "move", "jail1", "--to", "star", "--wait")
	if err != nil {
		t.Fatalf("move --wait: %v\n%s%s", err, out, errOut)
	}
	var steps []string
	for _, l := range strings.Split(out, "\n") {
		if name, _, ok := strings.Cut(l, ": "); ok && !strings.Contains(name, " ") {
			steps = append(steps, name)
		}
	}
	want := "marking copying stopping last_copy confirming changing_owner activating starting"
	if strings.Join(steps, " ") != want || !strings.Contains(out, "last move: completed from n-a to n-b") {
		t.Fatalf("steps %q, want %q:\n%s", steps, want, out)
	}

	// --wait ends non-zero for an aborted move and for a start that failed.
	for _, c := range []struct {
		end  models.MoveView
		text string
	}{
		{ended("aborted", "operator"), "the move of jail1 was aborted (operator)"},
		{ended("completed", models.MoveDetailStartFailed), "jail1 moved but did not start"},
	} {
		s.moves.script = []models.MoveView{moving("copying"), c.end}
		if _, _, err := skepctl(stateDir, nil, "", "jail", "move", "jail1", "--to", "star", "--wait"); err == nil || !strings.Contains(err.Error(), c.text) {
			t.Fatalf("move --wait ending %+v: %v", c.end.LastMove, err)
		}
	}

	// --wait --json: one object, the end.
	s.moves.script = []models.MoveView{moving("copying"), ended("completed", "")}
	out, _, err = skepctl(stateDir, nil, "", "jail", "move", "jail1", "--to", "star", "--wait", "--json")
	var v models.MoveView
	if err != nil || json.Unmarshal([]byte(out), &v) != nil || v.LastMove == nil || v.LastMove.Result != "completed" {
		t.Fatalf("--wait --json: %v\n%s", err, out)
	}

	// --wait gives up after errors that last.
	s.moves.script = []models.MoveView{moving("copying")}
	moveQuiet = 20 * time.Millisecond
	go func() {
		time.Sleep(5 * time.Millisecond)
		s.moves.mu.Lock()
		for range 10000 {
			s.moves.fail = append(s.moves.fail, unavailable)
		}
		s.moves.mu.Unlock()
	}()
	if _, _, err := skepctl(stateDir, nil, "", "jail", "move", "jail1", "--to", "star", "--wait"); err == nil || !strings.Contains(err.Error(), "agent_unavailable") {
		t.Fatalf("--wait through lasting errors: %v", err)
	}
	s.moves.mu.Lock()
	s.moves.fail = nil
	s.moves.mu.Unlock()
	moveQuiet = 2 * time.Second

	// show and abort.
	s.moves.script = []models.MoveView{moving("copying")}
	out, _, err = skepctl(stateDir, nil, "", "jail", "move", "show", "jail1")
	if err != nil || !strings.Contains(out, "jail1 is moving from n-a to n-b") || !strings.Contains(out, "step: copying") {
		t.Fatalf("show: %v\n%s", err, out)
	}
	s.moves.script = []models.MoveView{moving("copying")}
	out, _, err = skepctl(stateDir, nil, "", "jail", "move", "abort", "jail1")
	if err != nil || len(s.moves.aborts) != 1 || s.moves.aborts[0] != cliMoveID || !strings.Contains(out, "aborts") {
		t.Fatalf("abort: %v %v\n%s", err, s.moves.aborts, out)
	}
	s.moves.script = []models.MoveView{{}}
	if _, _, err := skepctl(stateDir, nil, "", "jail", "move", "abort", "jail1"); err == nil || !strings.Contains(err.Error(), "not moving") || len(s.moves.aborts) != 1 {
		t.Fatalf("abort without a move: %v", err)
	}

	// --discard-snapshots: the names, then the name typed back.
	s.jails.mu.Lock()
	s.jails.snaps = []models.Snapshot{{Name: "before-upgrade"}, {Name: "weekly"}}
	s.jails.mu.Unlock()
	n := len(s.moves.started)
	term := &terminal{lines: []string{"jail2"}}
	out, _, err = skepctl(stateDir, term, "", "jail", "move", "jail1", "--to", "star", "--discard-snapshots")
	if err == nil || !strings.Contains(err.Error(), "nothing was sent") || len(s.moves.started) != n {
		t.Fatalf("a wrong name: %v", err)
	}
	if !strings.Contains(out, "before-upgrade") || !strings.Contains(out, "weekly") || len(term.prompts) != 1 {
		t.Fatalf("the snapshots were not listed:\n%s %q", out, term.prompts)
	}
	if _, _, err := skepctl(stateDir, nil, "", "jail", "move", "jail1", "--to", "star", "--discard-snapshots"); err == nil || len(s.moves.started) != n {
		t.Fatalf("no terminal: %v", err)
	}
	term = &terminal{lines: []string{"jail1"}}
	if _, _, err := skepctl(stateDir, term, "", "jail", "move", "jail1", "--to", "star", "--discard-snapshots"); err != nil || !s.moves.started[n].DiscardSnapshots {
		t.Fatalf("the name typed back: %v", err)
	}
	term = &terminal{}
	if _, _, err := skepctl(stateDir, term, "", "jail", "move", "jail1", "--to", "star", "--discard-snapshots", "--yes"); err != nil || len(term.prompts) != 0 {
		t.Fatalf("--yes: %v %q", err, term.prompts)
	}

	// Refusals print the code; usage errors send nothing.
	s.moves.refuse = models.MoveRefused(models.ReasonNotTarget, "a guest moves only to its replication target", nil)
	if _, _, err := skepctl(stateDir, nil, "", "jail", "move", "jail1", "--to", "smith"); err == nil || !strings.Contains(err.Error(), models.CodeMoveRefused) {
		t.Fatalf("refused: %v", err)
	}
	s.moves.refuse = nil
	n = len(s.moves.started)
	for _, args := range [][]string{
		{"jail", "move", "jail1"},
		{"jail", "move", "jail1", "--to", "star", "--yes"},
		{"jail", "move"},
	} {
		if _, _, err := skepctl(stateDir, nil, "", args...); err == nil || len(s.moves.started) != n {
			t.Fatalf("%q: %v", args, err)
		}
	}
	// A viewer reads a move and may not start one.
	login(t, s, stateDir, "vera")
	s.moves.script = []models.MoveView{{}}
	if _, _, err := skepctl(stateDir, nil, "", "jail", "move", "show", "jail1"); err != nil {
		t.Fatalf("viewer show: %v", err)
	}
	if _, _, err := skepctl(stateDir, nil, "", "jail", "move", "jail1", "--to", "star"); err == nil || !strings.Contains(err.Error(), "forbidden") || len(s.moves.started) != n {
		t.Fatalf("viewer move: %v", err)
	}
}
