package hostops

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Skep's own state, copied daily by the agent (ADR 0014 step 9a-3c, D12):
// the three programs' "db backup", each by its absolute path, no shell, a
// fixed environment, at most 1 MiB of output and 2 minutes, into one
// directory under /var/db/skep/backup. Nothing here takes a path from a
// caller: the directory's name is checked against its one form.

// StateBackupParent is where the three programs write their backups.
const StateBackupParent = "/var/db/skep/backup"

// The three programs, as skep-setup runs them.
const (
	agentProgram   = "/usr/local/sbin/skep-agent"
	apiProgram     = "/usr/local/sbin/skep-api"
	clusterProgram = "/usr/local/sbin/skep-cluster"
)

const (
	stateBackupTimeout = 2 * time.Minute
	stateBackupOutput  = 1 << 20
	// stateBackupKeep is the -keep each command is given: the upgrade's
	// documented number, so a daily copy never prunes the upgrade's
	// backups below it.
	stateBackupKeep = 50
)

// stateEnv is skep-setup's fixed environment.
var stateEnv = []string{"LC_ALL=C", "PATH=/sbin:/bin:/usr/sbin:/usr/bin:/usr/local/sbin:/usr/local/bin", "HOME=/"}

// stateDirRE is the one form of the directory: daily-<UTC>.
var stateDirRE = regexp.MustCompile(`^daily-[0-9]{8}T[0-9]{6}Z$`)

// The parts of Skep's state, by the program that backs each up.
const (
	StatePartAgent   = "skep-agent"
	StatePartAPI     = "skep-api"
	StatePartCluster = "skep-cluster"
)

// StateDB runs the three programs' backups.
type StateDB interface {
	// ClusterInitialised is "skep-cluster init -check": false when this
	// host has no cluster, as the upgrade tells it.
	ClusterInitialised(ctx context.Context) (bool, error)
	// DBBackup runs "<part> db backup -dir <StateBackupParent>/<name>
	// -keep 50" and returns its output. A failure is a *CommandError.
	DBBackup(ctx context.Context, part, name string) ([]byte, error)
}

// StateDir is the path of a state backup directory by its name.
func StateDir(name string) (string, error) {
	if !stateDirRE.MatchString(name) {
		return "", fmt.Errorf("state backup directory %q is not daily-<UTC>", name)
	}
	return filepath.Join(StateBackupParent, name), nil
}

func stateProgram(part string) (string, error) {
	switch part {
	case StatePartAgent:
		return agentProgram, nil
	case StatePartAPI:
		return apiProgram, nil
	case StatePartCluster:
		return clusterProgram, nil
	}
	return "", fmt.Errorf("no such part of Skep's state: %q", part)
}

// ClusterInitialised implements StateDB.
func (h *host) ClusterInitialised(ctx context.Context) (bool, error) {
	er, err := h.envRunner()
	if err != nil {
		return false, err
	}
	out, err := er.RunEnv(ctx, EnvCommand{Path: clusterProgram, Args: []string{"init", "-check"}, Env: stateEnv,
		Timeout: 30 * time.Second, MaxOutput: stateBackupOutput})
	if err != nil {
		return false, cleanStderr(err)
	}
	switch strings.TrimSpace(string(out)) {
	case "initialised":
		return true, nil
	case "not-initialised":
		return false, nil
	}
	return false, fmt.Errorf("skep-cluster init -check printed %q", cleanLine(strings.TrimSpace(string(out)), 200))
}

// DBBackup implements StateDB.
func (h *host) DBBackup(ctx context.Context, part, name string) ([]byte, error) {
	prog, err := stateProgram(part)
	if err != nil {
		return nil, err
	}
	dir, err := StateDir(name)
	if err != nil {
		return nil, err
	}
	er, err := h.envRunner()
	if err != nil {
		return nil, err
	}
	out, err := er.RunEnv(ctx, EnvCommand{Path: prog, Args: []string{"db", "backup", "-dir", dir, "-keep", strconv.Itoa(stateBackupKeep)},
		Env: stateEnv, Timeout: stateBackupTimeout, MaxOutput: stateBackupOutput})
	return out, cleanStderr(err)
}
