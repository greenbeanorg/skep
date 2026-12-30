package replrelay

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Agent is this node's agent: agentclient.Client. Every call carries an
// agentproto caller in its context.
type Agent interface {
	Replicate(ctx context.Context, req models.ReplicateRequest) (models.Task, error)
	Replicas(ctx context.Context) (models.ReplicaList, error)
	Replica(ctx context.Context, guestID string) (models.Replica, error)
	DiscardReplica(ctx context.Context, guestID string) (models.Task, error)
	CheckReplication(ctx context.Context, req models.ReplicationGuest) (models.ReplicationCheck, error)
	ReplicationStatus(ctx context.Context, req models.ReplicateRequest) (models.ReplicationStatus, error)
	ClearReplication(ctx context.Context, req models.ReplicationGuest) (models.Task, error)
	Task(ctx context.Context, id string) (models.TaskDetail, error)
	CancelTask(ctx context.Context, id string) (models.Task, error)
	DialSend(ctx context.Context, taskID string) (*websocket.Conn, error)
	DialReceive(ctx context.Context, guestID string) (*websocket.Conn, error)
	// CheckActivation is a planned move's check on the target (D18).
	CheckActivation(ctx context.Context, guestID, base string) (models.MoveCheck, error)
	// HAGuests is the agent's HA flags, and whether it accepts HA.
	HAGuests(ctx context.Context) (models.AgentHA, error)
}

// HA is skep-cluster's ha-read and ha-write: haapi.Client.
type HA interface {
	Read(ctx context.Context, after uint64, wait time.Duration) (haapi.Answer, error)
	Write(ctx context.Context, req haapi.WriteRequest) (haapi.WriteResult, error)
}

// Nodes is the way to the other nodes: forward.Node.
type Nodes interface {
	PeersNow() (peerapi.PeersAnswer, bool)
	PeerHasKey(nodeID, pin string) bool
	ForwardNode(ctx context.Context, p peerapi.Peer, req forward.NodeRequest) forward.Result
	OpenNodeStream(ctx context.Context, p peerapi.Peer, req forward.NodeRequest) (*websocket.Conn, forward.Result)
	ReplicationStreams() *forward.Streams
}

// Options are a Service's dependencies.
type Options struct {
	Agent Agent
	HA    HA
	Nodes Nodes
	// Quorum reports whether this node's copy of the users has quorum.
	Quorum func() bool
	// Audit writes an access-audit entry.
	Audit  func(ctx context.Context, e audit.AccessEntry)
	Logger *slog.Logger
	// Every is the stream check interval; CheckEvery when zero.
	Every time.Duration
	// UpkeepEvery is the upkeep loop's interval; UpkeepInterval when zero.
	UpkeepEvery time.Duration
	// Now is the scheduler's clock; time.Now when nil.
	Now func() time.Time
}

// Service is replication between nodes on one skep-api.
type Service struct {
	o   Options
	log *slog.Logger

	mu sync.Mutex
	// runs are the runs going here, by guest ID, with their task IDs ("" until
	// submitted).
	runs map[string]string
	// stopped is set by Stop under mu; no run is added to wg after it
	// (review fix G3).
	stopped bool
	// locked are the guests whose HA or replication setting is changing.
	locked map[string]chan struct{}
	// leftOver are the left-over replicas already logged since this start
	// (review fix G1).
	leftOver map[string]bool
	// ctx ends every run when skep-api stops; wg waits for them.
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	// baseEvery and baseFor bound the owner's asking again for the
	// target's base (review fix G2).
	baseEvery, baseFor time.Duration

	// The scheduler's memory (step 9a-2c): the plan by guest ID, the
	// clears to submit again, why the last pass did nothing ("" when it
	// ran), its clock, how it starts a run, and its starts under way.
	plan     map[string]*planned
	clears   map[string]*clearing
	skip     string
	now      func() time.Time
	launchFn func(ctx context.Context, kind, guestID string) (models.Task, error)
	starting sync.WaitGroup
	// reread are the guests whose run slot was given back since their last
	// status read, and wake wakes the scheduler then (step 9a-3a, D1).
	reread map[string]bool
	wake   chan struct{}
}

// New returns a service; Stop ends its runs.
func New(o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Every <= 0 {
		o.Every = CheckEvery
	}
	if o.UpkeepEvery <= 0 {
		o.UpkeepEvery = UpkeepInterval
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{o: o, log: o.Logger, runs: map[string]string{}, leftOver: map[string]bool{}, locked: map[string]chan struct{}{}, ctx: ctx, cancel: cancel,
		baseEvery: BaseRetryEvery, baseFor: BaseRetryFor, plan: map[string]*planned{}, clears: map[string]*clearing{}, now: o.Now,
		reread: map[string]bool{}, wake: make(chan struct{}, 1)}
	s.launchFn = s.launch
	return s
}

// Stop ends the runs going here and waits for them. It marks the service
// stopped under the lock reserve takes to add a run to the wait group, so
// no run is added once Wait may have begun (review fix G3).
func (s *Service) Stop() {
	s.mu.Lock()
	s.stopped = true
	s.mu.Unlock()
	s.cancel()
	s.starting.Wait()
	s.wg.Wait()
}

func (s *Service) quorum() bool { return s.o.Quorum == nil || s.o.Quorum() }

// read is one fresh ha-read with no wait.
func (s *Service) read(ctx context.Context) (haapi.Answer, error) { return s.o.HA.Read(ctx, 0, 0) }

// peer returns a usable peer by node ID with its clock near enough, or the
// public error that says why not (the forwarder's rules, D8).
func (s *Service) peer(id string) (peerapi.Peer, *models.Error) {
	a, fresh := s.o.Nodes.PeersNow()
	p, ok := a.Find(id)
	if !ok {
		p = peerapi.Peer{NodeID: id, Name: id}
	}
	if !fresh || !a.Current || a.Joining || a.Removed || a.Stalled {
		return p, forward.Unreachable(p, "this node has no current peer list")
	}
	if !peerapi.Usable(p, a.NodeID) {
		why := peerapi.WhyNotUsable(p, a.NodeID)
		if why == "" {
			why = "it is not in this node's peer list"
		}
		return p, forward.Unreachable(p, why)
	}
	if e := forward.ClockSkew(p); e != nil {
		return p, e
	}
	return p, nil
}
