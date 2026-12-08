//go:build freebsd

package hostops

import (
	"context"
	"io"
	"time"
)

// commandEnv is the whole environment of every command Run and RunStream
// start.
var commandEnv = []string{"LC_ALL=C", "PATH=/sbin:/bin:/usr/sbin:/usr/bin"}

// execRunner is the real Runner: an absolute path, an explicit argument
// list, a fixed minimal environment, no stdin, a timeout, capped output.
// The process handling is in exec_unix.go.
type execRunner struct {
	timeout time.Duration
}

func (r execRunner) Run(ctx context.Context, path string, args ...string) ([]byte, error) {
	return runCommand(ctx, runOpts{timeout: r.timeout, limit: maxOutput, over: overflowCut,
		env: commandEnv}, path, args...)
}

// RunStream implements StreamRunner with Run's environment.
func (r execRunner) RunStream(ctx context.Context, stdin io.Reader, stdout io.Writer, path string, args ...string) error {
	return runStream(ctx, commandEnv, stdin, stdout, path, args...)
}

// RunEnv implements EnvRunner: the same rules as Run, with the command's
// own complete environment, timeout, and output cap.
func (r execRunner) RunEnv(ctx context.Context, c EnvCommand) ([]byte, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = r.timeout
	}
	if c.ConsoleLog != "" {
		return nil, runToConsoleLog(ctx, timeout, c)
	}
	return runCommand(ctx, envRunOpts(timeout, c), c.Path, c.Args...)
}
