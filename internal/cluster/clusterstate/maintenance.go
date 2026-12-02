package clusterstate

// applyMaintenance applies member.maintenance version 1 (step 8f-2, D1):
// it sets or clears a member's maintenance flag. The checks run in a fixed
// order, so every node refuses the same entry with the same code and text.
func (s *state) applyMaintenance(e Entry) (change, error) {
	var d MemberMaintenance
	if err := decodeOrStall(e, &d); err != nil {
		return change{}, err
	}
	mem, ok := s.members[d.NodeID]
	if !ok {
		return change{}, refuse(CodeNotFound, "node %s is not a member", d.NodeID)
	}
	if mem.State != StateMember {
		return change{}, refuse(CodeInvalid, "member %s is in state %s: maintenance is set only on a member", mem.Name, mem.State)
	}
	if d.On == mem.Maintenance {
		// The value the member already has: a success that changes
		// nothing (the guest entries' pattern).
		return change{unchanged: true}, nil
	}
	mem.Maintenance, mem.MaintenanceAt = d.On, 0
	kind := "member maintenance off"
	if d.On {
		mem.MaintenanceAt, kind = d.At, "member maintenance on"
	}
	s.members[d.NodeID] = mem
	return change{membership: true, events: []Event{{Kind: kind, NodeID: mem.ID, Name: mem.Name}}}, nil
}

// describeMaintenance is the entry's value for the cluster audit, "on" or
// "off": a text, so that a clear is not left out as an empty value (D4).
func describeMaintenance(e Entry) string {
	var d MemberMaintenance
	switch {
	case decodeData(e.Data, &d) != nil:
		return ""
	case d.On:
		return "on"
	}
	return "off"
}
