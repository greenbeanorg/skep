// Package rootapi is the root agent's client of its own node's
// skep-cluster: the two operations it reads, lease and ha-read (ADR 0014
// B1, amendment 12). skep-cluster runs as an unprivileged account; what it
// answers is read as an outsider's. On every connection, before a byte is
// sent, the server's credentials must be that account's, as the kernel
// gives them.
//
// The agent links it, so it imports nothing of Raft, the store, the
// service or the listener.
package rootapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/peercred"
	"github.com/greenbeanorg/skep/internal/sysaccount"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Account is the account skep-cluster runs as.
const Account = "skep-cluster"

// Limits of the two requests, and the longest lease the agent believes.
const (
	LeaseLimit = 2 * time.Second
	ReadLimit  = 3 * time.Second
	MaxLease   = 35 * time.Second
)

// Errors of a request.
var (
	// ErrNoAnswer: no complete answer came.
	ErrNoAnswer = errors.New("skep-cluster did not answer")
	// ErrPeer: the socket's server is not skep-cluster's account.
	ErrPeer = errors.New("the server of skep-cluster's socket is not the account " + Account)
	// ErrAnswer: the answer is not a valid one, and is not believed.
	ErrAnswer = errors.New("skep-cluster's answer is not valid")
)

// Options configures a client.
type Options struct {
	Socket string
	// NodeID is the agent's node: an answer of another is refused.
	NodeID string
	// DevMode accepts the agent's own UID besides.
	DevMode bool
	Logger  *slog.Logger

	// lookup finds the account's UID (tests); nil asks the system.
	lookup func() (uint32, error)
}

// Client asks skep-cluster.
type Client struct {
	o    Options
	http *http.Client

	mu      sync.Mutex
	uid     *uint32 // the account's, once found
	refused string  // what was last logged of the server's credentials
}

// New returns a client.
func New(o Options) *Client {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.lookup == nil {
		o.lookup = func() (uint32, error) {
			a, err := sysaccount.Lookup(Account)
			return a.UID, err
		}
	}
	c := &Client{o: o}
	c.http = &http.Client{
		// dial is the only way to a connection: no proxy, no connection is
		// kept, no redirect is followed.
		Transport:     &http.Transport{DialContext: c.dial, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return c
}

// dial connects and checks who serves the socket before the connection is
// used.
func (c *Client) dial(ctx context.Context, _, _ string) (net.Conn, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", c.o.Socket)
	if err != nil {
		return nil, err
	}
	if err := c.check(conn); err != nil {
		conn.Close()
		c.sayRefused(err.Error())
		return nil, fmt.Errorf("%w: %v", ErrPeer, err)
	}
	c.sayRefused("")
	return conn, nil
}

func (c *Client) check(conn net.Conn) error {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return errors.New("not a Unix socket")
	}
	allowed, err := c.allowed()
	if err != nil {
		return err
	}
	cred, err := peercred.FromConn(uc)
	if err != nil {
		return err
	}
	if !slices.Contains(allowed, cred.UID) {
		return fmt.Errorf("its UID is %d", cred.UID)
	}
	return nil
}

// allowed is the UIDs the server may have. The account is looked up again
// while it is not found.
func (c *Client) allowed() ([]uint32, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.uid == nil {
		uid, err := c.o.lookup()
		if err == nil {
			c.uid = &uid
		} else if !c.o.DevMode {
			return nil, err
		}
	}
	var out []uint32
	if c.uid != nil {
		out = append(out, *c.uid)
	}
	if c.o.DevMode {
		out = append(out, uint32(os.Getuid()))
	}
	return out, nil
}

// sayRefused logs a refused server once per change.
func (c *Client) sayRefused(why string) {
	c.mu.Lock()
	changed := c.refused != why
	c.refused = why
	c.mu.Unlock()
	if changed && why != "" {
		c.o.Logger.Error("the server of skep-cluster's socket is not believed", "socket", c.o.Socket, "reason", why)
	}
}

func (c *Client) get(ctx context.Context, path string, max int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://skep-cluster"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if errors.Is(err, ErrPeer) {
		return nil, err
	} else if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoAnswer, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNoAnswer, err)
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%w: longer than %d bytes", ErrAnswer, max)
	}
	if resp.StatusCode != http.StatusOK {
		var e models.ErrorResponse
		_ = json.Unmarshal(b, &e)
		return nil, fmt.Errorf("%w: status %d %.200q", ErrNoAnswer, resp.StatusCode, e.Error.Message)
	}
	return b, nil
}

// Lease asks for the node's lease, for LeaseLimit at most.
func (c *Client) Lease(ctx context.Context) (haapi.Lease, error) {
	ctx, cancel := context.WithTimeout(ctx, LeaseLimit)
	defer cancel()
	b, err := c.get(ctx, haapi.PathLease, 16<<10)
	if err != nil {
		return haapi.Lease{}, err
	}
	l, err := parseLease(b, c.o.NodeID)
	if err != nil {
		return haapi.Lease{}, fmt.Errorf("%w: %v", ErrAnswer, err)
	}
	return l, nil
}

// parseLease reads a lease answer strictly: every field of haapi.Lease and
// no other, each within its bounds.
func parseLease(b []byte, nodeID string) (haapi.Lease, error) {
	var a struct {
		Held         *bool   `json:"held"`
		RemainingMS  *int64  `json:"remaining_ms"`
		LengthMS     *int64  `json:"length_ms"`
		ClusterID    *string `json:"cluster_id"`
		NodeID       *string `json:"node_id"`
		FeatureLevel *int    `json:"feature_level"`
		Reason       *string `json:"reason"`
		Message      *string `json:"message"`
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&a); err != nil {
		return haapi.Lease{}, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return haapi.Lease{}, errors.New("more than one JSON value")
	}
	if a.Held == nil || a.RemainingMS == nil || a.LengthMS == nil || a.ClusterID == nil || a.NodeID == nil ||
		a.FeatureLevel == nil || a.Reason == nil || a.Message == nil {
		return haapi.Lease{}, errors.New("a field is missing")
	}
	l := haapi.Lease{Held: *a.Held, RemainingMS: *a.RemainingMS, LengthMS: *a.LengthMS, ClusterID: *a.ClusterID, NodeID: *a.NodeID,
		FeatureLevel: *a.FeatureLevel, Reason: *a.Reason, Message: *a.Message}
	limit := MaxLease.Milliseconds()
	_, known := haapi.LeaseReasons[l.Reason]
	switch {
	case nodeID == "" || l.NodeID != nodeID:
		return haapi.Lease{}, errors.New("it is of another node")
	case l.RemainingMS < 0 || l.RemainingMS > limit:
		return haapi.Lease{}, errors.New("remaining_ms is out of range")
	case l.LengthMS <= 0 || l.LengthMS > limit:
		return haapi.Lease{}, errors.New("length_ms is out of range")
	case l.Held && l.Reason != "":
		return haapi.Lease{}, errors.New("a held lease has a reason")
	case !l.Held && (l.RemainingMS != 0 || !known):
		return haapi.Lease{}, errors.New("a lease that is not held has time left, or no known reason")
	}
	return l, nil
}

// Read asks ha-read without a wait, for ReadLimit at most. The answer is
// the caller's to judge; one of another node is refused here.
func (c *Client) Read(ctx context.Context) (haapi.Answer, error) {
	ctx, cancel := context.WithTimeout(ctx, ReadLimit)
	defer cancel()
	b, err := c.get(ctx, haapi.PathHARead, 16<<20)
	if err != nil {
		return haapi.Answer{}, err
	}
	var a haapi.Answer
	if err := json.Unmarshal(b, &a); err != nil {
		return haapi.Answer{}, fmt.Errorf("%w: %v", ErrAnswer, err)
	}
	if c.o.NodeID == "" || a.NodeID != c.o.NodeID {
		return haapi.Answer{}, fmt.Errorf("%w: it is of another node", ErrAnswer)
	}
	return a, nil
}
