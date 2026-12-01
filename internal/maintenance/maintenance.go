// Package maintenance applies this node's maintenance flag, as the cluster
// holds it, to the node's own agent (step 8f-2, D12; ADR 0013 amendment
// 12). One goroutine in skep-api, on every node. It never writes to the
// cluster.
package maintenance

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/ids"
	"github.com/greenbeanorg/skep/pkg/models"
)

// CheckName is skep-api's health check of the applier (D13), not critical.
const CheckName = "cluster_maintenance"

// Timings (D12, D13).
const (
	every      = 60 * time.Second
	retryAfter = 5 * time.Second
	graceTime  = 10 * time.Second
)

// Peers is skep-api's copy of skep-cluster's peers-read answer
// (forward.Peers): the last answer, whether it is fresh (at most 15 s old
// and no read has failed since), and a channel closed at the next answer.
type Peers interface {
	Current() (peerapi.PeersAnswer, bool)
	Changed() <-chan struct{}
}

// Agent is the agent's maintenance mode (agentclient.Client).
type Agent interface {
	Maintenance(ctx context.Context) (agentproto.Maintenance, error)
	SetMaintenance(ctx context.Context, on bool) (agentproto.Maintenance, error)
}

// Applier sets the agent's flag to the cluster's.
type Applier struct {
	peers Peers
	agent Agent
	log   *slog.Logger
	now   func() time.Time

	mu sync.Mutex
	// readErr is why the agent's flag could not be read; differs is when
	// the two flags were first seen to differ, agentOn the agent's then,
	// and setErr why the agent's could not be set.
	readErr error
	differs time.Time
	agentOn bool
	setErr  error
}

// New returns an applier. Run keeps the agent's flag.
func New(peers Peers, agent Agent, log *slog.Logger, now func() time.Time) *Applier {
	if log == nil {
		log = slog.Default()
	}
	if now == nil {
		now = time.Now
	}
	return &Applier{peers: peers, agent: agent, log: log, now: now}
}

// desired is this node's flag as the cluster holds it, from an answer that
// may be acted on: fresh, current, not joining, removed or stalled, and
// listing this node. On any other answer ok is false and nothing changes.
func (a *Applier) desired() (self peerapi.Peer, ok bool) {
	ans, fresh := a.peers.Current()
	if !fresh || !ans.Current || ans.Joining || ans.Removed || ans.Stalled {
		return peerapi.Peer{}, false
	}
	return ans.Self()
}

// Run applies the flag at start, after every new answer and every 60 s;
// after an error again after 5 s; until ctx ends.
func (a *Applier) Run(ctx context.Context) {
	for ctx.Err() == nil {
		changed := a.peers.Changed()
		wait := every
		if err := a.Step(ctx); err != nil {
			wait = retryAfter
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-changed:
		case <-t.C:
		}
		t.Stop()
	}
}

// caller is the identity of one agent call: skep-api's own, with a new
// request ID.
func caller(ctx context.Context) (context.Context, error) {
	id, err := ids.NewUUID()
	if err != nil {
		return nil, err
	}
	return agentproto.WithCaller(ctx, agentproto.Caller{ActorID: agentproto.APIActor, ActorName: agentproto.APIActor, RequestID: id}), nil
}

// Step reads the agent's flag and sets it when the cluster's differs.
func (a *Applier) Step(ctx context.Context) error {
	if _, ok := a.desired(); !ok {
		a.record(nil, nil, false, false)
		return nil
	}
	cctx, err := caller(ctx)
	if err != nil {
		return err
	}
	cur, err := a.agent.Maintenance(cctx)
	if err != nil {
		a.record(err, nil, false, false)
		return err
	}
	// The read may have taken long: act only on what may be acted on now.
	self, ok := a.desired()
	if !ok || cur.Enabled == self.Maintenance {
		a.record(nil, nil, false, false)
		return nil
	}
	if cctx, err = caller(ctx); err != nil {
		return err
	}
	got, err := a.agent.SetMaintenance(cctx, self.Maintenance)
	if err == nil && got.Enabled != self.Maintenance {
		err = errors.New("the agent answered with another value")
	}
	if err != nil {
		a.record(nil, err, true, cur.Enabled)
		a.log.Warn("the agent's maintenance mode could not be set to the cluster's", "maintenance", self.Maintenance, "error", err)
		return err
	}
	a.record(nil, nil, false, false)
	a.log.Info("the agent's maintenance mode is set to the cluster's", "maintenance", self.Maintenance,
		"member", self.Name, "member_state", self.State)
	return nil
}

// record keeps the outcome of a step for the health check.
func (a *Applier) record(readErr, setErr error, differ, agentOn bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.readErr, a.setErr, a.agentOn = readErr, setErr, agentOn
	switch {
	case !differ:
		a.differs = time.Time{}
	case a.differs.IsZero():
		a.differs = a.now()
	}
}

// Health is the health check (D13).
func (a *Applier) Health(context.Context) string {
	self, ok := a.desired()
	if !ok {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.readErr != nil:
		return "the agent's maintenance flag cannot be read (" + text(a.readErr) + ")"
	case a.differs.IsZero() || a.agentOn == self.Maintenance || a.now().Sub(a.differs) <= graceTime:
		return ""
	}
	return fmt.Sprintf("the cluster puts this node in maintenance %s and its agent is %s (%s)", onOff(self.Maintenance), onOff(a.agentOn), text(a.setErr))
}

// text is an error as the health document shows it: an agent answer's
// message without the socket's path.
func text(err error) string {
	var me *models.Error
	if errors.As(err, &me) {
		return me.Message
	}
	return err.Error()
}

func onOff(on bool) string {
	if on {
		return "ON"
	}
	return "OFF"
}
