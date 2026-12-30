package service

import (
	"fmt"
	"sort"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
)

// checkUnprotected is the health check of HA guests that no other node
// could take over; it is on the owner's node, and never critical.
const checkUnprotected = "ha_unprotected"

// unprotectedAfter is how long a guest is unprotected before health says
// so: a move makes it so for a moment.
const unprotectedAfter = 2 * time.Minute

// maxUnprotected is the most guests the check names.
const maxUnprotected = 5

// whyUnprotected says what an HA guest lacks, "" when nothing.
func whyUnprotected(g clusterstate.HAGuest, view clusterstate.View, voters int) string {
	r := g.Settings.Replication
	if r == nil {
		return "it is not replicated"
	}
	name, member := r.Target, false
	if m, ok := memberOf(view, r.Target); ok {
		name, member = m.Name, m.State == clusterstate.StateMember
	}
	if !member {
		return "its replication target " + name + " is not a member"
	}
	ready, missing := false, 0
	for _, rr := range g.Settings.ReplicaReady {
		if rr.Target == r.Target {
			ready, missing = rr.Ready, len(rr.MissingBridges)
		}
	}
	switch {
	case !ready:
		return "the replica on " + name + " is not ready"
	case missing > 0:
		return name + " lacks bridges it uses"
	case voters < haVoters:
		return fmt.Sprintf("the cluster has %d voters and HA needs %d", voters, haVoters)
	}
	return ""
}

// watchProtection notes since when each HA guest of this node is not
// protected, and returns why, by guest name and ID.
func (s *Service) watchProtection() map[string]string {
	view, ha := s.machine.View(), s.machine.HA(s.cfg.NodeID)
	voters := -1
	why := map[string]string{}
	now := s.now()
	s.haMu.Lock()
	defer s.haMu.Unlock()
	for _, g := range ha.Guests {
		if g.Guest.Owner != s.cfg.NodeID || !g.Settings.HighlyAvailable() {
			continue
		}
		if voters < 0 {
			voters = len(leaseRaft{s}.Voters())
		}
		if w := whyUnprotected(g, view, voters); w != "" {
			why[g.Guest.ID] = g.Guest.Name + " (" + g.Guest.ID + "): " + w
			if _, known := s.unprotected[g.Guest.ID]; !known {
				if s.unprotected == nil {
					s.unprotected = map[string]time.Time{}
				}
				s.unprotected[g.Guest.ID] = now
			}
		}
	}
	for id, since := range s.unprotected {
		if why[id] == "" {
			delete(s.unprotected, id)
		} else if now.Sub(since) < unprotectedAfter {
			delete(why, id)
		}
	}
	return why
}

// unprotectedProblem is the check's text.
func (s *Service) unprotectedProblem() string {
	var list []string
	for _, w := range s.watchProtection() {
		list = append(list, w)
	}
	if len(list) == 0 {
		return ""
	}
	sort.Strings(list)
	more := len(list) - maxUnprotected
	if more > 0 {
		list = list[:maxUnprotected]
	}
	out := "HA is on and not protected, no other node can take the guest over: "
	for i, w := range list {
		if i > 0 {
			out += "; "
		}
		out += w
	}
	if more > 0 {
		out += fmt.Sprintf("; and %d more", more)
	}
	return out
}
