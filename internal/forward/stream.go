package forward

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
)

// A receiver's limits on the streams (forwarded consoles) it holds (step
// 8e-2b, D10).
const (
	MaxStreamsPerOrigin = 8
	MaxStreams          = 64
	// streamsWait is how long a stopping skep-api waits for its streams
	// to end.
	streamsWait = 5 * time.Second
)

// answerReader reads every answer but a 101 in full: websocket.Dial keeps
// only its first 1024 bytes (facts F1 of step 8e-2b).
type answerReader struct {
	http.RoundTripper
	status int
	header http.Header
	body   []byte
	err    error
}

func (a *answerReader) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := a.RoundTripper.RoundTrip(r)
	if err == nil && resp.StatusCode != http.StatusSwitchingProtocols {
		a.status, a.header = resp.StatusCode, resp.Header
		a.body, a.err = readAnswer(resp.Body)
	}
	return resp, err
}

// OpenStream opens a WebSocket on the peer's node listener with an
// envelope that covers the opening, and maps the outcome as Forward does
// (D2, D3). Result.Status is 101 with a connection; any other status is
// the receiver's handler's answer, passed through.
func (c *Client) OpenStream(ctx context.Context, p peerapi.Peer, req Request) (*websocket.Conn, Result) {
	req.Method, req.Body, req.ContentType, req.IdempotencyKey = http.MethodGet, nil, "", ""
	return c.openStream(ctx, p, func() (string, http.Header, *http.Transport, error) { return c.prepare(p, req) })
}

// openStream dials a WebSocket with what prepare makes for each attempt.
func (c *Client) openStream(ctx context.Context, p peerapi.Peer, prepare func() (string, http.Header, *http.Transport, error)) (*websocket.Conn, Result) {
	var conn *websocket.Conn
	res := c.run(ctx, p, http.MethodGet, func(ctx context.Context) (int, http.Header, []byte, error) {
		u, h, tr, err := prepare()
		if err != nil {
			return 0, nil, nil, err
		}
		defer tr.CloseIdleConnections()
		a := &answerReader{RoundTripper: tr}
		ws, resp, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPHeader: h,
			HTTPClient: &http.Client{Transport: a, CheckRedirect: noRedirect}})
		switch {
		case err == nil:
			conn = ws
			return resp.StatusCode, resp.Header, nil, nil
		case a.err != nil:
			return 0, nil, nil, a.err
		case a.status != 0:
			return a.status, a.header, a.body, nil
		}
		return 0, nil, nil, sendError(err)
	})
	if conn != nil && (res.Err != nil || res.Status != http.StatusSwitchingProtocols) {
		_ = conn.CloseNow()
		conn = nil
	}
	return conn, res
}

// Streams holds the open streams of this node, in both directions, so
// that they can be ended (D10, D11, D16).
type Streams struct {
	mu     sync.Mutex
	open   map[*Stream]struct{}
	origin map[string]int
	in     int
	closed bool
	// perOrigin and all are the limits of Accept.
	perOrigin, all int
}

// Stream is one open stream.
type Stream struct {
	s       *Streams
	inbound bool
	origin  string
	ended   chan struct{}
	end     sync.Once
}

// NewStreams returns an empty set.
func NewStreams() *Streams { return NewStreamsLimited(MaxStreamsPerOrigin, MaxStreams) }

// NewStreamsLimited returns an empty set whose Accept takes at most
// perOrigin streams of one origin and all in all.
func NewStreamsLimited(perOrigin, all int) *Streams {
	return &Streams{open: map[*Stream]struct{}{}, origin: map[string]int{}, perOrigin: perOrigin, all: all}
}

// Replication stream limits (step 9a-2b, D9): separate from the
// console's.
const (
	MaxReplicationPerOrigin = 2
	MaxReplication          = 4
)

// Accept counts a stream of an origin node against D10's limits; false
// over either, or when skep-api is stopping. The caller calls Done.
func (s *Streams) Accept(origin string) (*Stream, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.in >= s.all || s.origin[origin] >= s.perOrigin {
		return nil, false
	}
	s.in++
	s.origin[origin]++
	return s.add(&Stream{s: s, inbound: true, origin: origin}), true
}

// Open counts a stream this node opens. The caller calls Done.
func (s *Streams) Open() *Stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.add(&Stream{s: s})
	if s.closed {
		st.End()
	}
	return st
}

func (s *Streams) add(st *Stream) *Stream {
	st.ended = make(chan struct{})
	s.open[st] = struct{}{}
	return st
}

// Ended is closed when the stream must end: the connection between the
// nodes is no longer one this node keeps.
func (st *Stream) Ended() <-chan struct{} { return st.ended }

// End ends the stream.
func (st *Stream) End() { st.end.Do(func() { close(st.ended) }) }

// Done takes a stream that has ended out of the count.
func (st *Stream) Done() {
	st.s.mu.Lock()
	defer st.s.mu.Unlock()
	if _, ok := st.s.open[st]; !ok {
		return
	}
	delete(st.s.open, st)
	if st.inbound {
		st.s.in--
		if st.s.origin[st.origin]--; st.s.origin[st.origin] <= 0 {
			delete(st.s.origin, st.origin)
		}
	}
}

// endAll ends every stream, or only those this node accepted.
func (s *Streams) endAll(inboundOnly bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for st := range s.open {
		if st.inbound || !inboundOnly {
			st.End()
		}
	}
}

// stop ends every stream, refuses new ones, and waits up to streamsWait
// until they are gone.
func (s *Streams) stop() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	s.endAll(false)
	for deadline := time.Now().Add(streamsWait); time.Now().Before(deadline) && s.Count() > 0; {
		time.Sleep(20 * time.Millisecond)
	}
}

// Count is how many streams are open.
func (s *Streams) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.open)
}
