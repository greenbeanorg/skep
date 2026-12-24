package clusterstate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sync"
)

// Member states (ADR 0013 B1, amendment 1).
const (
	// StateJoining is a member entry created by join step 1. The node is
	// not a voter yet.
	StateJoining = "joining"
	// StateMember is a full member.
	StateMember = "member"
	// StateRemoving is a member being removed (removal step 0). Its keys
	// are accepted until the Raft configuration without it takes effect.
	StateRemoving = "removing"
)

// Member is one node's entry in the Skep membership (ADR 0013 B1).
type Member struct {
	// ID is the node ID, the UUID its agent created.
	ID string `json:"id"`
	// Name is the node's name.
	Name string `json:"name"`
	// Address is where other nodes reach it ("ip:8444"), or "" for a
	// single host without a listener.
	Address string `json:"address"`
	// Pin is the pin of the node key.
	Pin string `json:"pin"`
	// NextPin is the pin of the node's next key while it rotates (step
	// 8b-2b, D1); both pins are accepted as this node.
	NextPin string `json:"next_pin,omitempty"`
	// KeyAddIndex is the index of the member.key_add entry that set
	// NextPin; 0 without one.
	KeyAddIndex uint64 `json:"key_add_index,omitempty"`
	// APIPin is the pin of skep-api's node-to-node key. Empty until
	// step 8e creates that key.
	APIPin string `json:"api_pin,omitempty"`
	// State is the member's state.
	State string `json:"state"`
	// JoinedIndex is the log index of the join step 1 entry that created
	// this member entry; 0 for the founding member. The promotion rule
	// waits until every member has applied it.
	JoinedIndex uint64 `json:"joined_index,omitempty"`
	// JoinOp is the operation ID of that entry.
	JoinOp string `json:"join_op,omitempty"`
	// Maintenance is the member's maintenance flag and MaintenanceAt when
	// it was set (Unix seconds, 0 without it; step 8f-2, D1). They are not
	// in the applied-membership file.
	Maintenance   bool  `json:"maintenance,omitempty"`
	MaintenanceAt int64 `json:"maintenance_at,omitempty"`
}

// Pending is an admitted host that has not joined yet.
type Pending struct {
	NodeID  string `json:"node_id"`
	Name    string `json:"name"`
	Address string `json:"address"`
	Pin     string `json:"pin"`
	// ExpiresAt is in Unix seconds, by the clock of the leader that
	// proposed the entry.
	ExpiresAt int64 `json:"expires_at"`
	// OpID is the operation ID of the pending.create entry.
	OpID string `json:"op_id"`
}

// Stall says why the machine stopped applying entries.
type Stall struct {
	Index  uint64 `json:"index"`
	Reason string `json:"reason"`
}

// View is a copy of the replicated state.
type View struct {
	ClusterID string
	// Epoch is the membership epoch (ADR 0013 B4). It is 1 from
	// cluster.init until "recover" (step 8g) raises it.
	Epoch uint64
	// Members is sorted by ID.
	Members []Member
	// Pendings is sorted by node ID.
	Pendings []Pending
	// AppliedIndex is the index of the last entry the machine applied
	// (or refused, or found a duplicate). It is the machine's own, not the
	// library's, which also counts entries after a stall and the
	// library's own entries.
	AppliedIndex uint64
	// MembershipIndex is the index of the last entry that changed the
	// membership (not counting pending entries).
	MembershipIndex uint64
	// RemovedIndex is the index of the last member.removed entry
	// applied, 0 if none. Health on every member names the members whose
	// state machine has not reached it (decision D12 of step 8b-2a).
	RemovedIndex uint64
	// Stalled is set when the machine met an entry it cannot apply.
	Stalled *Stall
	// FeatureLevel is the cluster's feature level, 1 until it is raised
	// (step 8g-1, D13).
	FeatureLevel int
}

// Membership is what the applied-membership file holds (ADR 0013
// amendment 1, point 5): no pending entries.
type Membership struct {
	ClusterID string
	Epoch     uint64
	// Index is the log index this membership reflects.
	Index   uint64
	Members []Member
}

// MembershipWriter makes a new membership durable before the machine
// reports the entry that changed it as applied. An error stops the machine
// at that entry.
type MembershipWriter func(Membership) error

// AuditEntry is what the cluster audit records of one log entry this
// machine handled (D4 of step 8b-2b): applied, refused at apply, or a
// duplicate of an operation applied before.
type AuditEntry struct {
	Epoch, Index uint64
	Type         string
	Version      int
	OpID         string
	Actor        string
	Origin       string
	RequestID    string
	// Outcome is "applied", "refused" or "duplicate"; Reason says why an
	// entry was refused.
	Outcome string
	Reason  string
	// NodeID, Name, Address and Pins are what the entry names; At is its
	// own time (Unix seconds) where it has one.
	NodeID  string
	Name    string
	Address string
	Pins    []string
	At      int64
	// A user entry's user (D10 of step 8c-1): never a password hash.
	// Code is a refusal's code.
	UserID       string
	Username     string
	Role         string
	UserDisabled bool
	Code         string
	// Count and Usernames describe users.import.
	Count     int
	Usernames []string
	// A guest entry's guest (step 8d-1, D20): its ID, kind, name and
	// owner node.
	GuestID    string
	GuestKind  string
	GuestName  string
	GuestOwner string
	// A member entry's guests (step 8d-2, D7): the guests a member.join
	// version 2 adds; the counts a member.removing version 2 forgets, or
	// a member.removed removed.
	Guests           []JoinGuest
	GuestCount       int
	ReservationCount int
	// APIPin is a member.api_key entry's API pin (step 8e-1, D6).
	APIPin string
	// Maintenance is a member.maintenance entry's value, "on" or "off"
	// (step 8f-2, D4).
	Maintenance string
	// FeatureLevel is a cluster.feature_level entry's level (step 8g-1,
	// D14).
	FeatureLevel int
	// A planned move's entries (step 9b-1a, D6): the move, its two nodes,
	// and an ended move's result.
	MoveID     string
	MoveFrom   string
	MoveTo     string
	MoveResult string
}

// AuditWriter makes a log entry's record durable before the machine
// reports the entry as applied, and marks a snapshot installed past the
// audited index. An error stops the machine at that entry, as a failed
// write of the applied-membership file does.
type AuditWriter interface {
	AuditEntry(AuditEntry) error
	// AuditSnapshot gets the snapshot's member entries.
	AuditSnapshot(epoch, index uint64, members []Member) error
}

// Event is a membership event of an applied entry, for the log line every
// node writes (ADR 0013 B10; the cluster audit is the next run).
type Event struct {
	// Kind is for example "pending created" or "member joining".
	Kind   string
	NodeID string
	Name   string
}

// Result is the outcome of applying one entry.
type Result struct {
	// Duplicate is true when the entry's operation ID was applied
	// before; nothing changed.
	Duplicate bool
	// Err is why the entry changed nothing: it was refused by the
	// state (ErrRefused) or the machine is stalled (ErrStalled).
	Err error
	// Entry is the decoded entry, when it could be decoded.
	Entry Entry
	// Index is the entry's log index; OpIndex is, for a duplicate, the
	// index that applied the operation first.
	Index, OpIndex uint64
	// Events are the membership events the entry caused.
	Events []Event
	// Unchanged is true for a guest entry that was a success and changed
	// nothing (step 8d-1, D12–D15): its operation ID is recorded.
	Unchanged bool
}

// ErrStalled is returned once the machine has met an entry it cannot
// apply. It applies nothing after it (ADR 0013 B5: stop, never skip).
var ErrStalled = errors.New("the replicated state machine has stopped at an entry this build cannot apply")

// ErrRefused wraps the reason a well-formed entry changed nothing.
var ErrRefused = errors.New("entry refused")

// state is the replicated state proper.
type state struct {
	clusterID string
	epoch     uint64
	members   map[string]Member
	pendings  map[string]Pending
	// removedIndex is the index of the last member.removed entry.
	removedIndex uint64
	// users are the replicated users by ID (step 8c-1); usersIndex is
	// the index of the last entry that changed them.
	users      map[string]User
	usersIndex uint64
	// guests and reservations are the guest inventory (step 8d-1, D11);
	// guestsIndex is the index of the last entry that changed either.
	guests       map[string]Guest
	reservations map[string]Reservation
	guestsIndex  uint64
	// featureLevel is the cluster's feature level; 0 means 1 (step
	// 8g-1, D13).
	featureLevel int
	// settings are level 2's per-guest settings by guest ID (step 9a-1,
	// D1); empty below level 2.
	settings map[string]GuestSettings
}

func (s state) clone() state {
	return state{clusterID: s.clusterID, epoch: s.epoch, members: maps.Clone(s.members), pendings: maps.Clone(s.pendings),
		removedIndex: s.removedIndex, users: maps.Clone(s.users), usersIndex: s.usersIndex,
		guests: maps.Clone(s.guests), reservations: maps.Clone(s.reservations), guestsIndex: s.guestsIndex,
		featureLevel: s.featureLevel, settings: maps.Clone(s.settings)}
}

func (s state) sortedMembers() []Member {
	out := make([]Member, 0, len(s.members))
	for _, id := range slices.Sorted(maps.Keys(s.members)) {
		out = append(out, s.members[id])
	}
	return out
}

func (s state) sortedPendings() []Pending {
	out := make([]Pending, 0, len(s.pendings))
	for _, id := range slices.Sorted(maps.Keys(s.pendings)) {
		out = append(out, s.pendings[id])
	}
	return out
}

// Machine is the replicated state machine. Apply must be called with
// committed entries in log order; reads may come from any goroutine.
type Machine struct {
	mu sync.RWMutex
	st state
	// ops holds the operation IDs applied so far, with the index that
	// applied them; order lists them by that index, oldest first, and
	// forgot is set once one was forgotten (D8 of step 8c-1).
	ops       map[string]uint64
	order     []opAt
	forgot    bool
	applied   uint64
	memIndex  uint64
	stalled   *Stall
	writer    MembershipWriter
	audit     AuditWriter
	onApplied func()
	// onUsers is called, without the lock, after an entry that changed
	// the users and after a restore.
	onUsers func()
	// settingsIndex is the index of the last applied entry after which
	// level 2's per-guest settings differ, and after a restore the
	// snapshot's applied index (step 9a-2b, D1). It is kept here, not in
	// the replicated state: no snapshot format and no apply rule changes.
	// onSettings is called, without the lock, when it changes.
	settingsIndex uint64
	onSettings    func()
	// levels is the feature level table of the build that created the
	// machine (Levels; step 8g-1, D2).
	levels []map[string]int
}

// SetAuditWriter installs the cluster audit. It must be set before the
// first Apply or Restore.
func (m *Machine) SetAuditWriter(w AuditWriter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.audit = w
}

// auditOf describes entry e at index for the audit, by the state before
// it was applied (st) and after (next, nil when nothing changed).
func auditOf(st state, e Entry, index uint64, outcome, reason string) AuditEntry {
	epoch := st.epoch
	a := AuditEntry{Epoch: epoch, Index: index, Type: e.Type, Version: e.Version, OpID: e.OpID, Actor: e.Actor,
		Origin: e.Origin, RequestID: e.RequestID, Outcome: outcome, Reason: reason}
	if IsUserType(e.Type) {
		u := st.describeUser(e)
		a.UserID, a.Username, a.Role, a.UserDisabled, a.At, a.Count, a.Usernames = u.UserID, u.Username, u.Role, u.UserDisabled, u.At, u.Count, u.Usernames
	} else if IsGuestType(e.Type) {
		g := st.describeGuest(e)
		a.GuestID, a.GuestKind, a.GuestName, a.GuestOwner, a.At = g.GuestID, g.GuestKind, g.GuestName, g.GuestOwner, g.At
	} else if isLevelTwoGuestType(e.Type) {
		g := st.describeLevelTwoGuest(e)
		a.GuestID, a.GuestKind, a.GuestName, a.GuestOwner = g.GuestID, g.GuestKind, g.GuestName, g.GuestOwner
		if isMoveType(e.Type) {
			st.describeMove(e, &a)
		}
	} else {
		a.NodeID, a.Name, a.Address, a.Pins, a.At = st.describe(e)
		a.Guests, a.GuestCount, a.ReservationCount = st.describeGuests(e, outcome)
		if e.Type == TypeMemberAPIKey {
			var d MemberAPIKey
			if decodeData(e.Data, &d) == nil {
				a.APIPin = d.APIPin
			}
		}
		if e.Type == TypeMemberMaintenance {
			a.Maintenance = describeMaintenance(e)
		}
		if e.Type == TypeClusterFeatureLevel {
			var d struct {
				At int64 `json:"at"`
			}
			_ = json.Unmarshal(e.Data, &d)
			a.FeatureLevel, a.At = featureLevelOf(e), d.At
		}
	}
	if e.Type == TypeClusterInit && a.Epoch == 0 && outcome == "applied" {
		a.Epoch = 1
	}
	return a
}

// New returns an empty machine.
func New() *Machine {
	return &Machine{st: state{members: map[string]Member{}, pendings: map[string]Pending{}, users: map[string]User{},
		guests: map[string]Guest{}, reservations: map[string]Reservation{}}, ops: map[string]uint64{}, levels: Levels}
}

// SetMembershipWriter installs the writer of the applied-membership file.
// It must be set before the first Apply or Restore.
func (m *Machine) SetMembershipWriter(w MembershipWriter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.writer = w
}

// SetOnApplied installs a function called, without the machine's lock,
// after every entry that changed the membership or the pending entries,
// and after a restore. The listener uses it to close connections of keys
// that are no longer accepted.
func (m *Machine) SetOnApplied(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onApplied = f
}

// Apply applies the entry at the given log index.
func (m *Machine) Apply(index uint64, raw []byte) Result {
	res, notify := m.apply(index, raw)
	if notify != nil {
		notify()
	}
	return res
}

func (m *Machine) apply(index uint64, raw []byte) (Result, func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stalled != nil {
		return Result{Err: ErrStalled}, nil
	}
	stall := func(reason string) (Result, func()) {
		m.stalled = &Stall{Index: index, Reason: reason}
		return Result{Err: fmt.Errorf("%w: index %d: %s", ErrStalled, index, reason)}, m.onApplied
	}
	e, err := Decode(raw)
	if err != nil {
		return stall(err.Error())
	}
	max, ok := m.levels[len(m.levels)-1][e.Type]
	if !ok {
		return stall(fmt.Sprintf("entry type %q is unknown to this build", e.Type))
	}
	if e.Version > max {
		return stall(fmt.Sprintf("entry type %q has version %d; this build applies up to %d", e.Type, e.Version, max))
	}
	m.forget(index)
	if first, done := m.ops[e.OpID]; done {
		if m.audit != nil {
			if aerr := m.audit.AuditEntry(auditOf(m.st, e, index, "duplicate", "")); aerr != nil {
				return stall("cannot write the cluster audit: " + aerr.Error())
			}
		}
		m.applied = index
		return Result{Duplicate: true, Entry: e, Index: index, OpIndex: first}, nil
	}
	next := m.st.clone()
	// Step 8g-1, D4: an entry the cluster's current feature level does not
	// allow is refused, the same on every node.
	err = m.levelRefusal(e.Type, e.Version)
	var ch change
	switch {
	case err != nil:
	case e.Type == TypeClusterFeatureLevel:
		ch, err = next.applyFeatureLevel(e, len(m.levels))
	default:
		ch, err = next.apply(e, index)
	}
	var bad *malformedError
	if errors.As(err, &bad) {
		return stall(bad.Error())
	}
	if err != nil {
		// Refused: nothing changes, the same on every node.
		if m.audit != nil {
			a := auditOf(m.st, e, index, "refused", err.Error())
			a.Code = RefusalCode(err)
			if aerr := m.audit.AuditEntry(a); aerr != nil {
				return stall("cannot write the cluster audit: " + aerr.Error())
			}
		}
		m.applied = index
		return Result{Err: fmt.Errorf("%w: %w", ErrRefused, err), Entry: e, Index: index}, nil
	}
	if ch.membership && m.writer != nil {
		rec := Membership{ClusterID: next.clusterID, Epoch: next.epoch, Index: index, Members: next.sortedMembers()}
		if werr := m.writer(rec); werr != nil {
			// The entry is not applied and not reported as applied
			// (ADR 0013 amendment 1, point 5).
			return stall("cannot write the applied-membership file: " + werr.Error())
		}
	}
	if m.audit != nil {
		a := auditOf(m.st, e, index, "applied", "")
		a.Epoch = next.epoch
		if aerr := m.audit.AuditEntry(a); aerr != nil {
			// The record is written before the index is reported as
			// applied, next to the applied-membership file's rule.
			return stall("cannot write the cluster audit: " + aerr.Error())
		}
	}
	settings := !settingsEqual(m.st.settings, next.settings)
	if settings {
		m.settingsIndex = index
	}
	m.st = next
	m.ops[e.OpID] = index
	m.order = append(m.order, opAt{index: index, op: e.OpID})
	m.applied = index
	if ch.membership {
		m.memIndex = index
	}
	var notify func()
	if ch.membership || ch.pending {
		notify = m.onApplied
	}
	if settings && m.onSettings != nil {
		f, n := notify, m.onSettings
		notify = func() {
			if f != nil {
				f()
			}
			n()
		}
	}
	if ch.users && m.onUsers != nil {
		f, n := notify, m.onUsers
		notify = func() {
			if f != nil {
				f()
			}
			n()
		}
	}
	return Result{Entry: e, Events: ch.events, Index: index, Unchanged: ch.unchanged}, notify
}

// change says what an applied entry changed.
type change struct {
	membership bool
	pending    bool
	users      bool
	events     []Event
	// unchanged is a guest entry's success that changed nothing.
	unchanged bool
}

// malformedError is data a build that supports the version cannot read:
// the log is not what this build would have written, so it stops.
type malformedError struct{ err error }

func (e *malformedError) Error() string { return e.err.Error() }

func decodeOrStall(e Entry, v any) error {
	if err := decodeData(e.Data, v); err != nil {
		return &malformedError{fmt.Errorf("%s data: %w", e.Type, err)}
	}
	return nil
}

// checkMemberValues checks the values of a member entry.
func checkMemberValues(mem Member, needAddress bool) error {
	switch {
	case !ValidNodeID(mem.ID):
		return fmt.Errorf("node ID %q is not a node ID", mem.ID)
	case !ValidName(mem.Name):
		return fmt.Errorf("node name %q is not valid", mem.Name)
	case !ValidPin(mem.Pin):
		return fmt.Errorf("pin %q is not a key pin", mem.Pin)
	case mem.APIPin != "":
		return errors.New("an API pin is not accepted before step 8e")
	case mem.Maintenance || mem.MaintenanceAt != 0:
		return errors.New("a new member is not in maintenance")
	case mem.Address == "" && needAddress:
		return errors.New("an address is required")
	}
	if mem.Address != "" {
		if err := CheckAddress(mem.Address); err != nil {
			return err
		}
	}
	return nil
}

// conflict returns why a new node with these values would duplicate a
// member or a pending entry, ignoring the pending entry of skipPending.
func (s state) conflict(id, name, address, pin, skipPending string) error {
	for _, mem := range s.sortedMembers() {
		switch {
		case mem.ID == id:
			return fmt.Errorf("node ID %s is already a member (%s)", id, mem.Name)
		case mem.Name == name:
			return fmt.Errorf("the name %s belongs to member %s", name, mem.ID)
		case address != "" && mem.Address == address:
			return fmt.Errorf("the address %s belongs to member %s", address, mem.Name)
		case mem.Pin == pin || (mem.NextPin != "" && mem.NextPin == pin):
			return fmt.Errorf("the pin %s belongs to member %s", pin, mem.Name)
		}
	}
	for _, p := range s.sortedPendings() {
		if p.NodeID == skipPending {
			continue
		}
		switch {
		case p.NodeID == id:
			return fmt.Errorf("node ID %s is already pending (%s)", id, p.Name)
		case p.Name == name:
			return fmt.Errorf("the name %s belongs to the pending entry of %s", name, p.NodeID)
		case p.Address == address:
			return fmt.Errorf("the address %s belongs to the pending entry of %s", address, p.Name)
		case p.Pin == pin:
			return fmt.Errorf("the pin %s belongs to the pending entry of %s", pin, p.Name)
		}
	}
	return nil
}

func (s *state) apply(e Entry, index uint64) (change, error) {
	if e.Type != TypeClusterInit && s.clusterID == "" {
		return change{}, errors.New("the cluster does not exist yet")
	}
	if IsUserType(e.Type) {
		return s.applyUser(e, index)
	}
	if IsGuestType(e.Type) {
		return s.applyGuest(e, index)
	}
	if isLevelTwoGuestType(e.Type) {
		return s.applyLevelTwoGuest(e, index)
	}
	if e.Type == TypeMemberAPIKey {
		return s.applyAPIKey(e)
	}
	if e.Type == TypeMemberMaintenance {
		return s.applyMaintenance(e)
	}
	switch e.Type {
	case TypeClusterInit:
		var d ClusterInit
		if err := decodeOrStall(e, &d); err != nil {
			return change{}, err
		}
		if s.clusterID != "" {
			return change{}, fmt.Errorf("the cluster already exists (%s)", s.clusterID)
		}
		if !ValidNodeID(d.ClusterID) {
			return change{}, fmt.Errorf("cluster ID %q is not a UUID", d.ClusterID)
		}
		if err := checkMemberValues(d.Member, false); err != nil {
			return change{}, err
		}
		if d.Member.State != StateMember || d.Member.JoinedIndex != 0 || d.Member.JoinOp != "" {
			return change{}, errors.New("the founding member must be in state member")
		}
		s.clusterID, s.epoch = d.ClusterID, 1
		s.members[d.Member.ID] = d.Member
		return change{membership: true, events: []Event{{Kind: "member", NodeID: d.Member.ID, Name: d.Member.Name}}}, nil

	case TypeMemberAddress:
		var d MemberAddress
		if err := decodeOrStall(e, &d); err != nil {
			return change{}, err
		}
		mem, ok := s.members[d.NodeID]
		if !ok {
			return change{}, fmt.Errorf("node %s is not a member", d.NodeID)
		}
		if len(s.members) != 1 || len(s.pendings) != 0 {
			return change{}, errors.New("a member's address is changed only while it is the only member and nothing is pending")
		}
		if d.Address != "" {
			if err := CheckAddress(d.Address); err != nil {
				return change{}, err
			}
		}
		mem.Address = d.Address
		s.members[d.NodeID] = mem
		return change{membership: true}, nil

	case TypePendingCreate:
		var d PendingCreate
		if err := decodeOrStall(e, &d); err != nil {
			return change{}, err
		}
		if err := checkMemberValues(Member{ID: d.NodeID, Name: d.Name, Address: d.Address, Pin: d.Pin}, true); err != nil {
			return change{}, err
		}
		if d.ExpiresAt <= 0 {
			return change{}, errors.New("a pending entry needs an expiry time")
		}
		for _, mem := range s.sortedMembers() {
			// An admission and the join answer carry one pin per
			// node, and their formats do not change: no admission
			// while a member rotates its key (step 8b-2b, D1;
			// amendment 3, B5).
			if mem.NextPin != "" {
				return change{}, fmt.Errorf("member %s is rotating its key: no admission until the rotation has finished", mem.Name)
			}
			// An admission lists every member, the one being removed
			// too, and the joining node would accept that key.
			if mem.State == StateRemoving {
				return change{}, fmt.Errorf("member %s is being removed: no admission until its removal has finished", mem.Name)
			}
			if mem.Address == "" {
				return change{}, fmt.Errorf("member %s has no address: nobody could join it", mem.Name)
			}
		}
		if err := s.conflict(d.NodeID, d.Name, d.Address, d.Pin, ""); err != nil {
			return change{}, err
		}
		s.pendings[d.NodeID] = Pending{NodeID: d.NodeID, Name: d.Name, Address: d.Address, Pin: d.Pin, ExpiresAt: d.ExpiresAt, OpID: e.OpID}
		return change{pending: true, events: []Event{{Kind: "pending created", NodeID: d.NodeID, Name: d.Name}}}, nil

	case TypePendingWithdraw:
		var d PendingWithdraw
		if err := decodeOrStall(e, &d); err != nil {
			return change{}, err
		}
		p, ok := s.pendings[d.NodeID]
		if !ok || p.Name != d.Name {
			return change{}, fmt.Errorf("there is no pending entry for %s (%s)", d.Name, d.NodeID)
		}
		delete(s.pendings, d.NodeID)
		return change{pending: true, events: []Event{{Kind: "pending withdrawn", NodeID: p.NodeID, Name: p.Name}}}, nil

	case TypePendingExpire:
		var d PendingExpire
		if err := decodeOrStall(e, &d); err != nil {
			return change{}, err
		}
		p, ok := s.pendings[d.NodeID]
		if !ok || p.ExpiresAt != d.ExpiresAt {
			return change{}, fmt.Errorf("there is no pending entry for %s expiring at %d", d.NodeID, d.ExpiresAt)
		}
		if d.At < p.ExpiresAt {
			return change{}, fmt.Errorf("the pending entry of %s expires at %d, after %d", p.Name, p.ExpiresAt, d.At)
		}
		delete(s.pendings, d.NodeID)
		return change{pending: true, events: []Event{{Kind: "pending expired", NodeID: p.NodeID, Name: p.Name}}}, nil

	case TypeMemberJoin:
		// Each version is decoded strictly into its own struct (D2): a
		// version 1 entry with a guests field is malformed.
		var d MemberJoin
		var guests []JoinGuest
		if e.Version == 2 {
			var d2 MemberJoinV2
			if err := decodeOrStall(e, &d2); err != nil {
				return change{}, err
			}
			d, guests = MemberJoin{NodeID: d2.NodeID, Pin: d2.Pin, At: d2.At}, d2.Guests
		} else if err := decodeOrStall(e, &d); err != nil {
			return change{}, err
		}
		p, ok := s.pendings[d.NodeID]
		if !ok {
			return change{}, fmt.Errorf("there is no pending entry for %s", d.NodeID)
		}
		if d.Pin != p.Pin {
			return change{}, fmt.Errorf("the pin %s is not the pending entry's", d.Pin)
		}
		if d.At >= p.ExpiresAt {
			return change{}, fmt.Errorf("the pending entry of %s expired at %d (join at %d)", p.Name, p.ExpiresAt, d.At)
		}
		if err := s.conflict(p.NodeID, p.Name, p.Address, p.Pin, p.NodeID); err != nil {
			return change{}, err
		}
		// Version 2 (D3): the guests' checks a to f, then they are added
		// with the member entry.
		if e.Version == 2 {
			if err := s.checkJoinGuests(guests); err != nil {
				return change{}, err
			}
			s.addJoinGuests(p.NodeID, guests, index, d.At)
		}
		delete(s.pendings, d.NodeID)
		s.members[p.NodeID] = Member{ID: p.NodeID, Name: p.Name, Address: p.Address, Pin: p.Pin,
			State: StateJoining, JoinedIndex: index, JoinOp: e.OpID}
		return change{membership: true, pending: true, events: []Event{
			{Kind: "pending used", NodeID: p.NodeID, Name: p.Name},
			{Kind: "member joining", NodeID: p.NodeID, Name: p.Name},
		}}, nil

	case TypeMemberPromoted:
		var d MemberPromoted
		if err := decodeOrStall(e, &d); err != nil {
			return change{}, err
		}
		mem, ok := s.members[d.NodeID]
		if !ok {
			return change{}, fmt.Errorf("node %s is not a member", d.NodeID)
		}
		if mem.State != StateJoining {
			return change{}, fmt.Errorf("member %s is in state %s, not joining", mem.Name, mem.State)
		}
		mem.State = StateMember
		s.members[d.NodeID] = mem
		return change{membership: true, events: []Event{{Kind: "member", NodeID: mem.ID, Name: mem.Name}}}, nil

	case TypeMemberRemoving:
		var d MemberRemoving
		var d2 MemberRemovingV2
		if e.Version == 2 {
			if err := decodeOrStall(e, &d2); err != nil {
				return change{}, err
			}
			if d2.Guests < 0 || d2.Reservations < 0 || d2.Guests+d2.Reservations == 0 {
				return change{}, refuse(CodeInvalid, "a removal that forgets guests needs counts above 0 (version 1 is the removal of a member that owns nothing)")
			}
			d.NodeID = d2.NodeID
		} else if err := decodeOrStall(e, &d); err != nil {
			return change{}, err
		}
		mem, ok := s.members[d.NodeID]
		if !ok {
			return change{}, fmt.Errorf("node %s is not a member", d.NodeID)
		}
		if len(d.ForgetGuests) != 0 {
			return change{}, errors.New("guest entries cannot be named in this version of the entry (the guest inventory comes with step 8d)")
		}
		if mem.State == StateRemoving {
			return change{}, fmt.Errorf("member %s is already being removed", mem.Name)
		}
		if e.Version == 2 {
			// Step 8d-2, D5: the member owns exactly what the operator
			// confirmed.
			if err := s.refuseRemovingV2(mem, d2); err != nil {
				return change{}, err
			}
		} else if g, r := s.ownsGuests(mem.ID); g+r > 0 {
			// Version 1 is the removal of a member that owns nothing,
			// refused with 8d-1's text unchanged (every node records the
			// same reason, whatever its build).
			return change{}, fmt.Errorf("member %s owns %d guests and %d name reservations in the inventory; it cannot be removed while it owns any (step 8d-2 brings --forget-guests)", mem.Name, g, r)
		}
		// Decision D7a: no removal of another member while one joins.
		for _, other := range s.sortedMembers() {
			if other.ID != mem.ID && other.State == StateJoining {
				return change{}, fmt.Errorf("member %s is joining; %s cannot be removed until that join has finished or %s is removed", other.Name, mem.Name, other.Name)
			}
		}
		// Decision D5g: never the last member that is not being removed.
		rest := 0
		for _, other := range s.sortedMembers() {
			if other.ID != mem.ID && other.State != StateRemoving {
				rest++
			}
		}
		if rest == 0 {
			return change{}, fmt.Errorf("%s is the only member that is not being removed", mem.Name)
		}
		mem.State = StateRemoving
		s.members[d.NodeID] = mem
		ch := change{membership: true, events: []Event{{Kind: "member removing", NodeID: mem.ID, Name: mem.Name}}}
		// Decision D7b: every pending admission is withdrawn in the same
		// apply, so an admission issued before a removal is void.
		for _, p := range s.sortedPendings() {
			delete(s.pendings, p.NodeID)
			ch.pending = true
			ch.events = append(ch.events, Event{Kind: "pending withdrawn", NodeID: p.NodeID, Name: p.Name})
		}
		return ch, nil

	case TypeMemberRemoved:
		var d MemberRemoved
		if err := decodeOrStall(e, &d); err != nil {
			return change{}, err
		}
		mem, ok := s.members[d.NodeID]
		if !ok {
			return change{}, fmt.Errorf("node %s is not a member", d.NodeID)
		}
		if mem.State != StateRemoving {
			return change{}, fmt.Errorf("member %s is in state %s, not removing", mem.Name, mem.State)
		}
		// Both pins of the node go with its entry.
		delete(s.members, d.NodeID)
		s.removedIndex = index
		// Step 8d-2, D6 (the fifth change in place, ADR 0013 amendment
		// 7): the node's guests and reservations go too. A removing
		// member owns any only after a member.removing version 2, which
		// a build before this step stops at; in every other log there
		// is nothing to remove.
		s.forgetOwner(mem.ID, index)
		// ADR 0014 amendment 1 (F1): settings that replicate to the node
		// are cleared; their guests stay. None exist at level 1.
		s.forgetTarget(mem.ID)
		return change{membership: true, events: []Event{{Kind: "member removed", NodeID: mem.ID, Name: mem.Name}}}, nil

	case TypeMemberKeyAdd:
		var d MemberKeyAdd
		if err := decodeOrStall(e, &d); err != nil {
			return change{}, err
		}
		mem, ok := s.members[d.NodeID]
		if !ok {
			return change{}, fmt.Errorf("node %s is not a member", d.NodeID)
		}
		if mem.State != StateMember {
			return change{}, fmt.Errorf("member %s is in state %s, not member", mem.Name, mem.State)
		}
		if !ValidPin(d.NextPin) {
			return change{}, fmt.Errorf("next pin %q is not a key pin", d.NextPin)
		}
		for _, other := range s.sortedMembers() {
			switch {
			case other.NextPin != "":
				return change{}, fmt.Errorf("member %s is rotating its key: one rotation in the cluster at a time", other.Name)
			case other.State == StateJoining:
				return change{}, fmt.Errorf("member %s is joining: no key rotation until that join has finished", other.Name)
			case other.Pin == d.NextPin:
				return change{}, fmt.Errorf("the pin %s belongs to member %s", d.NextPin, other.Name)
			}
		}
		if len(s.pendings) != 0 {
			return change{}, errors.New("an admission is pending: no key rotation until it is used, withdrawn or expired")
		}
		mem.NextPin, mem.KeyAddIndex = d.NextPin, index
		s.members[d.NodeID] = mem
		return change{membership: true, events: []Event{{Kind: "member key rotation started", NodeID: mem.ID, Name: mem.Name}}}, nil

	case TypeMemberKeyDone:
		var d MemberKeyDone
		if err := decodeOrStall(e, &d); err != nil {
			return change{}, err
		}
		mem, ok := s.members[d.NodeID]
		if !ok {
			return change{}, fmt.Errorf("node %s is not a member", d.NodeID)
		}
		if mem.NextPin == "" {
			return change{}, fmt.Errorf("member %s is not rotating its key", mem.Name)
		}
		if d.AddIndex != mem.KeyAddIndex {
			return change{}, fmt.Errorf("the rotation of member %s began at index %d, not %d", mem.Name, mem.KeyAddIndex, d.AddIndex)
		}
		kind := ""
		switch d.Keep {
		case KeepNew:
			mem.Pin, kind = mem.NextPin, "member key rotated"
		case KeepOld:
			kind = "member key rotation aborted"
		default:
			return change{}, fmt.Errorf("keep %q is neither %q nor %q", d.Keep, KeepNew, KeepOld)
		}
		mem.NextPin, mem.KeyAddIndex = "", 0
		s.members[d.NodeID] = mem
		return change{membership: true, events: []Event{{Kind: kind, NodeID: mem.ID, Name: mem.Name}}}, nil
	}
	// A type a build declares in Supported without a case here changes
	// nothing (as in step 8a); TestEveryTypeHasAnApplyStep keeps every
	// type of this build in the switch.
	return change{}, nil
}

// View returns a copy of the state.
func (m *Machine) View() View {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.viewLocked()
}

// ViewAndOp returns the view and the index that applied an operation ID,
// read under one lock: a decision from both never sees an entry in one
// and not yet in the other.
func (m *Machine) ViewAndOp(opID string) (View, uint64, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	i, ok := m.ops[opID]
	return m.viewLocked(), i, ok
}

// viewLocked builds the view; m.mu is held.
func (m *Machine) viewLocked() View {
	v := View{ClusterID: m.st.clusterID, Epoch: m.st.epoch, AppliedIndex: m.applied, MembershipIndex: m.memIndex,
		RemovedIndex: m.st.removedIndex, Members: m.st.sortedMembers(), Pendings: m.st.sortedPendings(), FeatureLevel: m.st.level()}
	if m.stalled != nil {
		s := *m.stalled
		v.Stalled = &s
	}
	return v
}

// Member returns one member's entry.
func (m *Machine) Member(id string) (Member, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mem, ok := m.st.members[id]
	return mem, ok
}

// OpIndex returns the index that applied an operation ID, and whether one
// did (a refused entry applies nothing).
func (m *Machine) OpIndex(opID string) (uint64, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	i, ok := m.ops[opID]
	return i, ok
}

// AppliedIndex returns the machine's own applied index and whether it is
// stalled.
func (m *Machine) AppliedIndex() (uint64, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.applied, m.stalled != nil
}

// snapshotFormat is the version of the snapshot encoding. Format 1 (step
// 8a) has no pending entries and no epoch; format 2 (8b-1) no removal
// index; format 3 (8b-2a) no next pin; format 4 (8b-2b) no users and no
// forgotten operation IDs; format 5 (8c-1) no guests; format 6 (8d-1) no
// API pin (format 7, step 8e-1, D5, is written only once a member has
// one; the members already carry the field); format 7 no maintenance flag
// (format 8, step 8f-2, D3, is written only while a member is in
// maintenance); format 8 no feature level (format 9, step 8g-1, D13, was
// written only while the level was above 1); format 9 no guest settings
// (format 10, step 9a-1, D3, is written only while the level is 2 or
// above; this build writes no format 9). All are still read.
//
// Within 0.3's development, format 10 gains fields step by step (ADR 0014
// amendment 1): a development build reads a format-10 snapshot of an
// earlier development build of Milestone 9, not the reverse. Format 10 is
// fixed at the 0.3 release.
const (
	snapshotFormatAPIPin      = 7
	snapshotFormatMaintenance = 8
	snapshotFormat            = 10
)

type snapshot struct {
	Format          int               `json:"format"`
	ClusterID       string            `json:"cluster_id"`
	Epoch           uint64            `json:"epoch,omitempty"`
	Members         []Member          `json:"members"`
	Pendings        []Pending         `json:"pendings,omitempty"`
	Ops             map[string]uint64 `json:"ops"`
	Applied         uint64            `json:"applied"`
	MembershipIndex uint64            `json:"membership_index,omitempty"`
	RemovedIndex    uint64            `json:"removed_index,omitempty"`
	// Format 5 (step 8c-1): the users, the users index, and whether an
	// operation ID was forgotten.
	Users      []User `json:"users,omitempty"`
	UsersIndex uint64 `json:"users_index,omitempty"`
	Forgot     bool   `json:"forgot,omitempty"`
	// Format 6 (step 8d-1, D19): the guests, the reservations and the
	// guests index. A guest's flag is computed, never written.
	Guests       []Guest       `json:"guests,omitempty"`
	Reservations []Reservation `json:"reservations,omitempty"`
	GuestsIndex  uint64        `json:"guests_index,omitempty"`
	// Format 9 (step 8g-1, D13): the feature level, only above 1.
	FeatureLevel int `json:"feature_level,omitempty"`
	// Format 10 (step 9a-1, D3): level 2's per-guest settings, each only
	// when set.
	GuestSettings []GuestSettings `json:"guest_settings,omitempty"`
	// Stalled is read from snapshots written by the first 8a build and
	// ignored; it is never written. A stall belongs to the running build,
	// not to the state: a later build that can apply the entry must.
	Stalled *Stall `json:"stalled,omitempty"`
}

// ErrSnapshotWhileStalled is returned by Snapshot on a stalled machine. The
// library then takes no snapshot, so it never truncates the log past the
// entry the machine stopped at, and a build that can apply it still finds
// it and everything after it in the log.
var ErrSnapshotWhileStalled = errors.New("clusterstate: no snapshot while the state machine is stopped at an entry it cannot apply")

// Snapshot returns the state encoded for a snapshot. It refuses while the
// machine is stalled.
func (m *Machine) Snapshot() ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.stalled != nil {
		return nil, fmt.Errorf("%w (index %d)", ErrSnapshotWhileStalled, m.stalled.Index)
	}
	// Format 2 while no member was ever removed, so that a build of 8b-1
	// in a cluster being upgraded can still read a snapshot sent to it;
	// format 4 only while a member has a next pin (step 8b-2b).
	format := 3
	if m.st.removedIndex == 0 {
		format = 2
	}
	for _, mem := range m.st.members {
		if mem.NextPin != "" {
			format = 4
		}
	}
	s := snapshot{Format: format, ClusterID: m.st.clusterID, Epoch: m.st.epoch, Ops: maps.Clone(m.ops),
		Applied: m.applied, MembershipIndex: m.memIndex, RemovedIndex: m.st.removedIndex, Members: m.st.sortedMembers(), Pendings: m.st.sortedPendings()}
	// Format 5 only once the state holds users or has forgotten an
	// operation ID (D9 of step 8c-1), so that an 8b-2b build still reads
	// a snapshot of a cluster without users.
	if len(m.st.users) > 0 || m.st.usersIndex > 0 || m.forgot {
		s.Format, s.Users, s.UsersIndex, s.Forgot = 5, m.st.sortedUsers(), m.st.usersIndex, m.forgot
	}
	// Format 6 only once a guest or a reservation exists or the guests
	// index is above 0 (D19), so that an 8c build reads a snapshot of a
	// cluster that never had a guest.
	apiPin, maintenance := false, false
	for _, mem := range m.st.members {
		apiPin = apiPin || mem.APIPin != ""
		maintenance = maintenance || mem.Maintenance
	}
	if len(m.st.guests) > 0 || len(m.st.reservations) > 0 || m.st.guestsIndex > 0 || apiPin || maintenance {
		s.Format, s.Users, s.UsersIndex, s.Forgot = 6, m.st.sortedUsers(), m.st.usersIndex, m.forgot
		s.Guests, s.Reservations, s.GuestsIndex = m.st.sortedGuests(), m.st.sortedReservations(), m.st.guestsIndex
		for i := range s.Guests {
			s.Guests[i].Flagged = false
		}
	}
	// Format 7 only once a member has an API pin (step 8e-1, D5), so that
	// an 8d build reads a snapshot of a cluster that has none.
	if apiPin {
		s.Format = snapshotFormatAPIPin
	}
	// Format 8 only while a member is in maintenance (step 8f-2, D3), so
	// that an 8f-1 build reads a snapshot of a cluster without one.
	if maintenance {
		s.Format = snapshotFormatMaintenance
	}
	// Format 10 only while the feature level is 2 or above (step 9a-1, D3;
	// format 9 of step 8g-1 before it), so that an earlier build reads a
	// level-1 cluster's snapshot. It carries everything format 6 does.
	if m.st.level() > 1 {
		if s.Format < 6 {
			s.Format, s.Users, s.UsersIndex, s.Forgot = 6, m.st.sortedUsers(), m.st.usersIndex, m.forgot
			s.Guests, s.Reservations, s.GuestsIndex = m.st.sortedGuests(), m.st.sortedReservations(), m.st.guestsIndex
			for i := range s.Guests {
				s.Guests[i].Flagged = false
			}
		}
		s.Format, s.FeatureLevel, s.GuestSettings = snapshotFormat, m.st.level(), m.st.sortedSettings()
		if len(s.GuestSettings) == 0 {
			s.GuestSettings = nil
		}
	}
	return json.Marshal(s)
}

// SnapshotInfo is what a snapshot says about itself.
type SnapshotInfo struct {
	Format    int    `json:"format"`
	ClusterID string `json:"cluster_id"`
	Applied   uint64 `json:"applied"`
}

// ReadSnapshotInfo reads a snapshot's format, cluster ID and applied index
// from its bytes, so that they belong to exactly this snapshot (the
// machine may have applied entries since).
func ReadSnapshotInfo(b []byte) (SnapshotInfo, error) {
	var i SnapshotInfo
	if err := json.Unmarshal(b, &i); err != nil {
		return SnapshotInfo{}, fmt.Errorf("clusterstate: snapshot: %w", err)
	}
	return i, nil
}

// Restore replaces the state with a snapshot's. A snapshot changes the
// membership too: the applied-membership file is written first, by the
// same rules as for an entry, and a failed write leaves the state as it
// was and returns the error.
//
// A snapshot above the feature levels of the machine's table is refused and
// stops the machine (step 9a-1, D7): the node shows it as a stopped apply,
// with both levels, until a restore it can honour.
func (m *Machine) Restore(r io.Reader) error {
	raw, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("clusterstate: restore: %w", err)
	}
	// The level is read first and leniently, so that a snapshot of a
	// later build is named by its level even where its format or its
	// fields are unknown here.
	var head struct {
		Applied      uint64 `json:"applied"`
		FeatureLevel int    `json:"feature_level"`
	}
	if json.Unmarshal(raw, &head) == nil && head.FeatureLevel > len(m.levels) {
		// Step 8g-1, D3's rule for a snapshot: a build never goes on at
		// a level it cannot honour.
		reason := fmt.Sprintf("the snapshot is at feature level %d; this build supports feature levels up to %d: upgrade this node", head.FeatureLevel, len(m.levels))
		m.mu.Lock()
		m.stalled = &Stall{Index: head.Applied, Reason: reason}
		m.mu.Unlock()
		return fmt.Errorf("clusterstate: %s", reason)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var s snapshot
	if err := dec.Decode(&s); err != nil {
		return fmt.Errorf("clusterstate: restore: %w", err)
	}
	if s.Format < 1 || s.Format > snapshotFormat {
		return fmt.Errorf("clusterstate: snapshot format %d is unknown to this build", s.Format)
	}
	if s.FeatureLevel < 0 {
		return fmt.Errorf("clusterstate: the snapshot is at feature level %d", s.FeatureLevel)
	}
	st := state{clusterID: s.ClusterID, epoch: s.Epoch, members: map[string]Member{}, pendings: map[string]Pending{}, removedIndex: s.RemovedIndex,
		users: map[string]User{}, usersIndex: s.UsersIndex,
		guests: map[string]Guest{}, reservations: map[string]Reservation{}, guestsIndex: s.GuestsIndex, featureLevel: s.FeatureLevel}
	for _, u := range s.Users {
		st.users[u.ID] = u
	}
	for _, g := range s.Guests {
		g.Flagged = false
		st.guests[g.ID] = g
	}
	for _, r := range s.Reservations {
		st.reservations[resKey(r.Kind, r.Name)] = r
	}
	for _, g := range s.GuestSettings {
		if st.settings == nil {
			st.settings = map[string]GuestSettings{}
		}
		st.settings[g.GuestID] = g
	}
	if s.Format == 1 && st.clusterID != "" {
		st.epoch = 1
	}
	for _, mem := range s.Members {
		st.members[mem.ID] = mem
	}
	for _, p := range s.Pendings {
		st.pendings[p.NodeID] = p
	}
	if s.Ops == nil {
		s.Ops = map[string]uint64{}
	}
	memIndex := s.MembershipIndex
	if memIndex == 0 && st.clusterID != "" {
		// A format 1 snapshot does not say; its applied index is an
		// upper bound, and the file is never written back to a lower
		// one anyway.
		memIndex = s.Applied
	}
	m.mu.Lock()
	if m.writer != nil && st.clusterID != "" {
		rec := Membership{ClusterID: st.clusterID, Epoch: st.epoch, Index: memIndex, Members: st.sortedMembers()}
		if err := m.writer(rec); err != nil {
			m.mu.Unlock()
			return fmt.Errorf("clusterstate: restore: cannot write the applied-membership file: %w", err)
		}
	}
	if m.audit != nil && st.clusterID != "" {
		if err := m.audit.AuditSnapshot(st.epoch, s.Applied, st.sortedMembers()); err != nil {
			m.mu.Unlock()
			return fmt.Errorf("clusterstate: restore: cannot write the cluster audit: %w", err)
		}
	}
	// s.Stalled is ignored: this build applies again whatever stalled an
	// earlier one, and stalls again by itself if it cannot.
	m.st, m.ops, m.applied, m.memIndex, m.stalled = st, s.Ops, s.Applied, memIndex, nil
	m.order, m.forgot = orderOf(s.Ops), s.Forgot
	// The settings may have changed at any entry up to the snapshot.
	m.settingsIndex = max(m.settingsIndex+1, s.Applied)
	notify, users, settings := m.onApplied, m.onUsers, m.onSettings
	m.mu.Unlock()
	if notify != nil {
		notify()
	}
	if users != nil {
		users()
	}
	if settings != nil {
		settings()
	}
	return nil
}
