package replrelay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/pkg/models"
)

const envelope = "v1.payload.signature"

// targetRig is star, the target of guestA owned by langrishe, serving the
// receive route; agentGot gets each message star's agent receives.
func targetRig(t *testing.T) (*rig, string, chan []byte) {
	r := newRig(t, star, lang, star)
	agentGot := make(chan []byte, 16)
	agentURL := wsServer(t, func(c *websocket.Conn) {
		defer c.CloseNow()
		for {
			_, data, err := c.Read(context.Background())
			if err != nil {
				return
			}
			agentGot <- data
		}
	})
	r.agent.dial = func(ctx context.Context) (*websocket.Conn, error) { return dial(context.WithoutCancel(ctx), agentURL) }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.svc.ServeReceive(w, req, lang, "pin-langrishe", envelope, guestA)
	}))
	t.Cleanup(srv.Close)
	return r, "ws" + strings.TrimPrefix(srv.URL, "http"), agentGot
}

func header(guest string) []byte {
	b, _ := json.Marshal(map[string]any{"type": "header", "guest_id": guest, "origin_node": smith})
	return b
}

// V5 (step 9a-2b): a header naming another guest is refused before the
// agent is asked; the right header reaches the agent, asked as
// skep:replication with the envelope's origin and the envelope.
func TestReceiveHeaderCheck(t *testing.T) {
	r, url, agentGot := targetRig(t)
	ctx := context.Background()
	c, err := dial(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.Write(ctx, websocket.MessageText, header("bbbbbbbb-1111-4222-8333-444444444444"))
	_, data, err := c.Read(ctx)
	if err != nil || !strings.Contains(string(data), `"type":"refused"`) {
		t.Fatalf("a header of another guest: %s %v", data, err)
	}
	c.CloseNow()
	if calls := r.agent.take(); len(calls) != 0 {
		t.Fatalf("the agent was asked: %v", calls)
	}
	c, err = dial(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	_ = c.Write(ctx, websocket.MessageText, header(guestA))
	select {
	case got := <-agentGot:
		if string(got) != string(header(guestA)) {
			t.Fatalf("the agent got %s", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the header did not reach the agent")
	}
	r.agent.mu.Lock()
	caller := r.agent.callers[len(r.agent.callers)-1]
	r.agent.mu.Unlock()
	if caller.OriginNode != lang || caller.Envelope != envelope || caller.ActorID != haapi.ActorReplication {
		t.Fatalf("the agent's caller: %+v", caller)
	}
	// A message each way is copied unchanged.
	_ = c.Write(ctx, websocket.MessageBinary, []byte("chunk"))
	if got := <-agentGot; string(got) != "chunk" {
		t.Fatalf("the agent got %q", got)
	}
}

// V3 (step 9a-2b): the three refusals of D7 end an open stream at the next
// check, and so do a lost key and lost quorum.
func TestReceiveEndsAtCheck(t *testing.T) {
	for _, c := range []struct {
		name string
		set  func(r *rig)
		want string
	}{
		{"not_owner", func(r *rig) { r.ha.set(func(a *haapi.Answer) { a.Guests[0].Owner = smith }) }, ReasonNotOwner},
		{"not_target", func(r *rig) {
			r.ha.set(func(a *haapi.Answer) {
				a.Guests[0].Replication = &clusterstate.Replication{Target: smith, IntervalS: 900}
			})
		}, ReasonNotTarget},
		{"not_current", func(r *rig) { r.ha.set(func(a *haapi.Answer) { a.Current, a.Guests = false, nil }) }, ReasonNotCurrent},
		{"key", func(r *rig) { r.nodes.mu.Lock(); r.nodes.noKey = true; r.nodes.mu.Unlock() }, "usable peer"},
		{"quorum", func(r *rig) { r.setQuorum(false) }, "quorum"},
	} {
		r, url, agentGot := targetRig(t)
		ctx := context.Background()
		conn, err := dial(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.Write(ctx, websocket.MessageText, header(guestA))
		<-agentGot
		c.set(r)
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		_, _, err = conn.Read(rctx)
		cancel()
		var ce websocket.CloseError
		if !asClose(err, &ce) || ce.Code != StatusChecked || !strings.Contains(ce.Reason, c.want) {
			t.Fatalf("%s: %v", c.name, err)
		}
		conn.CloseNow()
	}
}

func asClose(err error, ce *websocket.CloseError) bool {
	if err == nil {
		return false
	}
	c := websocket.CloseStatus(err)
	if c == -1 {
		return false
	}
	*ce = websocket.CloseError{Code: c, Reason: err.Error()}
	return true
}

// D9: two streams of one origin at a time; the third is busy before any
// WebSocket handshake.
func TestReceiveLimits(t *testing.T) {
	_, url, agentGot := targetRig(t)
	ctx := context.Background()
	var open []*websocket.Conn
	for range 2 {
		c, err := dial(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.Write(ctx, websocket.MessageText, header(guestA))
		<-agentGot
		open = append(open, c)
	}
	_, resp, err := websocket.Dial(ctx, url, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusConflict {
		t.Fatalf("a third stream: %v %v", resp, err)
	}
	for _, c := range open {
		c.CloseNow()
	}
}

// D7: Authorize from one read with no wait.
func TestAuthorize(t *testing.T) {
	r := newRig(t, star, lang, star)
	ctx := context.Background()
	if reason, _ := r.svc.Authorize(ctx, lang, guestA); reason != "" {
		t.Fatalf("the owner asking the target: %s", reason)
	}
	for _, c := range []struct {
		origin, guest, want string
	}{
		{smith, guestA, ReasonNotOwner},
		{lang, "bbbbbbbb-1111-4222-8333-444444444444", ReasonNotTarget},
	} {
		if reason, _ := r.svc.Authorize(ctx, c.origin, c.guest); reason != c.want {
			t.Fatalf("%+v: %s", c, reason)
		}
	}
	r.ha.set(func(a *haapi.Answer) { a.Guests[0].Replication = nil })
	if reason, _ := r.svc.Authorize(ctx, lang, guestA); reason != ReasonNotTarget {
		t.Fatalf("no setting: %s", reason)
	}
	r.ha.set(func(a *haapi.Answer) { a.Current = false })
	if reason, _ := r.svc.Authorize(ctx, lang, guestA); reason != ReasonNotCurrent {
		t.Fatalf("not current: %s", reason)
	}
	if calls := r.agent.take(); len(calls) != 0 {
		t.Fatalf("the agent was asked: %v", calls)
	}
	// The replica route's answer: none, or the agent's record.
	rep, err := r.svc.Replica(ctx, lang, envelope, guestA)
	if err != nil || rep.State != StateNone || !slices.Equal(rep.MissingBridges, []string{}) {
		t.Fatalf("no replica: %+v %v", rep, err)
	}
	r.agent.replica = &models.Replica{GuestID: guestA, State: models.ReplicaReady, Base: &models.ReplicaBase{Snapshot: "skep-repl-3"}, Bytes: 7}
	if rep, _ := r.svc.Replica(ctx, lang, envelope, guestA); rep.State != models.ReplicaReady || rep.Base.Snapshot != "skep-repl-3" || rep.Bytes != 7 {
		t.Fatalf("a replica: %+v", rep)
	}
}
