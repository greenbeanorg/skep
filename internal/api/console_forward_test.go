package api

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/console"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/internal/ids"
	"github.com/greenbeanorg/skep/internal/internalapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// agentLog records the agent's audit entries.
type agentLog struct {
	mu      sync.Mutex
	entries []audit.Entry
}

func (l *agentLog) Write(_ context.Context, e audit.Entry) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, e)
	return nil
}

func (l *agentLog) find(action, requestID string) (audit.Entry, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.entries {
		if e.Action == action && e.RequestID == requestID {
			return e, true
		}
	}
	return audit.Entry{}, false
}

// agentConsole gives an agent one running VM whose console prints "boot"
// and echoes what is typed: the real broker and relay behind a WebSocket.
func agentConsole(t *testing.T, a *recAgent) *agentLog {
	t.Helper()
	log := &agentLog{}
	b := console.New(console.Options{Audit: log, Logger: quietLog(), Open: func(string) (io.ReadWriteCloser, error) {
		dev, guest := net.Pipe()
		go func() {
			_, _ = guest.Write([]byte("boot"))
			_, _ = io.Copy(guest, guest)
		}()
		return dev, nil
	}})
	a.console = func(ctx context.Context, id string) (*websocket.Conn, error) {
		c, _ := agentproto.CallerFrom(ctx)
		sess, err := b.Attach(ctx, id, true, console.Who{Actor: models.TaskActor{ID: c.ActorID, Name: c.ActorName},
			RequestID: c.RequestID, SourceIP: c.SourceIP, OriginNode: c.OriginNode, Envelope: c.Envelope})
		if err != nil {
			return nil, err
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			internalapi.Relay(context.Background(), conn, sess)
			_ = conn.CloseNow()
			sess.Detach(context.Background())
		}))
		t.Cleanup(srv.Close)
		conn, _, err := websocket.Dial(ctx, srv.URL, nil)
		return conn, err
	}
	return log
}

// consoleRig is the three nodes with star's VM fwGuest running.
type consoleRig struct {
	*threeNodes
	t   *testing.T
	log *agentLog
	srv *httptest.Server // smith's public API
}

func newConsoleRig(t *testing.T) *consoleRig {
	t.Helper()
	r := &consoleRig{threeNodes: newThreeNodes(t, shared(t)), t: t}
	r.m.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: "vm", Owner: r.star.id, OwnerName: "star"}
	r.log = agentConsole(t, r.star.agent)
	r.srv = httptest.NewServer(r.smith.h)
	t.Cleanup(r.srv.Close)
	return r
}

// dial opens the console through smith as a role.
func (r *consoleRig) dial(role string) (*websocket.Conn, *http.Response, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return websocket.Dial(ctx, r.srv.URL+Prefix+"/vms/"+fwGuest+"/console/serial",
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + r.e.tokens[role]}}})
}

// open opens it and reads the scrollback; it returns the request ID.
func (r *consoleRig) open(role string) (*websocket.Conn, string) {
	r.t.Helper()
	c, resp, err := r.dial(role)
	if err != nil {
		r.t.Fatalf("open: %v", err)
	}
	if resp.Header.Get(models.NodeHeader) != r.star.id {
		r.t.Fatalf("no Skep-Node: %v", resp.Header)
	}
	r.read(c, "boot")
	return c, resp.Header.Get("X-Request-Id")
}

func (r *consoleRig) read(c *websocket.Conn, want string) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	got := ""
	for !strings.Contains(got, want) {
		_, b, err := c.Read(ctx)
		if err != nil {
			r.t.Fatalf("read %q: %v", got, err)
		}
		got += string(b)
	}
}

// rotate writes a node's next key, as "skep-api nodekey rotate" does.
func (r *consoleRig) rotate(st *nodeStack) string {
	r.t.Helper()
	pin, err := nodekey.CreateNext(st.keyDir)
	if err != nil {
		r.t.Fatal(err)
	}
	return pin
}

// wantClose waits for the close frame, at most 15 s (a registration is
// repeated only every 10 s).
func (r *consoleRig) wantClose(name string, c *websocket.Conn, code websocket.StatusCode, reason string) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for {
		_, _, err := c.Read(ctx)
		if err == nil {
			continue
		}
		var ce websocket.CloseError
		if !errors.As(err, &ce) || ce.Code != code || !strings.Contains(ce.Reason, reason) {
			r.t.Fatalf("%s: closed with %v, want %d %q", name, err, code, reason)
		}
		return
	}
}

// wantAudit waits for one access audit entry.
func (r *consoleRig) wantAudit(name, where string, args ...any) {
	r.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		n := r.e.auditCount(r.t, where, args...)
		if n == 1 {
			return
		}
		if n > 1 || time.Now().After(deadline) {
			r.t.Fatalf("%s: %d entries", name, n)
		}
	}
}

const (
	auditOrigin   = "request_id = ? AND action = ? AND details LIKE '%\"target_node\":%' AND details LIKE ?"
	auditReceiver = "request_id = ? AND action = ? AND details LIKE '%\"origin_node\":%' AND details LIKE ?"
)

// ended checks which side each node's detach names.
func (r *consoleRig) ended(name, rid, origin, receiver string) {
	r.t.Helper()
	r.wantAudit(name+", origin's detach", auditOrigin, rid, actionConsoleDetach, "%\"ended_by\":\""+origin+"\"%")
	r.wantAudit(name+", receiver's detach", auditReceiver, rid, actionConsoleDetach, "%\"ended_by\":\""+receiver+"\"%")
}

// D26: attach, the scrollback, bytes both ways, detach; both nodes' access
// audits and the agent's entries; only the owner's agent is asked.
func TestConsoleThroughAnotherNode(t *testing.T) {
	r := newConsoleRig(t)
	c, rid := r.open(auth.RoleOperator)
	if err := c.Write(context.Background(), websocket.MessageBinary, []byte("hello guest")); err != nil {
		t.Fatal(err)
	}
	r.read(c, "hello guest")
	if err := c.Close(websocket.StatusNormalClosure, "bye"); err != nil {
		t.Fatal(err)
	}
	r.ended("closed by the client", rid, "client", "origin")
	r.wantAudit("origin's attach", auditOrigin, rid, actionConsoleAttach, "%\"target_name\":\"star\"%")
	r.wantAudit("receiver's attach", auditReceiver, rid, actionConsoleAttach, "%"+r.smith.id+"%")
	calls := r.star.agent.take()
	if len(r.smith.agent.take()) != 0 || len(calls) != 1 || calls[0].op != "DialConsole" || calls[0].caller.OriginNode != r.smith.id ||
		calls[0].caller.ActorID != r.e.ids[auth.RoleOperator] || calls[0].caller.RequestID != rid {
		t.Fatalf("agents: %+v", calls)
	}
	for _, action := range []string{console.ActionAttach, console.ActionDetach} {
		var e audit.Entry
		ok := false
		for deadline := time.Now().Add(5 * time.Second); !ok && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			e, ok = r.log.find(action, rid)
		}
		if !ok || e.Details["origin_node"] != r.smith.id || e.Details["envelope"] != calls[0].caller.Envelope {
			t.Errorf("agent's %s: %v %+v", action, ok, e.Details)
		}
	}
	if n := r.star.node.Streams(); n == nil || streamsOpen(r) != 0 {
		t.Errorf("%d streams left", streamsOpen(r))
	}
	// A viewer is refused on the origin: nothing reaches star.
	if _, resp, err := r.dial(auth.RoleViewer); err == nil || resp.StatusCode != 403 || len(r.star.agent.take()) != 0 {
		t.Fatalf("viewer: %v", err)
	}
	// The VM on smith itself: the local console, no Skep-Node, and the
	// local values of ended_by.
	r.m.mu.Lock()
	r.m.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: "vm", Owner: r.smith.id}
	r.m.mu.Unlock()
	agentConsole(t, r.smith.agent)
	c, resp, err := r.dial(auth.RoleOperator)
	if err != nil || resp.Header.Get(models.NodeHeader) != "" {
		t.Fatalf("local: %v", err)
	}
	r.read(c, "boot")
	_ = c.Close(websocket.StatusNormalClosure, "")
	r.wantAudit("local detach", "request_id = ? AND action = ? AND details LIKE ? AND details NOT LIKE '%_node%' AND details NOT LIKE '%close_code%'",
		resp.Header.Get("X-Request-Id"), actionConsoleDetach, "%\"ended_by\":\"client\"%")
}

// streamsOpen counts the streams smith and star hold, after a moment for
// the handlers to return.
func streamsOpen(r *consoleRig) int {
	n := 0
	for i := 0; i < 100; i++ {
		if n = r.smith.node.Streams().Count() + r.star.node.Streams().Count(); n == 0 {
			return 0
		}
		time.Sleep(20 * time.Millisecond)
	}
	return n
}

// D5: each check of the origin, with its close code; the receiver is told
// by a normal close, or dropped.
func TestConsoleOriginChecks(t *testing.T) {
	e := shared(t)
	r := newConsoleRig(t)
	noQuorum := "action = '" + ActionNoQuorum + "' AND request_id = ? AND details NOT LIKE '%origin_node%' AND ? = ''"
	t.Run("session", func(t *testing.T) {
		name, _ := ids.NewUUID()
		name = "stream-" + name[:8]
		u, err := e.users.Create(context.Background(), auth.Actor{Name: "local:0"}, auth.NewUser{Username: name, Password: testPassword, RoleID: auth.RoleOperator})
		if err != nil {
			t.Fatal(err)
		}
		res, err := e.authn.Login(context.Background(), auth.LoginRequest{Username: name, Password: testPassword, Kind: auth.BearerSession, SourceIP: "192.0.2.9"})
		if err != nil {
			t.Fatal(err)
		}
		e.tokens[name] = res.Token
		defer delete(e.tokens, name)
		c, rid := r.open(name)
		// Only this node's session ends: the user's epoch is unchanged.
		if _, err := e.db.Exec(`DELETE FROM sessions WHERE user_id = ?`, u.ID); err != nil {
			t.Fatal(err)
		}
		r.wantClose("session", c, statusSessionEnded, "the session has ended")
		r.ended("session", rid, "session", "origin")
	})
	t.Run("quorum", func(t *testing.T) {
		c, rid := r.open(auth.RoleAdmin)
		r.smith.quorum.Store(false)
		r.wantClose("quorum", c, statusNoQuorum, "no quorum")
		r.smith.quorum.Store(true)
		r.ended("quorum", rid, "no_quorum", "origin")
		r.wantAudit("request.no_quorum", noQuorum, rid, "")
	})
	t.Run("the receiver's pin changed", func(t *testing.T) {
		c, rid := r.open(auth.RoleAdmin)
		r.setPin(r.star.id, "sha256:"+strings.Repeat("0", 64))
		r.wantClose("pin", c, statusNodeConnection, "the connection between the nodes ended")
		r.wantAudit("detach", auditOrigin, rid, actionConsoleDetach, "%\"ended_by\":\"connection\"%")
		r.waitForward()
	})
	t.Run("the receiver is being removed", func(t *testing.T) {
		c, _ := r.open(auth.RoleAdmin)
		r.setState(r.star.id, "removing")
		r.wantClose("removing", c, statusNodeConnection, "")
		r.setState(r.star.id, "member")
		r.waitForward()
	})
	if n := streamsOpen(r); n != 0 {
		t.Errorf("%d streams left", n)
	}
}

// setPin and setState change a member entry as every node sees it.
func (r *consoleRig) setPin(id, pin string) {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	for i := range r.m.nodes {
		if r.m.nodes[i].NodeID == id {
			r.m.nodes[i].APIPin = pin
		}
	}
}

func (r *consoleRig) setState(id, state string) {
	r.m.mu.Lock()
	defer r.m.mu.Unlock()
	for i := range r.m.nodes {
		if r.m.nodes[i].NodeID == id {
			r.m.nodes[i].State = state
		}
	}
}

// waitForward waits until smith can forward to star again and star
// accepts smith.
func (r *consoleRig) waitForward() {
	r.t.Helper()
	for deadline := time.Now().Add(25 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		rec := r.e.serve(r.smith.h, request{method: "GET", path: Prefix + "/vms/" + fwGuest, role: auth.RoleViewer})
		if rec.Code == 200 {
			r.star.agent.take()
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("no forward: %d %s", rec.Code, rec.Body)
		}
	}
}

// D9: each check of the receiver, which alone ends the console: the
// origin's session, copy and quorum are unchanged.
func TestConsoleReceiverChecks(t *testing.T) {
	r := newConsoleRig(t)
	for _, tc := range []struct {
		name   string
		get    func(auth.User, error) (auth.User, error)
		code   websocket.StatusCode
		reason string
		by     string
	}{
		{"user gone", func(auth.User, error) (auth.User, error) { return auth.User{}, models.ErrNotFound }, statusSessionEnded, "the session has ended", "session"},
		{"user disabled", func(u auth.User, err error) (auth.User, error) { u.Disabled = true; return u, err }, statusSessionEnded, "the session has ended", "session"},
		{"credentials changed", func(u auth.User, err error) (auth.User, error) { u.CredentialEpoch++; return u, err }, statusSessionEnded, "the session has ended", "session"},
		{"role without vm:console", func(u auth.User, err error) (auth.User, error) {
			u.Role = auth.Role{Name: "x", Permissions: []string{auth.PermVMRead}}
			return u, err
		}, statusSessionEnded, "the session has ended", "session"},
		{"copy unreadable", func(auth.User, error) (auth.User, error) { return auth.User{}, errors.New("disk") }, statusNoQuorum, "cannot read its copy", "user_copy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rid := r.open(auth.RoleAdmin)
			r.star.users.set(tc.get)
			r.wantClose(tc.name, c, tc.code, tc.reason)
			r.star.users.set(nil)
			r.ended(tc.name, rid, "node", tc.by)
		})
	}
	t.Run("quorum", func(t *testing.T) {
		c, rid := r.open(auth.RoleAdmin)
		r.star.quorum.Store(false)
		r.wantClose("quorum", c, statusNoQuorum, "no quorum")
		r.ended("quorum", rid, "node", "no_quorum")
		r.wantAudit("request.no_quorum", auditReceiver, rid, ActionNoQuorum, "%\"reason\":\"no_quorum\"%")
		// Opening it now: star's own 503, passed through.
		_, resp, err := r.dial(auth.RoleAdmin)
		if err == nil || resp.StatusCode != 503 || resp.Header.Get(models.NodeHeader) != r.star.id {
			t.Fatalf("star without quorum: %v", resp)
		}
		r.star.quorum.Store(true)
	})
	if n := streamsOpen(r); n != 0 {
		t.Errorf("%d streams left", n)
	}
}

// D9 (1): the receiver alone no longer accepts the origin's key. Smith's
// own view is unchanged, so only star can end it.
func TestConsoleReceiverDropsAnOldKey(t *testing.T) {
	r := newConsoleRig(t)
	c, rid := r.open(auth.RoleAdmin)
	r.m.mu.Lock()
	r.m.view = map[string]func([]peerapi.Peer){r.star.id: func(ps []peerapi.Peer) {
		for i := range ps {
			if ps[i].NodeID == r.smith.id {
				ps[i].APIPin = "sha256:" + strings.Repeat("0", 64)
			}
		}
	}}
	r.m.mu.Unlock()
	r.wantClose("old key", c, statusNodeConnection, "")
	r.ended("old key", rid, "connection", "connection")
}

// D6: every kind of end of the receiver's connection.
func TestReceiverEndMapping(t *testing.T) {
	long := strings.Repeat("x", 123)
	for name, tc := range map[string]struct {
		err    error
		code   websocket.StatusCode
		reason string
		why    string
	}{
		"4001":         {websocket.CloseError{Code: 4001, Reason: "the session has ended"}, 4001, "the session has ended", "node"},
		"4002":         {websocket.CloseError{Code: 4002, Reason: "q"}, 4002, "q", "node"},
		"normal":       {websocket.CloseError{Code: 1000, Reason: "the console closed"}, 1000, "the console closed", "node"},
		"long":         {websocket.CloseError{Code: 1000, Reason: long}, 1000, long[:120], "node"},
		"not clean":    {websocket.CloseError{Code: 4002, Reason: "a\x1b[2J\u202eb"}, 4002, "a?[2J?b", "node"},
		"4003":         {websocket.CloseError{Code: 4003, Reason: "x"}, 4003, "the connection between the nodes ended", "connection"},
		"another code": {websocket.CloseError{Code: 1011, Reason: "x"}, 4003, "the connection between the nodes ended", "connection"},
		"no frame":     {io.EOF, 4003, "the connection between the nodes ended", "connection"},
		"no status":    {websocket.CloseError{Code: websocket.StatusNoStatusRcvd}, 4003, "the connection between the nodes ended", "connection"},
	} {
		e := receiverEnd(tc.err)
		if e.code != tc.code || e.reason != tc.reason || e.why != tc.why {
			t.Errorf("%s: %+v", name, e)
		}
	}
}

// D6 and D5 (4), over a real connection: the receiver's side ends normally,
// without a close frame, and stops answering pings.
func TestConsoleFarEnds(t *testing.T) {
	r := newConsoleRig(t)
	t.Run("the guest's console closes", func(t *testing.T) {
		old := r.star.agent.console
		defer func() { r.star.agent.console = old }()
		conns := make(chan *websocket.Conn, 1)
		r.star.agent.console = func(ctx context.Context, id string) (*websocket.Conn, error) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, rq *http.Request) {
				c, _ := websocket.Accept(w, rq, nil)
				_ = c.Write(context.Background(), websocket.MessageBinary, []byte("boot"))
				conns <- c
				<-rq.Context().Done()
			}))
			t.Cleanup(srv.CloseClientConnections)
			c, _, err := websocket.Dial(ctx, srv.URL, nil)
			return c, err
		}
		c, rid := r.open(auth.RoleAdmin)
		go func() { _ = (<-conns).Close(websocket.StatusNormalClosure, "the virtual machine stopped") }()
		r.wantClose("normal", c, websocket.StatusNormalClosure, "the console closed")
		r.ended("normal", rid, "node", "agent")
	})
	// A peer that is not Skep's: it opens the stream and does what the
	// case says.
	relay := func(name string, peer func(*websocket.Conn), code websocket.StatusCode) {
		t.Run(name, func(t *testing.T) {
			pair := func(h func(*websocket.Conn)) *websocket.Conn {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, rq *http.Request) {
					if c, err := websocket.Accept(w, rq, nil); err == nil {
						h(c)
					}
				}))
				t.Cleanup(srv.CloseClientConnections)
				c, _, err := websocket.Dial(context.Background(), srv.URL, nil)
				if err != nil {
					t.Fatal(err)
				}
				return c
			}
			ends := make(chan *streamEnd, 1)
			far := pair(peer)
			client := pair(func(near *websocket.Conn) {
				ends <- (&consoleRelay{near: near, far: far, nearName: "client", farName: "node",
					check:    func(context.Context) *streamEnd { return nil },
					nodeConn: far, readEnd: receiverEnd}).run(context.Background(), consoleTick)
			})
			ctx, cancel := context.WithTimeout(context.Background(), consolePingTimeout+5*time.Second)
			defer cancel()
			_, _, err := client.Read(ctx)
			if websocket.CloseStatus(err) != code {
				t.Fatalf("closed with %v", err)
			}
			if e := <-ends; e.code != code {
				t.Fatalf("%+v", e)
			}
		})
	}
	relay("no close frame", func(c *websocket.Conn) { _ = c.CloseNow() }, statusNodeConnection)
	relay("another code", func(c *websocket.Conn) { _ = c.Close(websocket.StatusInternalError, "x") }, statusNodeConnection)
	relay("4002", func(c *websocket.Conn) { _ = c.Close(statusNoQuorum, "x") }, statusNoQuorum)
	relay("pings unanswered", func(c *websocket.Conn) { time.Sleep(consolePingTimeout + 2*time.Second) }, statusNodeConnection)
	// D9 (5): the same on the receiver, where the origin is the near side.
	t.Run("the origin does not answer pings", func(t *testing.T) {
		ends := make(chan *streamEnd, 1)
		agent := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, rq *http.Request) {
			c, _ := websocket.Accept(w, rq, nil)
			_, _, _ = c.Read(context.Background())
		}))
		t.Cleanup(agent.CloseClientConnections)
		far, _, err := websocket.Dial(context.Background(), agent.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, rq *http.Request) {
			near, err := websocket.Accept(w, rq, nil)
			if err != nil {
				return
			}
			ends <- (&consoleRelay{near: near, far: far, nearName: "origin", farName: "agent",
				check:    func(context.Context) *streamEnd { return nil },
				nodeConn: near, readEnd: originEnd}).run(context.Background(), consoleTick)
		}))
		t.Cleanup(srv.CloseClientConnections)
		// The origin: it opens the stream and never reads.
		if _, _, err := websocket.Dial(context.Background(), srv.URL, nil); err != nil {
			t.Fatal(err)
		}
		select {
		case e := <-ends:
			if e.why != "connection" || e.code != statusNodeConnection {
				t.Fatalf("%+v", e)
			}
		case <-time.After(3 * consolePingTimeout):
			t.Fatal("the stream did not end")
		}
	})
}

// D3: the opening's refusals and a handler's refusal, each audited as an
// attach failure on the origin (D7).
func TestConsoleOpeningRefused(t *testing.T) {
	e := shared(t)
	for name, tc := range map[string]struct {
		set    func(*fwRig)
		status int
		code   string
		audit  string
	}{
		"not sent":     {func(r *fwRig) { r.f.res = forward.Result{Err: forward.Unreachable(r.f.ans.Peers[1], "x")} }, 503, models.CodeNodeUnreachable, models.CodeNodeUnreachable},
		"stale list":   {func(r *fwRig) { r.f.fresh = false }, 503, models.CodeNodeUnreachable, models.CodeNodeUnreachable},
		"not usable":   {func(r *fwRig) { r.f.ans.Peers[1].APIPin = "" }, 503, models.CodeNodeUnreachable, models.CodeNodeUnreachable},
		"clock":        {func(r *fwRig) { r.f.ans.Peers[1].Clock = peerapi.Clock{Known: true, OffsetMillis: 16000} }, 503, models.CodeNodeClockSkew, models.CodeNodeClockSkew},
		"stale_origin": {func(r *fwRig) { r.f.res = forward.Result{Err: &models.Error{Code: auth.CodeUnauthenticated}} }, 401, auth.CodeUnauthenticated, auth.CodeUnauthenticated},
		"not running": {func(r *fwRig) {
			r.f.res = forward.Result{Status: 409, Header: http.Header{"Content-Type": {"application/json"}},
				Body: []byte(`{"error":{"code":"` + models.CodeVMNotRunning + `","message":"x"}}`)}
		}, 409, models.CodeVMNotRunning, models.CodeVMNotRunning},
	} {
		t.Run(name, func(t *testing.T) {
			r := newFwRig(t, e)
			r.f.owners[fwGuest] = peerapi.GuestOwnerAnswer{Found: true, Kind: "vm", Owner: fwStar, OwnerName: "star"}
			tc.set(r)
			rec := e.serve(r.h, request{method: "GET", path: Prefix + "/vms/" + fwGuest + "/console/serial", role: auth.RoleAdmin})
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.code) {
				t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			if (rec.Code == 409) != (rec.Header().Get(models.NodeHeader) == fwStar) {
				t.Fatalf("Skep-Node %v", rec.Header())
			}
			if e.auditCount(t, "request_id = ? AND action = ? AND outcome <> 'success' AND details LIKE ? AND details LIKE ?", rec.Header().Get("X-Request-ID"),
				actionConsoleAttach, "%\"error_code\":\""+tc.audit+"\"%", "%\"target_node\":\""+fwStar+"\"%") != 1 {
				t.Fatal("no attach failure in the audit")
			}
			if r.agent.calls != 0 {
				t.Fatal("this node's agent was asked")
			}
		})
	}
}

// D10: at most 8 streams from one origin, refused with busy before the
// agent is asked; a stream that ended makes room.
func TestConsoleStreamLimit(t *testing.T) {
	r := newConsoleRig(t)
	// The agent's own limit is 4 clients a console: a plain echo instead.
	r.star.agent.console = func(ctx context.Context, id string) (*websocket.Conn, error) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, rq *http.Request) {
			c, _ := websocket.Accept(w, rq, nil)
			_ = c.Write(context.Background(), websocket.MessageBinary, []byte("boot"))
			_, _, _ = c.Read(context.Background())
			_ = c.CloseNow()
		}))
		t.Cleanup(srv.CloseClientConnections)
		c, _, err := websocket.Dial(ctx, srv.URL, nil)
		return c, err
	}
	var conns []*websocket.Conn
	for i := 0; i < forward.MaxStreamsPerOrigin; i++ {
		c, _ := r.open(auth.RoleAdmin)
		conns = append(conns, c)
	}
	r.star.agent.take()
	refused := "action = '" + ActionForwardRefused + "' AND details LIKE '%\"code\":\"busy\"%' AND details LIKE '%" + r.smith.id + "%'"
	before := r.e.auditCount(t, refused)
	_, resp, err := r.dial(auth.RoleAdmin)
	if err == nil || resp.StatusCode != 503 {
		t.Fatalf("the ninth: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	if eb := errorOf(t, b); eb.Code != models.CodeNodeUnreachable || eb.Details["reason"] != forward.CodeBusy || eb.Details["outcome"] != "not_written" {
		t.Fatalf("the ninth: %s", b)
	}
	if len(r.star.agent.take()) != 0 || r.e.auditCount(t, refused) != before+1 {
		t.Fatal("the agent was asked, or the refusal is not audited")
	}
	_ = conns[0].Close(websocket.StatusNormalClosure, "")
	for deadline := time.Now().Add(5 * time.Second); r.star.node.Streams().Count() == forward.MaxStreamsPerOrigin && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	c, _ := r.open(auth.RoleAdmin)
	for _, x := range append(conns[1:], c) {
		_ = x.Close(websocket.StatusNormalClosure, "")
	}
}

// D11: the node listener closes: every stream it accepted ends, 4003 at
// the client; skep-api stops on the origin: every stream it opened ends.
func TestConsoleEndsWithTheListener(t *testing.T) {
	for _, side := range []string{"receiver", "origin"} {
		r := newConsoleRig(t)
		c, rid := r.open(auth.RoleAdmin)
		if side == "receiver" {
			r.star.stop()
		} else {
			r.smith.stop()
		}
		r.wantClose(side, c, statusNodeConnection, "the connection between the nodes ended")
		r.wantAudit(side, auditOrigin, rid, actionConsoleDetach, "%\"ended_by\":\"connection\"%")
		if n := streamsOpen(r); n != 0 {
			t.Errorf("%s: %d streams left", side, n)
		}
	}
}

// D16, R2: a replacement of the receiver's key ends its streams at once
// with 4003, and a new console opens with the new key.
func TestConsoleEndsWithTheKeyReplacement(t *testing.T) {
	r := newConsoleRig(t)
	c, _ := r.open(auth.RoleAdmin)
	r.rotate(r.star)
	r.wantClose("replaced", c, statusNodeConnection, "the connection between the nodes ended")
	r.waitForward()
	c, _ = r.open(auth.RoleAdmin)
	_ = c.Close(websocket.StatusNormalClosure, "")
}
