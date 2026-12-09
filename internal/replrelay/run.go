package replrelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// attachWithin is how long the owner tries to attach to its new
// guest.replicate task's stream; the agent waits a minute for it.
const attachWithin = 50 * time.Second

func refused(reason, msg string) error { return models.ReplicationRefused(reason, msg, nil) }

// prepared is what the checks of a run found.
type prepared struct {
	guest  haapi.Guest
	target peerapi.Peer
}

// check is D11's step 1: every condition, before anything changes.
func (s *Service) check(ctx context.Context, kind, guestID string) (prepared, error) {
	if !s.quorum() {
		return prepared{}, auth.NoQuorum(auth.OutcomeNotWritten, "this node has no quorum: no replication starts; nothing was written")
	}
	a, err := s.read(ctx)
	if err != nil {
		return prepared{}, err
	}
	if a.FeatureLevel < 2 {
		return prepared{}, refused(models.ReasonLevel, haapi.LevelText)
	}
	if !a.Current {
		return prepared{}, refused(models.ReasonTargetUnusable, "this node's copy of the cluster state is not current")
	}
	g, ok := a.Find(guestID)
	if !ok || g.Owner != a.NodeID || g.Kind != kind {
		return prepared{}, refused(models.ReasonNotOwner, "this node does not own the guest")
	}
	if g.Replication == nil {
		return prepared{}, refused(models.ReasonNotConfigured, "the guest has no replication setting")
	}
	peers, fresh := s.o.Nodes.PeersNow()
	if !fresh || !peers.Current {
		return prepared{}, refused(models.ReasonTargetUnusable, "this node has no current peer list")
	}
	self, _ := peers.Find(a.NodeID)
	p, _ := peers.Find(g.Replication.Target)
	if self.Maintenance || p.Maintenance {
		return prepared{}, refused(models.ReasonMaintenance, "the guest's node or its target is in maintenance")
	}
	p, perr := s.peer(g.Replication.Target)
	if perr != nil {
		return prepared{}, models.ReplicationRefused(models.ReasonTargetUnusable, "the target cannot be used now: "+perr.Message,
			map[string]any{"target": g.Replication.Target, "error_code": perr.Code})
	}
	return prepared{guest: g, target: p}, nil
}

// reserve takes the guest's one run slot and adds the run to the wait
// group, under the lock Stop takes to mark the service stopped (review
// fix G3); release gives both back.
func (s *Service) reserve(guestID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, busy := s.runs[guestID]; busy {
		return refused(models.ReasonBusy, "a replication of this guest is going on here")
	}
	if s.stopped {
		return refused(models.ReasonBusy, "skep-api is stopping")
	}
	s.runs[guestID] = ""
	s.wg.Add(1)
	return nil
}

// release gives the slot back, marks the guest for a status read before
// the next pass decides anything about it, and wakes the scheduler,
// whoever started the run: a user's run that starts and ends between two
// passes then moves the schedule too (step 9a-3a, D1).
func (s *Service) release(guestID string) {
	s.mu.Lock()
	delete(s.runs, guestID)
	s.reread[guestID] = true
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	s.wg.Done()
}

// Running returns the task ID of the guest's run going here, or "".
func (s *Service) Running(guestID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.runs[guestID]
}

// targetReplica is D11's step 2: the target's replica of the guest.
func (s *Service) targetReplica(ctx context.Context, p peerapi.Peer, guestID string) (models.TargetReplica, error) {
	res := s.o.Nodes.ForwardNode(ctx, p, forward.NodeRequest{Method: http.MethodGet,
		URI: forward.NodePrefix + "replicas/" + url.PathEscape(guestID), RequestID: httpkit.RequestID(ctx)})
	if res.Err != nil {
		return models.TargetReplica{}, res.Err
	}
	if res.Status != http.StatusOK {
		return models.TargetReplica{}, receiverRefusal(res)
	}
	var r models.TargetReplica
	if err := json.Unmarshal(res.Body, &r); err != nil || r.GuestID != guestID {
		return models.TargetReplica{}, fmt.Errorf("replication: the target's answer cannot be read")
	}
	return r, nil
}

// BaseRetryEvery and BaseRetryFor bound how the owner asks again for the
// target's base while the target answers not_target or not_current: its
// copy of the cluster state may not have applied the setting yet when the
// owner leads (review fix G2).
const (
	BaseRetryEvery = 500 * time.Millisecond
	BaseRetryFor   = 10 * time.Second
)

// targetBase is targetReplica, asked again every baseEvery for at most
// baseFor while the target refuses not_target or not_current; then the
// target's refusal. No other answer is asked again; a refusal changes
// nothing on the target.
func (s *Service) targetBase(ctx context.Context, p peerapi.Peer, guestID string) (models.TargetReplica, error) {
	deadline := time.Now().Add(s.baseFor)
	for {
		r, err := s.targetReplica(ctx, p, guestID)
		if why := refusalReason(err); (why != ReasonNotTarget && why != ReasonNotCurrent) || !time.Now().Add(s.baseEvery).Before(deadline) {
			return r, err
		}
		select {
		case <-ctx.Done():
			return r, err
		case <-time.After(s.baseEvery):
		}
	}
}

// refusalReason is a replication refusal's details.reason, or "".
func refusalReason(err error) string {
	var me *models.Error
	if errors.As(err, &me) && me.Code == models.CodeReplicationRefused {
		r, _ := me.Details["reason"].(string)
		return r
	}
	return ""
}

// receiverRefusal passes a receiver's refusal on with its reason (D8).
func receiverRefusal(res forward.Result) error {
	var body models.ErrorResponse
	_ = json.Unmarshal(res.Body, &body)
	reason, _ := body.Error.Details["reason"].(string)
	if reason == "" {
		reason = body.Error.Code
	}
	if reason == "" {
		reason = models.ReasonTargetUnusable
	}
	return models.ReplicationRefused(reason, "the target refused: "+body.Error.Message, map[string]any{"status": res.Status})
}

// Run is one run on the owner (D11): the checks, the target's base, the
// agent's guest.replicate with that base, and the relay until the task
// ends. It returns the task once submitted; the relay goes on after the
// request, until the task ends or skep-api stops. ctx carries the
// requesting user's caller, which is the run's actor (D12).
func (s *Service) Run(ctx context.Context, kind, guestID string) (models.Task, error) {
	if err := s.reserve(guestID); err != nil {
		return models.Task{}, err
	}
	pre, err := s.check(ctx, kind, guestID)
	var t models.Task
	if err == nil {
		t, err = s.start(ctx, pre, kind, guestID)
	}
	if err != nil {
		s.release(guestID)
		return models.Task{}, err
	}
	return t, nil
}

func (s *Service) start(ctx context.Context, pre prepared, kind, guestID string) (models.Task, error) {
	r, err := s.targetBase(ctx, pre.target, guestID)
	if err != nil {
		return models.Task{}, err
	}
	return s.submit(ctx, pre, kind, guestID, r)
}

// submit is the rest of start once the target's base is known: the
// agent's guest.replicate with that base, and the relay in a goroutine
// that releases the guest's slot when the task has ended.
func (s *Service) submit(ctx context.Context, pre prepared, kind, guestID string, r models.TargetReplica) (models.Task, error) {
	req := models.ReplicateRequest{Kind: kind, GuestID: guestID}
	if r.State == models.ReplicaReady && r.Base != nil {
		req.Base = r.Base
	}
	t, err := s.o.Agent.Replicate(ctx, req)
	if err != nil {
		return models.Task{}, err
	}
	s.mu.Lock()
	s.runs[guestID] = t.ID
	s.mu.Unlock()
	caller, _ := agentproto.CallerFrom(ctx)
	rctx := httpkit.WithRequestIDValue(agentproto.WithCaller(s.ctx, caller), httpkit.RequestID(ctx))
	go func() {
		defer s.release(guestID)
		s.relaySend(rctx, pre, t.ID, guestID)
	}()
	return t, nil
}

// relaySend attaches to the task's stream, opens the target's receive and
// relays until the stream ends, then waits for the task to end. A stream
// that cannot be opened cancels the task.
func (s *Service) relaySend(ctx context.Context, pre prepared, taskID, guestID string) {
	log := s.log.With("guest_id", guestID, "task_id", taskID, "target", pre.target.NodeID)
	agent, err := s.attach(ctx, taskID)
	if err != nil {
		log.Warn("replication: the task's stream could not be attached", "error", err)
		s.cancelTask(ctx, taskID)
		return
	}
	defer agent.CloseNow()
	node, res := s.o.Nodes.OpenNodeStream(ctx, pre.target, forward.NodeRequest{
		URI: forward.NodePrefix + "replicas/" + url.PathEscape(guestID) + "/receive", RequestID: httpkit.RequestID(ctx)})
	if node == nil {
		e := res.Err
		if e == nil {
			e = receiverRefusal(res).(*models.Error)
		}
		log.Warn("replication: the target's receive could not be opened", "code", e.Code, "error", e.Message)
		s.cancelTask(ctx, taskID)
		return
	}
	defer node.CloseNow()
	end := (&Relay{Agent: agent, Node: node, Every: s.o.Every, Check: func(ctx context.Context) error {
		if !s.o.Nodes.PeerHasKey(pre.target.NodeID, pre.target.APIPin) {
			return errors.New("the target is no longer a usable peer with this key")
		}
		if !s.quorum() {
			return errors.New("this node has no quorum")
		}
		a, err := s.read(ctx)
		if err != nil || !a.Current {
			return errors.New("this node's copy of the cluster state is not current")
		}
		g, ok := a.Find(guestID)
		if !ok || g.Owner != a.NodeID {
			return errors.New("this node no longer owns the guest")
		}
		if g.Replication == nil || g.Replication.Target != pre.target.NodeID {
			return errors.New("the guest's replication target changed")
		}
		return nil
	}}).Run(ctx)
	log.Info("replication: the sent stream ended", "ended", end.String())
	s.waitTask(ctx, taskID)
}

// attach dials the task's send route until the task waits for its
// stream.
func (s *Service) attach(ctx context.Context, taskID string) (*websocket.Conn, error) {
	deadline := time.Now().Add(attachWithin)
	for {
		c, err := s.o.Agent.DialSend(ctx, taskID)
		if err == nil {
			return c, nil
		}
		if !errors.Is(err, models.ErrNotFound) || time.Now().After(deadline) {
			return nil, err
		}
		if t, terr := s.o.Agent.Task(ctx, taskID); terr == nil && t.Status.Terminal() {
			return nil, fmt.Errorf("the task ended before its stream was attached: %s", t.Status)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (s *Service) cancelTask(ctx context.Context, taskID string) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if _, err := s.o.Agent.CancelTask(cctx, taskID); err != nil {
		s.log.Warn("replication: the task was not cancelled", "task_id", taskID, "error", err)
	}
}

// waitTask waits until the task has ended, so that the guest's slot is
// held until then.
func (s *Service) waitTask(ctx context.Context, taskID string) {
	for {
		t, err := s.o.Agent.Task(ctx, taskID)
		if err == nil && t.Status.Terminal() {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
