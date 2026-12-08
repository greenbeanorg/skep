//go:build unix

package hostops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// meter is a writer that keeps nothing: it counts the bytes, hashes them,
// and remembers the largest single Write.
type meter struct {
	mu       sync.Mutex
	n        int64
	maxWrite int
	writes   int
	h        interface {
		io.Writer
		Sum([]byte) []byte
	}
}

var streamEnv = []string{"LC_ALL=C", "PATH=/sbin:/bin:/usr/sbin:/usr/bin"}

func newMeter() *meter { return &meter{h: sha256.New()} }

func (m *meter) Write(p []byte) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.n += int64(len(p))
	m.writes++
	m.maxWrite = max(m.maxWrite, len(p))
	m.h.Write(p)
	return len(p), nil
}

// V6 of step 9a-2a: a stream larger than Run's 4 MiB cap passes through
// the piped runner, and is not kept in memory on the way. How the test
// knows: the command's output reaches the test's writer in pieces no
// larger than one pipe read (the largest Write is far below the stream's
// size, and there are many), and the writer keeps nothing, so nothing in
// between held the stream; runCommand, which does keep output, caps the
// same command's output at maxOutput.
func TestRunStreamPassesLargeStreamThrough(t *testing.T) {
	const size = 5 << 20
	out := newMeter()
	err := runStream(context.Background(), streamEnv, nil, out, "/bin/dd", "if=/dev/zero", "bs=65536", "count=80", "status=none")
	if err != nil {
		t.Fatal(err)
	}
	if out.n != size {
		t.Fatalf("passed %d bytes, want %d", out.n, size)
	}
	if out.maxWrite > 1<<20 || out.writes < 5 {
		t.Fatalf("largest write %d bytes in %d writes: the stream was gathered somewhere", out.maxWrite, out.writes)
	}
	t.Logf("%d bytes in %d writes, the largest %d bytes", out.n, out.writes, out.maxWrite)

	// Standard input too: 5 MiB from a reader through cat, unchanged.
	in := bytes.Repeat([]byte("0123456789abcdef"), size/16)
	want := sha256.Sum256(in)
	out = newMeter()
	if err := runStream(context.Background(), streamEnv, bytes.NewReader(in), out, "/bin/cat"); err != nil {
		t.Fatal(err)
	}
	if out.n != size || !bytes.Equal(out.h.Sum(nil), want[:]) {
		t.Fatalf("cat passed %d bytes; the content changed", out.n)
	}
}

func TestRunStreamFailureFirstLine(t *testing.T) {
	err := runStream(context.Background(), streamEnv, nil, nil, "/bin/sh", "-c", "echo one >&2; echo two >&2; exit 3")
	var ce *CommandError
	if !errors.As(err, &ce) || ce.ExitCode != 3 || ce.Stderr != "one" || ce.Name != "sh" {
		t.Fatalf("err = %#v", err)
	}
	if err := runStream(context.Background(), streamEnv, nil, nil, "sh", "-c", "true"); err == nil || !strings.Contains(err.Error(), "non-absolute") {
		t.Fatalf("relative path: %v", err)
	}
}

// pidWriter catches the first line the command writes: its PID.
type pidWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *pidWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *pidWriter) pid() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	line, _, _ := strings.Cut(w.buf.String(), "\n")
	n, _ := strconv.Atoi(strings.TrimSpace(line))
	return n
}

// V6: a cancel kills the command, which is waited for.
func TestRunStreamCancelKills(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	out := &pidWriter{}
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- runStream(ctx, streamEnv, nil, out, "/bin/sh", "-c", "echo $$; exec sleep 60") }()
	deadline := time.Now().Add(5 * time.Second)
	for out.pid() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	pid := out.pid()
	if pid == 0 {
		t.Fatal("the command did not start")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("runStream did not return after the cancel")
	}
	if time.Since(start) > 10*time.Second {
		t.Fatal("too slow")
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("process %d still exists after the cancel (kill 0: %v)", pid, err)
	}
}
