package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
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

// rotateRig is a state directory with a node key; old is its pin.
func rotateRig(t *testing.T) (data string, cfg config.API, dir, old string) {
	t.Helper()
	data = t.TempDir()
	cfg, dir = nodeKeyState(t, data)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	k, err := nodekey.CreatePrefix(dir, nodekey.PrefixAPI, "n", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return data, cfg, dir, k.Pin()
}

// writeNext writes node.key.next, last modified age ago.
func writeNext(t *testing.T, dir string, content []byte, mode os.FileMode, age time.Duration) string {
	t.Helper()
	p := filepath.Join(dir, nodekey.NextKeyFile)
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(p, at, at); err != nil {
		t.Fatal(err)
	}
	return p
}

// validNext is the content of a whole key file.
func validNext(t *testing.T) []byte {
	t.Helper()
	dir := t.TempDir()
	if _, err := nodekey.CreateNext(dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, nodekey.NextKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// F2 c: an unfinished next key, older than a minute, is replaced: audited,
// said on stderr, the old key untouched, a valid next key at the end.
func TestNodeKeyRotateReplacesUnfinishedNext(t *testing.T) {
	whole := validNext(t)
	// "wide" is a whole key that FilePin refuses for its mode: not usable.
	for name, content := range map[string][]byte{
		"wide": whole, "empty": {}, "cut": whole[:len(whole)/2], "zeros": make([]byte, len(whole)), "64 KiB": bytes.Repeat([]byte("x"), 64<<10),
	} {
		t.Run(name, func(t *testing.T) {
			data, cfg, dir, old := rotateRig(t)
			before, err := os.ReadFile(filepath.Join(dir, nodekey.KeyFile))
			if err != nil {
				t.Fatal(err)
			}
			mode := os.FileMode(0o600)
			if name == "wide" {
				mode = 0o644
			}
			writeNext(t, dir, content, mode, 61*time.Second)
			out, said, err := nodeKeyRun(t, data, "rotate")
			if err != nil {
				t.Fatal(err)
			}
			next, err := nodekey.FilePin(dir, nodekey.NextKeyFile)
			if err != nil || out != "old_pin "+old+"\nnew_pin "+next+"\n" {
				t.Fatalf("%q %v", out, err)
			}
			if said != "an unfinished key file (node.key.next) was replaced\n" {
				t.Fatalf("stderr %q", said)
			}
			if after, _ := os.ReadFile(filepath.Join(dir, nodekey.KeyFile)); !bytes.Equal(after, before) {
				t.Fatal("node.key changed")
			}
			acts := localActions(t, cfg)
			if len(acts) != 2 || !strings.Contains(acts[0].Details, `"replaced_unfinished_next":true`) ||
				!strings.Contains(acts[0].Details, `"phase":"requested"`) || strings.Contains(acts[1].Details, "replaced_unfinished_next") ||
				!strings.Contains(acts[1].Details, next) {
				t.Fatalf("recorded %+v", acts)
			}
			// The new key waits: it is never replaced, however old.
			at := time.Now().Add(-time.Hour)
			if err := os.Chtimes(filepath.Join(dir, nodekey.NextKeyFile), at, at); err != nil {
				t.Fatal(err)
			}
			if out, _, err := nodeKeyRun(t, data, "rotate"); err == nil || out != "" || !strings.Contains(err.Error(), "a replacement is already waiting") {
				t.Fatalf("a valid waiting key: %q %v", out, err)
			}
			if p, _ := nodekey.FilePin(dir, nodekey.NextKeyFile); p != next {
				t.Fatal("the waiting key changed")
			}
		})
	}
	// a: without a next key nothing is said and no field is written.
	data, cfg, _, _ := rotateRig(t)
	if _, said, err := nodeKeyRun(t, data, "rotate"); err != nil || said != "" {
		t.Fatalf("%q %v", said, err)
	}
	if acts := localActions(t, cfg); len(acts) != 2 || strings.Contains(acts[0].Details, "replaced_unfinished_next") {
		t.Fatalf("recorded %+v", acts)
	}
}

// F2 d: everything else in the way is refused and changes nothing.
func TestNodeKeyRotateRefusesOtherNextFiles(t *testing.T) {
	old := 2 * time.Minute
	for name, c := range map[string]struct {
		put  func(t *testing.T, dir string)
		want string
	}{
		"directory": {func(t *testing.T, dir string) {
			if err := os.Mkdir(filepath.Join(dir, nodekey.NextKeyFile), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "is not a regular file"},
		"link": {func(t *testing.T, dir string) {
			if err := os.Symlink(nodekey.CertFile, filepath.Join(dir, nodekey.NextKeyFile)); err != nil {
				t.Fatal(err)
			}
		}, "is not a regular file"},
		"fifo": {func(t *testing.T, dir string) {
			if err := syscall.Mkfifo(filepath.Join(dir, nodekey.NextKeyFile), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "is not a regular file"},
		"unreadable": {func(t *testing.T, dir string) {
			if os.Getuid() == 0 {
				t.Skip("root reads everything")
			}
			writeNext(t, dir, nil, 0, old)
		}, "cannot be read"},
		"large": {func(t *testing.T, dir string) {
			writeNext(t, dir, make([]byte, 64<<10+1), 0o600, old)
		}, "is larger than 64 KiB"},
		"recent": {func(t *testing.T, dir string) {
			writeNext(t, dir, nil, 0o600, 50*time.Second)
		}, "try again in a minute"},
		"future": {func(t *testing.T, dir string) {
			writeNext(t, dir, nil, 0o600, -time.Hour)
		}, "in the future"},
	} {
		t.Run(name, func(t *testing.T) {
			data, cfg, dir, pin := rotateRig(t)
			c.put(t, dir)
			p := filepath.Join(dir, nodekey.NextKeyFile)
			before, err := os.Lstat(p)
			if err != nil {
				t.Fatal(err)
			}
			out, said, err := nodeKeyRun(t, data, "rotate")
			if err == nil || out != "" || said != "" || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "nothing was changed") {
				t.Fatalf("%q %q %v", out, said, err)
			}
			after, err := os.Lstat(p)
			if err != nil || !os.SameFile(before, after) || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) || after.Mode() != before.Mode() {
				t.Fatalf("the file changed: %v %v", after, err)
			}
			if now, err := nodekey.FilePin(dir, nodekey.KeyFile); err != nil || now != pin {
				t.Fatalf("node.key: %s %v", now, err)
			}
			if _, err := os.Lstat(cfg.Database.Path); err == nil {
				t.Fatal("a refusal was recorded as a change")
			}
		})
	}
}

// Two rotations at once over an unfinished key: one replaces it, and the
// other one refuses the valid key it finds instead.
func TestNodeKeyRotateTwoAtOnce(t *testing.T) {
	data, cfg, dir, _ := rotateRig(t)
	// The database exists, so the two do not race to create it.
	db, err := openDatabase(context.Background(), cfg, quietLogger(&bytes.Buffer{}))
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	writeNext(t, dir, nil, 0o600, 2*time.Minute)
	var wg sync.WaitGroup
	outs, errs := make([]string, 2), make([]error, 2)
	for i := range 2 {
		wg.Go(func() { outs[i], _, errs[i] = nodeKeyRun(t, data, "rotate") })
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("%v, %v", errs[0], errs[1])
	}
	done := 0
	if errs[0] != nil {
		done = 1
	}
	if !strings.Contains(errs[1-done].Error(), "already waiting") {
		t.Fatal(errs[1-done])
	}
	if next, err := nodekey.FilePin(dir, nodekey.NextKeyFile); err != nil || !strings.Contains(outs[done], "new_pin "+next) {
		t.Fatalf("%q %s %v", outs[done], next, err)
	}
}
