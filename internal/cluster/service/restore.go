package service

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/audit"
	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
	"github.com/greenbeanorg/skep/internal/cluster/clusterconf"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/membership"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/cluster/store"
	"github.com/greenbeanorg/skep/internal/ids"
)

// RestoreMarker is restore.json (step 8g-2, D21): written once
// state.restore/ is complete, removed last. While it exists the service
// refuses to start, and "db restore" run again finishes without asking.
type RestoreMarker struct {
	Format       int    `json:"format"`
	NewClusterID string `json:"new_cluster_id"`
	// StateSHA256 and ClusterID are the backup's.
	StateSHA256 string `json:"state_sha256"`
	ClusterID   string `json:"cluster_id"`
	// Replaced is the name, in the data directory, state/ is moved to.
	Replaced string `json:"replaced"`
	Started  string `json:"started"`
	// The backup's node, time and applied index, for the audit mark.
	BackupNode    string `json:"backup_node"`
	BackupTakenAt string `json:"backup_taken_at"`
	AppliedIndex  uint64 `json:"applied_index"`
}

const restoreFormat = 1

// ReadRestoreMarker reads restore.json; (nil, nil) without one.
func ReadRestoreMarker(dataDir string) (*RestoreMarker, error) {
	var m RestoreMarker
	ok, err := readMarker(filepath.Join(dataDir, layout.RestoreMarker), &m)
	if err != nil || !ok {
		return nil, err
	}
	if m.Format != restoreFormat || !clusterstate.ValidNodeID(m.NewClusterID) || !clusterstate.ValidNodeID(m.ClusterID) ||
		!isReplacedName(m.Replaced) || m.AppliedIndex == 0 {
		return nil, fmt.Errorf("%s: not a valid restore marker", filepath.Join(dataDir, layout.RestoreMarker))
	}
	return &m, nil
}

func isReplacedName(n string) bool {
	return filepath.Base(n) == n && len(n) > len(layout.ReplacedPrefix) && n[:len(layout.ReplacedPrefix)] == layout.ReplacedPrefix
}

// RestoreCheck is D17's refusals, as the service account: this node is a
// member in state member of the backup's state; state/ exists; no wipe,
// join, rotation or recover is under way. With a restore marker it returns
// the marker: the restore is finished, and a document, when there is one,
// must be the marker's.
func RestoreCheck(dataDir string, cfg clusterconf.Config, doc *clusterbackup.Document, x *clusterstate.Machine) (*RestoreMarker, error) {
	if err := layout.CheckOldLayout(dataDir); err != nil {
		return nil, err
	}
	if ok, err := layout.Exists(filepath.Join(dataDir, layout.RecoverMarker)); err != nil || ok {
		if err == nil {
			err = fmt.Errorf("%s exists: a recover did not finish; run \"skep-cluster recover\" again with the same lists first", filepath.Join(dataDir, layout.RecoverMarker))
		}
		return nil, err
	}
	m, err := ReadRestoreMarker(dataDir)
	if err != nil {
		return nil, err
	}
	if m != nil {
		if doc != nil && doc.StateSHA256 != m.StateSHA256 {
			return nil, fmt.Errorf("a restore of another backup (state %s) did not finish: run \"skep-cluster db restore\" without FILE to finish it; nothing was changed", m.StateSHA256)
		}
		return m, nil
	}
	if doc == nil {
		return nil, errors.New("no restore is under way: give the backup FILE")
	}
	for _, f := range []struct{ path, why string }{
		{layout.WipeMarker, "a wipe did not finish: run \"skep-cluster leave --wipe\" again"},
		{layout.JoinFile, "this host is joining a cluster: end the join first"},
		{layout.RotateFile, "this node is rotating its key: let the rotation finish or abort it (\"skep-cluster key rotate --abort\") first"},
	} {
		if ok, err := layout.Exists(filepath.Join(dataDir, f.path)); err != nil {
			return nil, err
		} else if ok {
			return nil, fmt.Errorf("%s exists: %s; nothing was changed", filepath.Join(dataDir, f.path), f.why)
		}
	}
	if ok, err := layout.Exists(layout.State(dataDir)); err != nil {
		return nil, err
	} else if !ok {
		return nil, errors.New("this host has no state/: run \"skep-cluster init\" first; nothing was changed")
	}
	return nil, CheckBackupMember(x, doc.ClusterID, cfg.NodeID)
}

// CheckBackupMember refuses a backup (its machine, from
// clusterbackup.Parse) in which nodeID has no member entry, or one not in
// state member (Andy, decision 5).
func CheckBackupMember(m *clusterstate.Machine, clusterID, nodeID string) error {
	mem, ok := m.Member(nodeID)
	if !ok {
		return fmt.Errorf("this host (node ID %s) is not a member in this backup of cluster %s: a backup is restored only onto a node that is a member in it; nothing was changed", nodeID, clusterID)
	}
	if mem.State != clusterstate.StateMember {
		return fmt.Errorf("this host (%s) is in state %s in this backup, not member: a backup is restored only onto a member; nothing was changed", mem.Name, mem.State)
	}
	return nil
}

// Crash points of the restore stage (stop hooks for the tests).
const (
	restoreStopAfterBuild  = "after state.restore/ is complete, before restore.json"
	restoreStopAfterMarker = "after restore.json"
	restoreStopAfterAside  = "after state/ is renamed to replaced.*"
	restoreStopAfterSwap   = "after state.restore/ is renamed to state/"
	restoreStopAfterMark   = "after the audit mark"
)

// Restore is D19 to D21's file steps, as the service account with the
// service stopped. raw is the backup document, checked again here; nil
// finishes a restore that has a marker.
func Restore(dataDir string, cfg clusterconf.Config, raw []byte, now time.Time) (RestoreMarker, error) {
	return restoreStage(dataDir, cfg, raw, now, nil)
}

func restoreStage(dataDir string, cfg clusterconf.Config, raw []byte, now time.Time, stop func(string) bool) (RestoreMarker, error) {
	stopped := func(p string) bool { return stop != nil && stop(p) }
	var doc *clusterbackup.Document
	var x *clusterstate.Machine
	if raw != nil {
		d, mach, err := clusterbackup.Parse(raw)
		if err != nil {
			return RestoreMarker{}, err
		}
		doc, x = &d, mach
	}
	m, err := RestoreCheck(dataDir, cfg, doc, x)
	if err != nil {
		return RestoreMarker{}, err
	}
	building := filepath.Join(dataDir, layout.RestoreDir)
	if m == nil {
		if m, err = buildRestore(dataDir, cfg, *doc, x, now); err != nil {
			_ = layout.RemoveAll(building)
			return RestoreMarker{}, err
		}
		if stopped(restoreStopAfterBuild) {
			return *m, errStopped
		}
		if err := writeFileAtomic(dataDir, layout.RestoreMarker, m); err != nil {
			return *m, err
		}
		if stopped(restoreStopAfterMarker) {
			return *m, errStopped
		}
	}
	replaced := filepath.Join(dataDir, m.Replaced)
	hasBuilding, err := layout.Exists(building)
	if err != nil {
		return *m, err
	}
	if hasBuilding {
		if hasState, err := layout.Exists(layout.State(dataDir)); err != nil {
			return *m, err
		} else if hasState {
			if err := renameSync(dataDir, layout.State(dataDir), replaced); err != nil {
				return *m, err
			}
		}
		if stopped(restoreStopAfterAside) {
			return *m, errStopped
		}
		if err := renameSync(dataDir, building, layout.State(dataDir)); err != nil {
			return *m, err
		}
	}
	if stopped(restoreStopAfterSwap) {
		return *m, errStopped
	}
	f, err := membership.Read(layout.State(dataDir))
	if err != nil || f == nil || f.ClusterID != m.NewClusterID {
		return *m, fmt.Errorf("state/ is not the restored store (membership.json: %v)", err)
	}
	details := map[string]string{"old_cluster_id": m.ClusterID, "new_cluster_id": m.NewClusterID, "backup_node": m.BackupNode,
		"backup_taken_at": m.BackupTakenAt, "applied_index": strconv.FormatUint(m.AppliedIndex, 10),
		"state_sha256": m.StateSHA256, "replaced": replaced, "operator": "root"}
	if err := audit.WithLog(dataDir, func(l *audit.Log) error {
		if l.LastMark(audit.EventRestored, f.Epoch, m.AppliedIndex) {
			return nil
		}
		return l.Mark(audit.EventRestored, f.Epoch, m.AppliedIndex, details)
	}); err != nil {
		return *m, fmt.Errorf("the cluster audit did not record %s: %w; run \"skep-cluster db restore\" again", audit.EventRestored, err)
	}
	if stopped(restoreStopAfterMark) {
		return *m, errStopped
	}
	if err := layout.RemoveFile(filepath.Join(dataDir, layout.RestoreMarker)); err != nil {
		return *m, err
	}
	return *m, nil
}

// buildRestore makes state.restore/ (D19, D20): the backup's state after
// the transform, at the backup's applied index, with this node alone.
func buildRestore(dataDir string, cfg clusterconf.Config, doc clusterbackup.Document, x *clusterstate.Machine, now time.Time) (*RestoreMarker, error) {
	building := filepath.Join(dataDir, layout.RestoreDir)
	if err := layout.RemoveAll(building); err != nil {
		return nil, err
	}
	key, err := nodekey.Load(dataDir)
	if err != nil {
		return nil, err
	}
	newID, err := ids.NewUUID()
	if err != nil {
		return nil, err
	}
	if err := x.Restored(newID, cfg.NodeID, key.Pin(), cfg.PeerAddress()); err != nil {
		return nil, err
	}
	state, err := x.Snapshot()
	if err != nil {
		return nil, err
	}
	if err := store.WriteRestored(building, cfg.NodeID, cfg.PeerAddress(), doc.AppliedIndex, state); err != nil {
		return nil, err
	}
	writer, err := membership.NewWriter(building)
	if err != nil {
		return nil, err
	}
	if err := writer.Write(x.Membership()); err != nil {
		return nil, err
	}
	if err := layout.SyncDir(building); err != nil {
		return nil, err
	}
	return &RestoreMarker{Format: restoreFormat, NewClusterID: newID, StateSHA256: doc.StateSHA256, ClusterID: doc.ClusterID,
		Replaced: layout.ReplacedPrefix + now.UTC().Format("20060102T150405Z"), Started: now.UTC().Format(time.RFC3339),
		BackupNode: doc.NodeName, BackupTakenAt: doc.TakenAt, AppliedIndex: doc.AppliedIndex}, nil
}

// renameSync renames from to to and fsyncs the data directory.
func renameSync(dataDir, from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	return layout.SyncDir(dataDir)
}
