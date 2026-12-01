package setup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// The upgrade's drain (ADR 0013 amendment 11, step 8f-1, D3 to D7): while
// it lasts the agent accepts no new task, and skep_api keeps running.

// drainReason is the upgrade's drain reason on the agent's socket.
const drainReason = "upgrade"

// DefaultDrainRenew is how often the upgrade renews its 60 s drain.
const DefaultDrainRenew = 20 * time.Second

// drainClearTimeout bounds clearing the drain, which a cancelled upgrade
// still does.
const drainClearTimeout = 10 * time.Second

// DrainStatus is the agent's answer to its drain operations.
type DrainStatus struct {
	Reason          string     `json:"reason"`
	ExpiresAt       *time.Time `json:"expires_at"`
	UnfinishedTasks int        `json:"unfinished_tasks"`
}

// Drainer is the agent's drain operations.
type Drainer interface {
	// Drain reads the drain.
	Drain(ctx context.Context) (DrainStatus, error)
	// SetDrain sets the drain with the reason "upgrade", or renews it.
	SetDrain(ctx context.Context) (DrainStatus, error)
	// ClearDrain clears the drain of the reason "upgrade".
	ClearDrain(ctx context.Context) error
}

// AgentError is an error answer on the agent's socket.
type AgentError struct {
	Status        int
	Code, Message string
}

func (e *AgentError) Error() string {
	return Clean(fmt.Sprintf("skep-agent answered %d %s: %s", e.Status, e.Code, e.Message))
}

// otherDrain reports whether err is the agent's 409 drain_active.
func otherDrain(err error) bool {
	var ae *AgentError
	return errors.As(err, &ae) && ae.Code == models.CodeDrainActive
}

// noDrainOperation reports whether err is the 404 of an agent built before
// the drain.
func noDrainOperation(err error) bool {
	var ae *AgentError
	return errors.As(err, &ae) && ae.Status == http.StatusNotFound
}

func (s SocketAgent) drain(ctx context.Context, method, query string, body []byte) (DrainStatus, error) {
	var st DrainStatus
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	resp, err := s.call(ctx, method, "/drain"+query, rd)
	if err != nil {
		return st, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return st, err
	}
	if resp.StatusCode != http.StatusOK {
		var e models.ErrorResponse
		_ = json.Unmarshal(b, &e)
		return st, &AgentError{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
	}
	err = json.Unmarshal(b, &st)
	return st, err
}

// Drain implements Drainer.
func (s SocketAgent) Drain(ctx context.Context) (DrainStatus, error) {
	return s.drain(ctx, http.MethodGet, "", nil)
}

// SetDrain implements Drainer.
func (s SocketAgent) SetDrain(ctx context.Context) (DrainStatus, error) {
	return s.drain(ctx, http.MethodPost, "", []byte(`{"reason":"`+drainReason+`"}`))
}

// ClearDrain implements Drainer.
func (s SocketAgent) ClearDrain(ctx context.Context) error {
	_, err := s.drain(ctx, http.MethodDelete, "?reason="+drainReason, nil)
	return err
}

// upgradeDrain is the upgrade's own drain: set once, renewed until
// stopRenewing, cleared at most once and only while it is the upgrade's.
type upgradeDrain struct {
	agent Drainer
	stop  chan struct{}
	done  chan struct{}
	once  sync.Once

	mu     sync.Mutex
	failed error // the first failed renewal
	lost   bool  // the drain is gone or another command's
}

// startDrain decides the path (D3). A drain is set and returned on the
// drain path; nil without an error is the API-stop path.
func (u *Upgrader) startDrain(ctx context.Context) (*upgradeDrain, error) {
	st, err := u.Agent.Drain(ctx)
	switch {
	case err == nil && st.Reason != "":
		until := "its expiry"
		if st.ExpiresAt != nil {
			until = st.ExpiresAt.UTC().Format(time.RFC3339)
		}
		return nil, &UpgradeRefusal{Reason: fmt.Sprintf("a drain (reason %s) is active until %s: another upgrade or a join is running on this host", Clean(st.Reason), until)}
	case ctx.Err() != nil:
		return nil, &UpgradeRefusal{Reason: "interrupted"}
	case noDrainOperation(err):
		u.printf("  the running agent has no drain operation (an older build): skep_api is stopped instead while tasks finish\n")
		return nil, nil
	case err != nil:
		u.printf("  the running agent's drain cannot be read (%s): skep_api is stopped instead while tasks finish\n", Clean(err.Error()))
		return nil, nil
	}
	d := &upgradeDrain{agent: u.Agent, stop: make(chan struct{}), done: make(chan struct{})}
	if st, err = u.Agent.SetDrain(ctx); err != nil {
		if otherDrain(err) {
			return nil, &UpgradeRefusal{Reason: "another drain was set meanwhile (" + Clean(err.Error()) + "): another upgrade or a join is running on this host"}
		}
		// The answer may have been lost after the drain was set.
		after := "the drain was cleared if it had been set; nothing else was changed"
		if cerr := d.clear(ctx); cerr != nil {
			after = "a drain that was set expires by itself within 60 s; nothing else was changed"
		}
		return nil, &UpgradeRefusal{Reason: "the agent's drain could not be set: " + Clean(err.Error()), After: after}
	}
	every := u.DrainRenew
	if every <= 0 {
		every = DefaultDrainRenew
	}
	go d.renew(context.WithoutCancel(ctx), every)
	u.printf("  drain: the agent accepts no new task; reads and running tasks go on (%d unfinished)\n", st.UnfinishedTasks)
	return d, nil
}

// renew renews the drain until stopRenewing. A renewal under way is never
// cancelled: one the agent handles after the clear would set the drain
// again.
func (d *upgradeDrain) renew(ctx context.Context, every time.Duration) {
	defer close(d.done)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-d.stop:
			return
		case <-t.C:
		}
		// A stop and a tick that are both due: the stop wins.
		select {
		case <-d.stop:
			return
		default:
		}
		if _, err := d.agent.SetDrain(ctx); err != nil {
			d.mu.Lock()
			d.failed = err
			d.lost = d.lost || otherDrain(err)
			d.mu.Unlock()
			return
		}
	}
}

// stopRenewing ends the renewal and waits for one under way.
func (d *upgradeDrain) stopRenewing() {
	d.once.Do(func() { close(d.stop) })
	<-d.done
}

// status reads the drain and checks that it is still the upgrade's and
// that no renewal has failed (D6).
func (d *upgradeDrain) status(ctx context.Context) (DrainStatus, error) {
	d.mu.Lock()
	failed := d.failed
	d.mu.Unlock()
	if failed != nil {
		return DrainStatus{}, fmt.Errorf("renewing the agent's drain failed: %w", failed)
	}
	st, err := d.agent.Drain(ctx)
	if err != nil {
		return st, fmt.Errorf("reading the agent's drain failed: %w", err)
	}
	if st.Reason != drainReason {
		d.mu.Lock()
		d.lost = true
		d.mu.Unlock()
		if st.Reason == "" {
			return st, errors.New("the agent's drain is gone")
		}
		return st, fmt.Errorf("the agent's drain is another command's (reason %s)", Clean(st.Reason))
	}
	return st, nil
}

// clear clears the drain if it is still the upgrade's, whatever ctx says
// (D7). The agent refuses to clear another reason's drain.
func (d *upgradeDrain) clear(ctx context.Context) error {
	d.mu.Lock()
	lost := d.lost
	d.mu.Unlock()
	if lost {
		return nil
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), drainClearTimeout)
	defer cancel()
	if err := d.agent.ClearDrain(cctx); err != nil && !otherDrain(err) {
		return err
	}
	return nil
}

// abort is every refusal of the drain path before the agent's stop: the
// renewal ends, the drain is cleared, nothing was restarted.
func (d *upgradeDrain) abort(ctx context.Context, reason, backups string) error {
	d.stopRenewing()
	after := "nothing was restarted: skep_agent and skep_api keep running the old build; " + backups
	if err := d.clear(ctx); err != nil {
		after += "; the agent's drain could not be cleared (" + Clean(err.Error()) + "): it expires by itself within 60 s"
	}
	if ctx.Err() != nil {
		reason = "interrupted (" + reason + ")"
	}
	return &UpgradeRefusal{Reason: reason, After: after}
}

// drainPhase is the drain path up to the agent's stop (D4 to D7): wait for
// the unfinished tasks, then the three backups, with skep_api running. It
// returns the backup directory and whether the cluster store's backup is
// postponed. After an error the drain is cleared.
func (u *Upgrader) drainPhase(ctx context.Context, d *upgradeDrain, cs clusterState, parent, old string) (string, bool, error) {
	none := "no backup was made"
	st, err := d.status(ctx)
	if err == nil && st.UnfinishedTasks > 0 && u.Wait > 0 {
		u.printf("  %d unfinished task(s); waiting up to %s for them to finish\n", st.UnfinishedTasks, u.Wait)
		for waited := time.Duration(0); err == nil && st.UnfinishedTasks > 0 && waited < u.Wait; waited += time.Second {
			if err = ctx.Err(); err == nil {
				u.Sleep(time.Second)
				st, err = d.status(ctx)
			}
		}
	}
	if err != nil {
		return "", false, d.abort(ctx, err.Error(), none)
	}
	if n := st.UnfinishedTasks; n > 0 {
		if !u.Force {
			return "", false, d.abort(ctx, fmt.Sprintf("%d unfinished task(s) after waiting %s with the agent drained; wait for them, ", n, max(u.Wait, 0))+forceHint, none)
		}
		u.printf("  --force: %d unfinished task(s) are interrupted by the agent restart and must be resubmitted\n", n)
	}
	dir := u.backupDir(parent, old)
	made := "the backups made so far are in " + dir
	for _, bin := range []string{agentBin, apiBin} {
		if err := u.backupDB(ctx, bin, dir); err != nil {
			return "", false, d.abort(ctx, "backup failed: "+err.Error(), made)
		}
		if _, err := d.status(ctx); err != nil {
			return "", false, d.abort(ctx, err.Error(), made)
		}
	}
	postponed, err := u.backupCluster(ctx, cs, dir)
	if err != nil {
		return "", false, d.abort(ctx, "backup failed: "+err.Error(), made)
	}
	_, err = d.status(ctx)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return "", false, d.abort(ctx, err.Error(), made)
	}
	// The agent's stop comes next and ends the drain with the process:
	// nothing clears it before, so no task can slip in.
	d.stopRenewing()
	return dir, postponed, nil
}
