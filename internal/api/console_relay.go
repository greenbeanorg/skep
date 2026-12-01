package api

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// consolePingTimeout bounds a ping to the other node (step 8e-2b, D5, D9).
const consolePingTimeout = 10 * time.Second

// readerGrace is how long a failed ping leaves the end to the reader of
// the same connection.
const readerGrace = time.Second

// streamEnd is how a console ended: which side or check ended it, and the
// close code and reason its client gets.
type streamEnd struct {
	why    string
	code   websocket.StatusCode
	reason string
	// cut: the far connection is dropped, without a close handshake.
	cut bool
}

func endSession() *streamEnd {
	return &streamEnd{why: "session", code: statusSessionEnded, reason: "the session has ended"}
}

// endConnection is D6's end: the connection between the nodes ended.
func endConnection() *streamEnd {
	return &streamEnd{why: "connection", code: statusNodeConnection, reason: "the connection between the nodes ended", cut: true}
}

// consoleRelay copies a console between two WebSockets until either side,
// a check or the stream ends (step 8e-2b, D4). It serves a local console
// (near: the client, far: the agent), the origin of a stream (near: the
// client, far: the receiver) and the receiver (near: the origin, far: the
// agent).
type consoleRelay struct {
	near, far         *websocket.Conn
	nearName, farName string
	// touch counts typing as use of the session, at most once a minute;
	// false ends the console. Nil on the receiver, which has no session.
	touch func(context.Context) bool
	// check is the periodic check; a non-nil end ends the console.
	check func(context.Context) *streamEnd
	// The rest is for streams only and nil for a local console. nodeConn
	// is the connection to the other node, pinged after every check;
	// readEnd maps the error of a read from it; cut ends the stream.
	nodeConn *websocket.Conn
	readEnd  func(error) *streamEnd
	cut      <-chan struct{}
}

// sideEnd is the end of one side: the plain name of the side, or, for the
// connection to the other node, what readEnd makes of the error.
func (l *consoleRelay) sideEnd(c *websocket.Conn, err error) *streamEnd {
	if c == l.nodeConn && l.readEnd != nil {
		return l.readEnd(err)
	}
	if c == l.far {
		return &streamEnd{why: l.farName, code: websocket.StatusNormalClosure, reason: "the console closed"}
	}
	return &streamEnd{why: l.nearName, code: websocket.StatusNormalClosure}
}

// run relays until the console ends, closes both sides and returns the
// end. It does not end with the request's context alone.
func (l *consoleRelay) run(parent context.Context, every time.Duration) *streamEnd {
	ctx, cancel := context.WithCancel(context.WithoutCancel(parent))
	defer cancel()
	l.near.SetReadLimit(maxConsoleMessage)
	l.far.SetReadLimit(maxConsoleMessage)

	ended := make(chan *streamEnd, 4)
	end := func(e *streamEnd) {
		select {
		case ended <- e:
		default: // it has ended already
		}
	}
	// over: the stream has ended, and nothing more is copied while the
	// close handshakes run. A local console closes as it always did.
	var over atomic.Bool
	stop := func() bool { return l.nodeConn != nil && over.Load() }
	// write copies one message to c, and reports whether it was written.
	// A failed write to the other node is left to the reader of that
	// connection, which knows whether there was a close frame.
	write := func(c *websocket.Conn, data []byte) bool {
		wctx, wcancel := context.WithTimeout(ctx, consoleWriteTimeout)
		err := c.Write(wctx, websocket.MessageBinary, data)
		wcancel()
		if err != nil && c != l.nodeConn {
			end(l.sideEnd(c, err))
		}
		return err == nil
	}
	// Browser to guest. Typing is activity: at most once a minute it
	// refreshes the session, which also re-checks it.
	go func() {
		lastTouch := time.Now()
		for {
			_, data, err := l.near.Read(ctx)
			if err != nil {
				end(l.sideEnd(l.near, err))
				return
			}
			if stop() {
				continue
			}
			if l.touch != nil && time.Since(lastTouch) >= consoleActivityInterval {
				if !l.touch(ctx) {
					end(endSession())
					return
				}
				lastTouch = time.Now()
			}
			if !write(l.far, data) {
				return
			}
		}
	}()
	// Guest to browser. Output is not activity.
	go func() {
		for {
			_, data, err := l.far.Read(ctx)
			if err != nil {
				end(l.sideEnd(l.far, err))
				return
			}
			if stop() {
				continue
			}
			if !write(l.near, data) {
				return
			}
		}
	}()

	check := time.NewTicker(every)
	defer check.Stop()
	var e *streamEnd
	for e == nil {
		select {
		case e = <-ended:
		case <-l.cut:
			e = endConnection()
		case <-check.C:
			if e = l.check(ctx); e == nil && l.nodeConn != nil {
				go func() {
					pctx, pcancel := context.WithTimeout(ctx, consolePingTimeout)
					defer pcancel()
					if l.nodeConn.Ping(pctx) == nil || ctx.Err() != nil {
						return
					}
					if pctx.Err() == nil {
						// Not an unanswered ping: the connection is
						// closing. Its reader knows whether there was a
						// close frame, and says so first.
						time.Sleep(readerGrace)
					}
					end(endConnection())
				}()
			}
		}
	}
	over.Store(true)
	if e.cut && l.near == l.nodeConn {
		// The receiver: the origin may still be there to be told.
		_ = l.far.Close(websocket.StatusNormalClosure, "")
		_ = l.near.Close(e.code, e.reason)
		cancel()
		return e
	}
	_ = l.near.Close(e.code, e.reason)
	if e.cut {
		_ = l.far.CloseNow()
	} else {
		_ = l.far.Close(websocket.StatusNormalClosure, "")
	}
	cancel()
	return e
}

// receiverEnd is D6: what the origin makes of the end of the receiver's
// connection. A close frame with 4001, 4002 or the normal closure is
// passed on; everything else is 4003.
func receiverEnd(err error) *streamEnd {
	var ce websocket.CloseError
	if errors.As(err, &ce) {
		switch ce.Code {
		case websocket.StatusNormalClosure, statusSessionEnded, statusNoQuorum:
			return &streamEnd{why: "node", code: ce.Code, reason: cleanReason(ce.Reason)}
		}
	}
	return endConnection()
}

// originEnd is what the receiver makes of the end of the origin's
// connection.
func originEnd(err error) *streamEnd {
	if websocket.CloseStatus(err) == websocket.StatusNormalClosure {
		return &streamEnd{why: "origin", code: websocket.StatusNormalClosure}
	}
	return endConnection()
}

// maxCloseReason is the longest reason passed on, below the protocol's 123
// bytes.
const maxCloseReason = 120

// cleanReason makes a reason from another node fit to pass on: printable
// characters only, at most maxCloseReason bytes.
func cleanReason(s string) string {
	out := make([]byte, 0, maxCloseReason)
	for _, c := range s {
		if c < ' ' || c > '~' {
			c = '?'
		}
		if len(out) == maxCloseReason {
			break
		}
		out = append(out, byte(c))
	}
	return string(out)
}
