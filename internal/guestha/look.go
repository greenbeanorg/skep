package guestha

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Look is one regular look: the agent lists its guests first and reads the
// cluster's state then, so that a guest is judged only by a state that is
// younger than its row. An answer that is not confirmed changes nothing,
// and neither does a guest's absence from an answer.
func (s *Service) Look(ctx context.Context) error {
	guests, err := s.o.Store.Guests(ctx)
	if err != nil {
		return err
	}
	limit, cancel := context.WithTimeout(ctx, StartLook)
	a, err := s.o.Cluster.Read(limit)
	cancel()
	if err != nil {
		return nil // skep-cluster is away; the keeper has logged it
	}
	return s.judge(ctx, guests, a)
}

func (s *Service) judge(ctx context.Context, guests []database.ListedGuest, a haapi.Answer) error {
	s.heard(a)
	s.flags(guests, a)
	if a.Unusable(s.o.NodeID, "") != "" {
		return nil
	}
	now := s.o.Now().UTC()
	var first error
	for _, g := range guests {
		st, ok := a.Find(g.ID)
		if !ok || g.Moving {
			continue
		}
		seen := database.Seen{ClusterID: a.ClusterID, Owner: st.Owner, Here: st.Owner == a.NodeID, HA: st.HighlyAvailable(), At: now}
		if !news(g, seen) {
			continue
		}
		wrote, err := s.o.Store.Record(ctx, g, seen)
		switch {
		case err != nil:
			if first == nil {
				first = err
			}
		case wrote && !seen.Here:
			s.log.Error("the cluster gave a guest of this node to another node without a move that this agent took part in; it is not started here",
				"guest_id", g.ID, "kind", g.Kind, "owner", st.Owner, "cluster_id", a.ClusterID, "epoch", a.Epoch)
		case wrote:
			s.log.Info("the cluster's state of a guest was taken over", "guest_id", g.ID, "kind", g.Kind, "ha", seen.HA)
		}
	}
	return first
}

// news says whether what was seen changes a row.
func news(g database.ListedGuest, seen database.Seen) bool {
	if !seen.Here {
		return g.Elsewhere == nil || g.Elsewhere.Owner != seen.Owner || g.Elsewhere.ClusterID != seen.ClusterID
	}
	return g.Elsewhere != nil ||
		(seen.HA && (g.Flag == nil || g.Flag.State != models.HAFlagOn || g.Flag.ClusterID != seen.ClusterID))
}

// heard keeps the last answer's cluster and epoch, also of an answer that
// is not confirmed.
func (s *Service) heard(a haapi.Answer) {
	if a.NodeID != s.o.NodeID || a.Joining || a.ClusterID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if a.ClusterID == s.cluster && a.Epoch < s.epoch {
		return // an epoch never goes back; a removed node's answer has none
	}
	s.cluster, s.epoch = a.ClusterID, a.Epoch
}

// flags notes since when a guest's flag stands against the cluster's state.
// The look never removes a flag.
func (s *Service) flags(guests []database.ListedGuest, a haapi.Answer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.against
	s.against = map[string]standing{}
	for _, g := range guests {
		if g.Flag == nil {
			continue
		}
		how, known := against(*g.Flag, a, s.o.NodeID)
		was, ok := old[g.ID]
		switch {
		case !known && ok:
			s.against[g.ID] = was
		case how == "" || g.Moving:
		case ok && was.how == how:
			s.against[g.ID] = was
		default:
			s.against[g.ID] = standing{since: s.o.Now(), how: how}
		}
	}
}

// against says how the answer contradicts a flag, "" when it does not.
// known is false when the answer cannot tell.
func against(f models.HAFlag, a haapi.Answer, node string) (how string, known bool) {
	switch {
	case a.NodeID != node || a.Joining:
		return "", false
	case a.Removed:
		return "this node was removed from its cluster", true
	case a.ClusterID != "" && a.ClusterID != f.ClusterID:
		return "this node is in another cluster than the one HA was turned on in", true
	case a.Unusable(node, "") != "":
		return "", false
	}
	if g, ok := a.Find(f.GuestID); !ok || !g.HighlyAvailable() {
		return "HA is off in the cluster's state", true
	}
	return "", true
}

// Loop looks every LookEvery until ctx ends.
func (s *Service) Loop(ctx context.Context) {
	t := time.NewTicker(LookEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := s.Look(ctx); err != nil && ctx.Err() == nil {
				s.log.Warn("the look at the cluster's state failed", "error", err)
			}
		}
	}
}

// WatchdogProbe is the health check ha_watchdog: degraded for as long as
// the exception is on (ADR 0014 B5).
func (s *Service) WatchdogProbe(context.Context) string {
	if !s.o.AllowWithoutWatchdog {
		return ""
	}
	return WatchdogText
}

// WatchdogText is what ha_watchdog says while the exception is on.
const WatchdogText = "HA without a watchdog is unsafe: if skep-agent is stuck, this node's HA guests may keep running after other nodes have started them " +
	"(ha.allow_without_watchdog is on)"

// ElsewhereProbe is the health check guest_elsewhere.
func (s *Service) ElsewhereProbe(ctx context.Context) string {
	st, err := s.State(ctx)
	if err != nil {
		return "the guests cannot be read"
	}
	var refused, named []string
	for _, e := range st.Elsewhere {
		show, refuses := s.stands(e)
		text := fmt.Sprintf("%s %s (now of node %s)", e.Kind, e.GuestID, e.Owner)
		switch {
		case refuses:
			refused = append(refused, text)
		case show:
			named = append(named, text)
		}
	}
	out := ""
	if len(refused) > 0 {
		out = "the cluster gave guests of this node to another node; they are not started here, and nothing was deleted: " + short(refused)
	}
	if len(named) > 0 {
		if out != "" {
			out += "; "
		}
		out += "the cluster was recovered or restored, and its state gives guests of this node to another node; make sure that only one node runs them: " + short(named)
	}
	return out
}

// FlagProbe is the health check ha_flag.
func (s *Service) FlagProbe(context.Context) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.o.Now()
	byHow := map[string][]string{}
	var order []string
	for _, id := range slices.Sorted(maps.Keys(s.against)) {
		if st := s.against[id]; now.Sub(st.since) >= FlagStands {
			if byHow[st.how] == nil {
				order = append(order, st.how)
			}
			byHow[st.how] = append(byHow[st.how], id)
		}
	}
	if len(order) == 0 {
		return ""
	}
	out := ""
	for _, how := range order {
		if out != "" {
			out += "; "
		}
		out += how + ", and this node still treats as highly available: " + short(byHow[how])
	}
	return out + ". Such a guest is started here only under a lease. If no other node runs it or can start it, run \"skep-agent ha clear GUEST\" as root"
}
