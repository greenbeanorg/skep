package replication

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// The stream (ADR 0014 B7.4, amendment 2; D9 and D12 of step 9a-2a). The
// sender's agent serves GET /internal/v1/replications/{task_id}/send, the
// receiver's GET /internal/v1/replicas/{id}/receive; whoever joins them
// copies each message from one to the other unchanged. In order:
//
//	sender   header   the guest, the mode, both bases, the datasets, the definition
//	receiver go       or refused (nothing is written before go)
//	sender   begin    one per dataset, parents first; then binary messages
//	                  of at most ChunkSize bytes of zfs send's output
//	sender   end      the dataset's byte count and SHA-256
//	sender   last     every dataset sent
//	receiver verdict  accepted with the base it now holds, or refused
//
// Text messages are JSON; binary messages are stream data.

// Message types.
const (
	msgHeader  = "header"
	msgGo      = "go"
	msgRefused = "refused"
	msgBegin   = "begin"
	msgEnd     = "end"
	msgLast    = "last"
	msgVerdict = "verdict"
)

// Limits of the stream.
const (
	// ChunkSize bounds a binary message.
	ChunkSize = 1 << 20
	// MaxTextMessage bounds a text message (the header carries the
	// definition and a VM's UEFI variables).
	MaxTextMessage = 2 << 20
	// WriteTimeout bounds every write; IdleTimeout ends a stream that
	// sends nothing for that long (D14).
	WriteTimeout = 30 * time.Second
	IdleTimeout  = 60 * time.Second
)

// Modes.
const (
	ModeFull      = "full"
	ModeIncrement = "increment"
)

// StreamDataset is one dataset of a stream: its name relative to the
// guest's top, its kind, and zfs send -nP's estimate of its size.
type StreamDataset struct {
	Rel  string `json:"rel"`
	Kind string `json:"kind"`
	Size int64  `json:"size"`
}

// Message is one text message; each type uses some of the fields.
type Message struct {
	Type string `json:"type"`

	GuestID    string              `json:"guest_id,omitempty"`
	Kind       string              `json:"kind,omitempty"`
	Mode       string              `json:"mode,omitempty"`
	From       *models.ReplicaBase `json:"from,omitempty"`
	Base       *models.ReplicaBase `json:"base,omitempty"`
	Datasets   []StreamDataset     `json:"datasets,omitempty"`
	Definition json.RawMessage     `json:"definition,omitempty"`
	OriginNode string              `json:"origin_node,omitempty"`

	Rel    string `json:"rel,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
	SHA256 string `json:"sha256,omitempty"`

	Accepted bool   `json:"accepted,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Text     string `json:"message,omitempty"`
}

// Conn is one end of a stream: a WebSocket in the agent, a pipe in tests.
type Conn interface {
	Read(ctx context.Context) (binary bool, data []byte, err error)
	Write(ctx context.Context, binary bool, data []byte) error
	// Close ends the stream; ok says whether it ended as it should.
	Close(ok bool)
}

func writeMsg(ctx context.Context, c Conn, m Message) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, WriteTimeout)
	defer cancel()
	return c.Write(ctx, false, b)
}

// errBinary is a binary message where a text message was due.
var errBinary = errors.New("replication: a binary message where a text message was due")

// VerdictTimeout is how long the sender waits for the verdict after its
// last message (review fix F2): the receiver still waits for its last zfs
// receive to end and installs the copy before it answers.
const VerdictTimeout = 5 * time.Minute

// read reads the next message, waiting at most IdleTimeout.
func read(ctx context.Context, c Conn) (bool, []byte, error) {
	return readWithin(ctx, c, IdleTimeout)
}

func readWithin(ctx context.Context, c Conn, wait time.Duration) (bool, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	return c.Read(ctx)
}

func readMsg(ctx context.Context, c Conn) (Message, error) {
	return readMsgWithin(ctx, c, IdleTimeout)
}

func readMsgWithin(ctx context.Context, c Conn, wait time.Duration) (Message, error) {
	bin, data, err := readWithin(ctx, c, wait)
	if err != nil {
		return Message{}, err
	}
	if bin {
		return Message{}, errBinary
	}
	var m Message
	if err := json.Unmarshal(data, &m); err != nil {
		return Message{}, fmt.Errorf("replication: a message that is not JSON: %w", err)
	}
	return m, nil
}

// chunkWriter turns zfs send's output into binary messages of at most
// ChunkSize bytes, counting and hashing it. It keeps at most one chunk; a
// part-full chunk is sent FlushAfter after the last message (step 9a-2b,
// D21), so that a slow zfs send never leaves the receiver silent for
// IdleTimeout.
type chunkWriter struct {
	ctx   context.Context
	conn  Conn
	fail  func()
	after time.Duration

	mu    sync.Mutex
	buf   []byte
	n     int64
	sum   hash.Hash
	wrErr error
	timer *time.Timer
	done  bool
}

// FlushAfter is how long a part-full chunk waits for more of zfs send's
// output after the last message.
const FlushAfter = 10 * time.Second

func newChunkWriter(ctx context.Context, c Conn, fail func()) *chunkWriter {
	return newChunkWriterAfter(ctx, c, fail, FlushAfter)
}

func newChunkWriterAfter(ctx context.Context, c Conn, fail func(), after time.Duration) *chunkWriter {
	return &chunkWriter{ctx: ctx, conn: c, buf: make([]byte, 0, ChunkSize), sum: sha256.New(), fail: fail, after: after}
}

func (w *chunkWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.wrErr != nil {
		return 0, w.wrErr
	}
	done := 0
	for len(p) > 0 {
		k := min(ChunkSize-len(w.buf), len(p))
		w.buf = append(w.buf, p[:k]...)
		p, done = p[k:], done+k
		if len(w.buf) == ChunkSize {
			if err := w.send(); err != nil {
				return done, err
			}
		}
	}
	if len(w.buf) > 0 && w.timer == nil && !w.done {
		w.timer = time.AfterFunc(w.after, w.timed)
	}
	return done, nil
}

// timed sends a part-full chunk when no message went out for after.
func (w *chunkWriter) timed() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.timer = nil
	if !w.done {
		_ = w.send()
	}
}

// flush sends what is left; nothing is sent after it.
func (w *chunkWriter) flush() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.done = true
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	return w.send()
}

// stop ends the writer without sending what is left.
func (w *chunkWriter) stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.done = true
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
}

// send writes the buffered bytes as one message. Called with mu held.
func (w *chunkWriter) send() error {
	if len(w.buf) == 0 || w.wrErr != nil {
		return w.wrErr
	}
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	ctx, cancel := context.WithTimeout(w.ctx, WriteTimeout)
	defer cancel()
	if err := w.conn.Write(ctx, true, w.buf); err != nil {
		// zfs send is stopped: a writer that fails would leave it
		// blocked on a full pipe.
		w.wrErr = err
		w.fail()
		return err
	}
	w.sum.Write(w.buf)
	w.n += int64(len(w.buf))
	w.buf = w.buf[:0]
	return nil
}

func (w *chunkWriter) digest() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return hex.EncodeToString(w.sum.Sum(nil))
}

// counts is the bytes sent and the write error, read after flush.
func (w *chunkWriter) counts() (int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.n, w.wrErr
}
