// Package guestmover is skep-api's side of a planned move (ADR 0014 B11,
// amendment 9; step 9b-1a, D22 to D28): it moves a replicated guest from
// its owner to its replication target with one request.
//
// The mover keeps nothing on disk. What it knows comes from three places:
// the cluster state through ha-read (and only from a current answer), the
// agent's move rows, and the agent's tasks. One loop follows ha-read; the
// old owner's steps run in one goroutine per move (at most one move per
// skep-api), the new owner's in one goroutine per guest.
package guestmover

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

// HA is skep-cluster's ha-read and ha-write: haapi.Client.
type HA interface {
	Read(ctx context.Context, after uint64, wait time.Duration) (haapi.Answer, error)
	Write(ctx context.Context, req haapi.WriteRequest) (haapi.WriteResult, error)
}

// Agent is this node's agent, as the mover uses it. Every call carries the
// mover's caller in its context.
type Agent interface {
	SubmitMove(ctx context.Context, typ string, req models.GuestMoveRequest) (models.Task, error)
	CheckMove(ctx context.Context, req models.GuestMoveRequest) (models.MoveCheck, error)
	MoveRows(ctx context.Context) ([]models.GuestMoveRow, error)
	Task(ctx context.Context, id string) (models.TaskDetail, error)
	// Tasks is a page of the agent's tasks, the newest first.
	Tasks(ctx context.Context, opts models.TaskListOptions) (models.TaskList, error)
	// Guest reports whether the agent holds the guest, and its state (the
	// agent's own word: stateStopped, stateRunning, starting, stopping,
	// failed, unknown).
	Guest(ctx context.Context, kind, id string) (exists bool, state string, err error)
	// Start and Stop submit a guest's start, stop or (a VM's) force-stop.
	Start(ctx context.Context, kind, id string) (models.Task, error)
	Stop(ctx context.Context, kind, id string, force bool) (models.Task, error)
	// NextMode is the agent's mode of the next copy onto base.
	NextMode(ctx context.Context, kind, id string, base *models.ReplicaBase) (string, error)
}

// The states the mover names, the same words for a VM and a jail. A
// guest is stopped only in stateStopped: in every other state, stopping and
// one not known here included, it may still run and write (amendment 10).
const (
	stateStopped  = models.VMStopped
	stateRunning  = models.VMRunning
	stateStopping = models.VMStopping
)

// Relay is replication between nodes (replrelay.Service): the move's
// copies and what it asks the target.
type Relay interface {
	// RunMove is a copy of the move; last says that it is the last one,
	// which the agent refuses unless the guest is stopped.
	RunMove(ctx context.Context, kind, guestID, moveID string, last bool) (models.Task, error)
	// Running is the task ID of a copy of the guest going here, or "".
	Running(guestID string) string
	// TargetReplica asks node to for its replica of the guest.
	TargetReplica(ctx context.Context, to, guestID string) (models.TargetReplica, error)
	// ActivationCheck asks node to whether it could activate its replica
	// (D18); base may be empty.
	ActivationCheck(ctx context.Context, to, guestID, base string) (models.MoveCheck, error)
	// Peers is nil when the node can be used now, else the refusal; and
	// whether either node is in maintenance.
	Peers(self, to string) (maintenance bool, err error)
}

// Options are a Mover's dependencies.
type Options struct {
	HA    HA
	Agent Agent
	Relay Relay
	// Quorum reports whether this node's copy of the users has quorum.
	Quorum func() bool
	Logger *slog.Logger
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// RetryEvery is how often a failed step is tried again (D24: 30 s);
	// StallAfter how long a step may wait without progress (D26: 10 min);
	// PollWait is ha-read's long-poll wait. Tests set them shorter.
	RetryEvery, StallAfter, PollWait time.Duration
	// StartFor is how long Start repeats a move's first entry (amendment
	// 11: 10 s). Tests set it shorter.
	StartFor time.Duration
	// Poll is how often a task or the state is read again while waiting;
	// 250 ms when zero.
	Poll time.Duration
	// NewID makes a move ID; a random UUID when nil.
	NewID func() string
	// Resolve is a node by ID or name; self is this node.
	Resolve func(ref, self string) (string, error)
}

// Defaults of Options.
const (
	RetryEvery = 30 * time.Second
	StallAfter = 10 * time.Minute
	// PollWait is skep-cluster's longest ha-read wait: a longer one is
	// refused (400), so every long-poll read would fail.
	PollWait = haapi.MaxWait
	// StartFor is how long Start repeats a move's first entry, with pauses
	// of startPause at the most (amendment 11), as usercopy.RepeatFor.
	StartFor   = 10 * time.Second
	startPause = 500 * time.Millisecond
)

// Mover is the planned moves of one skep-api.
type Mover struct {
	o   Options
	log *slog.Logger

	mu sync.Mutex
	// run is the move this node runs as the old owner, nil when none.
	run *run
	// arriving are the guests this node is activating or starting as a
	// move's new owner, by guest ID.
	arriving map[string]*step
	// settling are the guests whose left-over row is being finished (D27).
	settling map[string]bool
	// problems name what health reports (D33), by guest ID.
	problems map[string]string
	// downs are the guests an aborted move left stopped (review fix F4).
	downs map[string]down
	// started says the loop has judged the moves under way at its start.
	started bool
	// seen is the highest index of a current ha-read answer of the cluster
	// seenCluster (read).
	seen        uint64
	seenCluster string

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	wake   chan struct{}
}

// step is what one side of a move is doing: GET …/move's step, message
// and since.
type step struct {
	name, message string
	since         time.Time
}

// New returns a mover; Follow runs its loop, Stop ends it.
func New(o Options) *Mover {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.RetryEvery <= 0 {
		o.RetryEvery = RetryEvery
	}
	if o.StallAfter <= 0 {
		o.StallAfter = StallAfter
	}
	if o.PollWait <= 0 || o.PollWait > haapi.MaxWait {
		o.PollWait = PollWait
	}
	if o.StartFor <= 0 {
		o.StartFor = StartFor
	}
	if o.Poll <= 0 {
		o.Poll = 250 * time.Millisecond
	}
	if o.NewID == nil {
		o.NewID = newUUID
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Mover{o: o, log: o.Logger, arriving: map[string]*step{}, settling: map[string]bool{}, problems: map[string]string{}, downs: map[string]down{},
		ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1)}
}

// Stop ends the loop and every step, and waits for them. A move stopped
// here is taken up again by the next start (D26, D27).
func (m *Mover) Stop() {
	m.cancel()
	m.wg.Wait()
}

func (m *Mover) quorum() bool { return m.o.Quorum == nil || m.o.Quorum() }

func (m *Mover) poke() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// go_ runs fn in a goroutine Stop waits for.
func (m *Mover) go_(fn func()) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return false
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		fn()
	}()
	return true
}

func (m *Mover) setProblem(id, text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if text == "" {
		delete(m.problems, id)
	} else {
		m.problems[id] = text
	}
}

// sleep waits d, or until ctx ends.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// errStopped is a step ended because skep-api stops.
var errStopped = errors.New("skep-api is stopping")
