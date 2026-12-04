package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/cluster/clusterconf"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/cluster/service"
	"github.com/greenbeanorg/skep/internal/sysaccount"
)

// rotated is a fake skep-api: "rotate" prints the two pins, "status" what
// the test says.
func rotated(status ...string) func(string) ([]string, error) {
	return func(action string) ([]string, error) {
		if action == "rotate" {
			return []string{"old_pin " + kOld, "new_pin " + kNew}, nil
		}
		return status, nil
	}
}

// D20: "key rotate --api": its refusals change nothing (skep-api is not
// run), exit 0 only when the membership and the key file agree, exit 3
// when the wait ends first, exit 1 for skep-api's own refusal.
func TestKeyRotateAPI(t *testing.T) {
	w := newWorld(t)
	member := func(apiPin, state string) localapi.Status {
		return localapi.Status{NodeID: "n1", ListenAddress: "10.0.0.1:8444",
			Members: []clusterstate.Member{{ID: "n2", APIPin: kNew, State: "member"}, {ID: "n1", APIPin: apiPin, State: state}}}
	}
	k := &keyService{status: member(kNew, "member")}
	sock := k.start(t)
	set := func(st localapi.Status) {
		k.mu.Lock()
		k.status = st
		k.mu.Unlock()
	}
	rotate := func(euid int, extra ...string) (string, error) {
		w.out.Reset()
		w.nodeKeyCalls = nil
		err := run(context.Background(), append([]string{"key", "rotate", "--api", "-socket", sock, "-data-dir", w.dataDir}, extra...), w.env(euid))
		return w.out.String(), err
	}
	w.onNodeKey = rotated("key "+kNew, "next none")
	out, err := rotate(0)
	if err != nil || !strings.Contains(out, kOld) || !strings.Contains(out, kNew) || !strings.Contains(out, "Done:") {
		t.Fatalf("%v\n%s", err, out)
	}
	if strings.Join(w.nodeKeyCalls, ",") != "rotate,status" {
		t.Fatalf("ran %v", w.nodeKeyCalls)
	}
	// Refusals: nothing is run.
	joining, removed, none := member(kOld, "member"), member(kOld, "member"), member(kOld, "member")
	joining.Join, removed.Removed, none.ListenAddress = &localapi.JoinStatus{}, &localapi.RemovedStatus{}, ""
	absent := member(kOld, "member")
	absent.Members = absent.Members[:1]
	for name, st := range map[string]localapi.Status{"is joining": joining, "was removed": removed, "no listen address": none,
		"not in state member": member(kOld, "removing"), "entry in the membership": absent} {
		set(st)
		if _, err := rotate(0); err == nil || !strings.Contains(err.Error(), "refused") || !strings.Contains(err.Error(), name) || w.nodeKeyCalls != nil {
			t.Errorf("%s: %v, ran %v", name, err, w.nodeKeyCalls)
		}
	}
	set(member(kOld, "member"))
	if _, err := rotate(0, "--abort"); err == nil || !strings.Contains(err.Error(), "an API key replacement has no abort") || w.nodeKeyCalls != nil {
		t.Errorf("--abort: %v", err)
	}
	if _, err := rotate(1000); err == nil || !strings.Contains(err.Error(), "must be run as root") || w.nodeKeyCalls != nil {
		t.Errorf("as a user: %v", err)
	}
	if err := run(context.Background(), []string{"key", "rotate", "--api", "-socket", sock + "x", "-data-dir", w.dataDir}, w.env(0)); err == nil || w.nodeKeyCalls != nil {
		t.Errorf("no service: %v", err)
	}
	// The wait ends first: the pin not registered; registered but not yet
	// the key in use; the next key still there; status fails.
	var ec *exitCodeError
	for name, c := range map[string]struct {
		st  localapi.Status
		run func(string) ([]string, error)
	}{
		"not registered": {member(kOld, "member"), rotated("key "+kOld, "next "+kNew)},
		"not switched":   {member(kNew, "member"), rotated("key "+kOld, "next "+kNew)},
		"a next key":     {member(kNew, "member"), rotated("key "+kNew, "next "+kOld)},
		"status fails": {member(kNew, "member"), func(a string) ([]string, error) {
			if a == "rotate" {
				return rotated()(a)
			}
			return nil, errors.New("x")
		}},
	} {
		set(c.st)
		w.onNodeKey = c.run
		out, err := rotate(0, "-wait", "10ms")
		if !errors.As(err, &ec) || ec.code != 3 || !strings.Contains(out, "It waits for quorum") || !strings.Contains(out, "It finishes by itself") || !strings.Contains(out, "node_forwarding") {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
	// skep-api refuses: exit 1, its words cleaned; no pins: nothing of its
	// output is used.
	w.onNodeKey = func(string) ([]string, error) {
		return nil, errors.New("a replacement is already waiting\x1b[2J")
	}
	if _, err := rotate(0); err == nil || errors.As(err, &ec) && ec.code == 3 || !strings.Contains(err.Error(), "already waiting") || strings.Contains(err.Error(), "\x1b") {
		t.Errorf("refused by skep-api: %v", err)
	}
	w.onNodeKey = func(string) ([]string, error) { return []string{"old_pin " + kOld, "new_pin sha256:evil\x1b"}, nil }
	if out, err := rotate(0); err == nil || strings.Contains(out, "evil") {
		t.Errorf("not a pin: %v %s", err, out)
	}
	// Root-owned files are looked for at the end.
	if err := os.MkdirAll(w.dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.dataDir, "x"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	w.onNodeKey = rotated("key "+kNew, "next none")
	set(member(kNew, "member"))
	e := w.env(0)
	e.owner = func(os.FileInfo) (uint32, bool) { return 0, true }
	if err := run(context.Background(), []string{"key", "rotate", "--api", "-socket", sock, "-data-dir", w.dataDir}, e); err == nil || !strings.Contains(err.Error(), "root-owned") {
		t.Errorf("root-owned file: %v", err)
	}
}

// D22: "leave --wipe" removes skep-api's key after the listen address and
// before wipe-finish; a failure stops the wipe with the service stopped;
// every run repeats it, a resumed one included.
func TestLeaveWipeRemovesTheAPIKey(t *testing.T) {
	w := newWorld(t)
	if err := w.init(0, "-address", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	oldID, _, err := service.WipeInfo(w.dataDir, agentNode)
	if err != nil {
		t.Fatal(err)
	}
	g := serviceWithStatus(t, w, localapi.Status{})
	leave := func() error {
		w.out.Reset()
		return run(context.Background(), []string{"leave", "-wipe", "-cluster-id", oldID, "-config", w.config, "-data-dir", w.dataDir, "-socket", g.path}, w.env(0))
	}
	marker := func() bool {
		ok, _ := layout.Exists(filepath.Join(w.dataDir, layout.WipeMarker))
		return ok
	}
	w.onNodeKey = func(action string) ([]string, error) {
		if action != "remove" || !marker() || readConfig(t, w.config).ListenAddress != "" {
			t.Errorf("%s: marker %v, listen address %q", action, marker(), readConfig(t, w.config).ListenAddress)
		}
		return nil, errors.New("no such program\x1b")
	}
	w.serviceActions = nil
	key, _ := nodekey.Load(w.dataDir)
	err = leave()
	if err == nil || !strings.Contains(err.Error(), "no such program?") || !strings.Contains(err.Error(), "left stopped") ||
		strings.Join(w.serviceActions, ",") != "stop" || !marker() {
		t.Fatalf("%v, service %v", err, w.serviceActions)
	}
	if k, _ := nodekey.Load(w.dataDir); k.Pin() != key.Pin() {
		t.Fatal("the wipe went on")
	}
	// Resumed, with skep-api's key gone already; stopped once more before
	// wipe-finish is complete; resumed again.
	w.onNodeKey = nil
	e := w.env(0)
	stage := e.runAsAccount
	e.runAsAccount = func(ctx context.Context, uid, gid uint32, args []string, stdin []byte) ([]byte, error) {
		if args[1] == "wipe-finish" {
			return nil, errors.New("stopped by the test")
		}
		return stage(ctx, uid, gid, args, stdin)
	}
	args := []string{"leave", "-wipe", "-config", w.config, "-data-dir", w.dataDir, "-socket", g.path}
	if err := run(context.Background(), args, e); err == nil || !marker() {
		t.Fatalf("stopped: %v", err)
	}
	if err := leave(); err != nil || marker() {
		t.Fatalf("resumed: %v\n%s", err, w.out.String())
	}
	if strings.Join(w.nodeKeyCalls, ",") != "remove,remove,remove" {
		t.Fatalf("ran %v", w.nodeKeyCalls)
	}
	if out := w.out.String(); !strings.Contains(out, "node-to-node key (API key) was removed") || !strings.Contains(out, "a new one is made when this host gets a listen address again") {
		t.Fatalf("closing text:\n%s", out)
	}
	// A refused confirmation runs nothing.
	w.nodeKeyCalls = nil
	if err := run(context.Background(), append(args, "-cluster-id", oldID), w.env(0)); err == nil || w.nodeKeyCalls != nil {
		t.Fatalf("wrong cluster: %v, ran %v", err, w.nodeKeyCalls)
	}
}

// D20: how skep-api is run: a fixed environment, at most the limit of each
// output, the rest thrown away without blocking the program; its words on
// failure; the API account, never root.
func TestRunSkepAPI(t *testing.T) {
	acct, err := sysaccount.Lookup(clusterconf.APIAccount)
	if err != nil || acct.UID == 0 || os.Geteuid() != 0 {
		// Only root can become another account; the real call is made on
		// the lab. What does not need it is tested here.
		if _, _, err := runSkepAPI(context.Background(), "/usr/bin/true", 10); err == nil {
			t.Fatal("ran as another account")
		}
	}
	if _, err := hostNodeKey(context.Background(), "rotate -x"); err == nil || !strings.Contains(err.Error(), "unknown nodekey action") {
		t.Fatalf("an action that is not fixed: %v", err)
	}
	b := &limitedBuffer{max: 5}
	for range 3 {
		if n, err := b.Write([]byte("abc")); n != 3 || err != nil {
			t.Fatal(n, err)
		}
	}
	if b.String() != "abcab" {
		t.Fatalf("%q", b.String())
	}
}
