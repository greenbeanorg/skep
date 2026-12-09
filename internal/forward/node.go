package forward

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/layout"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/ids"
)

// Timings of the node's own work (D2, D15, D16).
const (
	registerEvery = 10 * time.Second
	bindRetry     = 10 * time.Second
	renewEvery    = 24 * time.Hour
	stepEvery     = time.Second
)

// CheckName is skep-api's health check of forwarding (D45), not critical.
const CheckName = "node_forwarding"

// Cluster is what the node needs from skep-cluster's socket
// (peerapi.Client).
type Cluster interface {
	PeersSource
	APIKey(ctx context.Context, req peerapi.APIKeyRequest) (peerapi.APIKeyResult, error)
	GuestOwner(ctx context.Context, id string) (peerapi.GuestOwnerAnswer, error)
}

// NodeOptions configures the node's forwarding.
type NodeOptions struct {
	// KeyDir is <API state directory>/nodekey: directory 0700, node.key
	// 0600, node.crt, owned by skep-api's account (D1).
	KeyDir  string
	Cluster Cluster
	Users   UserLookup
	// Port is the node listener's port; 0 is Port.
	Port int
	// Switched records a replacement of the API node key (step 8e-2b,
	// D16). Optional.
	Switched func(ctx context.Context, oldPin, newPin string)
	Now      func() time.Time
	Logger   *slog.Logger
}

// Node is skep-api's forwarding state: the API node key, the peers copy,
// the registration of the key, the node listener, the receiver and the
// client.
type Node struct {
	o      NodeOptions
	log    *slog.Logger
	now    func() time.Time
	peers  *Peers
	recv   *Receiver
	client *Client
	// streams are the forwarded consoles open now.
	streams *Streams
	// replStreams are the replication streams (step 9a-2b, D9).
	replStreams *Streams
	// syncKeyDir syncs KeyDir; tests stop the switch there.
	syncKeyDir func() error

	mu  sync.Mutex
	key *nodekey.Key
	// keyErr is why the key may not be used; Key is nil while it is set.
	keyErr error
	// nextPin is the pin of the waiting next key (D16), nextErr why the
	// next key cannot be used, switching the pin of a next key whose
	// rename this process did and whose switch is not complete.
	nextPin   string
	nextErr   error
	switching string
	handler   http.Handler
	listener  *NodeListener
	listenErr error
	nextBind  time.Time
	nextReg   time.Time
	regErr    string
	lastRenew time.Time
}

// NewNode returns the node's forwarding. SetHandler and Run complete it.
func NewNode(o NodeOptions) *Node {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Port == 0 {
		o.Port = Port
	}
	n := &Node{o: o, log: o.Logger, now: o.Now, streams: NewStreams(),
		replStreams: NewStreamsLimited(MaxReplicationPerOrigin, MaxReplication)}
	n.syncKeyDir = func() error { return layout.SyncDir(o.KeyDir) }
	n.peers = NewPeers(o.Cluster, o.Logger, o.Now)
	n.recv = NewReceiver(n.peers, o.Users, o.Now)
	n.client = NewClient(n, n.peers, o.Now)
	n.client.port = o.Port
	return n
}

// Peers is the peers copy.
func (n *Node) Peers() *Peers { return n.peers }

// Receiver makes the receiver's checks.
func (n *Node) Receiver() *Receiver { return n.recv }

// Client sends forwarded requests.
func (n *Node) Client() *Client { return n.client }

// PeersNow returns the last peers-read answer and whether it is fresh.
func (n *Node) PeersNow() (peerapi.PeersAnswer, bool) { return n.peers.Current() }

// GuestOwner asks skep-cluster which node owns a guest.
func (n *Node) GuestOwner(ctx context.Context, id string) (peerapi.GuestOwnerAnswer, error) {
	return n.o.Cluster.GuestOwner(ctx, id)
}

// Forward sends a request to a usable peer (Client.Forward).
func (n *Node) Forward(ctx context.Context, p peerapi.Peer, req Request) Result {
	return n.client.Forward(ctx, p, req)
}

// OpenStream opens a stream to a usable peer (Client.OpenStream).
func (n *Node) OpenStream(ctx context.Context, p peerapi.Peer, req Request) (*websocket.Conn, Result) {
	return n.client.OpenStream(ctx, p, req)
}

// Streams holds the streams open now.
func (n *Node) Streams() *Streams { return n.streams }

// ReplicationStreams holds the replication streams open now, with their
// own limits (step 9a-2b, D9).
func (n *Node) ReplicationStreams() *Streams { return n.replStreams }

// ForwardNode sends a node request to a usable peer (Client.ForwardNode).
func (n *Node) ForwardNode(ctx context.Context, p peerapi.Peer, req NodeRequest) Result {
	return n.client.ForwardNode(ctx, p, req)
}

// OpenNodeStream opens a stream on a node route of a usable peer
// (Client.OpenNodeStream).
func (n *Node) OpenNodeStream(ctx context.Context, p peerapi.Peer, req NodeRequest) (*websocket.Conn, Result) {
	return n.client.OpenNodeStream(ctx, p, req)
}

// PeerHasKey reports whether the peers copy is fresh and the node is a
// usable peer whose API pin is pin (D5, D9).
func (n *Node) PeerHasKey(nodeID, pin string) bool {
	p, ok := n.peers.ByAPIPin(pin)
	return ok && p.NodeID == nodeID
}

// StreamUser reads a user from this node's copy (D9).
func (n *Node) StreamUser(ctx context.Context, id string) (auth.User, error) {
	return n.o.Users.UserByID(ctx, id)
}

// Key implements Identity: the API node key, or nil while it may not be
// used.
func (n *Node) Key() *nodekey.Key {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.keyErr != nil {
		return nil
	}
	return n.key
}

// SetHandler sets the node listener's handler (api.NewNodeHandler).
func (n *Node) SetHandler(h http.Handler) {
	n.mu.Lock()
	n.handler = h
	n.mu.Unlock()
}

// Run keeps the peers copy, the key, the registration and the listener
// until ctx ends; the listener is closed then.
func (n *Node) Run(ctx context.Context) {
	done := make(chan struct{})
	go func() { defer close(done); n.peers.Run(ctx) }()
	t := time.NewTicker(stepEvery)
	defer t.Stop()
	for {
		changed := n.peers.Changed()
		n.Step(ctx)
		select {
		case <-ctx.Done():
			n.closeListener()
			n.streams.stop()
			n.replStreams.stop()
			<-done
			return
		case <-changed:
		case <-t.C:
		}
	}
}

// Step does one round of the work from the last fresh answer.
func (n *Node) Step(ctx context.Context) {
	a, fresh := n.peers.Current()
	if !fresh {
		return
	}
	if !n.checkKey(ctx, a) {
		return
	}
	if a.ListenAddress == "" {
		// A host without a listen address opens no port and creates no
		// key.
		n.closeListener()
		return
	}
	key := n.ensureKey(a.NodeID)
	if key == nil {
		return
	}
	if !n.replaceKey(ctx, a, key) {
		n.register(ctx, a, key.Pin())
	}
	n.ensureListener(a.ListenAddress, key)
}

// ensureKey loads or creates the API node key (D2). It never replaces a
// key: a key file that cannot be used is a health warning and nothing is
// deleted.
func (n *Node) ensureKey(nodeID string) *nodekey.Key {
	n.mu.Lock()
	key, due := n.key, n.lastRenew.IsZero() || n.now().Sub(n.lastRenew) >= renewEvery
	n.mu.Unlock()
	if key != nil {
		if due {
			n.renew(key, nodeID)
		}
		return key
	}
	var err error
	var repaired error
	if err = os.MkdirAll(n.o.KeyDir, 0o700); err == nil {
		err = os.Chmod(n.o.KeyDir, 0o700)
	}
	if err == nil {
		// A rename of the next key whose sync an earlier process did not
		// complete is synced before its key is used.
		err = n.syncKeyDir()
	}
	if err == nil {
		if nodekey.Exists(n.o.KeyDir) {
			key, repaired, err = nodekey.LoadRepairPrefix(n.o.KeyDir, nodekey.PrefixAPI, nodeID, n.now())
		} else {
			key, err = nodekey.CreatePrefix(n.o.KeyDir, nodekey.PrefixAPI, nodeID, n.now())
			if err == nil {
				n.log.Info("created the API node key for forwarding between nodes", "dir", n.o.KeyDir, "pin", key.Pin())
			}
		}
	}
	if repaired != nil {
		n.log.Warn("the API node key's certificate was issued again with the same key", "reason", repaired)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if err != nil {
		if n.keyErr == nil || n.keyErr.Error() != err.Error() {
			n.log.Error("cannot use the API node key; forwarding stays off and nothing is deleted", "dir", n.o.KeyDir, "error", err)
		}
		n.keyErr = err
		return nil
	}
	n.key, n.keyErr, n.lastRenew = key, nil, n.now()
	return key
}

func (n *Node) renew(key *nodekey.Key, nodeID string) {
	renewed, err := key.RenewIfDue(nodeID, n.now())
	n.mu.Lock()
	n.lastRenew = n.now()
	n.mu.Unlock()
	if err != nil {
		n.log.Error("cannot renew the API node key's certificate", "error", err)
	} else if renewed {
		n.log.Info("API node key's certificate renewed with the same key", "not_after", key.NotAfter())
	}
}

// maySetPin reports whether the answer says this node may change its own
// API pin now, and that pin.
func maySetPin(a peerapi.PeersAnswer) (string, bool) {
	self, ok := a.Self()
	return self.APIPin, ok && !a.Joining && !a.Removed && !a.Stalled && a.Current && self.State == clusterstate.StateMember
}

// register asks skep-cluster to set this node's API pin (D15), at most
// once every 10 s, while the answer says this node is a member whose API
// pin is not pin.
func (n *Node) register(ctx context.Context, a peerapi.PeersAnswer, pin string) {
	if cur, ok := maySetPin(a); !ok || cur == pin {
		return
	}
	n.mu.Lock()
	due := !n.now().Before(n.nextReg)
	if due {
		n.nextReg = n.now().Add(registerEvery)
	}
	n.mu.Unlock()
	if !due {
		return
	}
	op, err := ids.NewUUID()
	if err != nil {
		return
	}
	res, err := n.o.Cluster.APIKey(ctx, peerapi.APIKeyRequest{Pin: pin, OpID: op})
	n.mu.Lock()
	defer n.mu.Unlock()
	if err != nil {
		if err.Error() != n.regErr {
			n.log.Warn("the API node key could not be registered yet; retrying", "error", err)
		}
		n.regErr = err.Error()
		return
	}
	n.regErr = ""
	n.log.Info("the API node key is registered in the membership", "pin", pin, "index", res.Index, "outcome", res.Outcome)
}

// ensureListener opens, moves or keeps the node listener (D16).
func (n *Node) ensureListener(listen string, key *nodekey.Key) {
	want, err := nodeAddr(listen, n.o.Port)
	n.mu.Lock()
	l, h := n.listener, n.handler
	if l != nil && (err != nil || l.Addr() != want) {
		n.listener = nil
	}
	n.mu.Unlock()
	if l != nil {
		if err == nil && l.Addr() == want {
			return
		}
		_ = l.Close()
		n.streams.endAll(true)
		n.replStreams.endAll(true)
		n.log.Info("node listener closed: the listen address changed", "address", l.Addr().String())
	}
	n.mu.Lock()
	if err == nil && n.now().Before(n.nextBind) {
		n.mu.Unlock()
		return
	}
	n.mu.Unlock()
	if err == nil && h == nil {
		err = errors.New("no handler")
	}
	var nl *NodeListener
	if err == nil {
		nl, err = ListenNode(want, func() *tls.Certificate { return key.Certificate() }, n.peers.AcceptPin, h, n.now, n.log)
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if err != nil {
		if n.listenErr == nil || n.listenErr.Error() != err.Error() {
			n.log.Error("cannot open the node listener; retrying every 10 s", "address", want.String(), "error", err)
		}
		n.listenErr, n.nextBind = err, n.now().Add(bindRetry)
		return
	}
	n.listener, n.listenErr = nl, nil
	n.log.Info("node listener open (forwarding between nodes)", "address", nl.BoundAddr())
}

func (n *Node) closeListener() {
	n.mu.Lock()
	l := n.listener
	n.listener, n.listenErr = nil, nil
	n.mu.Unlock()
	if l != nil {
		_ = l.Close()
		// http.Server.Close leaves the streams it accepted open (D11).
		n.streams.endAll(true)
		n.replStreams.endAll(true)
		n.log.Info("node listener closed", "address", l.Addr().String())
	}
}

// ListenerAddr is the node listener's bound address, or "".
func (n *Node) ListenerAddr() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.listener == nil {
		return ""
	}
	return n.listener.BoundAddr()
}

// Health is the node_forwarding check (D45): empty on a host without a
// listen address (or before skep-cluster has ever answered).
func (n *Node) Health(context.Context) string {
	a, _ := n.peers.Current()
	if a.ListenAddress == "" {
		return ""
	}
	var out []string
	if p := n.peers.Problem(); p != "" {
		out = append(out, p+": nothing is forwarded and no node is accepted")
	}
	n.mu.Lock()
	key, keyErr, l, listenErr, regErr := n.key, n.keyErr, n.listener, n.listenErr, n.regErr
	nextPin, nextErr, switching := n.nextPin, n.nextErr, n.switching
	n.mu.Unlock()
	if nextErr != nil {
		msg := "the new API node key cannot be used, the current one stays in use: "
		if switching != "" {
			msg = "the new API node key is registered but the switch to it is not complete: "
		}
		out = append(out, msg+nextErr.Error())
	}
	switch {
	case keyErr != nil:
		out = append(out, "the API node key cannot be used: "+keyErr.Error())
	case key == nil:
		out = append(out, "the API node key does not exist yet")
	default:
		self, ok := a.Self()
		waiting := nextPin != "" && self.APIPin != nextPin
		switch {
		case switching != "":
			// nextErr says why it is not complete.
		case ok && waiting:
			msg := "a new API node key (" + nextPin + ") waits to be registered; every member must be up"
			if regErr != "" {
				msg += " (last answer: " + regErr + ")"
			}
			out = append(out, msg)
		case ok && nextPin == "" && self.APIPin != key.Pin():
			msg := "the API node key is not registered in the membership yet"
			if regErr != "" {
				msg += " (last answer: " + regErr + ")"
			}
			out = append(out, msg)
		}
	}
	if l == nil {
		msg := fmt.Sprintf("the node listener on %s port %d is not open", a.ListenAddress, n.o.Port)
		if listenErr != nil {
			msg += ": " + listenErr.Error()
		}
		out = append(out, msg)
	}
	return strings.Join(out, "; ")
}
