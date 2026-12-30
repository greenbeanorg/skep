package api

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/internal/guestinv"
	"github.com/greenbeanorg/skep/internal/guestinv/guestinvtest"
	"github.com/greenbeanorg/skep/pkg/models"
)

// fakeMembership is the three skep-clusters' replicated state as the
// three skep-apis see it: the member entries, the API pins they register
// and the guest owners.
type fakeMembership struct {
	mu     sync.Mutex
	nodes  []peerapi.Peer
	owners map[string]peerapi.GuestOwnerAnswer
	// cl, when set, answers the owner of a guest that owners lacks.
	cl *guestinvtest.Cluster
	// view, when set, changes the peers one node sees.
	view map[string]func([]peerapi.Peer)
}

// fakeCluster is one node's socket.
type fakeCluster struct {
	m    *fakeMembership
	self string
	ip   string
}

func (c *fakeCluster) Peers(ctx context.Context, after uint64, wait time.Duration) (peerapi.PeersAnswer, error) {
	c.m.mu.Lock()
	defer c.m.mu.Unlock()
	a := peerapi.PeersAnswer{ClusterID: "c0c0c0c0-0000-4000-8000-000000000000", NodeID: c.self, ListenAddress: c.ip, Current: true, LeaderKnown: true,
		MembershipIndex: after + 1, Peers: append([]peerapi.Peer(nil), c.m.nodes...)}
	if f := c.m.view[c.self]; f != nil {
		f(a.Peers)
	}
	if s, ok := a.Self(); ok {
		a.NodeName = s.Name
	}
	return a, nil
}

func (c *fakeCluster) APIKey(_ context.Context, req peerapi.APIKeyRequest) (peerapi.APIKeyResult, error) {
	c.m.mu.Lock()
	defer c.m.mu.Unlock()
	for i := range c.m.nodes {
		if c.m.nodes[i].NodeID == c.self {
			c.m.nodes[i].APIPin = req.Pin
		}
	}
	return peerapi.APIKeyResult{Index: 1, Outcome: peerapi.APIKeyApplied}, nil
}

func (c *fakeCluster) GuestOwner(_ context.Context, id string) (peerapi.GuestOwnerAnswer, error) {
	c.m.mu.Lock()
	defer c.m.mu.Unlock()
	if a, ok := c.m.owners[id]; ok || c.m.cl == nil {
		return a, nil
	}
	for _, g := range c.m.cl.Machine().Guests().Guests {
		if g.ID == id {
			return peerapi.GuestOwnerAnswer{Found: true, Kind: g.Kind, Owner: g.Owner}, nil
		}
	}
	return peerapi.GuestOwnerAnswer{}, nil
}

// freePort finds a TCP port free on loopback.
func freePort(t *testing.T) int {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// nodeStack is one skep-api of the in-process cluster, with its agent, its
// guest inventory socket and its quorum.
type nodeStack struct {
	id     string
	h      http.Handler
	node   *forward.Node
	users  *nodeUsers
	stop   context.CancelFunc
	keyDir string
	agent  *recAgent
	sock   *guestinvtest.Socket
	quorum atomic.Bool
	// repl is the node's replication service (step 9a-2b).
	repl *fakeRepl
}

// consoleTick is the consoles' periodic check in these tests.
const consoleTick = 100 * time.Millisecond

// nodeUsers is one node's copy of the users: the shared one, or what the
// test puts in its place.
type nodeUsers struct {
	forward.UserLookup
	mu  sync.Mutex
	get func(u auth.User, err error) (auth.User, error)
}

func (n *nodeUsers) set(get func(auth.User, error) (auth.User, error)) {
	n.mu.Lock()
	n.get = get
	n.mu.Unlock()
}

func (n *nodeUsers) UserByID(ctx context.Context, id string) (auth.User, error) {
	u, err := n.UserLookup.UserByID(ctx, id)
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.get != nil {
		return n.get(u, err)
	}
	return u, err
}

// threeNodes is an in-process three-node cluster: three skep-api stacks
// with their own API node keys, real node listeners on loopback, the
// registration of each key, and one replicated guest inventory.
type threeNodes struct {
	e                      *env
	m                      *fakeMembership
	cl                     *guestinvtest.Cluster
	smith, langrishe, star *nodeStack
}

func newThreeNodes(t *testing.T, e *env) *threeNodes {
	t.Helper()
	port := freePort(t)
	r := &threeNodes{e: e, cl: guestinvtest.New()}
	r.cl.AddStar()
	r.m = &fakeMembership{owners: map[string]peerapi.GuestOwnerAnswer{}, cl: r.cl}
	names := []string{"smith", "langrishe", "star"}
	ids := []string{guestinvtest.NodeA, guestinvtest.NodeB, guestinvtest.NodeC}
	// The nodes share loopback; each binds its own address.
	ips := []string{"127.0.0.1", "127.0.0.2", "127.0.0.3"}
	for i, n := range names {
		r.m.nodes = append(r.m.nodes, peerapi.Peer{NodeID: ids[i], Name: n, Address: ips[i] + ":8444", State: "member", RaftServer: true})
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	// Made before the nodes' cleanup is registered, so removed after it.
	keyBase := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	t.Cleanup(func() { cancel(); wg.Wait() })
	var nodes []*forward.Node
	for i, n := range names {
		users := &nodeUsers{UserLookup: e.stack.Store}
		keyDir := keyBase + "/" + n + "/nodekey"
		node := forward.NewNode(forward.NodeOptions{KeyDir: keyDir, Cluster: &fakeCluster{m: r.m, self: ids[i], ip: ips[i]},
			Users: users, Port: port, Logger: quiet})
		st := &nodeStack{id: ids[i], node: node, users: users, keyDir: keyDir, agent: newRecAgent(ids[i]), sock: r.cl.Node(ids[i])}
		st.quorum.Store(true)
		st.repl = &fakeRepl{}
		opts := Options{Backend: st.agent, Replication: st.repl, BackupJobs: &fakeJobs{}, HA: &fakeHA{}, Moves: &fakeMoves{rec: st.agent.rec}, Auth: e.authn, Users: e.users, Audit: e.access, AuditLog: e.access, Logger: quiet,
			Forward: node, Quorum: st.quorum.Load, ConsoleSessionCheck: consoleTick, Guests: guestinv.Service{Inventory: guestinv.New(st.sock, quiet)}}
		st.h = NewHandler(opts)
		opts.Forward, opts.Streams = nil, node
		node.SetHandler(NewNodeHandler(opts, node.Receiver()))
		nodes = append(nodes, node)
		switch i {
		case 0:
			r.smith = st
		case 1:
			r.langrishe = st
		case 2:
			r.star = st
		}
		wg.Add(1)
		nctx, ncancel := context.WithCancel(ctx)
		st.stop = ncancel
		go func() { defer wg.Done(); node.Run(nctx) }()
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		ready := true
		r.m.mu.Lock()
		for _, p := range r.m.nodes {
			ready = ready && p.APIPin != ""
		}
		r.m.mu.Unlock()
		for _, n := range nodes {
			ready = ready && n.ListenerAddr() != "" && n.Health(ctx) == ""
		}
		if ready {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("not ready: %+v %q", r.m.nodes, nodes[2].Health(ctx))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// D46: a forwarded power action across an in-process three-node cluster,
// with the user recorded on both sides.
func TestForwardAcrossThreeNodes(t *testing.T) {
	e := shared(t)
	r := newThreeNodes(t, e)
	r.m.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: "container", Owner: r.star.id, OwnerName: "star"}
	path := Prefix + "/containers/" + fwGuest + "/actions"
	rec := e.serve(r.smith.h, request{method: http.MethodPost, path: path, role: auth.RoleOperator, body: `{"action":"stop"}`})
	if rec.Code != http.StatusAccepted || rec.Header().Get(models.NodeHeader) != r.star.id {
		t.Fatalf("forwarded power action: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	rid := rec.Header().Get("X-Request-ID")
	calls := r.star.agent.take()
	if len(r.smith.agent.take()) != 0 || len(calls) != 1 || calls[0].op != "ContainerAction" || calls[0].caller.ActorID != e.ids[auth.RoleOperator] ||
		calls[0].caller.OriginNode != r.smith.id || !strings.HasPrefix(calls[0].caller.Envelope, "v1.") || calls[0].caller.RequestID != rid {
		t.Fatalf("star's agent: %+v", calls)
	}
	// Both sides recorded the user with the same request ID: smith's
	// forward.send, star's container.stop with the origin node.
	if e.auditCount(t, "request_id = ? AND action = ? AND actor_id = ?", rid, ActionForwardSend, e.ids[auth.RoleOperator]) != 1 ||
		e.auditCount(t, "request_id = ? AND action = ? AND actor_id = ? AND details LIKE ?", rid, "container.stop", e.ids[auth.RoleOperator], "%\"origin_node\":\""+r.smith.id+"\"%") != 1 {
		t.Fatal("the user is not recorded on both sides")
	}
	if rec := e.serve(r.langrishe.h, request{method: http.MethodGet, path: Prefix + "/containers/" + fwGuest, role: auth.RoleViewer}); rec.Code != 200 || rec.Header().Get(models.NodeHeader) != r.star.id {
		t.Fatalf("read through langrishe: %d", rec.Code)
	}
	// The guest owner on smith itself: served by smith's agent.
	r.m.mu.Lock()
	r.m.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: "container", Owner: r.smith.id}
	r.m.mu.Unlock()
	if rec := e.serve(r.smith.h, request{method: http.MethodGet, path: Prefix + "/containers/" + fwGuest, role: auth.RoleViewer}); rec.Code != 200 || rec.Header().Get(models.NodeHeader) != "" || len(r.smith.agent.take()) != 1 {
		t.Fatalf("local: %d", rec.Code)
	}
}
