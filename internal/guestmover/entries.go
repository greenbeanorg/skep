package guestmover

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// outcome is what an entry's write came to.
type outcome int

const (
	// applied: the entry applied now or before (a duplicate op ID).
	applied outcome = iota
	// refused: the state machine refused it; nothing was written.
	refused
	// unknown: no answer, or skep-cluster could not say (D25).
	unknown
)

// opID is a move entry's op ID: the same for every repeat of the entry, so
// that a repeat after an unknown outcome is a duplicate, never a second
// entry (D25).
func opID(moveID, what string) string { return "move:" + moveID + ":" + what }

// write writes one entry. A refusal returns the cluster's error.
func (m *Mover) write(ctx context.Context, typ, op, actor string, data any) (outcome, error) {
	b, err := json.Marshal(data)
	if err != nil {
		return refused, err
	}
	_, err = m.o.HA.Write(ctx, haapi.WriteRequest{Type: typ, OpID: op, Actor: actor, RequestID: httpkit.RequestID(ctx), Data: b})
	var e *haapi.Error
	switch {
	case err == nil:
		return applied, nil
	case errors.As(err, &e) && e.HTTPStatus >= 400 && e.HTTPStatus < 500:
		return refused, err
	default:
		return unknown, err
	}
}

// writeUntil writes an entry until it applies or is refused: while the
// outcome is unknown it repeats the same op ID and does nothing else
// (D25). It waits RetryEvery between repeats, saying so in st.
func (m *Mover) writeUntil(ctx context.Context, st func(string), typ, op, actor string, data any) (outcome, error) {
	for {
		out, err := m.write(ctx, typ, op, actor, data)
		if out != unknown {
			return out, err
		}
		if !m.quorum() {
			st("waiting for quorum: the cluster entry " + typ + " cannot be written now")
		} else {
			st("skep-cluster did not say whether " + typ + " was written; asking again")
		}
		m.log.Warn("move: an entry's outcome is unknown; it is written again with the same op ID", "type", typ, "op_id", op, "error", err)
		if err := sleep(ctx, min(m.o.RetryEvery, 5*time.Second)); err != nil {
			return unknown, err
		}
	}
}

// writeFirst writes a move's first entry, for StartFor at the most and only
// while this node believes in quorum (amendment 11). When it gives up, said
// is what is known: unknown unless every attempt was answered with a code
// that means that nothing was written. A leader may still hold the entry
// then: Follow aborts the move if it appears.
func (m *Mover) writeFirst(ctx context.Context, op, actor string, data haapi.MovingData) (out outcome, said string, err error) {
	ctx, cancel := context.WithTimeout(ctx, m.o.StartFor)
	defer cancel()
	said, err = auth.OutcomeNotWritten, errors.New("this node has no quorum")
	for m.quorum() {
		if out, err = m.write(ctx, clusterstate.TypeGuestMoving, op, actor, data); out != unknown {
			return out, "", err
		}
		if !nothingWritten(err) {
			said = auth.OutcomeUnknown
		}
		if !m.quorum() || sleep(ctx, min(m.o.RetryEvery, startPause)) != nil {
			break
		}
	}
	return unknown, said, err
}

// nothingWritten says whether an ha-write's answer proves that no entry is
// in any log. On the leader's own path and on the forwarded one:
//   - no_leader: this node joins, knows no leader, or could not send to it;
//   - not_leader: the leader's check before it builds the entry;
//   - not_committed: only raft.ErrNotLeader, given before an entry is
//     appended; a lost leadership is outcome_unknown.
//
// Not proven: unavailable, which also carries any other error of the
// leader's write (a stalled state machine's entry is in the log), an
// internal_error, outcome_unknown, and no answer. removed is a 409.
func nothingWritten(err error) bool {
	switch refusal(err) {
	case "no_leader", "not_leader", "not_committed":
		return true
	}
	return false
}

// read is every ha-read of the mover. An answer older than one the mover
// has already seen (two reads in flight at once can come back out of
// order) is marked not current, so that no step is taken from it: a
// state from before an entry the mover has seen applied could show a
// move that has not begun, or an owner that has changed. The indexes of
// another cluster (a wipe, a join, a restore) are other numbers: its first
// answer starts seen again (review fix F8).
func (m *Mover) read(ctx context.Context, after uint64, wait time.Duration) (haapi.Answer, error) {
	a, err := m.o.HA.Read(ctx, after, wait)
	if err != nil {
		return a, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if a.ClusterID != "" && a.ClusterID != m.seenCluster {
		m.seen, m.seenCluster = 0, a.ClusterID
	}
	if a.Index < m.seen {
		a.Current = false
	} else if a.Current {
		m.seen = a.Index
	}
	return a, nil
}

// current is one ha-read with no wait; only a current answer is used.
func (m *Mover) current(ctx context.Context) (haapi.Answer, bool) {
	a, err := m.read(ctx, 0, 0)
	if err != nil || !a.Current {
		return a, false
	}
	return a, true
}

// await waits until a current answer satisfies done, or ctx ends.
func (m *Mover) await(ctx context.Context, done func(haapi.Answer) bool) (haapi.Answer, error) {
	var after uint64
	for {
		a, err := m.read(ctx, after, m.o.PollWait)
		if err == nil && a.Current && done(a) {
			return a, nil
		}
		if err == nil && a.Index != after {
			after = a.Index
		} else if err := sleep(ctx, m.o.Poll); err != nil {
			return a, err
		}
		if ctx.Err() != nil {
			return a, ctx.Err()
		}
	}
}

// moveCaller is the mover's caller to its agent: skep:move, or the user
// who asked when there is one.
func moveCaller(ctx context.Context) context.Context {
	if c, ok := agentproto.CallerFrom(ctx); ok && c.ActorID != "" {
		return ctx
	}
	id := randomHex(12)
	ctx = httpkit.WithRequestIDValue(ctx, id)
	return agentproto.WithCaller(ctx, agentproto.Caller{ActorID: haapi.ActorMove, ActorName: haapi.ActorMove, RequestID: id})
}

// systemCtx is ctx's caller and request ID on the mover's own context, so
// that a step outlives the request that began it.
func (m *Mover) systemCtx(ctx context.Context) context.Context {
	c, ok := agentproto.CallerFrom(ctx)
	out := m.ctx
	if ok {
		out = agentproto.WithCaller(out, c)
	}
	return httpkit.WithRequestIDValue(out, httpkit.RequestID(ctx))
}

// userActor is the cluster actor of the user who asked, or skep:move.
func userActor(ctx context.Context) string {
	if c, ok := agentproto.CallerFrom(ctx); ok && c.ActorName != "" && c.ActorID != haapi.ActorMove {
		return "user:" + c.ActorName
	}
	return haapi.ActorMove
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

// waitTask waits until the agent's task ends; it is nil only when the
// task succeeded, else the task's error. stall bounds a task that does
// not start (D26); a running task is progress.
func (m *Mover) waitTask(ctx context.Context, id string) (models.TaskDetail, error) {
	pendingSince := m.o.Now()
	for {
		d, err := m.o.Agent.Task(ctx, id)
		switch {
		case err != nil && ctx.Err() != nil:
			return d, ctx.Err()
		case err != nil:
		case d.Status == models.TaskSucceeded:
			return d, nil
		case d.Status.Terminal():
			if d.Error != nil {
				return d, &models.Error{Code: d.Error.Code, Message: d.Error.Message, Details: d.Error.Details}
			}
			return d, fmt.Errorf("the task %s ended %s", d.Type, d.Status)
		case d.Status == models.TaskPending && m.o.Now().Sub(pendingSince) > m.o.StallAfter:
			return d, errStalled
		case d.Status != models.TaskPending:
			pendingSince = m.o.Now()
		}
		if err := sleep(ctx, m.o.Poll); err != nil {
			return d, err
		}
	}
}

// errStalled is a step that waited StallAfter without progress (D26).
var errStalled = errors.New("the step made no progress for ten minutes")

// result decodes a task's result.
func result(d models.TaskDetail, v any) error {
	b, err := json.Marshal(d.Result)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// refusal reads a cluster refusal's code.
func refusal(err error) string {
	var e *haapi.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

// noQuorum says whether err is a missing quorum: the mover waits, it does
// not abort (D26).
func noQuorum(err error) bool {
	var me *models.Error
	return errors.As(err, &me) && me.Code == "no_quorum"
}

// moved says whether a is a state in which the move moveID is over and the
// guest owned by owner.
func moved(a haapi.Answer, guestID, moveID, owner string) bool {
	g, ok := a.Find(guestID)
	return ok && g.Owner == owner && (g.Moving == nil || g.Moving.MoveID != moveID)
}

// movingData builds the data of a guest.moving entry.
func endedData(guestID, moveID, result, detail string) haapi.MovingData {
	return haapi.MovingData{GuestID: guestID, MoveID: moveID, Phase: clusterstate.MovePhaseEnded, Result: result, Detail: detail}
}
