// Command skep-cluster is the Skep cluster service (ADR 0013): it holds
// the node key, the cluster membership and the replicated store, as the
// unprivileged account "skep-cluster". It never talks to skep-agent.
//
// Without a command it runs the service. The commands are local, for the
// host's administrator:
//
//	skep-cluster init [-address ADDR]        create a one-node cluster (root)
//	skep-cluster init -check                 is this host initialised? (root, read-only)
//	skep-cluster listen -address ADDR        open the node-to-node listener (root)
//	skep-cluster join-request -address ADDR  print this host's join request (root)
//	skep-cluster admit REQUEST               admit a host, print its admission (root)
//	skep-cluster admit --withdraw NAME       withdraw a pending admission (root)
//	skep-cluster join ADMISSION              join a cluster (root)
//	skep-cluster join --abandon              give up a join past its point of no return (root)
//	skep-cluster remove NAME                 remove a member (root)
//	skep-cluster remove --forget-guests NAME remove a member that owns guests; the cluster forgets them (root)
//	skep-cluster leave --wipe                make this node a new one-node cluster with a new key (root)
//	skep-cluster listen -none                close the listener of a node that is alone (root)
//	skep-cluster key rotate [-wait D]        rotate this node's key (root)
//	skep-cluster key rotate --abort          abort this node's key rotation (root)
//	skep-cluster key rotate --api [-wait D]  replace skep-api's node-to-node key (root)
//	skep-cluster db backup [-dir DIR] [-keep N] [-offline]  back up the cluster store (root)
//	skep-cluster db restore FILE             restore a backup: a new cluster of this host alone (root)
//	skep-cluster recover --keep N --drop N   recover a cluster that lost its quorum for good (root)
//	skep-cluster audit verify [-dir DIR]     verify this node's cluster audit (root)
//	skep-cluster feature-level show          show the cluster's feature level and every member's (root)
//	skep-cluster feature-level raise N       raise the cluster's feature level (root)
//	skep-cluster status [-json]              show the node and its cluster
//	skep-cluster health                      show the service's health
//	skep-cluster version
//
// Every host is a one-node cluster until it joins another; its guests
// join with it, under names that must be free in the cluster (ADR 0013,
// step 8d-2).
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/syslog"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
	"github.com/greenbeanorg/skep/internal/cluster/clusterconf"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"

	"github.com/greenbeanorg/skep/internal/privdrop"
	"github.com/greenbeanorg/skep/internal/sysaccount"
	"github.com/greenbeanorg/skep/pkg/version"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := run(ctx, os.Args[1:], realEnv())
	var exitErr *exitCodeError
	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		if exitErr.msg != "" {
			fmt.Fprintln(os.Stderr, "skep-cluster:", termSafeLines(exitErr.msg))
		}
		os.Exit(exitErr.code)
	case errors.Is(err, flag.ErrHelp):
		os.Exit(2)
	default:
		fmt.Fprintln(os.Stderr, "skep-cluster:", termSafeLines(err.Error()))
		os.Exit(1)
	}
}

// exitCodeError ends the program with a given exit code.
type exitCodeError struct {
	code int
	msg  string
}

func (e *exitCodeError) Error() string { return e.msg }

// env is what the program takes from its surroundings. Tests replace it.
type env struct {
	stdout, stderr io.Writer
	euid           int
	// lookup returns the UID and primary GID of an account.
	lookup func(name string) (sysaccount.Account, error)
	// drop gives up root for the given user and group, for good.
	drop func(uid, gid uint32) error
	// chown changes a path's owner and group.
	chown func(path string, uid, gid int) error
	// owner returns the UID that owns a file.
	owner func(info fs.FileInfo) (uint32, bool)
	// hostname returns the host's name.
	hostname func() (string, error)
	// localAddrs returns the addresses assigned to this host.
	localAddrs func() ([]netip.Addr, error)
	// agentNodeID reads the node ID from skep-agent on its socket.
	agentNodeID func(ctx context.Context, socket string) (string, error)
	// configOwner returns the owner and group cluster.json gets: root and
	// the service account's group. Tests return -1, -1 (leave as is).
	configOwner func(accountGID uint32) (uid, gid int)
	// restartService restarts the skep_cluster service.
	restartService func(ctx context.Context) error
	// serviceCtl runs "service skep_cluster stop" or "start".
	serviceCtl func(ctx context.Context, action string) error
	// runAsAccount runs this program with args as the given user and
	// group (no supplementary groups), with stdin as its standard input
	// (none when nil), and returns its stdout.
	runAsAccount func(ctx context.Context, uid, gid uint32, args []string, stdin []byte) ([]byte, error)
	// stdin is this program's standard input (the join stage's guest
	// list, D13 of step 8d-2).
	stdin io.Reader
	// agentGuestList reads the host's VMs and jails from skep-agent as
	// root (D12).
	agentGuestList func(ctx context.Context, socket string) ([]clusterstate.JoinGuest, error)
	// agentDrain sets (POST), reads (GET) or clears (DELETE) skep-agent's
	// drain with the reason "join", as root (D11).
	agentDrain func(ctx context.Context, socket, method string) (drainAnswer, error)
	// agentMaintenance reads skep-agent's maintenance mode as root (step
	// 8f-2, D20). No command sets it.
	agentMaintenance func(ctx context.Context, socket string) (agentproto.Maintenance, error)
	// openTTY opens the controlling terminal.
	openTTY func() (io.ReadWriteCloser, error)
	// hostUsers lists the host's users from skep-api's api.db (one
	// "name role" line each), read as the API account.
	hostUsers func(ctx context.Context) ([]string, error)
	// hostImportState reads the state of the import of the host's users
	// ("skep-api admin list --import-state"), the same way.
	hostImportState func(ctx context.Context) (string, error)
	// apiNodeKey runs "skep-api nodekey ACTION" as the API account and
	// returns what it printed (step 8e-2b, D20, D22). Root never opens the
	// API's state directory itself.
	apiNodeKey func(ctx context.Context, action string) ([]string, error)
	// backupParent is the directory of the backup directories.
	backupParent string
	// notice writes one line to syslog at daemon.notice (recover's and
	// restore's lines, step 8g-2, D7).
	notice func(line string) error
}

func realEnv() env {
	return env{
		stdout: os.Stdout, stderr: os.Stderr,
		euid:   os.Geteuid(),
		lookup: sysaccount.Lookup,
		drop:   privdrop.To,
		chown:  os.Lchown,
		owner: func(info fs.FileInfo) (uint32, bool) {
			st, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				return 0, false
			}
			return st.Uid, true
		},
		configOwner: func(gid uint32) (int, int) { return 0, int(gid) },
		hostname:    os.Hostname,
		localAddrs:  interfaceAddrs,
		agentNodeID: agentNodeID,
		restartService: func(ctx context.Context) error {
			// A fixed program and fixed arguments; nothing from
			// the command line reaches it.
			cmd := exec.CommandContext(ctx, "/usr/sbin/service", "skep_cluster", "restart")
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			return cmd.Run()
		},
		serviceCtl: func(ctx context.Context, action string) error {
			if action != "stop" && action != "start" {
				return fmt.Errorf("unknown service action %q", action)
			}
			// A fixed program and fixed arguments.
			cmd := exec.CommandContext(ctx, "/usr/sbin/service", "skep_cluster", action)
			cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
			return cmd.Run()
		},
		runAsAccount:   runAsAccount,
		stdin:          os.Stdin,
		agentGuestList: agentGuestList,
		agentDrain:     agentDrain,

		agentMaintenance: agentMaintenance,
		openTTY: func() (io.ReadWriteCloser, error) {
			return os.OpenFile("/dev/tty", os.O_RDWR, 0)
		},
		hostUsers: func(ctx context.Context) ([]string, error) { return hostAdmin(ctx, "admin", "list") },
		hostImportState: func(ctx context.Context) (string, error) {
			lines, err := hostAdmin(ctx, "admin", "list", "--import-state")
			if err != nil {
				return "", err
			}
			if len(lines) != 1 {
				return "", fmt.Errorf("skep-api admin list --import-state printed %d lines", len(lines))
			}
			return lines[0], nil
		},
		apiNodeKey:   hostNodeKey,
		backupParent: backupParent,
		notice: func(line string) error {
			w, err := syslog.New(syslog.LOG_DAEMON|syslog.LOG_NOTICE, "skep-cluster")
			if err != nil {
				return err
			}
			defer w.Close()
			return w.Notice(line)
		},
	}
}

// skepAPI is the installed skep-api; "admin list" reads api.db read-only.
const skepAPI = "/usr/local/sbin/skep-api"

// maxHostOutput is the most of skep-api's output hostAdmin reads (F6d).
const maxHostOutput = 1 << 20

// maxNodeKeyOutput is the most of each output of "skep-api nodekey" read
// (step 8e-2b, D20).
const maxNodeKeyOutput = 64 << 10

// hostAdmin runs "skep-api admin list" (with or without --import-state).
// Its output is shown, never followed, and at most 1 MiB of it is read.
func hostAdmin(ctx context.Context, args ...string) ([]string, error) {
	lines, _, err := runSkepAPI(ctx, skepAPI, maxHostOutput, args...)
	return lines, err
}

// hostNodeKey runs "skep-api nodekey ACTION", one of three fixed actions;
// an error carries what it said, cleaned.
func hostNodeKey(ctx context.Context, action string) ([]string, error) {
	switch action {
	case "rotate", "status", "remove":
	default:
		return nil, fmt.Errorf("unknown nodekey action %q", action)
	}
	lines, said, err := runSkepAPI(ctx, skepAPI, maxNodeKeyOutput, "nodekey", action)
	if err != nil && said != "" {
		err = fmt.Errorf("%w: %s", err, termSafe(said))
	}
	return lines, err
}

// limitedBuffer keeps the first max bytes written to it.
type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if n := b.max - b.Len(); n > 0 {
		_, _ = b.Buffer.Write(p[:min(n, len(p))])
	}
	return len(p), nil
}

// runSkepAPI runs the installed skep-api as the API account (the owner of
// its state directory, which neither root opens nor the skep-cluster
// account can), with a fixed program, fixed arguments and a fixed
// environment, and returns its lines and what it said on stderr, at most
// max bytes of each.
func runSkepAPI(ctx context.Context, program string, max int, args ...string) ([]string, string, error) {
	acct, err := sysaccount.Lookup(clusterconf.APIAccount)
	if err != nil {
		return nil, "", err
	}
	if acct.UID == 0 {
		return nil, "", errors.New("the API account must not be root")
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, program, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: acct.UID, Gid: acct.GID, Groups: []uint32{}}}
	stdout, stderr := &limitedBuffer{max: max}, &limitedBuffer{max: max}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Run(); err != nil {
		return nil, strings.TrimSpace(stderr.String()), fmt.Errorf("skep-api %s: %w", strings.Join(args, " "), err)
	}
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		if l = strings.TrimSpace(l); l != "" && len(lines) < 2000 {
			lines = append(lines, l)
		}
	}
	return lines, "", nil
}

// runAsAccount runs this same executable, with a fixed environment, as the
// service account. Its arguments come from the root-run command, which
// validated them; the admission line is passed as one argument, never
// through a shell. stdin, when not nil, is its standard input (the join's
// guest list: no guest name is ever on its command line).
func runAsAccount(ctx context.Context, uid, gid uint32, args []string, stdin []byte) ([]byte, error) {
	if uid == 0 {
		return nil, errors.New("refusing to run the stage as root")
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, self, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "LC_ALL=C"}
	cmd.Dir = "/"
	cmd.Stderr = os.Stderr
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: gid, Groups: []uint32{}}}
	// Root reads at most maxStageOutput (and one byte, which says that
	// there was more).
	out := &limitedBuffer{max: maxStageOutput + 1}
	cmd.Stdout = out
	err = cmd.Run()
	if err == nil && out.Len() > maxStageOutput {
		err = fmt.Errorf("the stage printed more than %d bytes", maxStageOutput)
	}
	return out.Bytes(), err
}

// maxStageOutput is the most of a stage's output root reads (D13 of step
// 8f-1): a backup document.
const maxStageOutput = clusterbackup.MaxDocument

func interfaceAddrs() ([]netip.Addr, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var out []netip.Addr
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok {
			if ip, ok := netip.AddrFromSlice(ipn.IP); ok {
				out = append(out, ip.Unmap())
			}
		}
	}
	return out, nil
}

// errNeedsRoot is returned when a root-run command is started by anyone
// else.
func errNeedsRoot(cmd string) error {
	return fmt.Errorf("\"skep-cluster %s\" must be run as root", cmd)
}

func run(ctx context.Context, args []string, e env) error {
	if len(args) > 0 {
		switch args[0] {
		case "init":
			return runInit(ctx, args[1:], e)
		case "listen":
			return runListen(ctx, args[1:], e)
		case "join-request":
			return runJoinRequest(ctx, args[1:], e)
		case "admit":
			return runAdmit(ctx, args[1:], e)
		case "join":
			return runJoin(ctx, args[1:], e)
		case "remove":
			return runRemove(ctx, args[1:], e)
		case "leave":
			return runLeave(ctx, args[1:], e)
		case "recover":
			return runRecover(ctx, args[1:], e)
		case stageCommand:
			return runStageCmd(ctx, args[1:], e)
		case "status":
			return runStatus(ctx, args[1:], e)
		case "audit":
			return runAudit(ctx, args[1:], e)
		case "db":
			return runDB(ctx, args[1:], e)
		case "key":
			return runKey(ctx, args[1:], e)
		case "feature-level":
			return runFeatureLevel(ctx, args[1:], e)
		case "health":
			return runHealth(ctx, args[1:], e)
		case "test-init":
			return runTestInit(ctx, args[1:], e)
		case "version":
			v := version.Get()
			fmt.Fprintf(e.stdout, "skep-cluster %s (%s, built %s)\n", v.Version, v.Commit, v.BuildDate)
			return nil
		case "help", "-h", "-help", "--help":
			fmt.Fprint(e.stdout, usage)
			return nil
		}
		if len(args[0]) > 0 && args[0][0] != '-' {
			return fmt.Errorf("unknown command %q\n%s", args[0], usage)
		}
	}
	return runServe(ctx, args, e)
}

const usage = `usage:
  skep-cluster [-config FILE] [-data-dir DIR] [-socket PATH]   run the service (as the skep-cluster account)
  skep-cluster init [-address ADDR] [-name NAME]               create a one-node cluster (root)
  skep-cluster init -check                                     print "initialised" or "not-initialised" (root, read-only)
  skep-cluster listen -address ADDR                            open the node-to-node listener on ADDR:8444 (root)
  skep-cluster join-request -address ADDR                      print this host's join request; opens ADDR:8444 (root)
  skep-cluster admit REQUEST                                   admit a host; prints its admission (root, on a member)
  skep-cluster admit -withdraw NAME                            withdraw a pending admission (root, on a member)
  skep-cluster listen -none                                    close the listener; only while alone with nothing pending (root)
  skep-cluster join [-cluster-id ID] [-task-wait D] ADMISSION  join the cluster of an admission, with this host's guests (root)
  skep-cluster join --abandon                                  give up a join past its point of no return (root)
  skep-cluster remove [-allow-unanswered [-cluster-id ID]] NAME  remove a member (root, on a member)
  skep-cluster remove --forget-guests [-forget-count N] NAME   remove a member that owns guests; the cluster forgets them (root)
  skep-cluster leave --wipe [-cluster-id ID]                   wipe: a new one-node cluster, new key, no listener (root)
  skep-cluster key rotate [-wait D]                            rotate this node's key (root, on a member)
  skep-cluster key rotate --abort                              abort it, while this node still uses its old key (root)
  skep-cluster key rotate --api [-wait D]                      replace skep-api's node-to-node key (root, on a member)
  skep-cluster db backup [-dir DIR] [-keep N] [-offline]       back up the cluster store under /var/db/skep/backup (root)
  skep-cluster db restore [FILE] [-cluster-id ID]              restore a backup: a new cluster ID, this host alone; skep_cluster stopped (root)
  skep-cluster recover --keep NODE,... --drop NODE,... [-check] [-cluster-id ID]
                                                               recover a cluster that lost its quorum for good; skep_cluster stopped (root)
  skep-cluster audit verify [-dir DIR]                         verify this node's cluster audit (root, read-only)
  skep-cluster feature-level show                              the cluster's feature level, this build's and every member's (root, read-only)
  skep-cluster feature-level raise [-cluster-id ID] N          raise the cluster's feature level; cannot be undone (root, on a member)
  skep-cluster status [-json]                                  show the node and its cluster (root or skep)
  skep-cluster health                                          show the service's health (root or skep)
  skep-cluster version
`
