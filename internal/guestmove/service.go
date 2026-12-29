// Package guestmove is the agent's side of a planned move of a guest to its
// replication target (ADR 0014 B11, amendment 9; step 9b-1a): the intent
// rows of agent/0009, the gate that keeps a moving guest unchanged, the
// checks of a move on the old and the new owner, the four tasks
// guest.leave, guest.leave.cancel, guest.activate and guest.to_replica, and
// the start sweep that finishes what a crash left.
//
// The order is the same everywhere (D21): the row, then the disk, then one
// transaction that writes the guest's rows or the replica record and
// deletes the row. Nothing is decided from a ZFS property alone.
package guestmove

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Store is the move rows (database.MoveStore).
type Store interface {
	Get(ctx context.Context, guestID string) (database.MoveRow, bool, error)
	List(ctx context.Context) ([]database.MoveRow, error)
	Insert(ctx context.Context, r database.MoveRow) error
	Advance(ctx context.Context, guestID, moveID, from, to string, base *models.ReplicaBase, def, rows json.RawMessage) error
	Delete(ctx context.Context, guestID, moveID, state string) error
	Finish(ctx context.Context, guestID, moveID, state string, fn func(ctx context.Context, tx *sql.Tx) error) error
}

// Replicas is the replica records (database.ReplicaStore).
type Replicas interface {
	Replica(ctx context.Context, guestID string) (database.ReplicaRecord, bool, error)
	GuestExists(ctx context.Context, id string) (bool, error)
	MACHeld(ctx context.Context, mac string) error
}

// Rows writes and reads the guests' rows (a move's last transactions).
type Rows interface {
	InsertVM(ctx context.Context, tx *sql.Tx, vm models.VM) error
	InsertContainer(ctx context.Context, tx *sql.Tx, c models.Container) error
	DeleteGuest(ctx context.Context, tx *sql.Tx, kind, id string) error
	NameTaken(ctx context.Context, kind, name string) (bool, error)
	InterfacePrefixTaken(ctx context.Context, prefix string) (bool, error)
}

// Options configures the service.
type Options struct {
	Engine   *tasks.Engine
	Ops      hostops.Ops
	Store    Store
	Replicas Replicas
	Rows     Rows
	Guests   replication.Guests
	NodeID   string
	// Pool is replication.pool: a guest moves only within it (D12).
	Pool string
	// Bridges is network.bridges, for missing_bridges (D17).
	Bridges []string
	// Running says whether a guest runs (or is starting or stopping).
	Running func(ctx context.Context, kind, id string) (bool, error)
	// Busy refuses a guest with an unfinished backup, restore or set-aside
	// (D12 busy).
	Busy func(ctx context.Context, kind, id string) error
	// Firmware refuses a VM whose firmware this node lacks; Bhyve refuses
	// a VM when bhyve is not available here (D17).
	Firmware func(ctx context.Context, vm models.VM) error
	Bhyve    func(ctx context.Context) error
	// Cluster is the agent's own read of the cluster's state (amendment 12).
	Cluster Cluster
	Logger  *slog.Logger
	Now     func() time.Time
}

// Service is the agent's side of a move.
type Service struct {
	o   Options
	log *slog.Logger

	mu sync.Mutex
	// running is the guests with a move task running now: the sweep leaves
	// their rows to the task.
	running map[string]bool
	// problems names, by guest ID, why the sweep could not finish a row.
	problems map[string]string
	// waiting is the guests whose row waits only for the cluster's state.
	waiting map[string]bool

	lookEvery, lookFor time.Duration
}

// New returns the service. A check left out is an error (review fix F3).
func New(o Options) (*Service, error) {
	if o.Running == nil || o.Busy == nil || o.Firmware == nil || o.Bhyve == nil || o.Cluster == nil {
		return nil, errors.New("guestmove: Running, Busy, Firmware, Bhyve and Cluster are required")
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Service{o: o, log: o.Logger, running: map[string]bool{}, problems: map[string]string{}, waiting: map[string]bool{},
		lookEvery: lookEvery, lookFor: lookFor}, nil
}

// Timeouts of the four tasks.
const (
	leaveTimeout     = 2 * time.Minute
	activateTimeout  = 30 * time.Minute
	toReplicaTimeout = 30 * time.Minute
)

// Register registers the four task types (D11).
func (s *Service) Register() error {
	for _, d := range []tasks.Definition{
		{Type: models.TaskGuestLeave, Timeout: leaveTimeout, Validate: validRequest(false), Run: s.runLeave},
		{Type: models.TaskGuestLeaveCancel, Timeout: leaveTimeout, Validate: validRequest(false), Run: s.runCancel},
		{Type: models.TaskGuestActivate, Timeout: activateTimeout, Validate: validRequest(true), Run: s.runActivate},
		{Type: models.TaskGuestToReplica, Timeout: toReplicaTimeout, Validate: validRequest(true), Run: s.runToReplica},
	} {
		if err := s.o.Engine.Register(d); err != nil {
			return err
		}
	}
	return nil
}

// MaintenanceTypes are the move's tasks a node in maintenance accepts
// (D11): a cancel, an activation and a conversion finish what a move
// started; a leave starts one and is refused.
var MaintenanceTypes = []string{models.TaskGuestLeaveCancel, models.TaskGuestActivate, models.TaskGuestToReplica}

func validRequest(needBase bool) func(json.RawMessage) error {
	return func(p json.RawMessage) error {
		_, err := parseRequest(p, needBase)
		return err
	}
}

func parseRequest(p json.RawMessage, needBase bool) (models.GuestMoveRequest, error) {
	var r models.GuestMoveRequest
	if err := strictJSON(p, &r); err != nil {
		return r, models.Invalid("invalid move request: " + err.Error())
	}
	if r.Kind != hostops.OwnerVM && r.Kind != hostops.OwnerContainer {
		return r, models.Invalid("kind must be vm or container")
	}
	if !hostops.ValidID(r.GuestID) || !hostops.ValidID(r.MoveID) {
		return r, models.Invalid("invalid guest or move ID")
	}
	if needBase {
		if _, ok := hostops.ParseReplicationName(r.Base); !ok {
			return r, models.Invalid("base must name a replication snapshot")
		}
	} else if r.Base != "" {
		if _, ok := hostops.ParseReplicationName(r.Base); !ok {
			return r, models.Invalid("base must name a replication snapshot")
		}
	}
	if r.ClusterID != "" && !hostops.ValidID(r.ClusterID) {
		return r, models.Invalid("invalid cluster ID")
	}
	return r, nil
}

// resource is the guest's own task resource.
func resource(kind string) string {
	if kind == hostops.OwnerVM {
		return models.VMResource
	}
	return models.ContainerResource
}

// Submit submits one of the four tasks for who.
func (s *Service) Submit(ctx context.Context, who replication.Caller, typ string, req models.GuestMoveRequest) (tasks.Task, error) {
	payload, err := json.Marshal(req)
	if err != nil {
		return tasks.Task{}, err
	}
	if _, err := parseRequest(payload, typ == models.TaskGuestActivate || typ == models.TaskGuestToReplica); err != nil {
		return tasks.Task{}, err
	}
	t, _, err := s.o.Engine.Submit(ctx, tasks.Request{Type: typ, ResourceType: resource(req.Kind), ResourceID: req.GuestID,
		Payload: payload, Actor: who.Actor, PeerUID: who.PeerUID, RequestID: who.RequestID})
	return t, err
}

// Moving answers a guest's move row as its lists show it, or nil.
func (s *Service) Moving(ctx context.Context, guestID string) (*models.GuestMoving, error) {
	r, ok, err := s.o.Store.Get(ctx, guestID)
	if err != nil || !ok {
		return nil, err
	}
	return &models.GuestMoving{State: r.State, MoveID: r.MoveID}, nil
}

// HasRow reports whether a guest has a move row (the replica sweep, a
// receive and a discard leave such a guest alone, D20).
func (s *Service) HasRow(ctx context.Context, guestID string) (bool, error) {
	_, ok, err := s.o.Store.Get(ctx, guestID)
	return ok, err
}

// Rows lists every move row, with whether its task runs and the sweep's
// problem, for skep-api's health check and D27.
func (s *Service) Rows(ctx context.Context) ([]models.GuestMoveRow, error) {
	list, err := s.o.Store.List(ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []models.GuestMoveRow{}
	for _, r := range list {
		row := models.GuestMoveRow{GuestID: r.GuestID, Kind: r.Kind, State: r.State, MoveID: r.MoveID,
			ClusterID: r.ClusterID, WasRunning: r.WasRunning, Since: r.Since, Running: s.running[r.GuestID], Problem: s.problems[r.GuestID]}
		if r.Base != nil {
			row.Base = r.Base.Snapshot
		}
		out = append(out, row)
	}
	return out, nil
}

// hold marks a guest's move task running until the returned release.
func (s *Service) hold(id string) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[id] {
		return nil, false
	}
	s.running[id] = true
	return func() {
		s.mu.Lock()
		delete(s.running, id)
		s.mu.Unlock()
	}, true
}

func (s *Service) setProblem(id, p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.waiting, id)
	if p == "" {
		delete(s.problems, id)
	} else {
		s.problems[id] = p
	}
}

// result is a task's result, with what its finished audit entry keeps
// (D16: the media dropped, the original template and clone source).
type result struct{ models.GuestMoveResult }

// AuditDetails implements tasks.Audited.
func (r result) AuditDetails() map[string]any {
	d := map[string]any{"guest_id": r.GuestID, "kind": r.Kind, "move_id": r.MoveID, "changed": r.Changed}
	if len(r.MediaDropped) > 0 {
		d["media_dropped"] = r.MediaDropped
	}
	if r.TemplateID != "" {
		d["template_id"] = r.TemplateID
	}
	if r.ClonedFrom != "" {
		d["cloned_from"] = r.ClonedFrom
	}
	if r.StartDue {
		d["start_due"] = true
	}
	if r.QuotaNotSet {
		d["quota_not_set"] = true
	}
	if r.SnapshotsDiscarded > 0 {
		d["snapshots_discarded"] = r.SnapshotsDiscarded
	}
	return d
}

func strictJSON(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("more than one JSON value")
	}
	return nil
}
