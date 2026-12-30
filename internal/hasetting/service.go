// Package hasetting turns HA on and off for a guest, in the owner's
// skep-api (ADR 0014 A8, amendment 13). HA is in two places: the entry
// guest.ha in the cluster's state, and the agent's flag on the host, which
// holds the guest's start back while the node has no lease. The flag comes
// before the entry and goes after it, so that no guest has HA on in the
// state and no flag on its host. A sequence that is cut off anywhere is
// settled by a round: always towards off, or left on.
package hasetting

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// Agent is this node's agent: agentclient.Client.
type Agent interface {
	HAGuests(ctx context.Context) (models.AgentHA, error)
	SetHA(ctx context.Context, req models.HATask) (models.Task, error)
	Task(ctx context.Context, id string) (models.TaskDetail, error)
	SetAsides(ctx context.Context) (models.SetAsideList, error)
}

// HA is skep-cluster's ha-read and ha-write: haapi.Client.
type HA interface {
	Read(ctx context.Context, after uint64, wait time.Duration) (haapi.Answer, error)
	Write(ctx context.Context, req haapi.WriteRequest) (haapi.WriteResult, error)
}

// Relay is the replication service: the target's word, and the lock a
// guest's HA and replication settings share.
type Relay interface {
	TargetReplica(ctx context.Context, to, guestID string) (models.TargetReplica, error)
	LockGuest(ctx context.Context, guestID string) (func(), error)
	TryLockGuest(guestID string) (func(), bool)
}

// Options are a Service's dependencies.
type Options struct {
	Agent Agent
	HA    HA
	Relay Relay
	// Peers is this node's peer list and whether it is fresh.
	Peers  func() (peerapi.PeersAnswer, bool)
	Quorum func() bool
	Logger *slog.Logger
	// Times replaces the service's own when it is not nil.
	Times *Times
}

// Times are the limits of a change: how long an entry of unknown outcome is
// repeated, how long a request waits, a task, and this node's copy; the
// pause between two tries; and how long an entry may be on its way.
type Times struct{ RepeatFor, AnswerIn, TaskFor, ShowFor, Pause, LateFor time.Duration }

// Times of a change and of the settling round.
const (
	// RepeatFor bounds the repeats of an entry whose outcome is unknown.
	RepeatFor = 30 * time.Second
	// AnswerIn is the longest a request waits for its change, below the 50
	// s of a forwarded write. The change itself goes on.
	AnswerIn = 45 * time.Second
	// SettleEvery is the settling round's interval.
	SettleEvery = 30 * time.Second
	// taskFor bounds the wait for a guest.ha.set; the task asks the cluster
	// for 10 s at the most.
	taskFor = 20 * time.Second
	// showFor bounds the wait for this node's copy to show an entry.
	showFor = 20 * time.Second
	// lateFor is how long an entry may still reach the leader after its
	// sender has gone: the leader reads a request for raftnet.PeerTimeout
	// after the connection was accepted, and one whose sender has gone
	// before that is not sent.
	lateFor = 30 * time.Second
)

// Outcomes of PUT …/ha.
const (
	OutcomeApplied   = "applied"
	OutcomeUnchanged = "unchanged"
)

// Service changes and settles the HA setting of the guests of one node.
type Service struct {
	o   Options
	log *slog.Logger

	repeatFor, answerIn, taskFor, showFor, pause, lateFor time.Duration
	// quietAt is when no "on" of an earlier skep-api can come any more.
	quietAt time.Time

	mu sync.Mutex
	// late is quietAt for an "on" of this process whose outcome was
	// unknown, by guest.
	late map[string]time.Time
	// written is the index of the last entry written here, by guest: an
	// older answer says nothing about the guest.
	written map[string]writtenAt
	stopped bool
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

// writtenAt is an entry's place; the indexes of another cluster are other
// numbers.
type writtenAt struct {
	cluster string
	index   uint64
}

// older says whether an answer is from before this process's last entry of
// the guest.
func (s *Service) older(a haapi.Answer, guestID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	w := s.written[guestID]
	return a.ClusterID == w.cluster && a.Applied < w.index
}

// quiet is how long an "on" of the guest that nobody waits for may still
// come: until then neither an "off" nor the state says that HA stays off.
// Its operation ID does not help: a refused one is not remembered.
func (s *Service) quiet(guestID string) time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return max(time.Until(s.quietAt), time.Until(s.late[guestID]))
}

// New returns a service; Stop ends what it does.
func New(o Options) *Service {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	ctx, cancel := context.WithCancel(context.Background())
	t := Times{RepeatFor, AnswerIn, taskFor, showFor, 500 * time.Millisecond, lateFor}
	if o.Times != nil {
		t = *o.Times
	}
	return &Service{o: o, log: o.Logger, repeatFor: t.RepeatFor, answerIn: t.AnswerIn, taskFor: t.TaskFor, showFor: t.ShowFor,
		pause: t.Pause, lateFor: t.LateFor, quietAt: time.Now().Add(t.LateFor),
		late: map[string]time.Time{}, written: map[string]writtenAt{}, ctx: ctx, cancel: cancel}
}

// Stop ends the changes under way and waits for them.
func (s *Service) Stop() {
	s.mu.Lock()
	s.stopped = true
	s.mu.Unlock()
	s.cancel()
	s.wg.Wait()
}

func (s *Service) quorum() bool { return s.o.Quorum == nil || s.o.Quorum() }

func notWritten(msg string) error { return auth.NoQuorum(auth.OutcomeNotWritten, msg) }

// read is a fresh answer that is current and not older than this process's
// last entry of the guest, and the guest this node owns in it.
func (s *Service) read(ctx context.Context, kind, guestID string) (haapi.Answer, haapi.Guest, error) {
	a, err := s.o.HA.Read(ctx, 0, 0)
	if err != nil {
		return a, haapi.Guest{}, notWritten("skep-cluster did not answer: the HA setting cannot be read or written now")
	}
	if !a.Current || s.older(a, guestID) {
		return a, haapi.Guest{}, notWritten("this node's copy of the cluster state is not current: the HA setting cannot be read or written now")
	}
	g, ok := a.Find(guestID)
	if !ok || g.Kind != kind || g.Owner != a.NodeID {
		return a, g, models.HARefused(models.ReasonNotOwner, "this node does not own the guest in the cluster's guest inventory", nil)
	}
	return a, g, nil
}

// missing says what keeps an HA guest from being protected, by the state
// and the peer list.
func (s *Service) missing(g haapi.Guest) []models.HAUnprotected {
	list := []models.HAUnprotected{}
	add := func(reason, msg string) { list = append(list, models.HAUnprotected{Reason: reason, Message: msg}) }
	peers, _ := s.o.Peers()
	servers := 0
	for _, p := range peers.Peers {
		if p.State == "member" && p.RaftServer {
			servers++
		}
	}
	if servers < 3 {
		add(models.ReasonVoters, "HA needs three voting members; the cluster has fewer")
	}
	if g.Replication == nil {
		add(models.ReasonNoReplication, "HA needs the guest's replication to another node")
		return list
	}
	target := g.Replication.Target
	p, ok := peers.Find(target)
	name := p.Name
	if name == "" {
		name = target
	}
	if !ok || p.State != "member" {
		add(models.ReasonTargetMember, "the replication target "+name+" is not a member")
	}
	r, ok := g.Ready(target)
	if !ok || !r.Ready {
		add(models.ReasonReplicaState, "the replica on "+name+" is not ready")
	} else if len(r.MissingBridges) > 0 {
		add(models.ReasonBridges, name+" lacks bridges the guest uses")
	}
	return list
}

// Get is GET …/ha.
func (s *Service) Get(ctx context.Context, kind, guestID string) (models.HAView, error) {
	_, g, err := s.read(ctx, kind, guestID)
	if err != nil {
		return models.HAView{}, err
	}
	return s.view(ctx, g), nil
}

func (s *Service) view(ctx context.Context, g haapi.Guest) models.HAView {
	v := models.HAView{GuestID: g.ID, On: g.HighlyAvailable(), NotProtected: []models.HAUnprotected{}}
	h, err := s.o.Agent.HAGuests(ctx)
	if err != nil {
		v.HostError = body(err)
	} else if f := h.Flag(g.ID); f != nil {
		v.Host = &models.HAHostMark{State: f.State, Since: f.Since}
	}
	if v.On {
		v.NotProtected = s.missing(g)
		v.Protected = len(v.NotProtected) == 0
	}
	return v
}

func body(err error) *models.ErrorBody {
	var me *models.Error
	if errors.As(err, &me) {
		return &models.ErrorBody{Code: me.Code, Message: me.Message, Details: me.Details}
	}
	return &models.ErrorBody{Code: models.CodeAgentUnavailable, Message: err.Error()}
}

// Refuse refuses what is not possible while HA is on (D13), from this
// node's copy of the state. A state that cannot be read refuses nothing:
// the agent decides from its own flag.
func (s *Service) Refuse(ctx context.Context, guestID, what string) error {
	a, err := s.o.HA.Read(ctx, 0, 0)
	if err != nil || !a.Current {
		return nil
	}
	if g, ok := a.Find(guestID); ok && g.Owner == a.NodeID && g.HighlyAvailable() {
		return models.HAOn(guestID, what)
	}
	return nil
}

// Set is PUT …/ha. The change goes on when the request ends before it.
func (s *Service) Set(ctx context.Context, kind, guestID string, on bool) (models.HAView, error) {
	type answer struct {
		v   models.HAView
		err error
	}
	c, _ := agentproto.CallerFrom(ctx)
	wctx := httpkit.WithRequestIDValue(agentproto.WithCaller(s.ctx, c), httpkit.RequestID(ctx))
	done := make(chan answer, 1)
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return models.HAView{}, notWritten("skep-api is stopping")
	}
	s.wg.Add(1)
	s.mu.Unlock()
	t := time.NewTimer(s.answerIn)
	defer t.Stop()
	go func() {
		defer s.wg.Done()
		lctx, cancel := context.WithTimeout(wctx, s.answerIn/2)
		release, err := s.o.Relay.LockGuest(lctx, guestID)
		cancel()
		if err != nil {
			done <- answer{err: err}
			return
		}
		defer release()
		var v models.HAView
		if on {
			v, err = s.on(wctx, kind, guestID)
		} else {
			v, err = s.off(wctx, kind, guestID)
		}
		done <- answer{v, err}
	}()
	select {
	case r := <-done:
		return r.v, r.err
	case <-ctx.Done():
	case <-t.C:
	}
	return models.HAView{}, auth.NoQuorum(auth.OutcomeUnknown, "the change of HA is still under way: ask for the guest's HA in a minute")
}

// on turns HA on (D16): every condition, the agent's flag, the entry, and
// the wait until this node's copy shows it. The agent then makes its flag
// "on" by itself.
func (s *Service) on(ctx context.Context, kind, guestID string) (models.HAView, error) {
	a, g, err := s.read(ctx, kind, guestID)
	if err != nil {
		return models.HAView{}, err
	}
	switch {
	case a.FeatureLevel < 2:
		return models.HAView{}, models.HARefused(models.ReasonLevel, haapi.LevelText, nil)
	case g.HighlyAvailable():
		v := s.view(ctx, g)
		v.Outcome = OutcomeUnchanged
		return v, nil
	case g.Busy():
		return models.HAView{}, models.HARefused(models.ReasonMoving, "the guest is moving; change its HA after the move has ended", nil)
	}
	if m := s.missing(g); len(m) > 0 {
		return models.HAView{}, models.HARefused(m[0].Reason, m[0].Message, nil)
	}
	target := g.Replication.Target
	if err := s.hosts(ctx, target, guestID); err != nil {
		return models.HAView{}, err
	}
	op := newOpID()
	if err := s.task(ctx, models.HATask{Kind: kind, GuestID: guestID, Form: models.HAFormPending, OpID: op}); err != nil {
		return models.HAView{}, err
	}
	res, final, err := s.write(ctx, op, userActor(ctx), guestID, true)
	if err != nil {
		if final && s.quiet(guestID) <= 0 {
			// Refused: nothing comes any more, and the flag goes.
			if terr := s.task(ctx, models.HATask{Kind: kind, GuestID: guestID, Form: models.HAFormOff}); terr != nil {
				s.log.Warn("ha: refused, and the host's mark is still there; it is removed later", "guest_id", guestID, "error", terr)
			}
		}
		return models.HAView{}, err
	}
	if v, ok := s.shown(ctx, guestID, true); ok {
		v.Outcome = outcome(res)
		return v, nil
	}
	return models.HAView{GuestID: guestID, On: true, NotProtected: []models.HAUnprotected{}, Outcome: outcome(res),
		HostError: &models.ErrorBody{Code: models.CodeClusterStateUnknown, Message: "this node's copy of the cluster state does not show the change yet"}}, nil
}

// hosts checks what only the hosts know: no restore under way here, and
// that both agents accept HA without a watchdog.
func (s *Service) hosts(ctx context.Context, target, guestID string) error {
	l, err := s.o.Agent.SetAsides(ctx)
	if err != nil {
		return err
	}
	for _, c := range l.Unfinished {
		if c.GuestID == guestID {
			return models.HARefused(models.ReasonBusy, "a restore over the guest has not settled yet", nil)
		}
	}
	here, err := s.o.Agent.HAGuests(ctx)
	if err != nil {
		return err
	}
	const how = " does not accept HA without a watchdog: Skep has no watchdog yet, and ha.allow_without_watchdog in agent.json, which is unsafe outside a test, is not set"
	if !here.AllowWithoutWatchdog {
		return models.HARefused(models.ReasonNoWatchdog, "this node's agent"+how, nil)
	}
	tr, err := s.o.Relay.TargetReplica(ctx, target, guestID)
	if err != nil {
		return err
	}
	if !tr.HAAllowed {
		return models.HARefused(models.ReasonNoWatchdog, "the agent of the replication target"+how, map[string]any{"node": target})
	}
	return nil
}

// off turns HA off (D16): the entry, the wait until this node's copy shows
// it, and the end of the agent's flag. The setting counts as written when
// only the last step failed.
func (s *Service) off(ctx context.Context, kind, guestID string) (models.HAView, error) {
	a, g, err := s.read(ctx, kind, guestID)
	if err != nil {
		return models.HAView{}, err
	}
	if a.FeatureLevel < 2 {
		return models.HAView{}, models.HARefused(models.ReasonLevel, haapi.LevelText, nil)
	}
	marked := true
	if h, herr := s.o.Agent.HAGuests(ctx); herr == nil {
		marked = h.Flag(guestID) != nil
	}
	if !g.HighlyAvailable() && !marked {
		v := s.view(ctx, g)
		v.Outcome = OutcomeUnchanged
		return v, nil
	}
	if q := s.quiet(guestID); q > 0 {
		// An entry that turns it on may still come, whatever the state shows
		// now: it is waited for, and the off is written after it (D16).
		if err := s.sleepFor(ctx, q); err != nil {
			return models.HAView{}, notWritten("skep-api is stopping")
		}
		if _, g, err = s.read(ctx, kind, guestID); err != nil {
			return models.HAView{}, err
		}
	}
	if g.Busy() {
		return models.HAView{}, models.HARefused(models.ReasonMoving, "the guest is moving; change its HA after the move has ended", nil)
	}
	res, _, err := s.write(ctx, newOpID(), userActor(ctx), guestID, false)
	if err != nil {
		return models.HAView{}, err
	}
	s.shown(ctx, guestID, false)
	left := s.task(ctx, models.HATask{Kind: kind, GuestID: guestID, Form: models.HAFormOff})
	v := models.HAView{GuestID: guestID, NotProtected: []models.HAUnprotected{}}
	if _, g, rerr := s.read(ctx, kind, guestID); rerr == nil {
		v = s.view(ctx, g)
	}
	v.Outcome = outcome(res)
	if left != nil {
		v.MarkLeft = body(left)
		s.log.Warn("ha: turned off; the host's mark is still there and is removed later", "guest_id", guestID, "error", left)
	}
	return v, nil
}

func outcome(r haapi.WriteResult) string {
	if r.Outcome == "" {
		return OutcomeApplied
	}
	return r.Outcome
}

func newOpID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return "gha-" + hex.EncodeToString(b)
}

func userActor(ctx context.Context) string {
	c, _ := agentproto.CallerFrom(ctx)
	return "user:" + c.ActorName
}

// write writes guest.ha, repeating the same operation ID while its outcome
// is unknown, RepeatFor at the most. final says that the entry was refused
// and will not come. After an attempt of unknown outcome no refusal says
// that: it may have been given before an entry was made (too few voters,
// the level, a leader of an older build), or the first attempt may reach the
// leader after the refused one (D5).
func (s *Service) write(ctx context.Context, op, actor, guestID string, on bool) (res haapi.WriteResult, final bool, err error) {
	data, err := json.Marshal(haapi.HAData{GuestID: guestID, On: on})
	if err != nil {
		return res, false, err
	}
	req := haapi.WriteRequest{Type: clusterstate.TypeGuestHA, OpID: op, Actor: actor, RequestID: httpkit.RequestID(ctx), Data: data}
	until, unknown := time.Now().Add(s.repeatFor), false
	defer func() {
		if on && unknown && err != nil {
			s.mu.Lock()
			s.late[guestID] = time.Now().Add(s.lateFor)
			s.mu.Unlock()
		}
	}()
	for {
		res, err = s.o.HA.Write(ctx, req)
		if err == nil {
			s.mu.Lock()
			s.written[guestID] = writtenAt{res.ClusterID, res.Index}
			s.mu.Unlock()
			return res, false, nil
		}
		var e *haapi.Error
		if errors.As(err, &e) && e.HTTPStatus < 500 {
			if unknown {
				return res, false, outcomeUnknown(e.Message)
			}
			msg := e.Message
			if e.Code == haapi.CodeLevel {
				msg = haapi.LevelText
			}
			return res, true, models.HARefused(e.Code, msg, nil)
		}
		if !errors.As(err, &e) || !nothingWritten(e.Code) {
			unknown = true
		}
		if ctx.Err() != nil || time.Now().Add(s.pause).After(until) || s.sleep(ctx) != nil {
			break
		}
	}
	if unknown {
		return res, false, outcomeUnknown(err.Error())
	}
	return res, false, notWritten("the HA setting was not written: " + err.Error())
}

func outcomeUnknown(why string) error {
	return auth.NoQuorum(auth.OutcomeUnknown, "the cluster did not say whether the HA setting was written: "+why)
}

// nothingWritten is the mover's rule for ha-write's answers: these codes
// are given before an entry is appended to any log.
func nothingWritten(code string) bool {
	return code == "no_leader" || code == "not_leader" || code == "not_committed"
}

func (s *Service) sleep(ctx context.Context) error { return s.sleepFor(ctx, s.pause) }

func (s *Service) sleepFor(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// shown waits until this node's copy shows the setting.
func (s *Service) shown(ctx context.Context, guestID string, on bool) (models.HAView, bool) {
	ctx, cancel := context.WithTimeout(ctx, s.showFor)
	defer cancel()
	var after uint64
	for {
		a, err := s.o.HA.Read(ctx, after, haapi.MaxWait)
		behind := err == nil && s.older(a, guestID)
		if err == nil && !behind {
			if g, ok := a.Find(guestID); ok && g.HighlyAvailable() == on {
				return s.view(ctx, g), true
			}
		}
		if err == nil && !behind && a.Index != after {
			after = a.Index
		} else if s.sleep(ctx) != nil {
			return models.HAView{}, false
		}
		if ctx.Err() != nil {
			return models.HAView{}, false
		}
	}
}

// task runs one guest.ha.set to its end.
func (s *Service) task(ctx context.Context, req models.HATask) error {
	ctx, cancel := context.WithTimeout(ctx, s.taskFor)
	defer cancel()
	t, err := s.o.Agent.SetHA(ctx, req)
	if err != nil {
		return err
	}
	for {
		d, err := s.o.Agent.Task(ctx, t.ID)
		switch {
		case err != nil || !d.Status.Terminal():
		case d.Status == models.TaskSucceeded:
			return nil
		case d.Error != nil:
			return &models.Error{Code: d.Error.Code, Message: d.Error.Message, Details: d.Error.Details}
		default:
			return &models.Error{Code: models.CodeAgentUnavailable, Message: "the agent's task ended " + string(d.Status)}
		}
		if s.sleep(ctx) != nil {
			return &models.Error{Code: models.CodeAgentUnavailable, Message: "the agent did not finish the change of the host's HA mark in time"}
		}
	}
}
