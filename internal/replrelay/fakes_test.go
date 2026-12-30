package replrelay

import (
	"context"
	"fmt"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/pkg/models"
)

const (
	smith  = "0b5e3a52-7f0e-4c58-9d0b-3f1d6f0a9c11"
	lang   = "1c6f4b63-8a1f-4d69-8e1c-4a2e7a1b0d22"
	star   = "2d7a5c74-9b2a-4e7a-9f2d-5b3f8b2c1e33"
	guestA = "aaaaaaaa-1111-4222-8333-444444444444"
)

type fakeHA struct {
	mu     sync.Mutex
	ans    haapi.Answer
	err    error
	writes []haapi.WriteRequest
	reads  int
}

func (f *fakeHA) set(fn func(a *haapi.Answer)) {
	f.mu.Lock()
	fn(&f.ans)
	f.ans.Index++
	f.mu.Unlock()
}

func (f *fakeHA) Read(ctx context.Context, after uint64, wait time.Duration) (haapi.Answer, error) {
	f.mu.Lock()
	f.reads++
	a, err := f.ans, f.err
	f.mu.Unlock()
	if err == nil && wait > 0 && after == a.Index {
		select {
		case <-ctx.Done():
		case <-time.After(min(wait, 20*time.Millisecond)):
		}
	}
	return a, err
}

func (f *fakeHA) Write(_ context.Context, req haapi.WriteRequest) (haapi.WriteResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, req)
	return haapi.WriteResult{Index: 99, Outcome: haapi.WriteApplied}, nil
}

func (f *fakeHA) takeWritesPeek() []haapi.WriteRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.writes)
}

func (f *fakeHA) takeWrites() []haapi.WriteRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	w := f.writes
	f.writes = nil
	return w
}

type fakeAgent struct {
	haState  models.AgentHA
	haErr    error
	mu       sync.Mutex
	calls    []string
	callers  []agentproto.Caller
	replicas []models.Replica
	replica  *models.Replica
	check    models.ReplicationCheck
	dial     func(ctx context.Context) (*websocket.Conn, error)
	status   models.TaskStatus
	err      error
	clearErr error
	lastReq  models.ReplicateRequest
	// statusFn answers the status read; nil answers a guest with no run.
	statusFn func(req models.ReplicateRequest) (models.ReplicationStatus, error)
}

func (f *fakeAgent) rec(ctx context.Context, op string) {
	c, _ := agentproto.CallerFrom(ctx)
	f.mu.Lock()
	f.calls = append(f.calls, op)
	f.callers = append(f.callers, c)
	f.mu.Unlock()
}

// callerOf returns the callers of op's calls.
func (f *fakeAgent) callerOf(op string) []agentproto.Caller {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []agentproto.Caller
	for i, c := range f.calls {
		if c == op {
			out = append(out, f.callers[i])
		}
	}
	return out
}

// refuse is what the agent refuses of a caller (agentproto.Caller.Validate):
// no actor, or a field of the wrong shape (review fix H4).
func refuse(ctx context.Context) error {
	c, ok := agentproto.CallerFrom(ctx)
	if !ok {
		return &models.Error{Code: models.CodeInvalidRequest, Message: "fake agent: no caller"}
	}
	if err := c.Validate(); err != nil {
		return &models.Error{Code: models.CodeInvalidRequest, Message: "fake agent: " + err.Error()}
	}
	return nil
}

func (f *fakeAgent) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

func (f *fakeAgent) Replicate(ctx context.Context, req models.ReplicateRequest) (models.Task, error) {
	f.rec(ctx, "Replicate")
	if err := refuse(ctx); err != nil {
		return models.Task{}, err
	}
	f.mu.Lock()
	f.lastReq = req
	f.mu.Unlock()
	return models.Task{ID: "task-1", Status: models.TaskPending}, f.err
}
func (f *fakeAgent) Replicas(ctx context.Context) (models.ReplicaList, error) {
	f.rec(ctx, "Replicas")
	f.mu.Lock()
	defer f.mu.Unlock()
	return models.ReplicaList{Items: append([]models.Replica(nil), f.replicas...)}, nil
}
func (f *fakeAgent) Replica(ctx context.Context, id string) (models.Replica, error) {
	f.rec(ctx, "Replica")
	if f.replica == nil {
		return models.Replica{}, models.ErrNotFound
	}
	return *f.replica, nil
}
func (f *fakeAgent) DiscardReplica(ctx context.Context, id string) (models.Task, error) {
	f.rec(ctx, "DiscardReplica "+id)
	return models.Task{ID: "discard-1"}, nil
}
func (f *fakeAgent) CheckReplication(ctx context.Context, req models.ReplicationGuest) (models.ReplicationCheck, error) {
	f.rec(ctx, "CheckReplication")
	return f.check, nil
}
func (f *fakeAgent) ReplicationStatus(ctx context.Context, req models.ReplicateRequest) (models.ReplicationStatus, error) {
	f.rec(ctx, "ReplicationStatus")
	f.mu.Lock()
	fn := f.statusFn
	f.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return models.ReplicationStatus{GuestID: req.GuestID, Snapshots: []string{}, NextMode: "full"}, nil
}
func (f *fakeAgent) ClearReplication(ctx context.Context, req models.ReplicationGuest) (models.Task, error) {
	f.rec(ctx, "ClearReplication")
	if err := refuse(ctx); err != nil {
		return models.Task{}, err
	}
	if f.clearErr != nil {
		return models.Task{}, f.clearErr
	}
	return models.Task{ID: "clear-1"}, nil
}
func (f *fakeAgent) Task(ctx context.Context, id string) (models.TaskDetail, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.status
	if st == "" {
		st = models.TaskRunning
	}
	return models.TaskDetail{Task: models.Task{ID: id, Status: st}}, nil
}
func (f *fakeAgent) CancelTask(ctx context.Context, id string) (models.Task, error) {
	f.rec(ctx, "CancelTask")
	return models.Task{ID: id}, nil
}
func (f *fakeAgent) DialSend(ctx context.Context, taskID string) (*websocket.Conn, error) {
	f.rec(ctx, "DialSend")
	return f.dial(ctx)
}
func (f *fakeAgent) CheckActivation(ctx context.Context, id, base string) (models.MoveCheck, error) {
	f.rec(ctx, "CheckActivation")
	return models.MoveCheck{GuestID: id}, nil
}
func (f *fakeAgent) HAGuests(context.Context) (models.AgentHA, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.haState, f.haErr
}
func (f *fakeAgent) DialReceive(ctx context.Context, id string) (*websocket.Conn, error) {
	f.rec(ctx, "DialReceive")
	return f.dial(ctx)
}

type fakeNodes struct {
	mu      sync.Mutex
	ans     peerapi.PeersAnswer
	fresh   bool
	noKey   bool
	streams *forward.Streams
	forward func(req forward.NodeRequest) forward.Result
	open    func(ctx context.Context, req forward.NodeRequest) (*websocket.Conn, forward.Result)
	sent    []forward.NodeRequest
	// asked are the node IDs of sent, in order.
	asked []string
}

func (f *fakeNodes) PeersNow() (peerapi.PeersAnswer, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ans, f.fresh
}
func (f *fakeNodes) PeerHasKey(string, string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.noKey
}
func (f *fakeNodes) ForwardNode(_ context.Context, p peerapi.Peer, req forward.NodeRequest) forward.Result {
	// The real envelope refuses a request ID of the wrong shape
	// (forward.NodePayload.ValidShape): so does the fake.
	if !httpkit.ValidRequestID(req.RequestID) {
		return forward.Result{Err: &models.Error{Code: models.CodeInvalidRequest, Message: fmt.Sprintf("fake: node request with request ID %q", req.RequestID)}}
	}
	f.mu.Lock()
	f.sent = append(f.sent, req)
	f.asked = append(f.asked, p.NodeID)
	f.mu.Unlock()
	return f.forward(req)
}
func (f *fakeNodes) OpenNodeStream(ctx context.Context, _ peerapi.Peer, req forward.NodeRequest) (*websocket.Conn, forward.Result) {
	if !httpkit.ValidRequestID(req.RequestID) {
		return nil, forward.Result{Err: &models.Error{Code: models.CodeInvalidRequest, Message: fmt.Sprintf("fake: node stream with request ID %q", req.RequestID)}}
	}
	f.mu.Lock()
	f.sent = append(f.sent, req)
	f.mu.Unlock()
	return f.open(ctx, req)
}
func (f *fakeNodes) ReplicationStreams() *forward.Streams { return f.streams }

type recAudit struct {
	mu      sync.Mutex
	entries []audit.AccessEntry
}

func (r *recAudit) write(_ context.Context, e audit.AccessEntry) {
	r.mu.Lock()
	r.entries = append(r.entries, e)
	r.mu.Unlock()
}

// rig is one skep-api's replication service: this node is self, with
// smith, langrishe and star as members; guestA is owned by owner and
// replicated to target at level 2.
type rig struct {
	svc    *Service
	ha     *fakeHA
	agent  *fakeAgent
	nodes  *fakeNodes
	audit  *recAudit
	quorum struct {
		sync.Mutex
		ok bool
	}
}

func peer(id, name string) peerapi.Peer {
	return peerapi.Peer{NodeID: id, Name: name, State: clusterstate.StateMember, APIPin: "pin-" + name, RaftServer: true}
}

func newRig(t *testing.T, self, owner, target string) *rig {
	r := &rig{ha: &fakeHA{}, agent: &fakeAgent{}, audit: &recAudit{}}
	r.quorum.ok = true
	r.ha.ans = haapi.Answer{ClusterID: "c", NodeID: self, FeatureLevel: 2, Index: 10, Current: true,
		Guests: []haapi.Guest{{ID: guestA, Kind: "container", Name: "web1", Owner: owner}}}
	if target != "" {
		r.ha.ans.Guests[0].Replication = &clusterstate.Replication{Target: target, IntervalS: 900}
	}
	r.nodes = &fakeNodes{fresh: true, streams: forward.NewStreamsLimited(forward.MaxReplicationPerOrigin, forward.MaxReplication),
		ans: peerapi.PeersAnswer{ClusterID: "c", NodeID: self, Current: true,
			Peers: []peerapi.Peer{peer(smith, "smith"), peer(lang, "langrishe"), peer(star, "star")}}}
	r.svc = New(Options{Agent: r.agent, HA: r.ha, Nodes: r.nodes, Audit: r.audit.write, Every: 30 * time.Millisecond,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Quorum: func() bool { r.quorum.Lock(); defer r.quorum.Unlock(); return r.quorum.ok }})
	r.svc.baseEvery, r.svc.baseFor = 5*time.Millisecond, 200*time.Millisecond
	t.Cleanup(r.svc.Stop)
	return r
}

func (r *rig) setQuorum(ok bool) {
	r.quorum.Lock()
	r.quorum.ok = ok
	r.quorum.Unlock()
}

// wsServer is a WebSocket server whose handler gets each connection.
func wsServer(t *testing.T, handle func(c *websocket.Conn)) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		c.SetReadLimit(MaxText)
		handle(c)
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

func dial(ctx context.Context, url string) (*websocket.Conn, error) {
	c, _, err := websocket.Dial(ctx, url, nil)
	if err == nil {
		c.SetReadLimit(MaxText)
	}
	return c, err
}

func asUser(ctx context.Context) context.Context {
	// A user's request always carries a request ID (httpkit.WithRequestID).
	ctx = httpkit.WithRequestIDValue(ctx, "req-1")
	return agentproto.WithCaller(ctx, agentproto.Caller{ActorID: "u-1", ActorName: "andy", RequestID: "req-1"})
}
