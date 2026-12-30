package replrelay

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Outcomes of PUT …/replication.
const (
	OutcomeApplied   = "applied"
	OutcomeUnchanged = "unchanged"
)

// notCurrent is the answer while this node's copy of the cluster state is
// not current: the setting cannot be told.
func notCurrent() error {
	return auth.NoQuorum(auth.OutcomeNotWritten, "this node's copy of the cluster state is not current: the replication setting cannot be read or written now")
}

// ownGuest reads ha-read and returns the guest this node owns.
func (s *Service) ownGuest(ctx context.Context, kind, guestID string) (haapi.Answer, haapi.Guest, error) {
	a, err := s.read(ctx)
	if err != nil {
		// As the backup job answers it (review fix F3).
		return a, haapi.Guest{}, auth.NoQuorum(auth.OutcomeNotWritten,
			"skep-cluster did not answer: the replication setting cannot be read or written now")
	}
	if !a.Current {
		return a, haapi.Guest{}, notCurrent()
	}
	g, ok := a.Find(guestID)
	if !ok || g.Kind != kind || g.Owner != a.NodeID {
		return a, g, refused(models.ReasonNotOwner, "this node does not own the guest in the cluster's guest inventory")
	}
	return a, g, nil
}

func (s *Service) setting(r *clusterstate.Replication) *models.ReplicationSetting {
	if r == nil {
		return nil
	}
	name := r.Target
	if peers, _ := s.o.Nodes.PeersNow(); peers.NodeID != "" {
		if p, ok := peers.Find(r.Target); ok && p.Name != "" {
			name = p.Name
		}
	}
	return &models.ReplicationSetting{Target: r.Target, TargetName: name, IntervalS: r.IntervalS}
}

func errorBody(err error) *models.ErrorBody {
	var me *models.Error
	if errors.As(err, &me) {
		return &models.ErrorBody{Code: me.Code, Message: me.Message, Details: me.Details}
	}
	return &models.ErrorBody{Code: httpkit.CodeInternal, Message: "the target could not be asked; see the log"}
}

// Get is GET …/replication (D17): the setting, what the target last said
// of its replica, the run going here, and the target's replica as it
// answers now, or the reason it could not be asked.
func (s *Service) Get(ctx context.Context, kind, guestID string) (models.ReplicationView, error) {
	_, g, err := s.ownGuest(ctx, kind, guestID)
	if err != nil {
		return models.ReplicationView{}, err
	}
	v := models.ReplicationView{GuestID: guestID, Setting: s.setting(g.Replication), RunTaskID: s.Running(guestID)}
	if g.Replication == nil {
		return v, nil
	}
	if r, ok := g.Ready(g.Replication.Target); ok {
		v.ReplicaReady = &models.ReplicaReadiness{Ready: r.Ready, Base: r.Base, MissingBridges: nonNil(r.MissingBridges)}
	}
	var base *models.ReplicaBase
	if p, perr := s.peer(g.Replication.Target); perr != nil {
		v.ReplicaError = errorBody(perr)
	} else if r, err := s.targetReplica(ctx, p, guestID); err != nil {
		v.ReplicaError = errorBody(err)
	} else {
		v.Replica = &r
		if r.State == models.ReplicaReady {
			base = r.Base
		}
	}
	// The schedule (step 9a-2c, D12), and a run found by the status read
	// (D8).
	sched, running := s.schedule(ctx, kind, guestID, time.Duration(g.Replication.IntervalS)*time.Second, base)
	v.Schedule = sched
	if v.RunTaskID == "" {
		v.RunTaskID = running
	}
	return v, nil
}

// resolveTarget finds the member a request names by ID or name.
func (s *Service) resolveTarget(ref, self string) (string, error) {
	peers, fresh := s.o.Nodes.PeersNow()
	if !fresh || !peers.Current {
		return "", refused(models.ReasonTargetUnusable, "this node has no current peer list")
	}
	p, ok := peers.Find(ref)
	if !ok || p.State != "member" {
		return "", models.ReplicationRefused(models.ReasonTargetNotMember, "no member of this cluster is named "+ref, map[string]any{"target": ref})
	}
	if p.NodeID == self {
		return "", refused(models.ReasonTargetIsOwner, "the target must be another node than the guest's own")
	}
	return p.NodeID, nil
}

// actor is the ha-write actor of the requesting user (D3).
func actor(ctx context.Context) string {
	c, _ := agentproto.CallerFrom(ctx)
	return "user:" + c.ActorName
}

func newOpID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "repl-" + hex.EncodeToString(b)
}

// writeSetting writes guest.replication through ha-write, mapping its
// refusals to the public ones.
func (s *Service) writeSetting(ctx context.Context, d haapi.ReplicationData) (haapi.WriteResult, error) {
	res, err := s.o.HA.Write(ctx, haapi.WriteRequest{Type: clusterstate.TypeGuestReplication, OpID: newOpID(), Actor: actor(ctx),
		RequestID: httpkit.RequestID(ctx), Data: mustJSON(d)})
	var e *haapi.Error
	switch {
	case err == nil:
		return res, nil
	case errors.As(err, &e) && e.Code == haapi.CodeLevel:
		return res, refused(models.ReasonLevel, haapi.LevelText)
	case errors.As(err, &e) && e.Code == "outcome_unknown":
		return res, auth.NoQuorum(auth.OutcomeUnknown, "skep-cluster did not say whether the setting was written: "+e.Message)
	case errors.As(err, &e) && e.HTTPStatus < 500:
		return res, models.ReplicationRefused(e.Code, e.Message, nil)
	case errors.Is(err, haapi.ErrNoAnswer):
		return res, auth.NoQuorum(auth.OutcomeUnknown, "skep-cluster did not answer: the setting may or may not have been written")
	case errors.As(err, &e):
		return res, auth.NoQuorum(auth.OutcomeNotWritten, "the setting was not written: "+e.Message)
	}
	return res, err
}

// Set is PUT …/replication (D17). A new or changed target starts the first
// copy at once; turning replication off clears the guest's replication
// snapshots on this node (D15). Turning it off, or changing the target,
// first asks the old target to discard its replica (review fix G1); when
// it cannot be asked or refuses, the change goes on and ReplicaLeft names
// it.
func (s *Service) Set(ctx context.Context, kind, guestID string, req models.ReplicationSetRequest) (models.ReplicationSetResult, error) {
	release, err := s.LockGuest(ctx, guestID)
	if err != nil {
		return models.ReplicationSetResult{}, err
	}
	defer release()
	a, g, err := s.ownGuest(ctx, kind, guestID)
	if err != nil {
		return models.ReplicationSetResult{}, err
	}
	if a.FeatureLevel < 2 {
		return models.ReplicationSetResult{}, refused(models.ReasonLevel, haapi.LevelText)
	}
	if g.Busy() {
		// D28 (amendment 9): the setting does not change while the guest
		// moves or its activation is pending.
		return models.ReplicationSetResult{}, refused(models.ReasonMoving, "the guest is moving; change its replication after the move has ended")
	}
	out := models.ReplicationSetResult{GuestID: guestID, Outcome: OutcomeUnchanged}
	if req.Target == nil {
		if g.Replication == nil {
			return s.clearLeft(ctx, kind, guestID, out), nil
		}
		if err := s.haAllows(ctx, g); err != nil {
			return out, err
		}
		// The target is asked to discard its replica before the off
		// entry, while it is still the target (review fix G1).
		out.ReplicaLeft = s.AskDiscard(ctx, g.Replication.Target, guestID)
		if _, err := s.writeSetting(ctx, haapi.ReplicationData{GuestID: guestID}); err != nil {
			return out, err
		}
		out.Outcome = OutcomeApplied
		t, err := s.o.Agent.ClearReplication(ctx, models.ReplicationGuest{Kind: kind, GuestID: guestID})
		if err != nil {
			s.log.Warn("replication: turned off, but the clear was not submitted; it is submitted again", "guest_id", guestID, "error", err)
			out.ClearRefused = errorBody(err)
			s.RememberClear(kind, guestID)
			return out, nil
		}
		out.TaskID = t.ID
		return out, nil
	}
	target, err := s.resolveTarget(*req.Target, a.NodeID)
	if err != nil {
		return out, err
	}
	interval := int64(models.DefaultReplicationInterval)
	if req.IntervalS != nil {
		interval = *req.IntervalS
	}
	want := &clusterstate.Replication{Target: target, IntervalS: interval}
	out.Setting = s.setting(want)
	if g.Replication != nil && *g.Replication == *want {
		return out, nil
	}
	c, err := s.o.Agent.CheckReplication(ctx, models.ReplicationGuest{Kind: kind, GuestID: guestID})
	if err != nil {
		return out, err
	}
	if !c.Replicable {
		return out, refused(c.Reason, c.Message)
	}
	if g.Replication != nil && g.Replication.Target != target {
		if err := s.haAllows(ctx, g); err != nil {
			return out, err
		}
		// The old target is asked to discard its replica before the new
		// setting is written (review fix G1).
		out.ReplicaLeft = s.AskDiscard(ctx, g.Replication.Target, guestID)
	}
	if _, err := s.writeSetting(ctx, haapi.ReplicationData{GuestID: guestID, Target: target, IntervalS: interval}); err != nil {
		return out, err
	}
	out.Outcome = OutcomeApplied
	if g.Replication != nil && g.Replication.Target == target {
		return out, nil // only the interval changed
	}
	if err := s.awaitSetting(ctx, guestID, target); err != nil {
		out.FirstRunRefused = errorBody(err)
		return out, nil
	}
	t, err := s.Run(ctx, kind, guestID)
	if err != nil {
		out.FirstRunRefused = errorBody(err)
		return out, nil
	}
	out.TaskID = t.ID
	return out, nil
}

// haAllows refuses turning replication off, or giving it another target,
// while HA is on for the guest, before the target is asked to discard
// anything (ADR 0014 amendment 13): the entry's own refusal would come
// after the replica is gone. A target that is no longer a member does not
// hold the setting, as in the entry's rule. A mark on the host that is not
// settled yet counts as HA on: its entry may still come.
func (s *Service) haAllows(ctx context.Context, g haapi.Guest) error {
	on := g.HighlyAvailable()
	if !on {
		h, err := s.o.Agent.HAGuests(ctx)
		if err != nil {
			// This node's copy may not show an HA that was just turned on.
			return err
		}
		on = h.Flag(g.ID) != nil
	}
	if !on {
		return nil
	}
	peers, fresh := s.o.Nodes.PeersNow()
	if !fresh || !peers.Current {
		return refused(models.ReasonTargetUnusable, "HA is on for the guest, and this node has no current peer list")
	}
	if p, ok := peers.Find(g.Replication.Target); ok && p.State == "member" {
		return models.HAOn(g.ID, "its replication is turned off or gets another target")
	}
	return nil
}

// clearLeft is PUT …/replication off for a guest with no setting (D10):
// when its node still holds replication snapshots of it (a first clear
// was refused, or did not finish), the clear is submitted and the answer,
// still unchanged, carries its task; with none, nothing is submitted.
// Nothing clears replication snapshots because a setting is absent: only
// this request does.
func (s *Service) clearLeft(ctx context.Context, kind, guestID string, out models.ReplicationSetResult) models.ReplicationSetResult {
	st, err := s.o.Agent.ReplicationStatus(ctx, models.ReplicateRequest{Kind: kind, GuestID: guestID})
	if err != nil || len(st.Snapshots) == 0 {
		return out
	}
	t, err := s.o.Agent.ClearReplication(ctx, models.ReplicationGuest{Kind: kind, GuestID: guestID})
	if err != nil {
		out.ClearRefused = errorBody(err)
		s.RememberClear(kind, guestID)
		return out
	}
	out.TaskID = t.ID
	return out
}

// awaitSetting waits until this node's copy holds the new target, so that
// the first run's checks see it.
func (s *Service) awaitSetting(ctx context.Context, guestID, target string) error {
	var after uint64
	for range 4 {
		a, err := s.o.HA.Read(ctx, after, haapi.MaxWait)
		if err != nil {
			return err
		}
		if g, ok := a.Find(guestID); ok && g.Replication != nil && g.Replication.Target == target {
			return nil
		}
		after = a.Index
	}
	return refused(models.ReasonTargetUnusable, "this node's copy of the cluster state does not show the new setting yet")
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
