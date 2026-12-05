package service

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/audit"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/membership"
	"github.com/greenbeanorg/skep/internal/cluster/store"
)

// RecoverMarker is recover.json (step 8g-2, D8a): written first and
// removed last by "skep-cluster recover". While it exists the service
// refuses to start, and recover run again with lists that give its
// fingerprint finishes every step without asking (D9).
type RecoverMarker struct {
	Format      int            `json:"format"`
	ClusterID   string         `json:"cluster_id"`
	OldEpoch    uint64         `json:"old_epoch"`
	NewEpoch    uint64         `json:"new_epoch"`
	Keep        []string       `json:"keep"`
	Drop        []string       `json:"drop"`
	Position    store.Position `json:"position"`
	Fingerprint string         `json:"fingerprint"`
	// Joining are the dropped members that were joining, which the
	// transform sets to member: recorded here because a run after the
	// transform can no longer see them.
	Joining []string `json:"joining,omitempty"`
	Started string   `json:"started"`
}

const recoverFormat = 1

// ReadRecoverMarker reads recover.json; (nil, nil) without one.
func ReadRecoverMarker(dataDir string) (*RecoverMarker, error) {
	var m RecoverMarker
	ok, err := readMarker(filepath.Join(dataDir, layout.RecoverMarker), &m)
	if err != nil || !ok {
		return nil, err
	}
	if m.Format != recoverFormat || !clusterstate.ValidNodeID(m.ClusterID) || m.NewEpoch != m.OldEpoch+1 || m.Fingerprint == "" {
		return nil, fmt.Errorf("%s: not a valid recover marker", filepath.Join(dataDir, layout.RecoverMarker))
	}
	return &m, nil
}

// readMarker decodes a marker file strictly; false without one.
func readMarker(path string, v any) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return false, fmt.Errorf("%s: %w", path, err)
	}
	return true, nil
}

// RecoverMember is one member entry as recover reads it (D2).
type RecoverMember struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Address      string `json:"address"`
	State        string `json:"state"`
	Guests       int    `json:"guests"`
	Reservations int    `json:"reservations"`
}

// RecoverInfo is recover's read (D2): the state replayed from every stored
// entry, the stored latest Raft configuration and the position, and the
// marker of an earlier run.
type RecoverInfo struct {
	ClusterID string          `json:"cluster_id"`
	Epoch     uint64          `json:"epoch"`
	Members   []RecoverMember `json:"members"`
	Servers   []store.Server  `json:"servers"`
	Position  store.Position  `json:"position"`
	Marker    *RecoverMarker  `json:"marker,omitempty"`
}

// ReadRecoverInfo reads the store in dataDir read-only (D2) and refuses,
// naming the way out, what recover must not touch.
func ReadRecoverInfo(dataDir, nodeID string) (RecoverInfo, error) {
	if err := layout.CheckOldLayout(dataDir); err != nil {
		return RecoverInfo{}, err
	}
	if !store.Exists(layout.State(dataDir)) {
		return RecoverInfo{}, fmt.Errorf("there is no cluster store in %s: there is nothing to recover on this host", layout.State(dataDir))
	}
	for _, f := range []struct{ path, why string }{
		{layout.WipeMarker, "a wipe did not finish: run \"skep-cluster leave --wipe\" again; a wiped host is not recovered, it joins"},
		{layout.JoinFile, "this host is joining a cluster: end the join (\"skep-cluster join --abandon\") or drop this host and keep the others"},
		{layout.RestoreMarker, "a restore did not finish: run \"skep-cluster db restore\" again"},
		{filepath.Join(layout.StateDir, layout.RemovedFile), "this host was removed from its cluster: it is wiped (\"skep-cluster leave --wipe\"), never recovered"},
	} {
		if ok, err := layout.Exists(filepath.Join(dataDir, f.path)); err != nil {
			return RecoverInfo{}, err
		} else if ok {
			return RecoverInfo{}, fmt.Errorf("%s exists: %s", filepath.Join(dataDir, f.path), f.why)
		}
	}
	marker, err := ReadRecoverMarker(dataDir)
	if err != nil {
		return RecoverInfo{}, err
	}
	m, servers, pos, err := store.ReadRecover(layout.State(dataDir), nodeID)
	if err != nil {
		return RecoverInfo{}, err
	}
	v := m.View()
	if v.Stalled != nil {
		return RecoverInfo{}, fmt.Errorf("the replay of the stored log stopped at index %d (%s): install the build the cluster ran, then recover", v.Stalled.Index, v.Stalled.Reason)
	}
	if v.ClusterID == "" {
		return RecoverInfo{}, errors.New("the store holds no cluster: there is nothing to recover")
	}
	info := RecoverInfo{ClusterID: v.ClusterID, Epoch: v.Epoch, Servers: servers, Position: pos, Marker: marker}
	for _, mem := range v.Members {
		g, r := m.GuestsOwnedBy(mem.ID)
		info.Members = append(info.Members, RecoverMember{ID: mem.ID, Name: mem.Name, Address: mem.Address, State: mem.State, Guests: g, Reservations: r})
	}
	return info, nil
}

// NewEpoch is the epoch recover gives the state: the marker's when an
// earlier run began, otherwise one above the state's (never raised twice).
func (info RecoverInfo) NewEpoch() uint64 {
	if info.Marker != nil {
		return info.Marker.NewEpoch
	}
	return info.Epoch + 1
}

// OldEpoch is the epoch before the recover.
func (info RecoverInfo) OldEpoch() uint64 { return info.NewEpoch() - 1 }

// RecoverLists checks the two lists against the member entries (D3) and
// returns them as node IDs, sorted: a NODE is a member's name or node ID;
// every member entry is named exactly once; this node is kept; a kept
// member is in state member; drop is not empty. Each refusal names the
// node.
func (info RecoverInfo) RecoverLists(keep, drop []string, self string) ([]string, []string, error) {
	seen := map[string]string{}
	resolve := func(list []string, which string) ([]string, error) {
		var out []string
		for _, n := range list {
			var found *RecoverMember
			for i := range info.Members {
				if info.Members[i].ID == n || info.Members[i].Name == n {
					found = &info.Members[i]
				}
			}
			if found == nil {
				return nil, fmt.Errorf("%q is not a member of cluster %s (a NODE is a member's name or node ID); nothing was changed", n, info.ClusterID)
			}
			if prev, ok := seen[found.ID]; ok {
				return nil, fmt.Errorf("%s (%s) is named more than once (in %s and in %s); nothing was changed", found.Name, found.ID, prev, which)
			}
			seen[found.ID] = which
			if which == "--keep" && found.State != clusterstate.StateMember {
				return nil, fmt.Errorf("%s is in state %s: only a member in state member can be kept; drop it; nothing was changed", found.Name, found.State)
			}
			out = append(out, found.ID)
		}
		slices.Sort(out)
		return out, nil
	}
	k, err := resolve(keep, "--keep")
	if err != nil {
		return nil, nil, err
	}
	d, err := resolve(drop, "--drop")
	if err != nil {
		return nil, nil, err
	}
	for _, m := range info.Members {
		if _, ok := seen[m.ID]; !ok {
			return nil, nil, fmt.Errorf("%s (%s) is in neither list: every member is named, in --keep or in --drop; nothing was changed", m.Name, m.ID)
		}
	}
	if !slices.Contains(k, self) {
		return nil, nil, errors.New("this host is not in --keep: recover is run on a host that is kept; nothing was changed")
	}
	if len(d) == 0 {
		return nil, nil, errors.New("--drop is empty: recover drops at least one member; nothing was changed")
	}
	return k, d, nil
}

// RecoverFingerprint is D4's fingerprint: the first 16 hex digits of the
// SHA-256 of the text below, as four groups of four. The position is in it
// on purpose: survivors whose last stored entries differ print different
// fingerprints.
func RecoverFingerprint(clusterID string, newEpoch uint64, pos store.Position, keep, drop []string) string {
	k, d := slices.Sorted(slices.Values(keep)), slices.Sorted(slices.Values(drop))
	text := fmt.Sprintf("skep-recover-v1\ncluster %s\nepoch %d\nposition %d %d\nkeep %s\ndrop %s\n",
		clusterID, newEpoch, pos.Term, pos.Index, strings.Join(k, " "), strings.Join(d, " "))
	sum := sha256.Sum256([]byte(text))
	h := hex.EncodeToString(sum[:8])
	return h[0:4] + "-" + h[4:8] + "-" + h[8:12] + "-" + h[12:16]
}

// RecoverPlan is what root sends a recover stage on its standard input:
// the lists as node IDs and the fingerprint root computed.
type RecoverPlan struct {
	Keep        []string `json:"keep"`
	Drop        []string `json:"drop"`
	Fingerprint string   `json:"fingerprint"`
	Operator    string   `json:"operator"`
}

// checkPlan reads the store again and computes the fingerprint itself
// (D8): it must be root's, and an earlier run's marker's.
func checkPlan(dataDir, nodeID string, plan RecoverPlan) (RecoverInfo, []string, []string, string, error) {
	info, err := ReadRecoverInfo(dataDir, nodeID)
	if err != nil {
		return info, nil, nil, "", err
	}
	keep, drop, err := info.RecoverLists(plan.Keep, plan.Drop, nodeID)
	if err != nil {
		return info, nil, nil, "", err
	}
	fp := RecoverFingerprint(info.ClusterID, info.NewEpoch(), info.Position, keep, drop)
	if m := info.Marker; m != nil && (fp != m.Fingerprint || m.ClusterID != info.ClusterID) {
		return info, nil, nil, "", fmt.Errorf("an earlier recover with other lists did not finish (keep %s, drop %s, fingerprint %s): run it again with those lists; nothing was changed",
			strings.Join(m.Keep, ","), strings.Join(m.Drop, ","), m.Fingerprint)
	}
	if fp != plan.Fingerprint {
		return info, nil, nil, "", fmt.Errorf("the fingerprint read now (%s) is not the one confirmed (%s): the store changed; nothing was changed", fp, plan.Fingerprint)
	}
	return info, keep, drop, fp, nil
}

// RecoverStarted is D7's audit event, written by a stage before anything
// changes; its error stops the command.
func RecoverStarted(dataDir, nodeID string, plan RecoverPlan) error {
	info, keep, drop, fp, err := checkPlan(dataDir, nodeID, plan)
	if err != nil {
		return err
	}
	return audit.WithLog(dataDir, func(l *audit.Log) error {
		return l.Event(audit.EventRecoverStarted, recoverDetails(info, keep, drop, fp, map[string]string{
			"operator": plan.Operator, "resumed": strconv.FormatBool(info.Marker != nil)}))
	})
}

func recoverDetails(info RecoverInfo, keep, drop []string, fp string, more map[string]string) map[string]string {
	d := map[string]string{"cluster_id": info.ClusterID, "keep": strings.Join(keep, ","), "drop": strings.Join(drop, ","),
		"old_epoch": strconv.FormatUint(info.OldEpoch(), 10), "new_epoch": strconv.FormatUint(info.NewEpoch(), 10),
		"position": fmt.Sprintf("%d %d", info.Position.Term, info.Position.Index), "fingerprint": fp}
	for k, v := range more {
		d[k] = v
	}
	return d
}

// Crash points of the recover stage (stop hooks for the tests).
const (
	recoverStopAfterMarker     = "after recover.json"
	recoverStopAfterRecover    = "after RecoverCluster"
	recoverStopAfterMembership = "after membership.json"
	recoverStopAfterMark       = "after the audit mark"
)

// Recover is D8's change, as the service account with the service
// stopped: the marker first, RecoverCluster with the kept members as the
// only voters and the transform, the applied-membership file, the audit
// mark, the marker removed last. Every step can be repeated.
func Recover(dataDir, nodeID string, plan RecoverPlan, now time.Time) (RecoverMarker, error) {
	return recoverStage(dataDir, nodeID, plan, now, nil)
}

func recoverStage(dataDir, nodeID string, plan RecoverPlan, now time.Time, stop func(string) bool) (RecoverMarker, error) {
	stopped := func(p string) bool { return stop != nil && stop(p) }
	info, keep, drop, fp, err := checkPlan(dataDir, nodeID, plan)
	if err != nil {
		return RecoverMarker{}, err
	}
	m := info.Marker
	if m == nil {
		m = &RecoverMarker{Format: recoverFormat, ClusterID: info.ClusterID, OldEpoch: info.Epoch, NewEpoch: info.NewEpoch(),
			Keep: keep, Drop: drop, Position: info.Position, Fingerprint: fp, Started: now.UTC().Format(time.RFC3339)}
		for _, mem := range info.Members {
			if mem.State == clusterstate.StateJoining {
				m.Joining = append(m.Joining, mem.ID) // only dropped ones can be joining (D3)
			}
		}
		if err := writeFileAtomic(dataDir, layout.RecoverMarker, m); err != nil {
			return RecoverMarker{}, err
		}
	}
	if stopped(recoverStopAfterMarker) {
		return *m, errStopped
	}
	var servers []store.Server
	for _, mem := range info.Members {
		if slices.Contains(keep, mem.ID) {
			servers = append(servers, store.Server{ID: mem.ID, Address: mem.Address, Voter: true})
		}
	}
	stateDir := layout.State(dataDir)
	if err := store.Recover(stateDir, nodeID, servers, func(x *clusterstate.Machine) error {
		x.Recovered(m.NewEpoch, drop)
		return nil
	}); err != nil {
		return *m, err
	}
	if stopped(recoverStopAfterRecover) {
		return *m, errStopped
	}
	x, _, _, err := store.ReadRecover(stateDir, nodeID)
	if err != nil {
		return *m, err
	}
	if x.View().Epoch != m.NewEpoch {
		return *m, fmt.Errorf("the recovered state has epoch %d, not %d", x.View().Epoch, m.NewEpoch)
	}
	writer, err := membership.NewWriter(stateDir)
	if err != nil {
		return *m, err
	}
	if err := writer.Write(x.Membership()); err != nil {
		return *m, err
	}
	if stopped(recoverStopAfterMembership) {
		return *m, errStopped
	}
	details := recoverDetails(info, keep, drop, fp, map[string]string{"joining": strings.Join(m.Joining, ",")})
	if err := audit.WithLog(dataDir, func(l *audit.Log) error {
		if l.LastMark(audit.EventRecovered, m.NewEpoch, m.Position.Index) {
			return nil
		}
		return l.Mark(audit.EventRecovered, m.NewEpoch, m.Position.Index, details)
	}); err != nil {
		return *m, fmt.Errorf("the cluster audit did not record %s: %w; run recover again with the same lists", audit.EventRecovered, err)
	}
	if stopped(recoverStopAfterMark) {
		return *m, errStopped
	}
	if err := layout.RemoveFile(filepath.Join(dataDir, layout.RecoverMarker)); err != nil {
		return *m, err
	}
	return *m, nil
}
