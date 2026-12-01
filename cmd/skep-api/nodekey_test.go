package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/apidb"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/config"
	"github.com/greenbeanorg/skep/internal/database"
)

// nodeKeyRun runs "skep-api nodekey ARGS" in a state directory as uid 80.
func nodeKeyRun(t *testing.T, dataDir string, args ...string) (string, string, error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err := run(context.Background(), append(append([]string{"nodekey"}, args...), "-data-dir", dataDir, "-config", emptyConfig(t)),
		env{stdout: &out, stderr: &errOut, uid: 80, euid: 80})
	return out.String(), errOut.String(), err
}

func emptyConfig(t *testing.T) string {
	p := filepath.Join(t.TempDir(), "api.json")
	if err := os.WriteFile(p, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func nodeKeyState(t *testing.T, dataDir string) (config.API, string) {
	t.Helper()
	cfg, err := config.LoadAPI(config.APILoadOptions{Path: emptyConfig(t), Overrides: config.APIOverrides{DataDir: dataDir}})
	if err != nil {
		t.Fatal(err)
	}
	return cfg, nodeKeyDir(cfg)
}

// D15: rotate writes the next key and prints the two pins, recorded like
// the other local commands; its refusals change nothing; status.
func TestNodeKeyRotateAndStatus(t *testing.T) {
	data := t.TempDir()
	cfg, dir := nodeKeyState(t, data)
	if out, _, err := nodeKeyRun(t, data, "status"); err != nil || out != "key none\nnext none\n" {
		t.Fatalf("status without a key: %q %v", out, err)
	}
	if _, _, err := nodeKeyRun(t, data, "rotate"); err == nil || !strings.Contains(err.Error(), "this host has no API node key: it has no listen address") {
		t.Fatalf("no key: %v", err)
	}
	if _, err := os.Lstat(cfg.Database.Path); err == nil {
		t.Fatal("a refusal created api.db")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	k, err := nodekey.CreatePrefix(dir, nodekey.PrefixAPI, "n", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	out, _, err := nodeKeyRun(t, data, "rotate")
	if err != nil {
		t.Fatal(err)
	}
	next, err := nodekey.FilePin(dir, nodekey.NextKeyFile)
	if err != nil || out != "old_pin "+k.Pin()+"\nnew_pin "+next+"\n" {
		t.Fatalf("%q %v", out, err)
	}
	if st, _ := os.Lstat(filepath.Join(dir, nodekey.NextKeyFile)); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if out, _, err := nodeKeyRun(t, data, "status"); err != nil || out != "key "+k.Pin()+"\nnext "+next+"\n" {
		t.Fatalf("status: %q %v", out, err)
	}
	if out, _, err := nodeKeyRun(t, data, "rotate"); err == nil || out != "" || !strings.Contains(err.Error(), "a replacement is already waiting") {
		t.Fatalf("second: %q %v", out, err)
	}
	if p, _ := nodekey.FilePin(dir, nodekey.NextKeyFile); p != next {
		t.Fatal("the waiting key changed")
	}
	acts := localActions(t, cfg)
	if len(acts) != 2 || acts[0].Action != actionNodeKeyRotate || acts[0].Actor != "local:80" ||
		!strings.Contains(acts[0].Details, `"phase":"requested"`) || !strings.Contains(acts[1].Details, next) || !strings.Contains(acts[1].Details, k.Pin()) {
		t.Fatalf("recorded %+v", acts)
	}
	for _, args := range [][]string{{}, {"abort"}} {
		if err := run(context.Background(), append([]string{"nodekey"}, args...), env{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, uid: 80, euid: 80}); err == nil {
			t.Fatalf("%v accepted", args)
		}
	}
	// An unreadable next key is an error of status, not "none".
	if err := os.WriteFile(filepath.Join(dir, nodekey.NextKeyFile), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := nodeKeyRun(t, data, "status"); err == nil {
		t.Fatal("status hid an unreadable key")
	}
}

func localActions(t *testing.T, cfg config.API) []apidb.LocalAction {
	t.Helper()
	db, err := database.Open(context.Background(), cfg.Database.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	acts, err := apidb.NewAccessLog(db).LocalSinceLastStart(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return acts
}

// D22: remove deletes the three files and nothing else, is recorded, and
// is done when there is nothing; as root the state's owner is dropped to
// before anything is opened.
func TestNodeKeyRemove(t *testing.T) {
	data := t.TempDir()
	cfg, dir := nodeKeyState(t, data)
	if _, _, err := nodeKeyRun(t, filepath.Join(data, "absent"), "remove"); err != nil {
		t.Fatalf("no state directory: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(data, "absent")); err == nil {
		t.Fatal("remove made the state directory")
	}
	if err := os.MkdirAll(cfg.StateDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := nodeKeyRun(t, data, "remove"); err != nil {
		t.Fatalf("no directory: %v", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	k, err := nodekey.CreatePrefix(dir, nodekey.PrefixAPI, "n", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nodekey.CreateNext(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, _, err := nodeKeyRun(t, data, "remove"); err != nil {
			t.Fatal(err)
		}
		left, _ := os.ReadDir(dir)
		if len(left) != 1 || left[0].Name() != "other" {
			t.Fatalf("left %v", left)
		}
	}
	acts := localActions(t, cfg)
	if len(acts) != 6 || acts[2].Action != actionNodeKeyRemove || !strings.Contains(acts[3].Details, k.Pin()) {
		t.Fatalf("recorded %+v", acts)
	}
	dropped := false
	errDrop := errors.New("stop here")
	err = run(context.Background(), []string{"nodekey", "remove", "-data-dir", data, "-config", emptyConfig(t)},
		env{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}, euid: 0, drop: func(uint32, uint32) error { dropped = true; return errDrop }})
	if os.Getuid() != 0 && (!dropped || !errors.Is(err, errDrop)) {
		t.Fatalf("as root: dropped %v, %v", dropped, err)
	}
}
