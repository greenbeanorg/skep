//go:build unix

package hostops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// The command runner's portable part: plain POSIX process and pipe
// handling, built on every Unix so its tests run on the development
// machine as well as on FreeBSD. The Runner that uses it is FreeBSD's
// (exec_freebsd.go).

// maxOutput caps what is kept of one command's output.
const maxOutput = 4 << 20

// overflow is what runCommand does with output past its limit.
type overflow int

const (
	// overflowCut keeps the first limit bytes and drops the rest silently.
	overflowCut overflow = iota
	// overflowFail makes output past the limit an error (the template
	// builder parses pkg's whole output).
	overflowFail
	// overflowMark keeps the first limit bytes and the last limit bytes,
	// with a marker between them that counts the bytes dropped; it is
	// never an error (ADR 0010 amendments o and p: jail -r, whose output
	// is the jail's /etc/rc.shutdown's). At most 2*limit bytes are held.
	overflowMark
)

// runOpts is how runCommand runs one command.
type runOpts struct {
	timeout time.Duration
	// limit caps what is kept of standard output; over says what happens
	// past it.
	limit int
	over  overflow
	// env is the whole environment.
	env []string
	// stderrLast makes a failure report the last line of standard error,
	// cleaned by cleanLine and at most maxStderrLine bytes,
	// instead of the first; the last stderrTail bytes of standard error
	// are kept for it, not the first (amendment p: a failed jail -r).
	stderrLast bool
	// stderrTo, when set, receives after a successful run the last limit
	// bytes of standard error, preceded by a "skep: N bytes discarded"
	// line when more was written (amendment q: jail -r, whose stderr is
	// the jail's /etc/rc.shutdown's). Nothing is written to it when the
	// command fails, and a failed write to it is not an error.
	stderrTo io.Writer
	// keepOnFail returns what was kept of standard output, and writes
	// the stderr tail to stderrTo, on a failure or a timeout too
	// (amendment u: a failed jail -r).
	keepOnFail bool
	// stdin, when not nil, is the command's standard input.
	stdin []byte
}

// envRunOpts is how RunEnv runs an EnvCommand that has no ConsoleLog.
func envRunOpts(timeout time.Duration, c EnvCommand) runOpts {
	limit := c.MaxOutput
	if limit <= 0 {
		limit = maxOutput
	}
	over := overflowFail
	if c.MarkOverflow {
		over = overflowMark
	}
	return runOpts{timeout: timeout, limit: limit, over: over, env: c.Env,
		stderrLast: c.StderrLastLine, stderrTo: c.StderrTail, keepOnFail: c.OutputOnFailure, stdin: c.Stdin}
}

// stderrTail is how much of the end of standard error is kept when the
// last line is reported.
const stderrTail = 64 << 10

// runCommand runs one command with an explicit argument list, the given
// whole environment, no stdin unless o.stdin is set, a timeout, and
// capped output.
func runCommand(ctx context.Context, o runOpts, path string, args ...string) ([]byte, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("hostops: refusing to run non-absolute command %q", path)
	}
	timeout := o.timeout
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	stdout, stderr := capped{limit: o.limit}, capped{limit: maxOutput}
	// The marking mode keeps the head and the tail of standard output in
	// memory, laid out as the console log is: the head, then (if more
	// came) the marker and the tail.
	var marked bytes.Buffer
	headTail := newConsoleLog(&marked, o.limit, o.limit)
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = o.env
	if o.stdin != nil {
		cmd.Stdin = bytes.NewReader(o.stdin)
	}
	// The tail of standard error, for its last line.
	errTail := newConsoleLog(io.Discard, 0, stderrTail)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if o.over == overflowMark {
		cmd.Stdout = headTail
	}
	if o.stderrLast {
		cmd.Stderr = errTail
	}
	// The tail of standard error a successful run hands back.
	keptErr := newConsoleLog(o.stderrTo, 0, o.limit)
	if o.stderrTo != nil {
		cmd.Stderr = io.MultiWriter(cmd.Stderr, keptErr)
	}
	cmd.WaitDelay = time.Second

	if err := cmd.Run(); err != nil {
		name := filepath.Base(path)
		if ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			// Cancelled by the caller: nothing is kept.
			return nil, ctx.Err()
		}
		// What was kept, for a caller that wants it on a failure too
		// (amendment u). Writes to a bytes.Buffer do not fail, and a
		// failed write to the caller's stderr writer is not an error.
		var partial []byte
		if o.keepOnFail {
			if o.stderrTo != nil {
				_ = keptErr.finish()
			}
			if o.over == overflowMark {
				_ = headTail.finish()
				partial = marked.Bytes()
			} else {
				partial = stdout.buf.Bytes()
			}
		}
		var last string
		if o.stderrLast {
			last = cleanLine(lastLine(errTail.tail), maxStderrLine)
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return partial, &TimeoutError{Name: name, After: timeout, Stderr: last}
		}
		ce := &CommandError{Name: name, ExitCode: -1, Err: err}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			ce.ExitCode = exit.ExitCode()
		}
		if o.stderrLast {
			ce.Stderr = last
		} else {
			line, _, _ := strings.Cut(strings.TrimSpace(stderr.buf.String()), "\n")
			ce.Stderr = strings.TrimSpace(line)
		}
		return partial, ce
	}
	if o.stderrTo != nil {
		// The command succeeded: a failed write to the caller's writer
		// does not change that (amendment q: it never fails a removal).
		_ = keptErr.finish()
	}
	if o.over == overflowMark {
		// Writes to a bytes.Buffer do not fail.
		_ = headTail.finish()
		return marked.Bytes(), nil
	}
	if stdout.over && o.over == overflowFail {
		return nil, fmt.Errorf("hostops: %s wrote more than %d bytes", filepath.Base(path), o.limit)
	}
	return stdout.buf.Bytes(), nil
}

// runStream runs one command for StreamRunner: stdin and stdout are the
// caller's streams, standard error is capped at maxOutput for its first
// line, and only ctx bounds the run. When the command ends, its input is
// no longer read and its output pipe is drained for at most a second
// (WaitDelay), so a reader that never ends cannot hold the caller.
func runStream(ctx context.Context, env []string, stdin io.Reader, stdout io.Writer, path string, args ...string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("hostops: refusing to run non-absolute command %q", path)
	}
	stderr := capped{limit: maxOutput}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		ce := &CommandError{Name: filepath.Base(path), ExitCode: -1, Err: err}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			ce.ExitCode = exit.ExitCode()
		}
		line, _, _ := strings.Cut(strings.TrimSpace(stderr.buf.String()), "\n")
		ce.Stderr = strings.TrimSpace(line)
		return ce
	}
	return nil
}

// discardedMarker is the line written where output was dropped.
func discardedMarker(n int64) string {
	return fmt.Sprintf("\nskep: %d bytes discarded\n", n)
}

// capped keeps at most limit bytes, discards the rest, and remembers
// that it did and how much it saw.
type capped struct {
	buf   bytes.Buffer
	limit int
	over  bool
	total int64
}

func (c *capped) Write(p []byte) (int, error) {
	c.total += int64(len(p))
	room := c.limit - c.buf.Len()
	if room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	if len(p) > room {
		c.over = true
	}
	return len(p), nil
}

// The console log of a jail start (ADR 0010 amendment o, SR-01).
const (
	// ConsoleLogHead is how much of a start's output is written as it
	// arrives.
	ConsoleLogHead = 256 << 10
	// ConsoleLogTail is how much of the end of the output is kept, and
	// written after the marker, when the output is longer than the head.
	ConsoleLogTail = 64 << 10
	// consoleDrainGrace bounds how long the pipe is still read after the
	// command exited: what it wrote before exiting is in the pipe buffer.
	// End-of-file is never waited for, since processes the command left
	// running may hold the pipe forever.
	consoleDrainGrace = 100 * time.Millisecond
)

// runToConsoleLog runs a command whose standard output and error go to a
// pipe that the agent drains into c.ConsoleLog: the file is truncated, the
// first ConsoleLogHead bytes are written as they arrive, the rest is
// counted and dropped except the last ConsoleLogTail bytes, which are
// written after a marker when the command has ended. The read end is
// closed as soon as the command has ended (exited, failed, or timed out),
// so a process the command left running that writes later gets SIGPIPE,
// or EPIPE if it ignores the signal; no process ever holds a descriptor
// on the host file.
func runToConsoleLog(ctx context.Context, timeout time.Duration, c EnvCommand) error {
	if !filepath.IsAbs(c.Path) || !filepath.IsAbs(c.ConsoleLog) {
		return fmt.Errorf("hostops: refusing a non-absolute command %q or console log %q", c.Path, c.ConsoleLog)
	}
	f, err := os.OpenFile(c.ConsoleLog, os.O_WRONLY|os.O_CREATE|os.O_TRUNC|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return fmt.Errorf("hostops: open %s: %w", c.ConsoleLog, err)
	}
	defer f.Close()
	r, w, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("hostops: pipe for %s: %w", filepath.Base(c.Path), err)
	}
	defer r.Close()

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.Path, c.Args...)
	cmd.Env = c.Env
	// An *os.File, not an io.Writer: the child gets the pipe itself and
	// Wait returns when the command exits, not at end-of-file.
	cmd.Stdout, cmd.Stderr = w, w
	err = cmd.Start()
	w.Close() // only the child and what it starts hold the write end
	if err != nil {
		return fmt.Errorf("hostops: start %s: %w", filepath.Base(c.Path), err)
	}
	log := newConsoleLog(f, ConsoleLogHead, ConsoleLogTail)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		drainPipe(r, log)
	}()
	runErr := cmd.Wait()
	// The command has ended: read what it left in the pipe for a short,
	// bounded time, then close the read end whatever still holds the
	// write end.
	if err := r.SetReadDeadline(time.Now().Add(consoleDrainGrace)); err != nil {
		r.Close()
	}
	<-drained
	r.Close()
	logErr := log.finish()

	if runErr != nil {
		name := filepath.Base(c.Path)
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("hostops: %s timed out after %s", name, timeout)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		ce := &CommandError{Name: name, ExitCode: -1, Err: runErr, Stderr: "output in " + filepath.Base(c.ConsoleLog)}
		var exit *exec.ExitError
		if errors.As(runErr, &exit) {
			ce.ExitCode = exit.ExitCode()
		}
		return ce
	}
	if logErr != nil {
		return fmt.Errorf("hostops: writing %s: %w", c.ConsoleLog, logErr)
	}
	return nil
}

// drainPipe copies r into log until r fails: end-of-file, its deadline,
// or its closing.
func drainPipe(r io.Reader, log *consoleLog) {
	buf := make([]byte, 32<<10)
	for {
		n, err := r.Read(buf)
		if n > 0 {
			log.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// consoleLog lays a command's output out in a file: the first head bytes
// as they arrive; at finish, when more came, a marker counting the bytes
// dropped and then the last tail bytes. A failed write to the file stops
// the writing, never the reading, so the command never blocks on the
// pipe.
type consoleLog struct {
	w       io.Writer
	head    int
	tailMax int
	written int
	tail    []byte
	over    int64
	err     error
}

func newConsoleLog(w io.Writer, head, tail int) *consoleLog {
	return &consoleLog{w: w, head: head, tailMax: tail}
}

func (l *consoleLog) Write(p []byte) (int, error) {
	n := len(p)
	if room := l.head - l.written; room > 0 {
		k := min(room, len(p))
		if l.err == nil {
			_, l.err = l.w.Write(p[:k])
		}
		l.written += k
		p = p[k:]
	}
	if len(p) > 0 {
		l.over += int64(len(p))
		if len(p) >= l.tailMax {
			l.tail = append(l.tail[:0], p[len(p)-l.tailMax:]...)
		} else {
			l.tail = append(l.tail, p...)
			if extra := len(l.tail) - l.tailMax; extra > 0 {
				l.tail = append(l.tail[:0], l.tail[extra:]...)
			}
		}
	}
	return n, nil
}

// finish writes the marker and the tail, if output went past the head,
// and returns the first write error. With a head of 0 the marker has no
// leading empty line.
func (l *consoleLog) finish() error {
	if l.over == 0 || l.err != nil {
		return l.err
	}
	if dropped := l.over - int64(len(l.tail)); dropped > 0 {
		marker := discardedMarker(dropped)
		if l.written == 0 {
			// No head: the marker is the first line.
			marker = marker[1:]
		}
		if _, l.err = io.WriteString(l.w, marker); l.err != nil {
			return l.err
		}
	}
	_, l.err = l.w.Write(l.tail)
	return l.err
}
