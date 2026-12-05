package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
	"github.com/greenbeanorg/skep/internal/cluster/clusterconf"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/service"
)

// maxSumFile bounds a backup's .sha256 file.
const maxSumFile = 4096

// runRestore is "skep-cluster db restore FILE" (ADR 0013 B6, amendment
// 14; step 8g-2, D15 to D22): root, local, the restore and a one-node
// recover in one command, with a new cluster ID. Without FILE it finishes
// a restore that did not finish. It never stops or starts a service.
func runRestore(ctx context.Context, args []string, e env) error {
	flags := flag.NewFlagSet("skep-cluster db restore", flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	var (
		clusterID  = flags.String("cluster-id", "", "confirm without a terminal: must equal the backup's cluster ID")
		configPath = flags.String("config", clusterconf.DefaultPath, "path to cluster.json")
		dataDir    = flags.String("data-dir", clusterconf.DefaultDataDir, "data directory of the service")
		socket     = flags.String("socket", clusterconf.DefaultSocket, "Unix socket of the service")
		account    = flags.String("account", clusterconf.Account, "the service account")
	)
	// FILE may come before the flags.
	var file string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		file, args = args[0], args[1:]
	}
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 1 || (flags.NArg() == 1 && file != "") {
		return fmt.Errorf("unexpected argument %q", termSafe(flags.Arg(flags.NArg()-1)))
	}
	if flags.NArg() == 1 {
		file = flags.Arg(0)
	}
	if e.euid != 0 {
		return errNeedsRoot("db restore")
	}
	if err := refuseRunning(ctx, *socket, "db restore is run while its skep_cluster is stopped"); err != nil {
		return err
	}
	err := restoreHost(ctx, e, file, *clusterID, *configPath, *dataDir, *account)
	return errors.Join(err, checkNoRootFiles(e, *dataDir))
}

func restoreHost(ctx context.Context, e env, file, confirm, configPath, dataDir, account string) error {
	cfg, err := clusterconf.Load(configPath)
	if err != nil {
		return err
	}
	acct, err := serviceAccount(e, account)
	if err != nil {
		return err
	}
	// D10: an unfinished recover first (restore.json is finished below).
	if p := filepath.Join(dataDir, layout.RecoverMarker); func() bool { ok, _ := layout.Exists(p); return ok }() {
		return fmt.Errorf("%s exists: a recover did not finish: run \"skep-cluster recover\" again with the same lists. Nothing was changed", p)
	}
	var raw []byte
	var doc clusterbackup.Document
	if file != "" {
		if raw, err = readBackupFile(file, dataDir); err != nil {
			return err
		}
		d, x, err := clusterbackup.Parse(raw)
		if err != nil {
			return fmt.Errorf("refused: %s: %s; nothing was changed", termSafe(file), termSafe(err.Error()))
		}
		if err := service.CheckBackupMember(x, d.ClusterID, cfg.NodeID); err != nil {
			return errors.New(termSafe(err.Error()))
		}
		doc = d
		g := x.Guests()
		fmt.Fprintf(e.stdout, "Backup %s:\n  cluster %s, taken on %s (build %s) at %s, applied index %d\n", termSafe(file), doc.ClusterID,
			termSafe(doc.NodeName), termSafe(doc.Build), doc.TakenAt, doc.AppliedIndex)
		fmt.Fprintf(e.stdout, "  %d members, %d users, %d guests, %d name reservations\n", len(x.View().Members), len(x.Users().Users), len(g.Guests), len(g.Reservations))
	}
	base := []string{"-config", configPath, "-data-dir", dataDir}
	res, err := stageStrict(ctx, e, acct, append([]string{"restore-check"}, base...), raw)
	if err != nil {
		return err
	}
	// The backup as the line names it: the document's, or an unfinished
	// restore's marker's.
	cid, node, index, hash := doc.ClusterID, doc.NodeName, doc.AppliedIndex, doc.StateSHA256
	if m := res.Restore; m != nil {
		cid, node, index, hash = m.ClusterID, m.BackupNode, m.AppliedIndex, m.StateSHA256
		fmt.Fprintf(e.stdout, "A restore of the backup of cluster %s was begun and did not finish; finishing it (new cluster %s).\n",
			termSafe(res.Restore.ClusterID), termSafe(res.Restore.NewClusterID))
	} else {
		fmt.Fprintf(e.stdout, "This restores the backup on this host (%s):\n", cfg.NodeName)
		fmt.Fprintf(e.stdout, "  - the cluster gets a new cluster ID, and this host is its only voter;\n")
		fmt.Fprintf(e.stdout, "  - every session on this host ends (skep-api replaces its users with the backup's);\n")
		fmt.Fprintf(e.stdout, "  - the present store is kept aside in %s/replaced.<UTC time> (it holds every password hash; removing it is yours);\n", dataDir)
		fmt.Fprintf(e.stdout, "  - every other host is wiped (\"skep-cluster leave --wipe\") and joined again.\n")
		if confirm != "" && confirm != doc.ClusterID {
			return fmt.Errorf("refused: -cluster-id %s is not the backup's cluster ID %s; nothing was changed", termSafe(confirm), doc.ClusterID)
		}
		if err := confirmClusterID(e, "Restore this backup?", doc.ClusterID, confirm); err != nil {
			return err
		}
	}
	writeNotice(e, fmt.Sprintf("skep-cluster db restore started: cluster=%s backup_node=%s applied_index=%d state_sha256=%s operator=root",
		cid, node, index, hash))
	res, err = stageStrict(ctx, e, acct, append([]string{"restore"}, base...), raw)
	if err != nil {
		return fmt.Errorf("%w; if restore.json exists, skep_cluster refuses to start until \"skep-cluster db restore\", run again, finishes", err)
	}
	if res.Restore == nil {
		return errors.New("the stage did not answer the restore")
	}
	m := res.Restore
	fmt.Fprintf(e.stdout, "Restored: new cluster ID %s (the backup's was %s), applied index %d.\n", termSafe(m.NewClusterID), termSafe(m.ClusterID), m.AppliedIndex)
	fmt.Fprintf(e.stdout, "The store it replaced is %s: it holds every password hash; no Skep command deletes it.\n", filepath.Join(dataDir, termSafe(m.Replaced)))
	fmt.Fprintf(e.stdout, "Start skep_cluster: service skep_cluster start. Then wipe and join every other host.\n")
	return nil
}

// readBackupFile is D16: root reads FILE itself, never one under the data
// directory, without following a last link and without blocking on a
// FIFO, only a regular file of at most clusterbackup.MaxDocument bytes;
// when FILE.sha256 exists it must match.
func readBackupFile(file, dataDir string) ([]byte, error) {
	abs, err := filepath.Abs(file)
	if err != nil {
		return nil, err
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(abs))
	if err != nil {
		return nil, err
	}
	data, err := filepath.EvalSymlinks(dataDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if data != "" && (dir == data || strings.HasPrefix(dir+"/", data+"/")) {
		return nil, fmt.Errorf("refused: %s is in the service's data directory; root reads nothing there", termSafe(file))
	}
	path := filepath.Join(dir, filepath.Base(abs))
	raw, err := readRegular(path, clusterbackup.MaxDocument)
	if err != nil {
		return nil, err
	}
	sum, err := readRegular(path+".sha256", maxSumFile)
	if errors.Is(err, os.ErrNotExist) {
		return raw, nil
	}
	if err != nil {
		return nil, err
	}
	got := sha256.Sum256(raw)
	if want := strings.Fields(string(sum)); len(want) == 0 || want[0] != hex.EncodeToString(got[:]) {
		return nil, fmt.Errorf("refused: %s does not match %s.sha256; nothing was changed", termSafe(file), termSafe(file))
	}
	return raw, nil
}

// readRegular opens path with O_NOFOLLOW|O_NONBLOCK, refuses anything but
// a regular file, and reads at most max bytes of it.
func readRegular(path string, max int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("refused: %s is not a regular file", termSafe(path))
	}
	if info.Size() > max {
		return nil, fmt.Errorf("refused: %s is larger than %d bytes", termSafe(path), max)
	}
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("refused: %s is larger than %d bytes", termSafe(path), max)
	}
	return b, nil
}

// stageRestore runs the two restore actions as the service account; the
// document, when there is one, is on the standard input.
func stageRestore(e env, action, configPath, dataDir string) stageResult {
	cfg, err := clusterconf.Load(configPath)
	if err != nil {
		return fail(err.Error())
	}
	var raw []byte
	if e.stdin != nil {
		if raw, err = io.ReadAll(io.LimitReader(e.stdin, clusterbackup.MaxDocument+1)); err != nil {
			return fail(err.Error())
		}
		if len(raw) > clusterbackup.MaxDocument {
			return fail("the backup on the standard input is too large")
		}
		raw = bytes.TrimSpace(raw)
		if len(raw) == 0 {
			raw = nil
		}
	}
	if action == "restore-check" {
		var doc *clusterbackup.Document
		var m *service.RestoreMarker
		if raw != nil {
			d, x, err := clusterbackup.Parse(raw)
			if err != nil {
				return fail(err.Error())
			}
			doc = &d
			m, err = service.RestoreCheck(dataDir, cfg, doc, x)
			if err != nil {
				return fail(err.Error())
			}
		} else if m, err = service.RestoreCheck(dataDir, cfg, nil, nil); err != nil {
			return fail(err.Error())
		}
		return stageResult{Outcome: "ok", Restore: m}
	}
	m, err := service.Restore(dataDir, cfg, raw, time.Now())
	if err != nil {
		return fail(err.Error())
	}
	return stageResult{Outcome: "ok", Restore: &m}
}
