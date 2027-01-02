// Package haapi is the messages and the client of skep-cluster's two
// socket operations for feature level 2 (ADR 0014 B17.3; step 9a-2b, D1 to
// D3): ha-read, the level-2 settings of the guests this node owns or is
// the replication target of, and ha-write, which writes guest.replication
// and guest.replica_ready and, since step 9a-3c, guest.backup_job. skep-api imports it without the rest of
// skep-cluster.
package haapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Paths of the two operations.
const (
	PathHARead  = "/cluster/v1/ha"
	PathHAWrite = "/cluster/v1/ha/write"
)

// MaxWait is ha-read's longest wait.
const MaxWait = 5 * time.Second

// ActorReplication is the actor of guest.replica_ready (D3): Skep's own,
// a name no username can have.
const ActorReplication = "skep:replication"

// ActorMove is the actor of a planned move's entries that Skep writes by
// itself (step 9b-1a, D7): guest.owner, guest.activated, guest.moving
// ended completed, and an abort that no user asked for.
const ActorMove = "skep:move"

// ActorHA is the actor of a guest.ha off that Skep writes by itself, to
// settle what an interrupted change left. It never writes on.
const ActorHA = "skep:ha"

// Guest is one guest of an ha-read answer.
type Guest struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Name  string `json:"name"`
	Owner string `json:"owner"`
	// Replication is the setting, nil when off.
	Replication *clusterstate.Replication `json:"replication"`
	// ReplicaReady is what each target last said of its replica.
	ReplicaReady []clusterstate.ReplicaReady `json:"replica_ready"`
	// BackupJob is the daily backup job, nil when off (step 9a-3c, D5).
	// A skep-api of an earlier build ignores it (the client decodes
	// leniently).
	BackupJob *clusterstate.BackupJob `json:"backup_job"`
	// Moving, Activation and LastMove are a planned move's (step 9b-1a,
	// D7): the move under way, the activation pending on the new owner,
	// and the last move. Nil when there is none.
	Moving     *clusterstate.Moving     `json:"moving"`
	Activation *clusterstate.Activation `json:"activation"`
	LastMove   *clusterstate.LastMove   `json:"last_move"`
	// HA is the guest's HA setting, nil when off (amendment 13).
	HA *clusterstate.HASetting `json:"ha"`
}

// HighlyAvailable reports whether HA is on for the guest.
func (g Guest) HighlyAvailable() bool { return g.HA != nil && g.HA.On }

// Busy reports whether the guest is moving or its activation is pending.
func (g Guest) Busy() bool { return g.Moving != nil || g.Activation != nil }

// Ready returns what target last said of its replica, and whether it said
// anything.
func (g Guest) Ready(target string) (clusterstate.ReplicaReady, bool) {
	for _, r := range g.ReplicaReady {
		if r.Target == target {
			return r, true
		}
	}
	return clusterstate.ReplicaReady{}, false
}

// Answer is ha-read's answer (D1). Guests is set only when Current.
type Answer struct {
	ClusterID    string `json:"cluster_id"`
	NodeID       string `json:"node_id"`
	FeatureLevel int    `json:"feature_level"`
	// Index changes whenever any guest's level-2 settings change.
	Index uint64 `json:"index"`
	// Applied is the last entry this node's copy holds, whether it changed
	// anything or not: a copy at or after a write's index has seen it.
	Applied uint64 `json:"applied"`
	// Epoch is 1 until a recover or a restore of the cluster raises it.
	Epoch uint64 `json:"epoch"`
	// Current is peers-read's rule: the accepted keys come from the state
	// machine and the machine is up to date.
	Current bool `json:"current"`
	// Confirmed is set when the node, besides, holds a lease and its state
	// holds at least everything that was committed when the round that
	// granted it started (ADR 0014 amendment 12): Current alone can be true
	// for the state of a node that is cut off, or that has just started
	// again. The agent acts on a confirmed answer only.
	Confirmed bool    `json:"confirmed"`
	Guests    []Guest `json:"guests"`
	Joining   bool    `json:"joining"`
	Removed   bool    `json:"removed"`
	Stalled   bool    `json:"stalled"`
}

// Find returns a guest of the answer by its ID.
func (a Answer) Find(id string) (Guest, bool) {
	for _, g := range a.Guests {
		if g.ID == id {
			return g, true
		}
	}
	return Guest{}, false
}

// ReplicationData is the data of a guest.replication write: the setting.
type ReplicationData struct {
	GuestID   string `json:"guest_id"`
	Target    string `json:"target"`
	IntervalS int64  `json:"interval_s"`
}

// ReadyData is the data of a guest.replica_ready write: the target is the
// writer's node, never the body's.
type ReadyData struct {
	GuestID        string   `json:"guest_id"`
	Ready          bool     `json:"ready"`
	Base           string   `json:"base"`
	MissingBridges []string `json:"missing_bridges"`
}

// BackupJobData is the data of a guest.backup_job write (step 9a-3c, D4):
// enabled with keep 1 to 365, or off with keep 0.
type BackupJobData struct {
	GuestID string `json:"guest_id"`
	Enabled bool   `json:"enabled"`
	Keep    int64  `json:"keep"`
}

// MovingData is the data of a guest.moving write (step 9b-1a, D1): the
// origin is the writer's node.
type MovingData struct {
	GuestID    string `json:"guest_id"`
	MoveID     string `json:"move_id"`
	Phase      string `json:"phase"`
	To         string `json:"to,omitempty"`
	WasRunning bool   `json:"was_running,omitempty"`
	Result     string `json:"result,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// OwnerData is the data of a guest.owner write (D2): from is the writer's
// node, never the body's.
type OwnerData struct {
	GuestID string `json:"guest_id"`
	To      string `json:"to"`
	Reason  string `json:"reason"`
	MoveID  string `json:"move_id"`
	Base    string `json:"base"`
}

// ActivatedData is the data of a guest.activated write (D3).
type ActivatedData struct {
	GuestID string `json:"guest_id"`
	MoveID  string `json:"move_id"`
}

// Unusable says why an answer proves nothing about who owns a guest, ""
// when it does (ADR 0014 amendment 12, D11): only a confirmed answer of
// this node counts. cluster is the cluster it must be of, "" for any.
func (a Answer) Unusable(node, cluster string) string {
	switch {
	case a.NodeID != node:
		return "the answer is of another node"
	case a.Removed:
		return "this node was removed from its cluster"
	case a.Joining:
		return "this node is joining a cluster"
	case a.Stalled:
		return "the node's cluster state machine is stopped"
	case !a.Confirmed || !a.Current:
		return "the node's state is not confirmed: it holds no lease, or has not caught up"
	case cluster != "" && a.ClusterID != cluster:
		return "the node is in another cluster than the one expected"
	}
	return ""
}

// HAData is the data of a guest.ha write.
type HAData struct {
	GuestID string `json:"guest_id"`
	On      bool   `json:"on"`
}

// IsWriteType reports whether ha-write takes entries of typ.
func IsWriteType(typ string) bool {
	switch typ {
	case clusterstate.TypeGuestReplication, clusterstate.TypeGuestReplicaReady, clusterstate.TypeGuestBackupJob,
		clusterstate.TypeGuestMoving, clusterstate.TypeGuestOwner, clusterstate.TypeGuestActivated,
		clusterstate.TypeGuestHA:
		return true
	}
	return false
}

// WriteRequest is ha-write's body (D2). It names no origin and no time.
type WriteRequest struct {
	Type      string          `json:"type"`
	OpID      string          `json:"op_id"`
	Actor     string          `json:"actor"`
	RequestID string          `json:"request_id,omitempty"`
	Data      json.RawMessage `json:"data"`
}

// Outcomes of a write, as guests-write's.
const (
	WriteApplied   = "applied"
	WriteDuplicate = "duplicate"
	WriteUnchanged = "unchanged"
)

// WriteResult is ha-write's answer: the applied entry's index and the
// outcome.
type WriteResult struct {
	Index     uint64 `json:"index"`
	ClusterID string `json:"cluster_id,omitempty"`
	Outcome   string `json:"outcome"`
}

// CodeLevel is the refusal code below feature level 2; LevelText is B7.1's
// text.
const (
	CodeLevel = "level"
	// CodeVoters is the leader's refusal of guest.ha on with fewer than
	// three voters. It is given before the entry is built, so it does not say
	// that an earlier attempt with the same operation ID will not apply.
	CodeVoters = "voters"
	LevelText  = "the cluster is at feature level 1; raise it to 2 first"
)

var (
	userActorRE = regexp.MustCompile(`^user:[a-z][a-z0-9._-]{0,31}$`)
	opIDRE      = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,96}$`)
)

// ValidActor is D3's rule: user:NAME for guest.replication and
// guest.backup_job (step 9a-3c, D4), skep:replication for
// guest.replica_ready, nothing else.
func ValidActor(typ, actor string) bool {
	switch typ {
	case clusterstate.TypeGuestReplication, clusterstate.TypeGuestBackupJob:
		return userActorRE.MatchString(actor)
	case clusterstate.TypeGuestReplicaReady:
		return actor == ActorReplication
	case clusterstate.TypeGuestMoving:
		return userActorRE.MatchString(actor) || actor == ActorMove
	case clusterstate.TypeGuestOwner, clusterstate.TypeGuestActivated:
		return actor == ActorMove
	case clusterstate.TypeGuestHA:
		return userActorRE.MatchString(actor) || actor == ActorHA
	}
	return false
}

// ValidMoveActor is D7's rule for guest.moving, which depends on the
// data: started is user:NAME; ended aborted is user:NAME or skep:move;
// ended completed is skep:move only. guest.ha on is user:NAME only: Skep
// never turns HA on by itself. Other types answer ValidActor's.
func ValidMoveActor(typ, actor string, data json.RawMessage) bool {
	if !ValidActor(typ, actor) {
		return false
	}
	if typ == clusterstate.TypeGuestHA {
		var d HAData
		return strict(data, &d) == nil && (!d.On || actor != ActorHA)
	}
	if typ != clusterstate.TypeGuestMoving {
		return true
	}
	var d MovingData
	if strict(data, &d) != nil {
		return false
	}
	switch {
	case d.Phase == clusterstate.MovePhaseStarted:
		return userActorRE.MatchString(actor)
	case d.Phase == clusterstate.MovePhaseEnded && d.Result == clusterstate.MoveCompleted:
		return actor == ActorMove
	}
	return true
}

// ValidOpID is the caller's part of an operation ID.
func ValidOpID(id string) bool { return opIDRE.MatchString(id) }

func strict(b []byte, v any) error {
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

// Entry builds the entry's data from a write's data and the writer's node:
// the target of guest.replica_ready is the writer's node.
func Entry(typ string, data json.RawMessage, node string) (any, error) {
	switch typ {
	case clusterstate.TypeGuestReplication:
		var d ReplicationData
		if err := strict(data, &d); err != nil {
			return nil, err
		}
		return clusterstate.GuestReplication{GuestID: d.GuestID, Target: d.Target, IntervalS: d.IntervalS}, nil
	case clusterstate.TypeGuestReplicaReady:
		var d ReadyData
		if err := strict(data, &d); err != nil {
			return nil, err
		}
		if d.MissingBridges == nil {
			d.MissingBridges = []string{}
		}
		return clusterstate.GuestReplicaReady{GuestID: d.GuestID, Target: node, Ready: d.Ready, Base: d.Base, MissingBridges: d.MissingBridges}, nil
	case clusterstate.TypeGuestBackupJob:
		var d BackupJobData
		if err := strict(data, &d); err != nil {
			return nil, err
		}
		return clusterstate.GuestBackupJob{GuestID: d.GuestID, Enabled: d.Enabled, Keep: d.Keep}, nil
	case clusterstate.TypeGuestMoving:
		var d MovingData
		if err := strict(data, &d); err != nil {
			return nil, err
		}
		return clusterstate.GuestMoving(d), nil
	case clusterstate.TypeGuestOwner:
		var d OwnerData
		if err := strict(data, &d); err != nil {
			return nil, err
		}
		return clusterstate.GuestOwner{GuestID: d.GuestID, From: node, To: d.To, Reason: d.Reason, MoveID: d.MoveID, Base: d.Base}, nil
	case clusterstate.TypeGuestActivated:
		var d ActivatedData
		if err := strict(data, &d); err != nil {
			return nil, err
		}
		return clusterstate.GuestActivated(d), nil
	case clusterstate.TypeGuestHA:
		var d HAData
		if err := strict(data, &d); err != nil {
			return nil, err
		}
		return clusterstate.GuestHA(d), nil
	}
	return nil, errors.New("not a level-2 guest entry type")
}

// Client calls the two operations on skep-cluster's socket.
type Client struct {
	http *http.Client
}

// NewClient returns a client of the socket at path.
func NewClient(socket string) *Client {
	return &Client{http: &http.Client{
		Timeout: 25 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
			},
			DisableKeepAlives: true,
		},
	}}
}

// Error is a refusal of skep-cluster.
type Error struct {
	HTTPStatus int
	Code       string
	Message    string
}

func (e *Error) Error() string {
	return fmt.Sprintf("skep-cluster answered %d %s: %s", e.HTTPStatus, e.Code, e.Message)
}

// ErrNoAnswer is a request that got no complete answer.
var ErrNoAnswer = errors.New("skep-cluster did not answer")

func (c *Client) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://skep-cluster"+path, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNoAnswer, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNoAnswer, err)
	}
	if resp.StatusCode != http.StatusOK {
		var e models.ErrorResponse
		_ = json.Unmarshal(b, &e)
		return &Error{HTTPStatus: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
	}
	return json.Unmarshal(b, out)
}

// Read asks ha-read, waiting up to wait for the index to differ from after.
func (c *Client) Read(ctx context.Context, after uint64, wait time.Duration) (Answer, error) {
	q := url.Values{"after": {strconv.FormatUint(after, 10)}, "wait": {strconv.Itoa(int(wait / time.Second))}}
	var a Answer
	err := c.do(ctx, http.MethodGet, PathHARead+"?"+q.Encode(), nil, &a)
	return a, err
}

// Write asks ha-write.
func (c *Client) Write(ctx context.Context, req WriteRequest) (WriteResult, error) {
	var res WriteResult
	err := c.do(ctx, http.MethodPost, PathHAWrite, req, &res)
	return res, err
}
