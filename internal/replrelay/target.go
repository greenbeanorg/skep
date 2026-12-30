package replrelay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/httpkit"
	"github.com/greenbeanorg/skep/pkg/models"
)

// D7's refusal reasons of a node route.
const (
	ReasonNotCurrent = "not_current"
	ReasonNotOwner   = "not_owner"
	ReasonNotTarget  = "not_target"
)

// Authorize is D7: may origin use a node route for guestID? It reads
// ha-read once, with no wait. The answer must be current; the guest must
// be in it (a guest neither owned by this node nor replicated to it is not
// listed), owned by origin, and replicated to this node. It returns "" or
// the refusal's reason, with its text.
func (s *Service) Authorize(ctx context.Context, origin, guestID string) (string, string) {
	a, err := s.read(ctx)
	if err != nil || !a.Current {
		return ReasonNotCurrent, "this node's copy of the cluster state is not current"
	}
	g, ok := a.Find(guestID)
	switch {
	case ok && g.Owner != origin:
		return ReasonNotOwner, "the asking node does not own the guest"
	case !ok || g.Replication == nil || g.Replication.Target != a.NodeID:
		return ReasonNotTarget, "this node is not the guest's replication target"
	}
	return "", ""
}

// StateNone is TargetReplica's state when the agent holds no replica.
const StateNone = "none"

// replicationCaller is the target's caller to its agent (D9, D12): actor
// skep:replication, the origin and its node envelope when a node asked.
func replicationCaller(ctx context.Context, origin, envelope string) context.Context {
	return agentproto.WithCaller(ctx, agentproto.Caller{ActorID: haapi.ActorReplication, ActorName: haapi.ActorReplication,
		RequestID: httpkit.RequestID(ctx), OriginNode: origin, Envelope: envelope})
}

// Replica reads the replica of a guest from this node's agent.
func (s *Service) Replica(ctx context.Context, origin, envelope, guestID string) (models.TargetReplica, error) {
	r, err := s.o.Agent.Replica(replicationCaller(ctx, origin, envelope), guestID)
	if errors.Is(err, models.ErrNotFound) {
		return models.TargetReplica{GuestID: guestID, State: StateNone, MissingBridges: []string{}}, nil
	}
	if err != nil {
		return models.TargetReplica{}, err
	}
	out := models.TargetReplica{GuestID: guestID, State: r.State, Base: r.Base, ReceivedAt: r.ReceivedAt, Bytes: r.Bytes,
		MissingBridges: nonNil(r.MissingBridges)}
	// Not known counts as not allowed.
	if a, err := s.o.Agent.HAGuests(replicationCaller(ctx, origin, envelope)); err == nil {
		out.HAAllowed = a.AllowWithoutWatchdog
	}
	return out, nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// streamMessage is what the target reads of the first message.
type streamMessage struct {
	Type    string `json:"type"`
	GuestID string `json:"guest_id"`
}

// refusedMessage is the stream protocol's refusal, written before the
// agent is asked.
func refusedMessage(reason, text string) []byte {
	b, _ := json.Marshal(map[string]string{"type": "refused", "reason": reason, "text": text})
	return b
}

// ServeReceive serves GET /node/v1/replicas/{guest_id}/receive (D9, D10):
// the node receiver's checks, D7 and the quorum gate have passed. Over the
// replication stream limits the answer is busy. The header is read first
// and refused unless it names the path's guest; then this node's agent is
// asked to receive as skep:replication with the envelope's origin, and the
// stream relayed until it ends or a check fails.
func (s *Service) ServeReceive(w http.ResponseWriter, r *http.Request, origin, pin, envelope, guestID string) {
	st, ok := s.o.Nodes.ReplicationStreams().Accept(origin)
	if !ok {
		httpkit.WriteErrorDetails(w, r, http.StatusConflict, models.CodeReplicationRefused,
			"this node holds the most replication streams it takes", map[string]any{"reason": models.ReasonBusy})
		return
	}
	defer st.Done()
	liftDeadlines(w)
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		s.log.Warn("replication: another node's WebSocket handshake failed", "guest_id", guestID, "origin", origin, "error", err)
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(MaxText)
	ctx := r.Context()
	hctx, cancel := context.WithTimeout(ctx, time.Minute)
	typ, first, err := conn.Read(hctx)
	cancel()
	if err != nil {
		return
	}
	var m streamMessage
	if typ != websocket.MessageText || json.Unmarshal(first, &m) != nil || m.Type != "header" || m.GuestID != guestID {
		wctx, wcancel := context.WithTimeout(ctx, WriteTimeout)
		_ = conn.Write(wctx, websocket.MessageText, refusedMessage(models.ReasonInvalid,
			"the first message must be the header of the path's guest's stream"))
		wcancel()
		_ = conn.Close(websocket.StatusPolicyViolation, "header refused")
		return
	}
	agent, err := s.o.Agent.DialReceive(replicationCaller(ctx, origin, envelope), guestID)
	if err != nil {
		wctx, wcancel := context.WithTimeout(ctx, WriteTimeout)
		_ = conn.Write(wctx, websocket.MessageText, refusedMessage(models.ReasonInvalid, "this node's agent did not take the stream: "+err.Error()))
		wcancel()
		_ = conn.Close(websocket.StatusNormalClosure, "")
		return
	}
	defer agent.CloseNow()
	wctx, wcancel := context.WithTimeout(ctx, WriteTimeout)
	err = agent.Write(wctx, websocket.MessageText, first)
	wcancel()
	if err != nil {
		return
	}
	end := (&Relay{Agent: agent, Node: conn, Every: s.o.Every, Cut: st.Ended(),
		Check: func(ctx context.Context) error {
			if !s.o.Nodes.PeerHasKey(origin, pin) {
				return errors.New("the origin is no longer a usable peer with this key")
			}
			if !s.quorum() {
				return errors.New("this node has no quorum")
			}
			if reason, text := s.Authorize(ctx, origin, guestID); reason != "" {
				return fmt.Errorf("%s: %s", reason, text)
			}
			return nil
		}}).Run(context.WithoutCancel(ctx))
	s.log.Info("replication: a received stream ended", "guest_id", guestID, "origin", origin, "ended", end.String())
}

// liftDeadlines: the server's per-request deadlines do not apply to a
// stream.
func liftDeadlines(w http.ResponseWriter) {
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})
}
