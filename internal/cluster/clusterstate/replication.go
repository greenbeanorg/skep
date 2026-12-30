package clusterstate

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Feature level 2's entry types (ADR 0014 B9, B17.2; step 9a-1, D1). No
// build writes them before the cluster is raised to level 2, and step 9a-1
// writes them nowhere (D2): they exist in the level table, in apply, in the
// state and in the snapshot. Neither is a guest entry type: guests-write
// does not accept them.
const (
	// TypeGuestReplication sets or clears a guest's replication: its
	// target node and its interval. Written by the owner's skep-api.
	TypeGuestReplication = "guest.replication"
	// TypeGuestReplicaReady records whether the target holds a usable
	// replica of a guest. Written by the target's skep-api.
	TypeGuestReplicaReady = "guest.replica_ready"
)

// MinReplicationInterval is the shortest replication interval, in seconds
// (ADR 0014 B9).
const MinReplicationInterval = 60

// GuestReplication is the data of guest.replication, version 1. An empty
// Target turns replication off; then IntervalS is 0.
type GuestReplication struct {
	GuestID   string `json:"guest_id"`
	Target    string `json:"target"`
	IntervalS int64  `json:"interval_s"`
}

// GuestReplicaReady is the data of guest.replica_ready, version 1. Base is
// the name of the snapshot the replica is at; MissingBridges are the
// guest's bridges the target's configuration does not list.
type GuestReplicaReady struct {
	GuestID        string   `json:"guest_id"`
	Target         string   `json:"target"`
	Ready          bool     `json:"ready"`
	Base           string   `json:"base"`
	MissingBridges []string `json:"missing_bridges"`
}

// Replication is a guest's replication setting.
type Replication struct {
	Target    string `json:"target"`
	IntervalS int64  `json:"interval_s"`
}

// ReplicaReady is what a target last said of its replica of a guest.
type ReplicaReady struct {
	Target         string   `json:"target"`
	Ready          bool     `json:"ready"`
	Base           string   `json:"base,omitempty"`
	MissingBridges []string `json:"missing_bridges,omitempty"`
}

// GuestSettings is what feature level 2 adds to a guest, each part only
// when set. It is kept beside the guest inventory, not in Guest, so that
// nothing that carries a Guest changes. A value is never changed in place:
// apply builds a new one.
type GuestSettings struct {
	GuestID      string         `json:"guest_id"`
	Replication  *Replication   `json:"replication,omitempty"`
	ReplicaReady []ReplicaReady `json:"replica_ready,omitempty"`
	// BackupJob is the daily backup job (step 9a-3c, D2), nil when off.
	BackupJob *BackupJob `json:"backup_job,omitempty"`
	// Moving, Activation and LastMove are a planned move's (step 9b-1a,
	// D4): the move under way, the activation pending on the new owner,
	// and the last move's outcome.
	Moving     *Moving     `json:"moving,omitempty"`
	Activation *Activation `json:"activation,omitempty"`
	LastMove   *LastMove   `json:"last_move,omitempty"`
	// HA is set while the guest is highly available (amendment 13).
	HA *HASetting `json:"ha,omitempty"`
}

func (g GuestSettings) empty() bool {
	return g.Replication == nil && len(g.ReplicaReady) == 0 && g.BackupJob == nil && g.Moving == nil && g.Activation == nil &&
		g.LastMove == nil && g.HA == nil
}

// isLevelTwoGuestType reports whether typ is one of level 2's guest types.
func isLevelTwoGuestType(typ string) bool {
	return typ == TypeGuestReplication || typ == TypeGuestReplicaReady || typ == TypeGuestBackupJob || typ == TypeGuestHA || isMoveType(typ)
}

// isMoveType reports whether typ is one of a planned move's types.
func isMoveType(typ string) bool {
	return typ == TypeGuestMoving || typ == TypeGuestOwner || typ == TypeGuestActivated
}

// bridgeNameRE is an interface name as the agent's configuration accepts it
// (internal/config, interfaceNameRE).
var bridgeNameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,14}$`)

// maxMissingBridges bounds missing_bridges.
const maxMissingBridges = 64

// applyLevelTwoGuest applies guest.replication, guest.replica_ready and
// guest.backup_job version 1 by ADR 0014 B9's rules. The writer's node is
// the entry's origin. Nothing else in the state changes: each rule keeps
// the parts of a guest's settings it does not set.
func (s *state) applyLevelTwoGuest(e Entry, index uint64) (change, error) {
	if s.settings == nil {
		s.settings = map[string]GuestSettings{}
	}
	switch e.Type {
	case TypeGuestReplication:
		return s.applyReplication(e)
	case TypeGuestBackupJob:
		return s.applyBackupJob(e)
	case TypeGuestHA:
		return s.applyHA(e)
	case TypeGuestMoving:
		return s.applyMoving(e, index)
	case TypeGuestOwner:
		return s.applyOwner(e, index)
	case TypeGuestActivated:
		return s.applyActivated(e)
	}
	return s.applyReplicaReady(e)
}

func (s *state) applyReplication(e Entry) (change, error) {
	var d GuestReplication
	if err := decodeOrStall(e, &d); err != nil {
		return change{}, err
	}
	g, ok := s.guests[d.GuestID]
	if !ok {
		return change{}, refuse(CodeInvalid, "guest %s does not exist", d.GuestID)
	}
	if g.Owner != e.Origin {
		return change{}, refuse(CodeNotOwner, "the guest %s belongs to node %s, not to the writer %s", d.GuestID, s.holderName(g.Owner), e.Origin)
	}
	var next *Replication
	switch {
	case d.Target == "" && d.IntervalS != 0:
		return change{}, refuse(CodeInvalid, "replication off takes no interval")
	case d.Target == "":
	case d.Target == g.Owner:
		return change{}, refuse(CodeInvalid, "the replication target must be another member than the guest's owner")
	case s.members[d.Target].State != StateMember:
		return change{}, refuse(CodeInvalid, "the replication target %s is not a member in state member", d.Target)
	case d.IntervalS < MinReplicationInterval:
		return change{}, refuse(CodeInvalid, "the replication interval must be at least %d seconds", MinReplicationInterval)
	default:
		next = &Replication{Target: d.Target, IntervalS: d.IntervalS}
	}
	// B9: refused while the guest is moving or its activation is pending
	// (step 9b-1a, D5). No such state exists at level 1.
	cur := s.settings[d.GuestID]
	if cur.Busy() {
		return change{}, refuse(CodeMoving, "the guest %s is moving or its activation is pending; change its replication when the move has ended", d.GuestID)
	}
	if (cur.Replication == nil && next == nil) || (cur.Replication != nil && next != nil && *cur.Replication == *next) {
		return change{unchanged: true}, nil
	}
	if err := s.haKeepsTarget(cur, next); err != nil {
		return change{}, err
	}
	// Each rule copies the present value and changes its own part (D4).
	out := cur
	out.GuestID, out.Replication, out.ReplicaReady = d.GuestID, next, nil
	oldTarget, newTarget := "", ""
	if cur.Replication != nil {
		oldTarget = cur.Replication.Target
	}
	if next != nil {
		newTarget = next.Target
	}
	for _, r := range cur.ReplicaReady {
		// Changing the target clears replica_ready for the old target.
		if r.Target == oldTarget && oldTarget != newTarget {
			continue
		}
		out.ReplicaReady = append(out.ReplicaReady, r)
	}
	s.setSettings(out)
	return change{}, nil
}

func (s *state) applyReplicaReady(e Entry) (change, error) {
	var d GuestReplicaReady
	if err := decodeOrStall(e, &d); err != nil {
		return change{}, err
	}
	cur := s.settings[d.GuestID]
	if _, ok := s.guests[d.GuestID]; !ok || cur.Replication == nil || cur.Replication.Target != e.Origin || d.Target != e.Origin {
		return change{}, refuse(CodeInvalid, "node %s is not the replication target of guest %s", e.Origin, d.GuestID)
	}
	if (d.Ready && d.Base == "") || (d.Base != "" && !ValidGuestName(d.Base)) {
		return change{}, refuse(CodeInvalid, "a ready replica needs the name of its base snapshot, and a base is a valid name")
	}
	if len(d.MissingBridges) > maxMissingBridges {
		return change{}, refuse(CodeInvalid, "missing_bridges lists more than %d bridges", maxMissingBridges)
	}
	for i, b := range d.MissingBridges {
		if !bridgeNameRE.MatchString(b) || slices.Contains(d.MissingBridges[:i], b) {
			return change{}, refuse(CodeInvalid, "missing_bridges holds %q, not a bridge name or a repeat", b)
		}
	}
	rec := ReplicaReady{Target: d.Target, Ready: d.Ready, Base: d.Base, MissingBridges: slices.Clone(d.MissingBridges)}
	if len(rec.MissingBridges) == 0 {
		rec.MissingBridges = nil
	}
	out := cur
	out.GuestID, out.ReplicaReady = d.GuestID, nil
	for _, r := range cur.ReplicaReady {
		if r.Target != d.Target {
			out.ReplicaReady = append(out.ReplicaReady, r)
		} else if r.Ready == rec.Ready && r.Base == rec.Base && slices.Equal(r.MissingBridges, rec.MissingBridges) {
			return change{unchanged: true}, nil
		}
	}
	out.ReplicaReady = append(out.ReplicaReady, rec)
	slices.SortFunc(out.ReplicaReady, func(a, b ReplicaReady) int { return strings.Compare(a.Target, b.Target) })
	s.setSettings(out)
	return change{}, nil
}

// setSettings stores a guest's settings, or forgets them when empty.
func (s *state) setSettings(g GuestSettings) {
	if g.empty() {
		delete(s.settings, g.GuestID)
		return
	}
	s.settings[g.GuestID] = g
}

// forgetSettings drops the settings of a guest that leaves the inventory.
// At level 1 there are none, so no level-1 log applies differently.
func (s *state) forgetSettings(guestID string) {
	if len(s.settings) > 0 {
		delete(s.settings, guestID)
	}
}

// forgetTarget clears every replication setting whose target is a removed
// node, with that node's replica_ready; the guests stay (member.removed,
// ADR 0014 amendment 1, F1: B9's target is a member). At level 1 there
// are no settings, so no level-1 log applies differently.
func (s *state) forgetTarget(nodeID string) {
	for _, id := range slices.Sorted(maps.Keys(s.settings)) {
		cur := s.settings[id]
		out := cur
		out.GuestID, out.ReplicaReady = id, nil
		if cur.Replication != nil && cur.Replication.Target == nodeID {
			out.Replication = nil
		}
		for _, r := range cur.ReplicaReady {
			if r.Target != nodeID {
				out.ReplicaReady = append(out.ReplicaReady, r)
			}
		}
		if out.Replication != cur.Replication || len(out.ReplicaReady) != len(cur.ReplicaReady) {
			s.setSettings(out)
		}
	}
}

// sortedSettings returns the guests' settings by guest ID.
func (s state) sortedSettings() []GuestSettings {
	out := make([]GuestSettings, 0, len(s.settings))
	for _, id := range slices.Sorted(maps.Keys(s.settings)) {
		out = append(out, s.settings[id])
	}
	return out
}

// GuestSettings returns one guest's level-2 settings, and whether any is
// set.
func (m *Machine) GuestSettings(guestID string) (GuestSettings, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	g, ok := m.st.settings[guestID]
	return g, ok
}

// describeLevelTwoGuest fills the audit's guest fields of a level-2 guest
// entry from the entry and the state before it.
func (s state) describeLevelTwoGuest(e Entry) (a AuditEntry) {
	var d struct {
		GuestID string `json:"guest_id"`
	}
	_ = json.Unmarshal(e.Data, &d)
	a.GuestID = d.GuestID
	if g, ok := s.guests[d.GuestID]; ok {
		a.GuestKind, a.GuestName, a.GuestOwner = g.Kind, g.Name, g.Owner
	}
	return a
}

// settingsEqual reports whether two settings maps hold the same values.
func settingsEqual(a, b map[string]GuestSettings) bool {
	return maps.EqualFunc(a, b, func(x, y GuestSettings) bool {
		return x.GuestID == y.GuestID && equalReplication(x.Replication, y.Replication) && equalBackupJob(x.BackupJob, y.BackupJob) &&
			equalPtr(x.Moving, y.Moving) && equalPtr(x.Activation, y.Activation) && equalPtr(x.LastMove, y.LastMove) &&
			equalPtr(x.HA, y.HA) &&
			slices.EqualFunc(x.ReplicaReady, y.ReplicaReady, func(p, q ReplicaReady) bool {
				return p.Target == q.Target && p.Ready == q.Ready && p.Base == q.Base && slices.Equal(p.MissingBridges, q.MissingBridges)
			})
	})
}

// equalPtr compares two optional values of a comparable struct.
func equalPtr[T comparable](a, b *T) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

func equalReplication(a, b *Replication) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// SetOnSettings installs a function called, without the machine's lock,
// after every entry that changed level 2's per-guest settings and after a
// restore: the ha-read long poll waits on it (step 9a-2b, D1).
func (m *Machine) SetOnSettings(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onSettings = f
}

// HAGuest is one guest with its level-2 settings, as one read sees them.
type HAGuest struct {
	Guest    Guest
	Settings GuestSettings
}

// HAView is level 2's settings as one read sees them (step 9a-2b, D1).
type HAView struct {
	ClusterID string
	// Epoch is above 1 after a recover or a restore: the state may then be
	// older than what the nodes hold.
	Epoch uint64
	// Index changes whenever any guest's settings change.
	Index uint64
	// Applied is the last entry this copy holds, whatever it changed.
	Applied      uint64
	FeatureLevel int
	// Guests are the guests whose owner is node or whose replication
	// target is node, by ID.
	Guests []HAGuest
}

// HA returns the settings of the guests that node owns or is the
// replication target of.
func (m *Machine) HA(node string) HAView {
	m.mu.RLock()
	defer m.mu.RUnlock()
	v := HAView{ClusterID: m.st.clusterID, Epoch: m.st.epoch, Index: m.settingsIndex, Applied: m.applied, FeatureLevel: max(m.st.featureLevel, 1), Guests: []HAGuest{}}
	for _, g := range m.st.sortedGuests() {
		set := m.st.settings[g.ID]
		set.GuestID = g.ID
		if g.Owner == node || (set.Replication != nil && set.Replication.Target == node) {
			v.Guests = append(v.Guests, HAGuest{Guest: g, Settings: set})
		}
	}
	return v
}
