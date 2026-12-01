package forward

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// keyCluster is the socket of a node alone in its view: it answers the
// peers with the registered pin and records every registration.
type keyCluster struct {
	mu     sync.Mutex
	ans    peerapi.PeersAnswer
	pins   []string // every pin asked for
	refuse error
}

func (c *keyCluster) Peers(context.Context, uint64, time.Duration) (peerapi.PeersAnswer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	a := c.ans
	a.Peers = append([]peerapi.Peer(nil), a.Peers...)
	return a, nil
}

func (c *keyCluster) APIKey(_ context.Context, req peerapi.APIKeyRequest) (peerapi.APIKeyResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pins = append(c.pins, req.Pin)
	if c.refuse != nil {
		return peerapi.APIKeyResult{}, c.refuse
	}
	c.ans.Peers[0].APIPin = req.Pin
	return peerapi.APIKeyResult{Index: 1, Outcome: peerapi.APIKeyApplied}, nil
}

func (c *keyCluster) GuestOwner(context.Context, string) (peerapi.GuestOwnerAnswer, error) {
	return peerapi.GuestOwnerAnswer{}, nil
}

func (c *keyCluster) asked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.pins...)
}

// keyRig is one node whose steps the test makes.
type keyRig struct {
	t        *testing.T
	dir      string
	c        *keyCluster
	n        *Node
	now      time.Time
	switched []string
}

func newKeyRig(t *testing.T) *keyRig {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	r := &keyRig{t: t, dir: t.TempDir() + "/nodekey", now: time.Now()}
	r.c = &keyCluster{ans: peerapi.PeersAnswer{ClusterID: clusterID, NodeID: smithID, NodeName: "smith", ListenAddress: "127.0.0.1", Current: true,
		Peers: []peerapi.Peer{{NodeID: smithID, Name: "smith", State: "member", RaftServer: true}}}}
	r.start(port)
	t.Cleanup(func() { r.n.closeListener() })
	return r
}

// start is a new skep-api process on the same directory.
func (r *keyRig) start(port int) {
	r.n = NewNode(NodeOptions{KeyDir: r.dir, Cluster: r.c, Port: port, Logger: quiet, Now: func() time.Time { return r.now },
		Switched: func(_ context.Context, o, n string) { r.switched = append(r.switched, o+" "+n) }})
	r.n.SetHandler(http.NotFoundHandler())
}

// restart is the process stopping (nothing is written) and starting again.
func (r *keyRig) restart() {
	r.n.closeListener()
	r.start(r.n.o.Port)
}

// step makes one step n times, 11 s apart (past the registration's pause).
func (r *keyRig) step(n int) {
	r.t.Helper()
	for i := 0; i < n; i++ {
		r.now = r.now.Add(11 * time.Second)
		if err := r.n.peers.Sync(context.Background()); err != nil {
			r.t.Fatal(err)
		}
		r.n.Step(context.Background())
	}
}

func (r *keyRig) next() string {
	r.t.Helper()
	pin, err := nodekey.CreateNext(r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	return pin
}

func (r *keyRig) file(name string) string {
	pin, err := nodekey.FilePin(r.dir, name)
	if err != nil {
		return ""
	}
	return pin
}

// want checks the key in use, in memory, on disk and at the listener.
func (r *keyRig) want(name, pin string) {
	r.t.Helper()
	k := r.n.Key()
	if k == nil || k.Pin() != pin || r.file(nodekey.KeyFile) != pin || r.file(nodekey.NextKeyFile) != "" {
		r.t.Fatalf("%s: key %v, node.key %s, next %s, want %s", name, k, r.file(nodekey.KeyFile), r.file(nodekey.NextKeyFile), pin)
	}
	addr := r.n.ListenerAddr()
	if addr == "" {
		r.t.Fatalf("%s: no listener", name)
	}
	got := ""
	c, err := tls.Dial("tcp", addr, &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true, VerifyConnection: func(cs tls.ConnectionState) error {
		got = nodekey.PinOfCertificate(cs.PeerCertificates[0])
		return nil
	}})
	if err == nil {
		c.Close()
	}
	if got != pin {
		r.t.Fatalf("%s: the listener shows %s, want %s", name, got, pin)
	}
}

func count(list []string, s string) int {
	n := 0
	for _, x := range list {
		if x == s {
			n++
		}
	}
	return n
}

// D16: the next key is registered, then used, in place; one registration;
// recorded; every stream ends; an envelope is made with the new key.
func TestReplaceKey(t *testing.T) {
	r := newKeyRig(t)
	r.step(2)
	old := r.n.Key()
	oldPin := old.Pin()
	r.want("first", oldPin)
	in, _ := r.n.Streams().Accept(langID)
	out := r.n.Streams().Open()
	next := r.next()
	r.step(1) // registers; the answer of this step still had the old pin
	if r.n.Key().Pin() != oldPin || r.file(nodekey.NextKeyFile) != next {
		t.Fatal("switched before the member entry carried the pin")
	}
	r.step(1)
	r.want("switched", next)
	if r.n.Key() != old {
		t.Fatal("not adopted in place")
	}
	for _, st := range []*Stream{in, out} {
		select {
		case <-st.Ended():
		default:
			t.Fatal("a stream did not end")
		}
	}
	if a := r.c.asked(); len(a) != 2 || a[1] != next || len(r.switched) != 1 || r.switched[0] != oldPin+" "+next {
		t.Fatalf("asked %v, switched %v", a, r.switched)
	}
	if h := r.n.Health(context.Background()); h != "" {
		t.Fatalf("health %q", h)
	}
	r.step(3)
	if len(r.c.asked()) != 2 {
		t.Fatalf("asked %v", r.c.asked())
	}
}

// D16, D17, D26: the guard refuses while a member is down: the node keeps
// its key, says what it waits for, never registers the current key's pin
// again, and finishes by itself.
func TestReplaceKeyWaitsForTheGuard(t *testing.T) {
	r := newKeyRig(t)
	r.step(2)
	oldPin := r.n.Key().Pin()
	next := r.next()
	r.c.refuse = errors.New("langrishe does not answer")
	r.step(4)
	// Even with another pin in the member entry, only the next is asked.
	r.c.mu.Lock()
	r.c.ans.Peers[0].APIPin = "sha256:" + strings.Repeat("0", 64)
	r.c.mu.Unlock()
	r.step(3)
	if r.n.Key().Pin() != oldPin || r.file(nodekey.NextKeyFile) != next || r.n.ListenerAddr() == "" {
		t.Fatal("the current key is not in use")
	}
	if a := r.c.asked(); count(a, oldPin) != 1 || count(a, next) != 7 {
		t.Fatalf("asked %v", a)
	}
	if h := r.n.Health(context.Background()); !strings.Contains(h, next) || !strings.Contains(h, "waits to be registered") || !strings.Contains(h, "langrishe does not answer") {
		t.Fatalf("health %q", h)
	}
	// At most once every 10 s.
	before := len(r.c.asked())
	for i := 0; i < 5; i++ {
		r.n.Step(context.Background())
	}
	if len(r.c.asked()) != before {
		t.Fatal("asked again within 10 s")
	}
	r.c.refuse = nil
	r.step(2)
	r.want("the member answered", next)
	// Not while joining, removed, stalled, behind, or in another state.
	for name, set := range map[string]func(a *peerapi.PeersAnswer){
		"joining": func(a *peerapi.PeersAnswer) { a.Joining = true }, "removed": func(a *peerapi.PeersAnswer) { a.Removed = true },
		"stalled": func(a *peerapi.PeersAnswer) { a.Stalled = true }, "behind": func(a *peerapi.PeersAnswer) { a.Current = false },
		"removing": func(a *peerapi.PeersAnswer) { a.Peers[0].State = "removing" },
	} {
		r := newKeyRig(t)
		r.step(2)
		oldPin := r.n.Key().Pin()
		next := r.next()
		r.c.mu.Lock()
		r.c.ans.Peers[0].APIPin = next
		set(&r.c.ans)
		r.c.mu.Unlock()
		r.step(3)
		if r.file(nodekey.KeyFile) != oldPin || len(r.c.asked()) != 1 {
			t.Errorf("%s: switched or registered", name)
		}
	}
}

// D16, D18, V3: stopped at every point, the next process ends with the new
// key in use and one registration of it.
func TestReplaceKeyCrashPoints(t *testing.T) {
	errStop := errors.New("stopped")
	for _, point := range []string{"after node.key.next", "after the registration", "after the rename, before the sync",
		"after the rename, before the sync, the rename lost", "after the sync", "after the adoption"} {
		t.Run(point, func(t *testing.T) {
			r := newKeyRig(t)
			r.step(2)
			oldPin := r.n.Key().Pin()
			next := r.next()
			switch point {
			case "after the registration":
				r.step(1)
			case "after the rename, before the sync", "after the rename, before the sync, the rename lost":
				r.n.syncKeyDir = func() error { return errStop }
				r.step(4)
				if r.n.Key().Pin() != oldPin || r.file(nodekey.KeyFile) != next || len(r.switched) != 0 {
					t.Fatal("the new key is in use before the sync")
				}
				if h := r.n.Health(context.Background()); !strings.Contains(h, "not complete") {
					t.Fatalf("health %q", h)
				}
				// This node never registers the old pin again.
				if a := r.c.asked(); count(a, oldPin) != 1 {
					t.Fatalf("asked %v", a)
				}
				if strings.HasSuffix(point, "lost") {
					// The old key's file is back under its name.
					if err := os.Rename(filepath.Join(r.dir, nodekey.KeyFile), filepath.Join(r.dir, nodekey.NextKeyFile)); err != nil {
						t.Fatal(err)
					}
					if _, err := nodekey.CreatePrefix(r.dir, nodekey.PrefixAPI, smithID, r.now); err != nil {
						t.Fatal(err)
					}
				}
			case "after the sync":
				_ = os.Remove(filepath.Join(r.dir, nodekey.CertFile))
				if err := os.Mkdir(filepath.Join(r.dir, nodekey.CertFile), 0o700); err != nil {
					t.Fatal(err)
				}
				r.step(3) // no certificate can be issued
				if r.n.Key().Pin() != oldPin {
					t.Fatal("a key without a certificate is in use")
				}
				_ = os.Remove(filepath.Join(r.dir, nodekey.CertFile))
			case "after the adoption":
				r.step(2)
			}
			r.restart()
			r.step(3)
			r.want(point, next)
			if a := r.c.asked(); count(a, next) != 1 {
				t.Fatalf("asked %v", a)
			}
		})
	}
	// A failed sync without a restart: the same process completes it.
	r := newKeyRig(t)
	r.step(2)
	next := r.next()
	sync := r.n.syncKeyDir
	r.n.syncKeyDir = func() error { return errStop }
	r.step(3)
	r.n.syncKeyDir = sync
	r.step(1)
	r.want("retried", next)
	if len(r.switched) != 1 {
		t.Fatalf("switched %v", r.switched)
	}
	// A start does not use a key before the directory is synced.
	r.restart()
	r.n.syncKeyDir = func() error { return errStop }
	r.step(1)
	if r.n.Key() != nil {
		t.Fatal("a key is in use before the sync at the start")
	}
}

// D18: a node.key.next that cannot be read is a health warning; nothing is
// deleted, the current key stays in use and nothing is registered.
func TestNextKeyUnreadable(t *testing.T) {
	r := newKeyRig(t)
	r.step(2)
	oldPin := r.n.Key().Pin()
	path := filepath.Join(r.dir, nodekey.NextKeyFile)
	if err := os.WriteFile(path, []byte("not a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		r.step(3)
		if r.n.Key() == nil || r.n.Key().Pin() != oldPin || len(r.c.asked()) != 1 {
			t.Fatal("the current key is not in use, or a pin was registered")
		}
		if h := r.n.Health(context.Background()); !strings.Contains(h, "the new API node key cannot be used, the current one stays in use") {
			t.Fatalf("health %q", h)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != "not a key" {
			t.Fatal("the file changed")
		}
		r.restart()
	}
}

// D19, D23: node.key is gone: the key in memory is forgotten, the listener
// closed; without a listen address nothing is made; with one a new key is,
// and only its pin is registered. Another key on disk: forwarding is off,
// a health error, nothing deleted, until skep-api is restarted.
func TestKeyOnDisk(t *testing.T) {
	r := newKeyRig(t)
	r.step(2)
	p1 := r.n.Key().Pin()
	st := r.n.Streams().Open()
	remove := func() {
		for _, f := range []string{nodekey.NextKeyFile, nodekey.KeyFile, nodekey.CertFile} {
			_ = os.Remove(filepath.Join(r.dir, f))
		}
	}
	// leave --wipe, and at once join-request: the host is now a one-node
	// cluster without a listen address, then with one, and no pin.
	remove()
	r.c.mu.Lock()
	r.c.ans.ListenAddress, r.c.ans.Peers[0].APIPin = "", ""
	r.c.mu.Unlock()
	r.step(1)
	if r.n.Key() != nil || r.n.ListenerAddr() != "" || r.file(nodekey.KeyFile) != "" {
		t.Fatal("the removed key is still in use")
	}
	select {
	case <-st.Ended():
	default:
		t.Fatal("a stream goes on with the removed key")
	}
	r.c.mu.Lock()
	r.c.ans.ListenAddress = "127.0.0.1"
	r.c.mu.Unlock()
	r.step(3)
	p2 := r.n.Key().Pin()
	r.want("a new key", p2)
	if a := r.c.asked(); p2 == p1 || len(a) != 2 || a[1] != p2 {
		t.Fatalf("P1 %s, P2 %s, asked %v", p1, p2, a)
	}
	// The same without a step in between: join-request before skep-api
	// has seen that the key is gone.
	remove()
	r.c.mu.Lock()
	r.c.ans.Peers[0].APIPin = ""
	r.c.mu.Unlock()
	r.step(3)
	p3 := r.n.Key().Pin()
	r.want("at once", p3)
	if a := r.c.asked(); len(a) != 3 || a[2] != p3 || p3 == p2 {
		t.Fatalf("asked %v", a)
	}

	// Another key.
	remove()
	other, err := nodekey.CreatePrefix(r.dir, nodekey.PrefixAPI, smithID, r.now)
	if err != nil {
		t.Fatal(err)
	}
	r.step(3)
	if r.n.Key() != nil || r.n.ListenerAddr() != "" || len(r.c.asked()) != 3 || r.file(nodekey.KeyFile) != other.Pin() {
		t.Fatal("forwarding goes on with a key that is not on disk, or the other key was touched")
	}
	if h := r.n.Health(context.Background()); !strings.Contains(h, "another key") || !strings.Contains(h, "restart skep-api") {
		t.Fatalf("health %q", h)
	}
	r.restart()
	r.step(3)
	r.want("restarted", other.Pin())
}

// D10: the limits of a receiver, and a stopping skep-api accepts none.
func TestStreamLimits(t *testing.T) {
	s := NewStreams()
	var open []*Stream
	for o := 0; o < MaxStreams/MaxStreamsPerOrigin; o++ {
		for i := 0; i < MaxStreamsPerOrigin; i++ {
			st, ok := s.Accept(string(rune('a' + o)))
			if !ok {
				t.Fatalf("origin %d, stream %d refused", o, i)
			}
			open = append(open, st)
		}
		if _, ok := s.Accept(string(rune('a' + o))); ok {
			t.Fatal("a ninth stream of one origin")
		}
	}
	if _, ok := s.Accept("z"); ok {
		t.Fatal("a 65th stream")
	}
	s.Open() // what this node opens is not counted
	open[0].Done()
	open[0].Done() // twice counts once
	if _, ok := s.Accept("z"); !ok {
		t.Fatal("no room after one ended")
	}
	if _, ok := s.Accept("z"); ok {
		t.Fatal("a 65th stream")
	}
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	open[1].Done()
	if _, ok := s.Accept("z"); ok {
		t.Fatal("accepted while stopping")
	}
	select {
	case <-s.Open().Ended():
	default:
		t.Fatal("a stream opened while stopping goes on")
	}
}

// D3: the opening's mapping, per refusal code, with the attempts; an error
// answer longer than the 1024 bytes websocket.Dial keeps is passed through
// whole; D2: the headers.
func TestOpenStreamMapping(t *testing.T) {
	refusal := func(code string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) { WriteRefusal(w, r, code, "no") }
	}
	for code, want := range map[string]struct {
		public, outcome string
		minA, maxA      int
	}{
		CodeBehind: {models.CodeNodeBehind, "not_written", 9, 11}, CodeUserUnknown: {models.CodeNodeBehind, "not_written", 9, 11},
		CodeBeforeStart: {models.CodeNodeUnreachable, "not_written", 9, 11}, CodeStaleOrigin: {auth.CodeUnauthenticated, "", 1, 1},
		CodeClock: {models.CodeNodeClockSkew, "not_written", 1, 1}, CodeVersion: {models.CodeNodeVersionMismatch, "not_written", 1, 1},
		CodeNoRoute: {models.CodeNodeVersionMismatch, "not_written", 1, 1}, CodeBusy: {models.CodeNodeUnreachable, "not_written", 1, 1},
		CodeReplay: {models.CodeNodeUnreachable, "not_written", 1, 1}, CodeNotMember: {models.CodeNodeUnreachable, "not_written", 1, 1},
		CodeBadEnvelope: {models.CodeNodeUnreachable, "not_written", 1, 1}, CodeWrongTarget: {models.CodeNodeUnreachable, "not_written", 1, 1},
	} {
		t.Run(code, func(t *testing.T) {
			t.Parallel()
			cl, star, _ := originRig(t, refusal(code))
			conn, res := cl.OpenStream(context.Background(), star, Request{URI: "/api/v1/vms/x/console/serial", UserID: userID, Epoch: 3})
			if conn != nil || res.Err == nil || res.Err.Code != want.public || res.Attempts < want.minA || res.Attempts > want.maxA {
				t.Fatalf("%+v, %d attempts", res.Err, res.Attempts)
			}
			if want.outcome != "" && res.Err.Details["outcome"] != want.outcome {
				t.Fatalf("details %v", res.Err.Details)
			}
			if _, has := res.Err.Details["reason"]; has != (want.public == models.CodeNodeUnreachable && code != CodeBeforeStart) {
				t.Fatalf("details %v", res.Err.Details)
			}
		})
	}
	t.Run("not sent", func(t *testing.T) {
		cl, star, _ := originRig(t, http.NotFoundHandler())
		cl.port = 1
		conn, res := cl.OpenStream(context.Background(), star, Request{URI: "/api/v1/vms/x/console/serial", UserID: userID})
		if conn != nil || res.Attempts != 2 || res.Err == nil || res.Err.Code != models.CodeNodeUnreachable || res.Err.Details["outcome"] != "not_written" {
			t.Fatalf("%+v", res)
		}
	})
	t.Run("a handler's refusal", func(t *testing.T) {
		long := strings.Repeat("y", 5000)
		cl, star, _ := originRig(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(long))
		}))
		conn, res := cl.OpenStream(context.Background(), star, Request{URI: "/api/v1/vms/x/console/serial", UserID: userID})
		if conn != nil || res.Err != nil || res.Status != 409 || string(res.Body) != long || res.Attempts != 1 {
			t.Fatalf("%d, %d bytes, %+v", res.Status, len(res.Body), res.Err)
		}
	})
	t.Run("headers, and the receiver's checks", func(t *testing.T) {
		var got http.Header
		var rig *rig
		checked := make(chan string, 4)
		var first string
		cl, star, r := originRig(t, http.HandlerFunc(func(w http.ResponseWriter, rq *http.Request) {
			got = rq.Header.Clone()
			acc, ref := rig.recv.Check(rq)
			if ref != nil {
				checked <- ref.Code
				WriteRefusal(w, rq, ref.Code, ref.Message)
				return
			}
			first = acc.Envelope.Raw
			c, err := websocket.Accept(w, rq, nil)
			if err != nil {
				return
			}
			checked <- "ok"
			_, _, _ = c.Read(context.Background())
			_ = c.CloseNow()
		}))
		rig = r
		rig.recv.now = time.Now
		ctx, cancel := context.WithCancel(context.Background())
		conn, res := cl.OpenStream(ctx, star, Request{URI: "/api/v1/vms/x/console/serial?a=b", RequestID: "req-1", SourceIP: "192.0.2.7", UserID: userID, Epoch: 3,
			Method: "POST", Body: []byte("x"), ContentType: "text/plain", IdempotencyKey: "k"})
		if conn == nil || res.Status != 101 || <-checked != "ok" {
			t.Fatalf("%+v", res)
		}
		cancel() // the opening's context does not end the stream
		if err := conn.Write(context.Background(), websocket.MessageBinary, []byte("x")); err != nil {
			t.Fatal(err)
		}
		for k := range got {
			switch k {
			case Header, "X-Request-Id", "Connection", "Upgrade", "Sec-Websocket-Key", "Sec-Websocket-Version":
			default:
				t.Errorf("the origin sent %s", k)
			}
		}
		_ = conn.CloseNow()
		// The same envelope again is a replay.
		rq := rig.raw(rig.smith, first, "GET", "/api/v1/vms/x/console/serial?a=b", nil)
		if _, ref := rig.recv.Check(rq); ref == nil || ref.Code != CodeReplay {
			t.Fatalf("a replayed envelope: %+v", ref)
		}
	})
	// A 101 that carries a refusal, or no WebSocket at all, is no stream.
	for name, h := range map[string]http.HandlerFunc{
		"refused 101": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set(RefusalHeader, CodeBusy)
			if c, err := websocket.Accept(w, r, nil); err == nil {
				_, _, _ = c.Read(context.Background())
			}
		},
		"not a WebSocket": func(w http.ResponseWriter, r *http.Request) {
			c, rw, _ := http.NewResponseController(w).Hijack()
			_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: other\r\n\r\n")
			_ = rw.Flush()
			_ = c.Close()
		},
	} {
		cl, star, _ := originRig(t, h)
		conn, res := cl.OpenStream(context.Background(), star, Request{URI: "/api/v1/vms/x/console/serial", UserID: userID})
		if conn != nil || res.Err == nil || res.Err.Code != models.CodeNodeUnreachable {
			t.Errorf("%s: %+v", name, res)
		}
	}
}
