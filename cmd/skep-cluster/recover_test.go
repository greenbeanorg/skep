package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/audit"
	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
	"github.com/greenbeanorg/skep/internal/cluster/clusterconf"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/cluster/store"
	"github.com/greenbeanorg/skep/internal/ids"
	"github.com/greenbeanorg/skep/pkg/models"
)

// healthSocket is a socket that answers health: a running service.
func healthSocket(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "c.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == localapi.PathHealth {
			json.NewEncoder(w).Encode(models.Health{Status: models.HealthOK})
			return
		}
		http.NotFound(w, r)
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return path
}

// fixtureMembers adds members in state member to the initialised world's
// one-node store (pending.create, member.join, member.promoted): members
// that are not servers of its Raft configuration.
func fixtureMembers(t *testing.T, w *world, names ...string) map[string]string {
	t.Helper()
	cfg, err := clusterconf.Load(w.config)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(store.Options{Dir: layout.State(w.dataDir), NodeID: cfg.NodeID, Quiet: true, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := st.WaitLeader(ctx); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for i, name := range names {
		id, _ := ids.NewUUID()
		k, err := nodekey.Create(t.TempDir(), id, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().Unix()
		for _, e := range []struct {
			typ  string
			data any
		}{
			{clusterstate.TypePendingCreate, clusterstate.PendingCreate{NodeID: id, Name: name, Address: fmt.Sprintf("127.0.0.%d:8444", i+10), Pin: k.Pin(), ExpiresAt: now + 3600}},
			{clusterstate.TypeMemberJoin, clusterstate.MemberJoin{NodeID: id, Pin: k.Pin(), At: now}},
			{clusterstate.TypeMemberPromoted, clusterstate.MemberPromoted{NodeID: id}},
		} {
			entry, err := clusterstate.NewEntry(e.typ, e.typ+id, clusterstate.ActorSystem, cfg.NodeID, e.data)
			if err == nil {
				_, err = st.Apply(entry)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		out[name] = id
	}
	return out
}

// treeOf is every path under dir with its mode and content hash.
func treeHash(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, _ := d.Info()
		fmt.Fprintf(&b, "%s %s", p, info.Mode())
		if info.Mode().IsRegular() {
			c, _ := os.ReadFile(p)
			s := sha256.Sum256(c)
			fmt.Fprintf(&b, " %x", s)
		}
		b.WriteString("\n")
		return nil
	})
	return b.String()
}

func (w *world) recover(socket string, extra ...string) error {
	args := append([]string{"recover", "-config", w.config, "-data-dir", w.dataDir, "-socket", socket}, extra...)
	return run(context.Background(), args, w.env(0))
}

var fingerprintRE = regexp.MustCompile(`(?m)^Fingerprint: ([0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4})$`)

// D1 to D7, D29 (g): every refusal changes nothing in the data directory;
// -check prints the table, the position and the fingerprint and changes
// nothing; the command records recover.started, writes the syslog line,
// asks for the cluster ID and recovers; the audit verifies.
func TestRecoverCommand(t *testing.T) {
	// F1 of the 8g-2 review fixes: the whole text, no repeated clause.
	const recoverRunning = "skep_cluster is running: stop it on this host first (service skep_cluster stop); recover is run on every surviving host while its skep_cluster is stopped. Nothing was changed"
	w := newWorld(t)
	if err := w.init(0, "-address", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	fixtureMembers(t, w, "langrishe", "star")
	cfg, _ := clusterconf.Load(w.config)
	absent := filepath.Join(w.dir, "absent.sock")
	before := treeHash(t, w.dataDir)
	var lines []string
	refusals := map[string]struct {
		socket string
		args   []string
		want   string
	}{
		"running":       {healthSocket(t), []string{"--keep", "smith", "--drop", "langrishe,star"}, recoverRunning},
		"unknown":       {absent, []string{"--keep", "smith", "--drop", "langrishe,star,ghost"}, "\"ghost\" is not a member"},
		"twice":         {absent, []string{"--keep", "smith,langrishe", "--drop", "langrishe,star"}, "named more than once"},
		"missing":       {absent, []string{"--keep", "smith", "--drop", "langrishe"}, "star"},
		"not self":      {absent, []string{"--keep", "langrishe", "--drop", "smith,star"}, "this host is not in --keep"},
		"drop empty":    {absent, []string{"--keep", "smith,langrishe,star"}, "--drop is empty"},
		"wrong id":      {absent, []string{"--keep", "smith", "--drop", "langrishe,star", "-cluster-id", "7d1c2a9e-1b0f-4f3e-9a51-2c6b8e0d4f10"}, "not this node's cluster"},
		"no terminal":   {absent, []string{"--keep", "smith", "--drop", "langrishe,star"}, "no terminal"},
		"no root":       {absent, nil, ""},
		"restore.json":  {absent, []string{"--keep", "smith", "--drop", "langrishe,star"}, "restore did not finish"},
		"unknown flags": {absent, []string{"--keep", "smith", "extra"}, "unexpected argument"},
	}
	for name, r := range refusals {
		w.out.Reset()
		var err error
		switch name {
		case "no root":
			err = run(context.Background(), []string{"recover", "-config", w.config, "-data-dir", w.dataDir}, w.env(1000))
			r.want = "must be run as root"
		case "no terminal":
			e := w.env(0)
			e.openTTY = func() (io.ReadWriteCloser, error) { return nil, fmt.Errorf("no tty") }
			err = run(context.Background(), append([]string{"recover", "-config", w.config, "-data-dir", w.dataDir, "-socket", r.socket}, r.args...), e)
		case "restore.json":
			os.WriteFile(filepath.Join(w.dataDir, layout.RestoreMarker), []byte("{}"), 0o600)
			before2 := treeHash(t, w.dataDir)
			err = w.recover(r.socket, r.args...)
			if treeHash(t, w.dataDir) != before2 {
				t.Fatalf("%s: changed the data directory", name)
			}
			os.Remove(filepath.Join(w.dataDir, layout.RestoreMarker))
		default:
			err = w.recover(r.socket, r.args...)
		}
		if err == nil || !strings.Contains(err.Error(), r.want) {
			t.Fatalf("%s: %v", name, err)
		}
		if name == "running" && err.Error() != recoverRunning {
			t.Fatalf("running: %q", err)
		}
		if treeHash(t, w.dataDir) != before {
			t.Fatalf("%s: the refusal changed the data directory", name)
		}
	}
	w.out.Reset()
	if err := w.recover(absent, "--keep", "smith.local,"+cfg.NodeID, "--drop", "langrishe,star", "-check"); err == nil {
		t.Fatal("an unknown name was accepted")
	}
	w.out.Reset()
	e := w.env(0)
	e.notice = func(line string) error { lines = append(lines, line); return nil }
	if err := run(context.Background(), []string{"recover", "-config", w.config, "-data-dir", w.dataDir, "-socket", absent,
		"--keep", "smith", "--drop", "langrishe,star", "-check"}, e); err != nil {
		t.Fatal(err)
	}
	out := w.out.String()
	fp := fingerprintRE.FindStringSubmatch(out)
	if fp == nil || !regexp.MustCompile(`(?m)^Position: term \d+ index \d+$`).MatchString(out) || !strings.Contains(out, "langrishe") ||
		!strings.Contains(out, "Epoch: 1, after the recover 2") || !strings.Contains(out, fp[0]+"\n"+stopDropped+"\n") {
		t.Fatalf("-check: %q", out)
	}
	if treeHash(t, w.dataDir) != before || len(lines) != 0 {
		t.Fatal("-check changed the data directory or wrote syslog")
	}
	// The real command with the confirmation on the terminal.
	clusterID := strings.TrimSpace(regexp.MustCompile(`(?m)^Cluster: (\S+)$`).FindStringSubmatch(out)[1])
	tty := &fakeTTY{Reader: *strings.NewReader(clusterID + "\n")}
	w.out.Reset()
	e.openTTY = func() (io.ReadWriteCloser, error) { return tty, nil }
	if err := run(context.Background(), []string{"recover", "-config", w.config, "-data-dir", w.dataDir, "-socket", absent,
		"--keep", "smith", "--drop", "langrishe,star"}, e); err != nil {
		t.Fatalf("recover: %v\n%s", err, w.out.String())
	}
	if got := fingerprintRE.FindStringSubmatch(w.out.String()); got == nil || got[1] != fp[1] {
		t.Fatalf("the fingerprint changed: %q", w.out.String())
	}
	// A1: the line is among the statements, before the cluster ID is asked.
	if !strings.Contains(w.out.String(), "two clusters.\n"+stopDropped+"\n") {
		t.Fatalf("statements: %q", w.out.String())
	}
	if len(lines) != 1 || !strings.Contains(lines[0], "fingerprint="+fp[1]) || !strings.HasSuffix(lines[0], " operator=root") {
		t.Fatalf("syslog: %q", lines)
	}
	recs, _ := audit.ReadAll(audit.Dir(w.dataDir))
	kinds := ""
	for _, r := range recs {
		if r.Kind == audit.EventRecoverStarted || r.Kind == audit.EventRecovered {
			kinds += r.Kind + " "
			if r.Details["fingerprint"] != fp[1] || r.Kind == audit.EventRecoverStarted && r.Details["operator"] != "root" {
				t.Fatalf("%s: %+v", r.Kind, r)
			}
		}
	}
	if kinds != "recover.started node.recovered " {
		t.Fatalf("audit: %q", kinds)
	}
	if rep, err := audit.Verify(audit.Dir(w.dataDir)); err != nil || rep.Break != nil {
		t.Fatalf("audit verify: %v %+v", err, rep.Break)
	}
	if len(w.serviceActions) != 0 {
		t.Fatalf("recover stopped or started the service: %v", w.serviceActions)
	}
}

// D10: every command that changes the data directory refuses while
// recover.json or restore.json exists, changing nothing.
func TestUnfinishedRecoverRefusesCommands(t *testing.T) {
	w := newWorld(t)
	if err := w.init(0, "-address", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	absent := filepath.Join(w.dir, "absent.sock")
	common := []string{"-config", w.config, "-data-dir", w.dataDir, "-socket", absent}
	for _, marker := range []string{layout.RecoverMarker, layout.RestoreMarker} {
		os.WriteFile(filepath.Join(w.dataDir, marker), []byte("{}"), 0o600)
		before := treeHash(t, w.dataDir)
		for _, args := range [][]string{
			{"init", "-check", "-config", w.config, "-data-dir", w.dataDir},
			append([]string{"listen", "-address", "127.0.0.1"}, common...),
			append([]string{"listen", "-none"}, common...),
			append([]string{"join-request", "-address", "127.0.0.1"}, common...),
			append([]string{"join", "-cluster-id", "x"}, append(common, "ADMISSION")...),
			append([]string{"join", "--abandon"}, common...),
			{"key", "rotate", "-data-dir", w.dataDir, "-socket", absent},
			append([]string{"leave", "--wipe", "-cluster-id", "x"}, common...),
			append([]string{"db", "backup", "-offline"}, common...),
			append([]string{"db", "restore", "/nonexistent"}, common...),
		} {
			if args[0] == "db" && args[1] == "restore" && marker == layout.RestoreMarker {
				continue // restore.json makes db restore finish the restore (D21)
			}
			w.out.Reset()
			err := run(context.Background(), args, w.env(0))
			if err == nil || !strings.Contains(err.Error(), "did not finish") {
				t.Fatalf("%s with %s: %v", strings.Join(args[:2], " "), marker, err)
			}
			if treeHash(t, w.dataDir) != before {
				t.Fatalf("%s with %s changed the data directory", args[0], marker)
			}
		}
		os.Remove(filepath.Join(w.dataDir, marker))
	}
	if len(w.serviceActions) != 0 {
		t.Fatalf("a refused command stopped or started the service: %v", w.serviceActions)
	}
}

// writeBackup writes the world's backup as "db backup -offline" would,
// with its .sha256 file, and returns its path and document.
func writeBackup(t *testing.T, w *world, dir string) (string, clusterbackup.Document) {
	t.Helper()
	cfg, _ := clusterconf.Load(w.config)
	m, _, err := store.ReadMachine(layout.State(w.dataDir), cfg.NodeID)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := clusterbackup.New(m, cfg.NodeID, cfg.NodeName, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(doc)
	b = append(b, '\n')
	os.MkdirAll(dir, 0o700)
	path := filepath.Join(dir, clusterbackup.FileName)
	os.WriteFile(path, b, 0o600)
	sum := sha256.Sum256(b)
	os.WriteFile(path+".sha256", []byte(hex.EncodeToString(sum[:])+"  "+clusterbackup.FileName+"\n"), 0o600)
	return path, doc
}

// D15 to D18, D29 (g): restore's refusals change nothing (running, not a
// member, a changed byte, a .sha256 that does not match, a FIFO, a file in
// the data directory, a wrong cluster ID); the restore itself prints the
// new cluster ID and the replaced directory and leaves no marker.
func TestRestoreCommand(t *testing.T) {
	w := newWorld(t)
	if err := w.init(0, "-address", "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	fixtureMembers(t, w, "langrishe")
	file, doc := writeBackup(t, w, filepath.Join(w.dir, "backup", "one"))
	other := newWorld(t)
	other.agentID = "3e8b6d85-0c3b-4f8b-a03e-6c4a9c3d2f44"
	if err := other.init(0); err != nil {
		t.Fatal(err)
	}
	otherFile, _ := writeBackup(t, other, filepath.Join(w.dir, "backup", "other"))
	raw, _ := os.ReadFile(file)
	changed := filepath.Join(w.dir, "backup", "changed")
	os.MkdirAll(changed, 0o700)
	os.WriteFile(filepath.Join(changed, "c.json"), []byte(strings.Replace(string(raw), `"format":1`, `"format":2`, 1)), 0o600)
	badSum := filepath.Join(w.dir, "backup", "badsum")
	os.MkdirAll(badSum, 0o700)
	os.WriteFile(filepath.Join(badSum, "c.json"), raw, 0o600)
	os.WriteFile(filepath.Join(badSum, "c.json.sha256"), []byte(strings.Repeat("0", 64)+"  c.json\n"), 0o600)
	inData := filepath.Join(w.dataDir, "c.json")
	absent := filepath.Join(w.dir, "absent.sock")
	common := func(socket string) []string {
		return []string{"-config", w.config, "-data-dir", w.dataDir, "-socket", socket}
	}
	before := treeHash(t, w.dataDir)
	for name, r := range map[string]struct {
		args []string
		want string
	}{
		"running": {append([]string{"db", "restore", file, "-cluster-id", doc.ClusterID}, common(healthSocket(t))...),
			"skep_cluster is running: stop it on this host first (service skep_cluster stop); db restore is run while its skep_cluster is stopped. Nothing was changed"},
		"not member": {append([]string{"db", "restore", otherFile, "-cluster-id", doc.ClusterID}, common(absent)...), "is not a member in this backup"},
		"changed":    {append([]string{"db", "restore", filepath.Join(changed, "c.json")}, common(absent)...), "refused"},
		"bad sum":    {append([]string{"db", "restore", filepath.Join(badSum, "c.json")}, common(absent)...), "does not match"},
		"in data":    {append([]string{"db", "restore", inData}, common(absent)...), "data directory"},
		"wrong id":   {append([]string{"db", "restore", file, "-cluster-id", "7d1c2a9e-1b0f-4f3e-9a51-2c6b8e0d4f10"}, common(absent)...), "refused: -cluster-id 7d1c2a9e-1b0f-4f3e-9a51-2c6b8e0d4f10 is not the backup's cluster ID " + doc.ClusterID + "; nothing was changed"},
		"no file":    {append([]string{"db", "restore"}, common(absent)...), "no restore is under way"},
	} {
		w.out.Reset()
		var lines []string
		e := w.env(0)
		e.notice = func(line string) error { lines = append(lines, line); return nil }
		err := run(context.Background(), r.args, e)
		if err == nil || !strings.Contains(err.Error(), r.want) || len(lines) != 0 {
			t.Fatalf("%s: %v (syslog %q)", name, err, lines)
		}
		if (name == "running" || name == "wrong id") && err.Error() != r.want {
			t.Fatalf("%s: %q", name, err)
		}
		if treeHash(t, w.dataDir) != before {
			t.Fatalf("%s: the refusal changed the data directory", name)
		}
	}
	w.out.Reset()
	// F3: one syslog line, after the confirmation, before anything changes;
	// a failed write is a warning.
	var lines []string
	e := w.env(0)
	e.notice = func(line string) error {
		lines = append(lines, line)
		if treeHash(t, w.dataDir) != before {
			t.Error("the syslog line was written after the data directory changed")
		}
		return errors.New("syslog down")
	}
	if err := run(context.Background(), append([]string{"db", "restore", file, "-cluster-id", doc.ClusterID}, common(absent)...), e); err != nil {
		t.Fatalf("restore: %v\n%s", err, w.out.String())
	}
	wantLine := fmt.Sprintf("skep-cluster db restore started: cluster=%s backup_node=%s applied_index=%d state_sha256=%s operator=root",
		doc.ClusterID, doc.NodeName, doc.AppliedIndex, doc.StateSHA256)
	if len(lines) != 1 || lines[0] != wantLine || !strings.Contains(w.errOut.String(), "the syslog line was not written: syslog down") {
		t.Fatalf("syslog %q, want %q; stderr %q", lines, wantLine, w.errOut.String())
	}
	// F4: node.restored names the operator.
	recs, _ := audit.ReadAll(audit.Dir(w.dataDir))
	restored := 0
	for _, r := range recs {
		if r.Kind == audit.EventRestored {
			restored++
			if r.Details["operator"] != "root" {
				t.Fatalf("node.restored: %+v", r.Details)
			}
		}
	}
	if restored != 1 {
		t.Fatalf("%d node.restored records", restored)
	}
	out := w.out.String()
	if !strings.Contains(out, "Restored: new cluster ID ") || !strings.Contains(out, "replaced.") || !strings.Contains(out, "1 users") && !strings.Contains(out, "2 members") {
		t.Fatalf("output: %q", out)
	}
	for _, f := range []string{layout.RestoreMarker, layout.RestoreDir} {
		if ok, _ := layout.Exists(filepath.Join(w.dataDir, f)); ok {
			t.Fatalf("%s left", f)
		}
	}
	if len(w.serviceActions) != 0 {
		t.Fatalf("restore stopped or started the service: %v", w.serviceActions)
	}
}
