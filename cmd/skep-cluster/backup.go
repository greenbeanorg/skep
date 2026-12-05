package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"path/filepath"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/audit"
	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
	"github.com/greenbeanorg/skep/internal/cluster/clusterconf"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/store"
	"github.com/greenbeanorg/skep/internal/dbbackup/backupdir"
	"github.com/greenbeanorg/skep/pkg/version"
)

// backupParent holds the backup directories, the agent's and the API's
// too. It is fixed: root writes a backup nowhere else.
const backupParent = "/var/db/skep/backup"

// Exit codes of "skep-cluster db backup" beside 0 and 1 (D12 of step
// 8f-1); skep-setup decides by them alone.
const (
	exitBackupNotNow  = 3 // the running service cannot hand out a backup now
	exitBackupStopped = 4 // the socket does not answer, and no -offline
)

// runDB is "skep-cluster db backup" (ADR 0013 amendment 11, D12): root,
// local. It gets the document from the running service's socket, or with
// -offline from the stage that reads the stopped service's store as the
// service account; checks it; and writes it as root under backupParent.
// Root opens nothing under the data directory (the root-owned-file check
// at the end of every root command lists it).
func runDB(ctx context.Context, args []string, e env) error {
	if len(args) > 0 && args[0] == "restore" {
		return runRestore(ctx, args[1:], e)
	}
	if len(args) == 0 || args[0] != "backup" {
		fmt.Fprintf(e.stderr, "usage: skep-cluster db backup [-dir DIR] [-keep N] [-offline]\n       skep-cluster db restore [FILE] [-cluster-id ID]\n")
		return &exitCodeError{code: 2}
	}
	flags := flag.NewFlagSet("skep-cluster db backup", flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	var (
		dir        = flags.String("dir", "", "backup directory, "+backupParent+"/<version>+<commit>-<UTC timestamp> (default: a new one)")
		keep       = flags.Int("keep", 0, "keep the newest N backup directories, this one included, and delete the older ones (default: delete none)")
		offline    = flags.Bool("offline", false, "read the store of a stopped skep_cluster; only on a node alone in its cluster")
		configPath = flags.String("config", clusterconf.DefaultPath, "path to cluster.json")
		dataDir    = flags.String("data-dir", clusterconf.DefaultDataDir, "data directory of the service")
		socket     = flags.String("socket", clusterconf.DefaultSocket, "Unix socket of the service")
		account    = flags.String("account", clusterconf.Account, "the service account")
	)
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", termSafe(flags.Arg(0)))
	}
	if e.euid != 0 {
		return errNeedsRoot("db backup")
	}
	keepGiven := false
	flags.Visit(func(f *flag.Flag) { keepGiven = keepGiven || f.Name == "keep" })
	v := version.Get()
	where := backupdir.Options{Parent: e.backupParent, Dir: *dir, Label: backupdir.Label(v.Version, v.Commit), Keep: *keep, KeepAll: !keepGiven, Now: time.Now}
	err := takeBackup(ctx, e, where, *offline, *socket, *configPath, *dataDir, *account)
	if rootErr := checkNoRootFiles(e, *dataDir); rootErr != nil {
		// Exit 1, whatever the backup's own exit code was.
		var code *exitCodeError
		if errors.As(err, &code) {
			err = errors.New(code.msg)
		}
		return errors.Join(err, rootErr)
	}
	return err
}

func takeBackup(ctx context.Context, e env, where backupdir.Options, offline bool, socket, configPath, dataDir, account string) error {
	// A bad -dir or -keep is refused before anything is read.
	if _, err := where.Path(); err != nil {
		return err
	}
	client := localapi.NewClient(socket)
	var raw []byte
	var err error
	if offline {
		if err := refuseUnfinished(dataDir); err != nil {
			return err
		}
		raw, err = offlineBackup(ctx, e, client, configPath, dataDir, account)
	} else {
		raw, err = onlineBackup(ctx, client)
	}
	if err != nil {
		return err
	}
	doc, _, err := clusterbackup.Parse(raw)
	if err != nil {
		return fmt.Errorf("the backup from skep-cluster is refused: %s; nothing was written", termSafe(err.Error()))
	}
	// Written from the checked document, not from the bytes received.
	content, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	res, err := backupdir.File(where, clusterbackup.FileName, append(content, '\n'))
	if res.File != "" {
		fmt.Fprintf(e.stdout, "skep-cluster db backup: %s sha256 %s (applied index %d)\n", res.File, res.SHA256, doc.AppliedIndex)
	}
	for _, d := range res.Pruned {
		fmt.Fprintf(e.stdout, "skep-cluster db backup: removed the old backup %s\n", d)
	}
	if res.File != "" && !offline {
		warnBehind(ctx, e, client, doc.AppliedIndex)
	}
	if err != nil && res.File != "" {
		return fmt.Errorf("the backup %s is written, but finishing its directory failed: %w", res.File, err)
	}
	return err
}

// warnBehind prints a warning when the node may be behind its cluster: the
// copy is not refused (Andy, 2026-12-01). Nothing from the status is printed.
func warnBehind(ctx context.Context, e env, client *localapi.Client, index uint64) {
	why := "this node has no leader or its state machine is not up to date"
	st, err := client.Status(ctx)
	switch {
	case err != nil:
		why = "the node's status could not be read"
	case st.Raft.LeaderID != "" && st.StateMachine.UpToDate:
		return
	}
	fmt.Fprintf(e.stdout, "skep-cluster db backup: warning: %s (applied index %d); the cluster may be ahead of this copy: compare its index with another member's\n", why, index)
}

// onlineBackup asks the running service.
func onlineBackup(ctx context.Context, client *localapi.Client) ([]byte, error) {
	raw, err := client.Backup(ctx)
	var se *localapi.StatusError
	switch {
	case err == nil:
		return raw, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.As(err, &se) && se.HTTPStatus == http.StatusNotFound:
		return nil, &exitCodeError{code: exitBackupNotNow, msg: "skep_cluster is an older build without the backup operation"}
	case errors.As(err, &se) && se.HTTPStatus == http.StatusConflict && se.Code == "stalled":
		return nil, &exitCodeError{code: exitBackupNotNow, msg: se.Message}
	case errors.Is(err, localapi.ErrUnavailable):
		// Only a socket that does not answer at all is a stopped
		// service; one that answers its health broke this answer off.
		if _, herr := client.Health(ctx); !answers(herr) {
			return nil, &exitCodeError{code: exitBackupStopped,
				msg: "skep_cluster is not running; with the service stopped use -offline, which works only on a node alone in its cluster"}
		}
		return nil, fmt.Errorf("skep-cluster did not answer the backup completely: %w; nothing was written", err)
	}
	return nil, fmt.Errorf("%w; nothing was written", err)
}

// answers reports whether a socket call's error means that something
// answered: an error answer is an answer.
func answers(err error) bool { return err == nil || !errors.Is(err, localapi.ErrUnavailable) }

// offlineBackup reads the store through the stage (D13). Root reads only
// the stage's output.
func offlineBackup(ctx context.Context, e env, client *localapi.Client, configPath, dataDir, account string) ([]byte, error) {
	if _, err := client.Health(ctx); answers(err) {
		return nil, errors.New("refused: skep_cluster is running (its socket answers): run \"skep-cluster db backup\" without -offline; nothing was written")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	acct, err := e.lookup(account)
	if err != nil {
		return nil, fmt.Errorf("the service account: %w", err)
	}
	if acct.UID == 0 {
		return nil, errors.New("the service account must not be root")
	}
	out, err := e.runAsAccount(ctx, acct.UID, acct.GID, []string{stageCommand, "backup-read", "-config", configPath, "-data-dir", dataDir}, nil)
	if err != nil {
		return nil, fmt.Errorf("the part of the command that runs as the service account failed: %w; nothing was written", err)
	}
	if len(out) > clusterbackup.MaxDocument {
		return nil, fmt.Errorf("the stage's output is longer than %d bytes; nothing was written", clusterbackup.MaxDocument)
	}
	// A refusal is a stage result; a document has no outcome.
	var res struct {
		Outcome string `json:"outcome"`
		Message string `json:"message"`
	}
	if jerr := json.Unmarshal(out, &res); jerr == nil && res.Outcome != "" {
		return nil, fmt.Errorf("refused: %s; nothing was written", termSafe(res.Message))
	}
	return bytes.TrimSpace(out), nil
}

// stageBackupRead is the "backup-read" stage (D13), as the service account
// with the service stopped. It changes nothing in state/.
func stageBackupRead(e env, configPath, dataDir string) (clusterbackup.Document, error) {
	cfg, err := clusterconf.Load(configPath)
	if err != nil {
		return clusterbackup.Document{}, err
	}
	if err := layout.CheckOldLayout(dataDir); err != nil {
		return clusterbackup.Document{}, err
	}
	if ok, err := layout.Exists(layout.State(dataDir)); err != nil {
		return clusterbackup.Document{}, err
	} else if !ok {
		return clusterbackup.Document{}, errors.New("this host has no cluster store")
	}
	for _, f := range []struct{ path, why string }{
		{layout.WipeMarker, "a wipe of this node was begun and did not finish"},
		{layout.JoinFile, "this node is joining a cluster"},
		{layout.RotateFile, "this node is rotating its key"},
		{filepath.Join(layout.StateDir, layout.RemovedFile), "this node was removed from its cluster"},
	} {
		if ok, err := layout.Exists(filepath.Join(dataDir, f.path)); err != nil {
			return clusterbackup.Document{}, err
		} else if ok {
			return clusterbackup.Document{}, fmt.Errorf("%s (%s exists)", f.why, filepath.Join(dataDir, f.path))
		}
	}
	m, servers, err := store.ReadMachine(layout.State(dataDir), cfg.NodeID)
	if errors.Is(err, store.ErrNotAlone) {
		return clusterbackup.Document{}, fmt.Errorf("this node is in a cluster of %d servers; with the service stopped its last log entries may be uncommitted: start skep_cluster, or take the backup on another member", len(servers))
	}
	if err != nil {
		return clusterbackup.Document{}, err
	}
	d, err := clusterbackup.New(m, cfg.NodeID, cfg.NodeName, time.Now())
	if err != nil {
		return clusterbackup.Document{}, err
	}
	// As the running service's event: a failed write is printed on
	// stderr and blocks nothing. The audit's lock is free while the
	// service is stopped.
	if aerr := audit.WithLog(dataDir, func(l *audit.Log) error { return l.Event(clusterbackup.EventTaken, d.EventDetails()) }); aerr != nil {
		fmt.Fprintf(e.stderr, "skep-cluster: warning: the cluster audit did not record %s: %v\n", clusterbackup.EventTaken, aerr)
	}
	return d, nil
}
