package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/config"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

const haUsage = `usage: skep-agent ha show  [-config FILE] [-socket PATH]
       skep-agent ha clear [-config FILE] [-socket PATH] [-yes] GUEST-ID

show lists the guests this host treats as highly available, and those the
cluster gives to another node.

clear removes the mark of a guest whose cluster can no longer say anything
about it: this host was removed or wiped, or the cluster was recovered and
lost the guest's owner. Everywhere else turn HA off instead.
It is refused while the cluster's state is not known on this host: start
skep_cluster, or wait until the host reaches the cluster. When the cluster has
lost its majority for good, run "skep-cluster recover" first.`

// haActor is the actor of the root commands in the audit log.
const haActor = "root"

// haWait bounds how long "ha clear" waits for its task.
const haWait = 90 * time.Second

// runHA is "skep-agent ha": root's commands over the running agent's
// socket (ADR 0014 amendment 13).
func runHA(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	if len(args) == 0 || (args[0] != "show" && args[0] != "clear") {
		fmt.Fprintln(stderr, haUsage)
		return flag.ErrHelp
	}
	flags := flag.NewFlagSet("skep-agent ha "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprintln(stderr, haUsage) }
	configPath := flags.String("config", "", "path to the JSON configuration file")
	socket := flags.String("socket", "", "the agent's Unix socket")
	yes := new(bool)
	if args[0] == "clear" {
		yes = flags.Bool("yes", false, "do not ask for the guest's ID again")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	cfg, err := config.Load(config.LoadOptions{Path: *configPath, Overrides: config.Overrides{SocketPath: *socket}})
	if err != nil {
		return err
	}
	c := haClient{path: cfg.Socket.Path}
	var st models.AgentHA
	if args[0] == "show" {
		if flags.NArg() != 0 {
			return fmt.Errorf("unexpected argument %q", flags.Arg(0))
		}
		if err := c.call(ctx, http.MethodGet, "/ha/guests", nil, &st); err != nil {
			return err
		}
		showHA(stdout, st)
		return nil
	}
	if flags.NArg() != 1 || !hostops.ValidID(flags.Arg(0)) {
		return errors.New("give the ID of one guest (skep-agent ha show lists them)")
	}
	id := flags.Arg(0)
	if err := c.call(ctx, http.MethodGet, "/ha/guests", nil, &st); err != nil {
		return err
	}
	f := st.Flag(id)
	if f == nil {
		return fmt.Errorf("the guest %s has no mark on this host; there is nothing to clear", id)
	}
	fmt.Fprintf(stdout, "This removes this host's mark that the %s %s is highly available.\n"+
		"After it the guest can be started and deleted here without a lease.\n"+
		"It must be true that no other node runs this guest or can start it: two running copies destroy its data.\n", f.Kind, id)
	if !*yes {
		fmt.Fprint(stdout, "Type the guest's ID again to go on: ")
		line, err := bufio.NewReader(stdin).ReadString('\n')
		if err != nil && line == "" {
			return errors.New("nothing was typed; nothing was changed")
		}
		if strings.TrimSpace(line) != id {
			return errors.New("that is not the guest's ID; nothing was changed")
		}
	}
	var t models.Task
	if err := c.call(ctx, http.MethodPost, "/ha/clear", models.HATask{Kind: f.Kind, GuestID: id}, &t); err != nil {
		return err
	}
	return c.wait(ctx, t.ID, stdout)
}

func showHA(w io.Writer, st models.AgentHA) {
	if len(st.Flags) == 0 {
		fmt.Fprintln(w, "No guest of this host is marked as highly available.")
	}
	for _, f := range st.Flags {
		fmt.Fprintf(w, "highly available: %s %s state %s since %s cluster %s\n", f.Kind, f.GuestID, f.State, f.Since.UTC().Format(time.RFC3339), f.ClusterID)
	}
	if len(st.Elsewhere) == 0 {
		fmt.Fprintln(w, "The cluster gives no guest of this host to another node.")
	}
	for _, e := range st.Elsewhere {
		fmt.Fprintf(w, "given to another node: %s %s owner %s since %s cluster %s\n", e.Kind, e.GuestID, e.Owner, e.Since.UTC().Format(time.RFC3339), e.ClusterID)
	}
	if st.AllowWithoutWatchdog {
		fmt.Fprintln(w, "ha.allow_without_watchdog is on: unsafe.")
	}
}

// haClient calls the running agent as root.
type haClient struct{ path string }

func (c haClient) call(ctx context.Context, method, path string, body, out any) error {
	hc := &http.Client{Timeout: 15 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", c.path)
		}}}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://agent"+agentproto.Prefix+path, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	agentproto.Caller{ActorID: haActor, ActorName: haActor}.SetHeaders(req.Header)
	resp, err := hc.Do(req)
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return errors.New("only root may use this command")
		}
		return fmt.Errorf("the agent does not answer: %w", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		var e models.ErrorResponse
		if json.Unmarshal(b, &e) == nil && e.Error.Code != "" {
			return fmt.Errorf("%s (%s)", e.Error.Message, e.Error.Code)
		}
		return fmt.Errorf("the agent answered status %d", resp.StatusCode)
	}
	return json.Unmarshal(b, out)
}

func (c haClient) wait(ctx context.Context, id string, stdout io.Writer) error {
	ctx, cancel := context.WithTimeout(ctx, haWait)
	defer cancel()
	for {
		var t models.TaskDetail
		if err := c.call(ctx, http.MethodGet, "/tasks/"+id, nil, &t); err != nil {
			return fmt.Errorf("the task %s was submitted, but its end is not known: %w", id, err)
		}
		switch {
		case t.Status == models.TaskSucceeded:
			fmt.Fprintln(stdout, "The mark is removed.")
			return nil
		case t.Status.Terminal() && t.Error != nil:
			return fmt.Errorf("%s (%s)", t.Error.Message, t.Error.Code)
		case t.Status.Terminal():
			return fmt.Errorf("the task ended %s", t.Status)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("the task %s has not ended; see the agent's log", id)
		case <-time.After(500 * time.Millisecond):
		}
	}
}
