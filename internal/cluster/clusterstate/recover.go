package clusterstate

import (
	"errors"
	"slices"
)

// The transforms of recover and restore (step 8g-2, D8c and D19). They
// change the state outside the log: no entry type calls them (Apply never
// reaches this file), and the only callers are the stages of "skep-cluster
// recover" and "skep-cluster db restore", on a machine that is not part
// of a running node.

// Recovered is recover's transform (D8c): the epoch becomes newEpoch, and
// every member in drop that is in state joining is set to member, so that
// the leader does not go on adding it to the Raft configuration and the
// dropped-member step treats it like every other dropped member. Nothing
// else changes. It returns the IDs of the members that were joining. It
// can be repeated: the epoch is set, never raised.
func (m *Machine) Recovered(newEpoch uint64, drop []string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.st.epoch = newEpoch
	var joining []string
	for _, id := range drop {
		if mem, ok := m.st.members[id]; ok && mem.State == StateJoining {
			mem.State = StateMember
			m.st.members[id] = mem
			joining = append(joining, id)
		}
	}
	slices.Sort(joining)
	return joining
}

// Restored is restore's transform (D19): a new cluster ID; the epoch one
// higher; this node's member entry gets pin (the node key on disk now), no
// next pin, and address; every other member in state joining is set to
// member; every pending admission is removed. Users, guests, reservations,
// operation IDs, the applied index and the other indexes are kept.
func (m *Machine) Restored(clusterID, nodeID, pin, address string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	self, ok := m.st.members[nodeID]
	if !ok || self.State != StateMember {
		return errors.New("clusterstate: this node is not a member in state member of the restored state")
	}
	if !ValidNodeID(clusterID) || !ValidPin(pin) {
		return errors.New("clusterstate: the restored state needs a valid cluster ID and pin")
	}
	m.st.clusterID = clusterID
	m.st.epoch++
	self.Pin, self.NextPin, self.KeyAddIndex, self.Address = pin, "", 0, address
	m.st.members[nodeID] = self
	for id, mem := range m.st.members {
		if mem.State == StateJoining {
			mem.State = StateMember
			m.st.members[id] = mem
		}
	}
	m.st.pendings = map[string]Pending{}
	return nil
}

// Membership returns what the applied-membership file holds for the state
// now: the transforms change the membership without an entry, so their
// stage writes the file through the ordinary writer (D8d, D20).
func (m *Machine) Membership() Membership {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return Membership{ClusterID: m.st.clusterID, Epoch: m.st.epoch, Index: m.memIndex, Members: m.st.sortedMembers()}
}

// Refusal reports whether applying e now would refuse it, without
// changing anything (the leader's dropped-member step, D12, proposes only
// what the apply rule accepts). nil means it would apply.
func (m *Machine) Refusal(e Entry) error {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if err := m.levelRefusal(e.Type, e.Version); err != nil {
		return err
	}
	next := m.st.clone()
	_, err := next.apply(e, m.applied+1)
	return err
}
