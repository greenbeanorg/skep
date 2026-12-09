package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/auth"
	"github.com/greenbeanorg/skep/internal/forward"
)

// V1 and V3 (step 9a-2b) across three real node listeners: a node
// envelope on a user route and a user envelope on a node route are
// refused bad_envelope before any handler runs; D7's three refusals are
// 403 with their reason and an access-audit entry naming the origin, with
// nothing asked of the replication service but the permission; without
// quorum 503; allowed, the handler runs with the envelope's origin.
func TestNodeRoutesAcrossNodes(t *testing.T) {
	e := shared(t)
	r := newThreeNodes(t, e)
	ctx := context.Background()
	a, _ := r.smith.node.PeersNow()
	star, ok := a.Find(r.star.id)
	if !ok {
		t.Fatal("no star in smith's peers")
	}
	replica := forward.NodePrefix + "replicas/" + fwGuest
	nodeGet := func(uri, rid string) forward.Result {
		return r.smith.node.ForwardNode(ctx, star, forward.NodeRequest{Method: http.MethodGet, URI: uri, RequestID: rid})
	}

	// A node envelope on a user route.
	res := nodeGet(Prefix+"/vms", "req-n-1")
	if res.Refusal != forward.CodeBadEnvelope || res.Status == http.StatusOK {
		t.Fatalf("a node envelope on GET /api/v1/vms: %+v", res)
	}
	if n := len(r.star.agent.take()); n != 0 {
		t.Fatalf("star's agent was asked %d times", n)
	}
	// A user envelope on a node route.
	u, _ := e.stack.Store.UserByID(ctx, e.ids[auth.RoleAdmin])
	res = r.smith.node.Forward(ctx, star, forward.Request{Method: http.MethodGet, URI: replica, UserID: u.ID, Epoch: u.CredentialEpoch, RequestID: "req-n-2"})
	if res.Refusal != forward.CodeBadEnvelope || res.Status == http.StatusOK {
		t.Fatalf("a user envelope on a node route: %+v", res)
	}
	if c := r.star.repl.take(); len(c) != 0 {
		t.Fatalf("the replication service was asked: %v", c)
	}
	// D7's refusals.
	for _, reason := range []string{"not_current", "not_owner", "not_target"} {
		r.star.repl.setAuthorize(reason)
		for _, uri := range []string{replica, replica + "/receive"} {
			res = nodeGet(uri, "req-d7-"+reason)
			got, _, _, _ := errorDetails(res.Body)
			if res.Err != nil || res.Status != http.StatusForbidden || got != reason {
				t.Fatalf("%s %s: %+v %s", reason, uri, res, res.Body)
			}
			if c := r.star.repl.take(); !slices.Equal(c, []string{"Authorize " + r.smith.id}) {
				t.Fatalf("%s %s: calls %v", reason, uri, c)
			}
		}
		if e.auditCount(t, "action = ? AND details LIKE ? AND details LIKE ?", ActionNodeRefused,
			"%\"origin\":\""+r.smith.id+"\"%", "%\"reason\":\""+reason+"\"%") != 2 {
			t.Fatalf("%s: the refusals are not audited with the origin", reason)
		}
	}
	r.star.repl.setAuthorize("")
	// Without quorum: 503 after the permission, nothing served.
	r.star.quorum.Store(false)
	res = nodeGet(replica, "req-q")
	if res.Status != http.StatusServiceUnavailable {
		t.Fatalf("without quorum: %+v %s", res, res.Body)
	}
	if c := r.star.repl.take(); !slices.Equal(c, []string{"Authorize " + r.smith.id}) {
		t.Fatalf("without quorum: calls %v", c)
	}
	r.star.quorum.Store(true)
	// Allowed.
	res = nodeGet(replica, "req-ok")
	if res.Err != nil || res.Status != http.StatusOK {
		t.Fatalf("allowed: %+v %s", res, res.Body)
	}
	if c := r.star.repl.take(); !slices.Equal(c, []string{"Authorize " + r.smith.id, "Replica " + r.smith.id}) {
		t.Fatalf("allowed: calls %v", c)
	}
	// Another method, and a path outside the table, are no_route.
	res = r.smith.node.ForwardNode(ctx, star, forward.NodeRequest{Method: http.MethodPost, URI: replica, RequestID: "req-post"})
	if res.Refusal != forward.CodeNoRoute {
		t.Fatalf("POST on a node route: %+v", res)
	}
	res = nodeGet(forward.NodePrefix+"replicas", "req-list")
	if res.Refusal != forward.CodeNoRoute {
		t.Fatalf("GET /node/v1/replicas: %+v", res)
	}
}

// V2 of the review run (review fix G1 b): POST
// /node/v1/replicas/{guest_id}/discard behind the node receiver's checks,
// D7 and the quorum gate. D7's three refusals are 403 with their reason
// and discard nothing; accepted, it asks the service once with the
// envelope's origin: 202 with the task, or 200 state none; the access
// audit names the origin and the guest.
func TestNodeDiscardRoute(t *testing.T) {
	e := shared(t)
	r := newThreeNodes(t, e)
	ctx := context.Background()
	a, _ := r.smith.node.PeersNow()
	star, ok := a.Find(r.star.id)
	if !ok {
		t.Fatal("no star in smith's peers")
	}
	uri := forward.NodePrefix + "replicas/" + fwGuest + "/discard"
	post := func(rid string) forward.Result {
		return r.smith.node.ForwardNode(ctx, star, forward.NodeRequest{Method: http.MethodPost, URI: uri, RequestID: rid})
	}
	for _, reason := range []string{"not_current", "not_owner", "not_target"} {
		r.star.repl.setAuthorize(reason)
		res := post("req-dd7-" + reason)
		got, _, _, _ := errorDetails(res.Body)
		if res.Err != nil || res.Status != http.StatusForbidden || got != reason {
			t.Fatalf("%s: %+v %s", reason, res, res.Body)
		}
		if c := r.star.repl.take(); !slices.Equal(c, []string{"Authorize " + r.smith.id}) {
			t.Fatalf("%s: calls %v", reason, c)
		}
	}
	r.star.repl.setAuthorize("")
	// Without quorum: 503, nothing discarded.
	r.star.quorum.Store(false)
	if res := post("req-dq"); res.Status != http.StatusServiceUnavailable {
		t.Fatalf("without quorum: %+v %s", res, res.Body)
	}
	if c := r.star.repl.take(); slices.Contains(c, "Discard "+r.smith.id) {
		t.Fatalf("without quorum: calls %v", c)
	}
	r.star.quorum.Store(true)
	// Accepted: one discard with the origin, 202 and the task.
	res := post("req-dd-ok")
	if res.Err != nil || res.Status != http.StatusAccepted || !strings.Contains(string(res.Body), `"discard-1"`) {
		t.Fatalf("accepted: %+v %s", res, res.Body)
	}
	if c := r.star.repl.take(); !slices.Equal(c, []string{"Authorize " + r.smith.id, "Discard " + r.smith.id}) {
		t.Fatalf("accepted: calls %v", c)
	}
	if e.auditCount(t, "action = ? AND resource_id = ? AND details LIKE ? AND details LIKE ?", ActionReplicaDiscard, fwGuest,
		"%\"origin\":\""+r.smith.id+"\"%", "%\"task_id\":\"discard-1\"%") != 1 {
		t.Fatal("the discard is not audited with the origin and the guest")
	}
	// No replica held: 200, state none.
	r.star.repl.mu.Lock()
	r.star.repl.none = true
	r.star.repl.mu.Unlock()
	res = post("req-dd-none")
	if res.Err != nil || res.Status != http.StatusOK || !strings.Contains(string(res.Body), `"state":"none"`) {
		t.Fatalf("none: %+v %s", res, res.Body)
	}
	// GET on the discard path is no_route.
	res = r.smith.node.ForwardNode(ctx, star, forward.NodeRequest{Method: http.MethodGet, URI: uri, RequestID: "req-dd-get"})
	if res.Refusal != forward.CodeNoRoute {
		t.Fatalf("GET on the discard route: %+v", res)
	}
}
