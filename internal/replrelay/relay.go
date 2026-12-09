// Package replrelay is skep-api's half of replication between nodes (ADR
// 0014 amendment 3): the relay of a replication stream between this node's
// agent and another node's skep-api, one run on the guest's owner, the
// target's node routes and the target's upkeep loop. It never runs as
// root: it talks to its agent over the agent's socket, to skep-cluster
// over the cluster socket, and to other nodes with the node envelope.
package replrelay

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	// MaxBinary and MaxText bound one message of the stream (D9): a chunk
	// of zfs send's output, and a text message (the header carries the
	// definition).
	MaxBinary = 1 << 20
	MaxText   = 2 << 20
	// WriteTimeout bounds every write.
	WriteTimeout = 30 * time.Second
	// CheckEvery is how often both sides check a running stream (D10).
	CheckEvery = 10 * time.Second
	// pingTimeout bounds the ping to the other node after a check.
	pingTimeout = 10 * time.Second
)

// StatusChecked is the close code of a stream a check ended; its reason
// says which check.
const StatusChecked websocket.StatusCode = 4010

// End is how a relayed stream ended: which side or check, and the error.
type End struct {
	Why string
	Err error
}

// Normal reports whether the stream ended as the protocol ends it: a side
// closed it with the normal closure.
func (e End) Normal() bool { return websocket.CloseStatus(e.Err) == websocket.StatusNormalClosure }

func (e End) String() string {
	if e.Err == nil {
		return e.Why
	}
	return e.Why + ": " + e.Err.Error()
}

// Conn is the side of a WebSocket the relay uses: *websocket.Conn.
type Conn interface {
	Read(ctx context.Context) (websocket.MessageType, []byte, error)
	Write(ctx context.Context, typ websocket.MessageType, data []byte) error
	Ping(ctx context.Context) error
	Close(code websocket.StatusCode, reason string) error
	CloseNow() error
	SetReadLimit(n int64)
}

// Relay copies a replication stream between two WebSockets, unchanged, in
// both directions (D9): each message is written before the next is read
// from the same side, so the relay holds at most one message each way.
type Relay struct {
	// Agent is the connection to this node's agent; Node the connection
	// to the other node.
	Agent, Node Conn
	// Check is D10's check; an error ends the stream.
	Check func(context.Context) error
	// Every is how often Check runs; CheckEvery when zero.
	Every time.Duration
	// Cut ends the stream when it is closed (the stream limits' stop).
	Cut <-chan struct{}
}

// Run relays until either side closes, a message is over its bound, a
// write takes too long, a check fails, the ping to the other node fails or
// Cut is closed; then it ends both connections and returns the end. The
// parent's cancellation ends it too.
func (l *Relay) Run(parent context.Context) End {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	l.Agent.SetReadLimit(MaxText)
	l.Node.SetReadLimit(MaxText)
	ended := make(chan End, 4)
	end := func(e End) {
		select {
		case ended <- e:
		default:
		}
	}
	var over atomic.Bool
	copyTo := func(from, to Conn, fromName, toName string) {
		for {
			typ, data, err := from.Read(ctx)
			if err != nil {
				end(End{Why: fromName, Err: err})
				return
			}
			if over.Load() {
				return
			}
			if typ == websocket.MessageBinary && len(data) > MaxBinary {
				end(End{Why: fromName, Err: fmt.Errorf("a binary message of %d bytes, over %d", len(data), MaxBinary)})
				return
			}
			wctx, wcancel := context.WithTimeout(ctx, WriteTimeout)
			err = to.Write(wctx, typ, data)
			wcancel()
			if err != nil {
				end(End{Why: toName, Err: err})
				return
			}
		}
	}
	go copyTo(l.Agent, l.Node, "agent", "node")
	go copyTo(l.Node, l.Agent, "node", "agent")
	every := l.Every
	if every <= 0 {
		every = CheckEvery
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	var e End
	for done := false; !done; {
		select {
		case e = <-ended:
			done = true
		case <-l.Cut:
			e, done = End{Why: "stopped", Err: errors.New("the stream was stopped")}, true
		case <-ctx.Done():
			e, done = End{Why: "stopped", Err: ctx.Err()}, true
		case <-tick.C:
			if err := l.Check(ctx); err != nil {
				e, done = End{Why: "check", Err: err}, true
				break
			}
			go func() {
				pctx, pcancel := context.WithTimeout(ctx, pingTimeout)
				defer pcancel()
				if err := l.Node.Ping(pctx); err != nil && ctx.Err() == nil {
					end(End{Why: "ping", Err: err})
				}
			}()
		}
	}
	over.Store(true)
	switch {
	case e.Normal():
		_ = l.Agent.Close(websocket.StatusNormalClosure, "")
		_ = l.Node.Close(websocket.StatusNormalClosure, "")
	case e.Why == "check":
		reason := cut(e.Err.Error())
		_ = l.Node.Close(StatusChecked, reason)
		_ = l.Agent.Close(StatusChecked, reason)
	default:
		_ = l.Node.CloseNow()
		_ = l.Agent.CloseNow()
	}
	return e
}

// cut keeps a close reason under the protocol's 123 bytes.
func cut(s string) string {
	if len(s) > 120 {
		return s[:120]
	}
	return s
}
