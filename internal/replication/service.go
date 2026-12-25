// Package replication is replication's agent half (ADR 0014 B7, amendment
// 2; step 9a-2a): the guest.replicate task on the guest's owner, which
// takes a replication snapshot and sends it over a stream; the receiver,
// which keeps the copy as a replica under <pool>/<root>/replica; the
// replica records; and guest.replica.discard. Nothing here talks to
// another node: the two streams are joined by their caller.
package replication

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/audit"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Resource types of the two tasks. guest.replicate has its own resource,
// so that a start or a stop of the guest is never held up by it (D10).
const (
	ResourceReplication = "replication"
	ResourceReplica     = "replica"
	// ResourceReplicationClear is guest.replication.clear's resource: it
	// must start while guest.replicate holds ResourceReplication, to end it.
	ResourceReplicationClear = "replication.clear"
)

// Limits (D10, D12).
const (
	MaxSends    = 2
	MaxReceives = 4
	// AttachTimeout bounds the wait for the stream (D7).
	AttachTimeout = 60 * time.Second
	// endTimeout bounds the wait for a cancelled replication to end.
	endTimeout = 2 * time.Minute
	// cleanupTimeout bounds clean-up after a failure or a cancel.
	cleanupTimeout = 2 * time.Minute
)

// Store is the replica records (database.ReplicaStore).
type Store interface {
	Replica(ctx context.Context, guestID string) (database.ReplicaRecord, bool, error)
	Replicas(ctx context.Context) ([]database.ReplicaRecord, error)
	PutReplica(ctx context.Context, r database.ReplicaRecord) error
	DeleteReplica(ctx context.Context, guestID string) error
	GuestExists(ctx context.Context, id string) (bool, error)
	MACHeld(ctx context.Context, mac string) error
}

// Guests reads the owner's guest rows.
type Guests interface {
	VM(ctx context.Context, id string) (models.VM, error)
	Container(ctx context.Context, id string) (models.Container, error)
}

// Options configures the service.
type Options struct {
	Engine *tasks.Engine
	Ops    hostops.Ops
	Store  Store
	Guests Guests
	Audit  audit.Writer
	NodeID string
	// Pool is replication.pool; empty refuses every receive.
	Pool string
	// Bridges is network.bridges, for missing_bridges.
	Bridges []string
	// History is the task store's read of a guest's guest.replicate tasks,
	// for the status read (step 9a-2c, D1); nil answers no runs.
	History History
	// Moves is the move rows (guestmove.Service, ADR 0014 amendment 9);
	// nil when the agent has none.
	Moves  MoveRows
	Logger *slog.Logger
}

// MoveRows is what replication asks of a move (D15, D20): whether a guest
// has a move row, the base of a move's copy, and whether the guest is
// stopped, as its last copy needs it (amendment 10).
type MoveRows interface {
	HasRow(ctx context.Context, guestID string) (bool, error)
	SetBase(ctx context.Context, guestID, moveID string, base models.ReplicaBase) error
	CheckStopped(ctx context.Context, kind, guestID string) error
}

// SetMoves sets the move rows after New (the move service is made from
// the same engine, after this one).
func (s *Service) SetMoves(m MoveRows) { s.opts.Moves = m }

// moving reports whether the guest has a move row: the replica sweep, a
// receive and a discard leave such a guest alone (D20).
func (s *Service) moving(ctx context.Context, guestID string) (bool, error) {
	if s.opts.Moves == nil {
		return false, nil
	}
	return s.opts.Moves.HasRow(ctx, guestID)
}

// Service is replication on one agent.
type Service struct {
	opts Options
	log  *slog.Logger

	mu sync.Mutex
	// sends are the running guest.replicate tasks by guest ID.
	sends map[string]*sendSession
	// slots are the submitted guest.replicate tasks by guest ID, until
	// they finish: at most MaxSends.
	slots map[string]string
	// receives are the open receives (and discards) by guest ID.
	receives map[string]*receiveSession
	// exclusive counts the delete, rollback and disk removal of a guest
	// in progress: no replication of it starts meanwhile.
	exclusive map[string]int
}

// New returns the service.
func New(opts Options) *Service {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	return &Service{opts: opts, log: opts.Logger, sends: map[string]*sendSession{}, slots: map[string]string{},
		receives: map[string]*receiveSession{}, exclusive: map[string]int{}}
}

// Definitions are the two task types.
func (s *Service) Definitions() []tasks.Definition {
	return []tasks.Definition{
		{Type: models.TaskGuestReplicate, Cancellable: true, Timeout: 24 * time.Hour,
			Validate: validateReplicate, Run: s.runReplicate},
		{Type: models.TaskGuestReplicaDiscard, Timeout: 30 * time.Minute, Run: s.runDiscard},
		{Type: models.TaskGuestReplicationClear, Timeout: 30 * time.Minute, Validate: validateClear, Run: s.runClear},
	}
}

func validateReplicate(raw json.RawMessage) error {
	var p models.ReplicateRequest
	if err := json.Unmarshal(raw, &p); err != nil {
		return err
	}
	return checkRequest(p)
}

func checkRequest(p models.ReplicateRequest) error {
	if p.Kind != hostops.OwnerVM && p.Kind != hostops.OwnerContainer {
		return errors.New("kind must be vm or container")
	}
	if !hostops.ValidID(p.GuestID) {
		return errors.New("invalid guest ID")
	}
	if p.Base != nil {
		if _, ok := hostops.ParseReplicationName(p.Base.Snapshot); !ok || len(p.Base.GUIDs) == 0 {
			return errors.New("invalid base")
		}
	}
	return nil
}

// Caller is who asked, for the task and the audit log.
type Caller struct {
	Actor     models.TaskActor
	PeerUID   uint32
	RequestID string
	// OriginNode and Envelope are the node and the node envelope skep-api
	// received a stream with (step 9a-2b, D9); empty when root calls.
	OriginNode string
	Envelope   string
}

// Replicate submits guest.replicate; a third one while two are unfinished
// is refused at once with busy (D10).
func (s *Service) Replicate(ctx context.Context, who Caller, req models.ReplicateRequest) (tasks.Task, error) {
	if err := checkRequest(req); err != nil {
		return tasks.Task{}, models.Invalid(err.Error())
	}
	payload, err := json.Marshal(req)
	if err != nil {
		return tasks.Task{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, taskID := range s.slots {
		if t, err := s.opts.Engine.Get(ctx, taskID); err == nil && t.Status.Terminal() {
			delete(s.slots, id)
		}
	}
	treq := tasks.Request{Type: models.TaskGuestReplicate,
		ResourceType: ResourceReplication, ResourceID: req.GuestID, Payload: payload,
		Actor: who.Actor, PeerUID: who.PeerUID, RequestID: who.RequestID}
	if _, ok := s.slots[req.GuestID]; !ok && len(s.slots) >= MaxSends {
		me := models.ReplicationRefused(models.ReasonBusy,
			fmt.Sprintf("this node already runs %d replications; try again when one has finished", MaxSends), nil)
		treq.Payload = nil
		s.opts.Engine.Refuse(ctx, treq, audit.Denied, me)
		return tasks.Task{}, me
	}
	t, _, err := s.opts.Engine.Submit(ctx, treq)
	if err == nil {
		s.slots[req.GuestID] = t.ID
	}
	return t, err
}

// Discard submits guest.replica.discard.
func (s *Service) Discard(ctx context.Context, who Caller, guestID string) (tasks.Task, error) {
	if !hostops.ValidID(guestID) {
		return tasks.Task{}, models.Invalid("invalid guest ID")
	}
	t, _, err := s.opts.Engine.Submit(ctx, tasks.Request{Type: models.TaskGuestReplicaDiscard,
		ResourceType: ResourceReplica, ResourceID: guestID, Payload: json.RawMessage(`{}`),
		Actor: who.Actor, PeerUID: who.PeerUID, RequestID: who.RequestID})
	return t, err
}

// EndReplication ends a running replication of the guest as a cancel and
// keeps any other from starting until release is called: a delete, a
// rollback or a disk removal calls it first (D10). Starting, stopping and
// the console never do.
func (s *Service) EndReplication(ctx context.Context, guestID string, actor models.TaskActor) (release func(), err error) {
	s.mu.Lock()
	s.exclusive[guestID]++
	sess := s.sends[guestID]
	s.mu.Unlock()
	release = func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.exclusive[guestID]--; s.exclusive[guestID] <= 0 {
			delete(s.exclusive, guestID)
		}
	}
	if sess == nil {
		return release, nil
	}
	s.log.Info("ending a replication first", "guest_id", guestID, "task_id", sess.taskID)
	if _, err := s.opts.Engine.Cancel(ctx, sess.taskID, tasks.CancelRequest{Actor: actor}); err != nil &&
		!errors.Is(err, models.ErrNotFound) {
		var me *models.Error
		if !errors.As(err, &me) || me.Code != models.CodeNotCancellable {
			release()
			return nil, err
		}
	}
	select {
	case <-sess.finished:
		return release, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	case <-time.After(endTimeout):
		release()
		return nil, errors.New("replication: the running replication did not end")
	}
}

// Replicas lists the records with missing_bridges.
func (s *Service) Replicas(ctx context.Context) (models.ReplicaList, error) {
	recs, err := s.opts.Store.Replicas(ctx)
	if err != nil {
		return models.ReplicaList{}, err
	}
	out := models.ReplicaList{Items: []models.Replica{}}
	for _, r := range recs {
		out.Items = append(out.Items, s.view(r))
	}
	return out, nil
}

// Replica returns one record.
func (s *Service) Replica(ctx context.Context, guestID string) (models.Replica, error) {
	if !hostops.ValidID(guestID) {
		return models.Replica{}, models.Invalid("invalid guest ID")
	}
	r, ok, err := s.opts.Store.Replica(ctx, guestID)
	switch {
	case err != nil:
		return models.Replica{}, err
	case !ok:
		// D28 (amendment 9): no record while this agent holds the guest or
		// a move row: the old owner of a move has not yet converted its
		// copy. The new owner waits; it never sends a full copy for it.
		held, herr := s.opts.Store.GuestExists(ctx, guestID)
		if herr != nil {
			return models.Replica{}, herr
		}
		moving, merr := s.moving(ctx, guestID)
		if merr != nil {
			return models.Replica{}, merr
		}
		if held || moving {
			return models.Replica{GuestID: guestID, State: models.ReplicaConverting, MACAddresses: []string{}, MissingBridges: []string{}}, nil
		}
		return models.Replica{}, fmt.Errorf("replica %s: %w", guestID, models.ErrNotFound)
	}
	return s.view(r), nil
}

func (s *Service) view(r database.ReplicaRecord) models.Replica {
	v := models.Replica{GuestID: r.GuestID, Kind: r.Kind, State: r.State, Base: r.Base, Definition: r.Definition,
		MACAddresses: r.MACs, OriginNode: r.OriginNode, Bytes: r.Bytes, MissingBridges: []string{}}
	if v.MACAddresses == nil {
		v.MACAddresses = []string{}
	}
	if r.Pending != nil {
		v.Next = &r.Pending.Base
	}
	if !r.ReceivedAt.IsZero() {
		t := r.ReceivedAt
		v.ReceivedAt = &t
	}
	if d, err := parseDefinition(r.Definition); err == nil {
		for _, b := range d.Bridges {
			if !slices.Contains(s.opts.Bridges, b) {
				v.MissingBridges = append(v.MissingBridges, b)
			}
		}
	}
	return v
}

func failure(err error) error {
	var me *models.Error
	if errors.As(err, &me) {
		return &tasks.Failure{Code: me.Code, Message: me.Message, Details: me.Details}
	}
	return err
}

func refused(reason, msg string) *tasks.Failure {
	return &tasks.Failure{Code: models.CodeReplicationRefused, Message: msg, Details: map[string]any{"reason": reason}}
}

func failed(reason, msg string, guestID string) *tasks.Failure {
	return &tasks.Failure{Code: models.CodeReplicationFailed, Message: msg,
		Details: map[string]any{"reason": reason, "guest_id": guestID}}
}
