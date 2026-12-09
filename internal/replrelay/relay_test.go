package replrelay

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// pipeConn is one end of an unbuffered in-memory WebSocket: a write
// blocks until the other end reads it.
type pipeConn struct {
	in      chan frame
	peer    *pipeConn
	closed  chan struct{}
	once    sync.Once
	code    atomic.Int32
	reads   atomic.Int64
	pingErr atomic.Value
}

type frame struct {
	typ  websocket.MessageType
	data []byte
}

func pipe() (*pipeConn, *pipeConn) {
	a := &pipeConn{in: make(chan frame), closed: make(chan struct{})}
	b := &pipeConn{in: make(chan frame), closed: make(chan struct{})}
	a.peer, b.peer = b, a
	return a, b
}

var errPipeClosed = websocket.CloseError{Code: websocket.StatusNormalClosure}

func (c *pipeConn) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	select {
	case f := <-c.in:
		c.reads.Add(1)
		return f.typ, f.data, nil
	case <-c.closed:
		return 0, nil, errPipeClosed
	case <-c.peer.closed:
		if websocket.StatusCode(c.peer.code.Load()) == websocket.StatusNormalClosure {
			return 0, nil, errPipeClosed
		}
		return 0, nil, errors.New("the connection was cut")
	case <-ctx.Done():
		return 0, nil, ctx.Err()
	}
}

func (c *pipeConn) Write(ctx context.Context, typ websocket.MessageType, data []byte) error {
	select {
	case c.peer.in <- frame{typ, data}:
		return nil
	case <-c.closed:
		return errors.New("closed")
	case <-c.peer.closed:
		return errors.New("the other end closed")
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *pipeConn) Ping(context.Context) error {
	if e, ok := c.pingErr.Load().(error); ok {
		return e
	}
	return nil
}

func (c *pipeConn) Close(code websocket.StatusCode, _ string) error {
	c.once.Do(func() { c.code.Store(int32(code)); close(c.closed) })
	return nil
}

func (c *pipeConn) CloseNow() error    { return c.Close(websocket.StatusAbnormalClosure, "") }
func (c *pipeConn) SetReadLimit(int64) {}

func (c *pipeConn) isClosed() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

// relayRig is the relay between an agent's end and a node's end; the test
// holds the other two ends.
func relayRig(t *testing.T, check func(context.Context) error) (agentFar, nodeFar, agentNear, nodeNear *pipeConn, done chan End) {
	agentFar, agentNear = pipe()
	nodeFar, nodeNear = pipe()
	if check == nil {
		check = func(context.Context) error { return nil }
	}
	done = make(chan End, 1)
	go func() {
		done <- (&Relay{Agent: agentNear, Node: nodeNear, Every: 20 * time.Millisecond, Check: check}).Run(context.Background())
	}()
	return
}

func waitEnd(t *testing.T, done chan End) End {
	t.Helper()
	select {
	case e := <-done:
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("the relay did not end")
		return End{}
	}
}

// V4 (step 9a-2b): back-pressure: with the node not reading, the relay
// reads one message from the agent and holds it; the other way likewise,
// so it never holds more than two.
func TestRelayBackPressure(t *testing.T) {
	agentFar, nodeFar, agentNear, nodeNear, done := relayRig(t, nil)
	stop := make(chan struct{})
	var sent atomic.Int64
	for _, w := range []*pipeConn{agentFar, nodeFar} {
		go func() {
			for {
				select {
				case w.peer.in <- frame{websocket.MessageBinary, []byte("x")}:
					sent.Add(1)
				case <-stop:
					return
				}
			}
		}()
	}
	time.Sleep(200 * time.Millisecond)
	if a, n := agentNear.reads.Load(), nodeNear.reads.Load(); a != 1 || n != 1 {
		t.Fatalf("the relay read %d from the agent and %d from the node with neither side reading", a, n)
	}
	close(stop)
	_ = agentFar.Close(websocket.StatusNormalClosure, "")
	waitEnd(t, done)
	if !agentNear.isClosed() || !nodeNear.isClosed() {
		t.Fatal("the relay left a connection open")
	}
}

// V4: a stream over 64 MiB passes whole; the agent's normal close ends
// both connections normally.
func TestRelayLargeStream(t *testing.T) {
	agentFar, nodeFar, _, _, done := relayRig(t, nil)
	chunk := make([]byte, MaxBinary)
	const n = 65
	got := make(chan int64, 1)
	go func() {
		var total int64
		for {
			_, data, err := nodeFar.Read(context.Background())
			if err != nil {
				got <- total
				return
			}
			total += int64(len(data))
		}
	}()
	for range n {
		if err := agentFar.Write(context.Background(), websocket.MessageBinary, chunk); err != nil {
			t.Fatal(err)
		}
	}
	_ = agentFar.Close(websocket.StatusNormalClosure, "")
	e := waitEnd(t, done)
	if total := <-got; total != n*MaxBinary || !e.Normal() {
		t.Fatalf("%d of %d bytes, end %v", total, n*MaxBinary, e)
	}
}

// V4: a message over 1 MiB, a cut on either side, and a failed check each
// end both connections.
func TestRelayEnds(t *testing.T) {
	_, _, agentNear, nodeNear, done := relayRig(t, nil)
	agentFar := agentNear.peer
	_ = agentFar.Write(context.Background(), websocket.MessageBinary, make([]byte, MaxBinary+1))
	if e := waitEnd(t, done); !strings.Contains(e.String(), "over") || !agentNear.isClosed() || !nodeNear.isClosed() {
		t.Fatalf("over the bound: %v", e)
	}
	for _, side := range []string{"agent", "node"} {
		agentFar, nodeFar, agentNear, nodeNear, done := relayRig(t, nil)
		if side == "agent" {
			_ = agentFar.CloseNow()
		} else {
			_ = nodeFar.CloseNow()
		}
		if e := waitEnd(t, done); e.Normal() || !agentNear.isClosed() || !nodeNear.isClosed() {
			t.Fatalf("a cut on the %s's side: %v", side, e)
		}
	}
	var fail atomic.Bool
	_, _, agentNear, nodeNear, done = relayRig(t, func(context.Context) error {
		if fail.Load() {
			return errors.New("not_owner: the asking node does not own the guest")
		}
		return nil
	})
	time.Sleep(60 * time.Millisecond)
	fail.Store(true)
	e := waitEnd(t, done)
	if e.Why != "check" || websocket.StatusCode(nodeNear.code.Load()) != StatusChecked || websocket.StatusCode(agentNear.code.Load()) != StatusChecked {
		t.Fatalf("a failed check: %v", e)
	}
	// An unanswered ping after a check ends it too.
	_, _, agentNear, nodeNear, done = relayRig(t, nil)
	nodeNear.pingErr.Store(errors.New("no pong"))
	if e := waitEnd(t, done); e.Why != "ping" || !agentNear.isClosed() {
		t.Fatalf("a failed ping: %v", e)
	}
}
