// Package guestha is the agent's own part of a guest's high availability
// (ADR 0014 A8, B4, B9, amendment 13): the flag that makes a guest an HA
// guest on this node, the rule under which such a guest is started, and a
// regular look at the cluster's state, which also finds a guest that the
// cluster gave to another node.
//
// What it refuses rests on a row of agent.db or on a missing lease, never
// on a guest being absent from an answer. It stops no guest.
package guestha

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/ha"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Store is the two tables (database.HAStore).
type Store interface {
	Guests(ctx context.Context) ([]database.ListedGuest, error)
	Flag(ctx context.Context, guestID string) (models.HAFlag, bool, error)
	Elsewhere(ctx context.Context, guestID string) (models.GuestElsewhere, bool, error)
	SetPending(ctx context.Context, f models.HAFlag) error
	DeleteFlag(ctx context.Context, guestID string) error
	Record(ctx context.Context, g database.ListedGuest, seen database.Seen) (bool, error)
}

// Cluster reads the cluster's state of this node's guests from its
// skep-cluster, without a wait (*rootapi.Client).
type Cluster interface {
	Read(ctx context.Context) (haapi.Answer, error)
}

// Lease is the keeper of the node's lease (*ha.Keeper).
type Lease interface {
	State() ha.State
}

// Times of the start rule and of the look.
const (
	// NeedLease is how much of the lease must be left to start an HA guest:
	// S + 5 s of ADR 0014 B3.
	NeedLease = 15 * time.Second
	// LookEvery is the period of the regular look.
	LookEvery = 10 * time.Second
	// StartLook bounds the look at the agent's start, and every read of one.
	StartLook = 3 * time.Second
	// FlagStands is how long a flag must stand against the cluster's state
	// before health names it.
	FlagStands = 2 * time.Minute

	askEvery = time.Second
	askFor   = 10 * time.Second
	// AskFor is how long a task asks for a confirmed state.
	AskFor = askFor

	taskTimeout = time.Minute
	// maxNamed is how many guests a health check names.
	maxNamed = 5
)

// Options configures the service.
type Options struct {
	Engine  *tasks.Engine
	Store   Store
	Cluster Cluster
	Lease   Lease
	NodeID  string
	// AllowWithoutWatchdog is ha.allow_without_watchdog.
	AllowWithoutWatchdog bool
	Logger               *slog.Logger
	Now                  func() time.Time
	// AskEvery and AskFor are how often and how long a task asks for a
	// confirmed state; a second and ten when not set.
	AskEvery, AskFor time.Duration
}

// Service is the agent's part of HA.
type Service struct {
	o   Options
	log *slog.Logger

	mu sync.Mutex
	// cluster and epoch are the last answer's, "" and 0 before one.
	cluster string
	epoch   uint64
	// against says, by guest, since when its flag stands against the
	// cluster's state, and how.
	against map[string]standing

	askEvery, askFor time.Duration
}

type standing struct {
	since time.Time
	how   string
}

// New returns the service.
func New(o Options) (*Service, error) {
	if o.Engine == nil || o.Store == nil || o.Cluster == nil || o.Lease == nil || o.NodeID == "" {
		return nil, errors.New("guestha: a task engine, the store, the cluster, the lease and a node ID are required")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Service{o: o, log: o.Logger, against: map[string]standing{}, askEvery: cmp.Or(o.AskEvery, askEvery), askFor: cmp.Or(o.AskFor, askFor)}, nil
}

// Register registers the two task types.
func (s *Service) Register() error {
	for _, d := range []tasks.Definition{
		{Type: models.TaskGuestHASet, Timeout: taskTimeout, Validate: validate(true), Run: s.RunSet},
		{Type: models.TaskGuestHAClear, Timeout: taskTimeout, Validate: validate(false), Run: s.runClear},
	} {
		if err := s.o.Engine.Register(d); err != nil {
			return err
		}
	}
	return nil
}

func validate(set bool) func(json.RawMessage) error {
	return func(p json.RawMessage) error { _, err := parse(p, set); return err }
}

func parse(p json.RawMessage, set bool) (models.HATask, error) {
	var r models.HATask
	if err := json.Unmarshal(p, &r); err != nil {
		return r, models.Invalid("invalid HA request: " + err.Error())
	}
	switch {
	case r.Kind != hostops.OwnerVM && r.Kind != hostops.OwnerContainer:
		return r, models.Invalid("kind must be vm or container")
	case !hostops.ValidID(r.GuestID):
		return r, models.Invalid("invalid guest ID")
	case !set && (r.Form != "" || r.OpID != ""), set && r.Form == models.HAFormOff && r.OpID != "":
		return r, models.Invalid("this request takes no operation ID and no form")
	case set && r.Form != models.HAFormPending && r.Form != models.HAFormOff:
		return r, models.Invalid(`form must be "pending" or "off"`)
	case set && r.Form == models.HAFormPending && !haapi.ValidOpID(r.OpID):
		return r, models.Invalid("invalid operation ID")
	}
	return r, nil
}

// Set submits guest.ha.set, and Clear guest.ha.clear, on the guest's own
// resource: they exclude the guest's other tasks and meet the same gates.
func (s *Service) Set(ctx context.Context, who replication.Caller, req models.HATask) (tasks.Task, error) {
	return s.submit(ctx, who, models.TaskGuestHASet, req)
}

// Clear submits guest.ha.clear.
func (s *Service) Clear(ctx context.Context, who replication.Caller, req models.HATask) (tasks.Task, error) {
	return s.submit(ctx, who, models.TaskGuestHAClear, req)
}

func (s *Service) submit(ctx context.Context, who replication.Caller, typ string, req models.HATask) (tasks.Task, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return tasks.Task{}, err
	}
	if _, err := parse(payload, typ == models.TaskGuestHASet); err != nil {
		return tasks.Task{}, err
	}
	resource := models.ContainerResource
	if req.Kind == hostops.OwnerVM {
		resource = models.VMResource
	}
	t, _, err := s.o.Engine.Submit(ctx, tasks.Request{Type: typ, ResourceType: resource, ResourceID: req.GuestID,
		Payload: payload, Actor: who.Actor, PeerUID: who.PeerUID, RequestID: who.RequestID})
	return t, err
}

// State answers both tables and the exception.
func (s *Service) State(ctx context.Context) (models.AgentHA, error) {
	out := models.AgentHA{Flags: []models.HAFlag{}, Elsewhere: []models.GuestElsewhere{}, AllowWithoutWatchdog: s.o.AllowWithoutWatchdog}
	list, err := s.o.Store.Guests(ctx)
	if err != nil {
		return out, err
	}
	for _, g := range list {
		if g.Flag != nil {
			out.Flags = append(out.Flags, *g.Flag)
		}
		if g.Elsewhere != nil {
			out.Elsewhere = append(out.Elsewhere, *g.Elsewhere)
		}
	}
	return out, nil
}

// RunSet is guest.ha.set, as the engine runs it.
func (s *Service) RunSet(ctx context.Context, task tasks.Task, report tasks.Reporter) (any, error) {
	p, err := parse(task.Payload, true)
	if err != nil {
		return nil, err
	}
	if p.Form == models.HAFormPending {
		return s.setPending(ctx, p)
	}
	return s.setOff(ctx, p, report)
}

// setPending marks the guest before the cluster's state gets HA.
func (s *Service) setPending(ctx context.Context, p models.HATask) (any, error) {
	st := s.o.Lease.State()
	if !enough(st) {
		return nil, models.HARefused(models.ReasonNoLease, "this node holds no lease of its cluster now, or its lease ends within "+
			NeedLease.String()+"; HA can be turned on only while it holds one", nil)
	}
	if !s.o.AllowWithoutWatchdog {
		return nil, s.noWatchdog()
	}
	if err := s.o.Store.SetPending(ctx, models.HAFlag{GuestID: p.GuestID, Kind: p.Kind, ClusterID: st.ClusterID,
		State: models.HAFlagPending, OpID: p.OpID, Since: s.o.Now().UTC()}); err != nil {
		return nil, err
	}
	s.log.Info("HA: the guest is marked; it is started here only under a lease", "guest_id", p.GuestID, "op_id", p.OpID)
	return p, nil
}

func (s *Service) noWatchdog() error { return NoWatchdog("this node") }

// NoWatchdog refuses HA on a node without the exception; node is "this
// node" or the other's name.
func NoWatchdog(node string) error {
	return models.HARefused(models.ReasonNoWatchdog, "this version of Skep cannot use a watchdog yet, and "+node+
		" does not allow HA without one (ha.allow_without_watchdog in agent.json; it is unsafe)", nil)
}

// setOff removes the mark when a confirmed state shows this node as the
// owner and HA off. An answer that still shows HA on is asked again: this
// node's copy may be behind the entry that turned HA off.
func (s *Service) setOff(ctx context.Context, p models.HATask, report tasks.Reporter) (any, error) {
	f, ok, err := s.o.Store.Flag(ctx, p.GuestID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return p, nil
	}
	report.Progress("waiting for the cluster's state to show HA off", nil)
	on := false
	why, done, err := s.ask(ctx, func(a haapi.Answer) (bool, string) {
		// Only the cluster the mark was made in can say that no other node
		// may start the guest.
		on = false
		if w := a.Unusable(s.o.NodeID, f.ClusterID); w != "" {
			return false, w
		}
		g, ok := a.Find(p.GuestID)
		if !ok || g.Owner != a.NodeID {
			return false, "the cluster's state does not show this node as the guest's owner"
		}
		on = g.HighlyAvailable()
		return !on, ""
	})
	switch {
	case err != nil:
		return nil, err
	case !done && on:
		return nil, models.HAOn(p.GuestID, "its mark on this node can be removed")
	case !done:
		return nil, models.ClusterStateUnknown(why)
	}
	if err := s.o.Store.DeleteFlag(ctx, p.GuestID); err != nil {
		return nil, err
	}
	s.log.Info("HA: the guest's mark is removed; it is started here without a lease again", "guest_id", p.GuestID)
	return p, nil
}

// runClear is guest.ha.clear: root's way out for a guest whose cluster can
// say nothing about it any more. A cluster that says nothing now is another
// matter: a node that is cut off, or whose skep-cluster is stopped, is where
// a guest "does not start", and where the other nodes may start it. So it
// goes on only when the answer shows which of the two it is (mayClear), and
// no switch passes over that.
func (s *Service) runClear(ctx context.Context, task tasks.Task, report tasks.Reporter) (any, error) {
	p, err := parse(task.Payload, false)
	if err != nil {
		return nil, err
	}
	f, ok, err := s.o.Store.Flag(ctx, p.GuestID)
	if err != nil || !ok {
		return p, err
	}
	report.Progress("asking for the cluster's state", nil)
	owned := false
	why, known, err := s.ask(ctx, func(a haapi.Answer) (known bool, why string) {
		known, owned, why = mayClear(a, s.o.NodeID, f)
		return known, why
	})
	switch {
	case err != nil:
		return nil, err
	case !known:
		return nil, clearUnknown(why)
	case owned:
		return nil, models.HARefused(models.ReasonHAOwned, "the cluster's state shows this node as the guest's owner and HA on: turn HA off instead", nil)
	}
	if err := s.o.Store.DeleteFlag(ctx, p.GuestID); err != nil {
		return nil, err
	}
	s.log.Warn("HA: root cleared the guest's mark; it is started here without a lease again", "guest_id", p.GuestID)
	return p, nil
}

// mayClear judges one answer for runClear. known is false when it does not
// tell whether the mark may go, and why says so. owned means that it may
// not: the guest is this node's, with HA on.
func mayClear(a haapi.Answer, node string, f models.HAFlag) (known, owned bool, why string) {
	switch {
	case a.NodeID == node && a.Removed:
		return true, false, ""
	case a.NodeID == node && !a.Joining && a.ClusterID != "" && a.ClusterID != f.ClusterID:
		// Also when it is not confirmed: a wiped node is alone, at level 1,
		// and has no lease.
		return true, false, ""
	}
	if w := a.Unusable(node, f.ClusterID); w != "" {
		return false, false, w
	}
	g, ok := a.Find(f.GuestID)
	return true, ok && g.Owner == a.NodeID && g.HighlyAvailable(), ""
}

// clearUnknown refuses the clear while the cluster's state is not known.
func clearUnknown(why string) *models.Error {
	return &models.Error{Code: models.CodeClusterStateUnknown,
		Message: "the cluster's state is not known on this node now (" + why + "), so another node may own the guest or start it; the mark stays. " +
			"If skep-cluster does not run, start skep_cluster; otherwise wait until this node reaches the cluster. " +
			"If the cluster has lost its majority for good, run \"skep-cluster recover\" first",
		Details: map[string]any{"reason": models.ReasonNotConfirmed}}
}

// ask reads the cluster's state every askEvery for at most askFor until
// judge says it is done. why is the last reason it was not.
func (s *Service) ask(ctx context.Context, judge func(haapi.Answer) (done bool, why string)) (why string, done bool, err error) {
	limit, cancel := context.WithTimeout(ctx, s.askFor)
	defer cancel()
	for {
		a, err := s.o.Cluster.Read(limit)
		if err == nil {
			if done, w := judge(a); done {
				return "", true, nil
			} else if w != "" {
				why = w
			}
		} else if why == "" || limit.Err() == nil {
			why = err.Error()
		}
		t := time.NewTimer(s.askEvery)
		select {
		case <-limit.Done():
			t.Stop()
			return why, false, ctx.Err()
		case <-t.C:
		}
	}
}

func enough(st ha.State) bool {
	return st.Held && time.Duration(st.RemainingMS)*time.Millisecond > NeedLease
}

func short(names []string) string {
	out := ""
	for i, n := range names {
		if i == maxNamed {
			return out + fmt.Sprintf(" and %d more", len(names)-maxNamed)
		}
		if i > 0 {
			out += ", "
		}
		out += n
	}
	return out
}
