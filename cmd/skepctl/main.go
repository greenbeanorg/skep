// Command skepctl is the command-line client for Skep. It uses only the
// public REST API, exactly as the web UI does, through pkg/client.
//
// It logs in with a bearer session whose token it keeps in a 0600 file,
// and it trusts a server by pinning the SHA-256 of the server's public key
// on first use, after the user has confirmed it (ADR 0006 decisions 3 and
// 6). There is no way to skip that check.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/greenbeanorg/skep/internal/ctlstate"
	"github.com/greenbeanorg/skep/internal/termpass"
	"github.com/greenbeanorg/skep/pkg/version"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	stateDir, err := ctlstate.DefaultDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "skepctl:", err)
		os.Exit(1)
	}
	err = run(ctx, os.Args[1:], env{
		stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr,
		stateDir:     stateDir,
		readPassword: termpass.Read,
		confirm:      confirmOnTerminal,
		readLine:     lineOnTerminal,
		now:          time.Now,
	})
	switch {
	case err == nil:
	case errors.Is(err, flag.ErrHelp):
		os.Exit(2)
	default:
		printError(os.Stderr, err)
		os.Exit(1)
	}
}

// printError prints the error of a command. Its text can be the server's,
// or another node's that the server passed on, so every line is cleaned.
func printError(w io.Writer, err error) {
	fmt.Fprintln(w, "skepctl:", cleanLines(err.Error()))
}

// env is what the program takes from its surroundings. Tests replace it.
type env struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	// stateDir holds the pins and the session tokens.
	stateDir string
	// readPassword asks for a password on the terminal, without echo.
	readPassword func(ctx context.Context, prompt string) (string, error)
	// confirm asks a yes/no question on the terminal.
	confirm func(ctx context.Context, prompt string) (bool, error)
	// readLine asks for one line on the terminal (the cluster ID typed
	// back before a removal).
	readLine func(ctx context.Context, prompt string) (string, error)
	now      func() time.Time
}

const usage = `usage: skepctl <command> [flags]

Session:
  login     --server HOST[:PORT] --username NAME [--password-stdin]
            [--trust-key PIN] [--ca-file FILE | --system-roots]
            log in; on first contact, confirm the server's public key, or, for an
            operator-supplied certificate, verify it against a CA file or the system roots
  logout    [--server HOST[:PORT]]
            end the session on the server and forget its token

Read-only:
  system    [--node NODE] [--json]           the node's system document
  hardware  [--node NODE] [--json]           hardware discovery (default: this node)
  tasks list [--node NODE] [--status S] [--limit N] [--cursor C] [--json]
  tasks show ID [--node NODE] [--json]       one task with its events
  audit list [--limit N] [--cursor C] [--json]
                                             the access audit log, newest first
  version                                    print skepctl's version

Virtual machines:
  vm list | show VM | create -f FILE | start VM | stop VM [--timeout S]
     | force-stop VM | restart VM | delete VM      [--wait] [--json]
                                             VM is an ID or a name; see "skepctl vm"
  vm clone VM NAME [--snapshot SNAPSHOT]     a linked clone
  vm snapshot list | create | rollback | delete
                                             see "skepctl vm snapshot"
  vm replication show | set | off | run      see "skepctl vm replication"
  vm backup create VM [--wait]               back the VM up now; see "skepctl vm backup"

Jails:
  jail list | show JAIL | create -f FILE | start JAIL | stop JAIL [--timeout S]
     | restart JAIL | delete JAIL                [--wait] [--json]
                                             JAIL is an ID or a name; see "skepctl jail"
  jail clone JAIL NAME [--snapshot SNAPSHOT] a linked clone
  jail console-log JAIL                      the end of its console log
  jail snapshot list | create | rollback | delete
                                             see "skepctl jail snapshot"
  jail replication show | set | off | run    see "skepctl jail replication"
  jail backup create JAIL [--wait]           back the jail up now; see "skepctl jail backup"

Cluster:
  cluster show [--json]                      this node's view of its cluster
  cluster admit REQUEST                      admit a host by its join request line
  cluster withdraw NAME                      withdraw a pending admission
  cluster remove NAME [--cluster-id ID]      remove a member (asks for the cluster ID)
                                             see "skepctl cluster"

Replicas:
  replica list [--node NODE]                 the replicas a node holds, with their role
  replica discard GUEST_ID [--node NODE]     discard a left-over replica (asks for the guest ID)

Backups:
  backup list [--node NODE]                  the backup files a node's directory holds
  backup restore BACKUP_ID --node NODE [--name NAME] [--pool POOL]
                                             restore a backup as a new guest; see "skepctl backup"
  backup restore BACKUP_ID --node NODE --over
                                             restore it over the stopped original (asks for its name)

Set-aside copies:
  ha set-aside list [--node NODE]            a node's set-aside copies of guests
  ha set-aside discard ID --node NODE        destroy one (asks for the guest ID)

Every command takes --server; without it, the server of the last login is used.
NODE is another node of the cluster, by node ID or name, which the server asks
for you. The vm and jail commands take --node too: see "skepctl vm".
skepctl keeps its state in $SKEPCTL_CONFIG_DIR or ~/.config/skepctl.`

// run is the whole program; main only maps its error to an exit code.
func run(ctx context.Context, args []string, e env) error {
	if len(args) == 0 {
		fmt.Fprintln(e.stderr, usage)
		return errors.New("missing command")
	}
	switch args[0] {
	case "login":
		return cmdLogin(ctx, args[1:], e)
	case "logout":
		return cmdLogout(ctx, args[1:], e)
	case "system":
		return cmdSystem(ctx, args[1:], e)
	case "hardware":
		return cmdHardware(ctx, args[1:], e)
	case "tasks":
		return cmdTasks(ctx, args[1:], e)
	case "audit":
		return cmdAudit(ctx, args[1:], e)
	case "vm":
		return cmdVM(ctx, args[1:], e)
	case "jail":
		return cmdJail(ctx, args[1:], e)
	case "cluster":
		return cmdCluster(ctx, args[1:], e)
	case "backup":
		return cmdBackup(ctx, args[1:], e)
	case "replica":
		return cmdReplica(ctx, args[1:], e)
	case "ha":
		return cmdHA(ctx, args[1:], e)
	case "version", "-version", "--version":
		fmt.Fprintln(e.stdout, "skepctl", version.Get())
		return nil
	case "help", "-h", "-help", "--help":
		fmt.Fprintln(e.stdout, usage)
		return nil
	default:
		fmt.Fprintln(e.stderr, usage)
		return fmt.Errorf("unknown command %q", args[0])
	}
}

// userAgent identifies skepctl to the server.
func userAgent() string { return "skepctl/" + version.Version }

// parseInterspersed parses flags that may come before or after the
// positional arguments, and returns the positional arguments.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}
