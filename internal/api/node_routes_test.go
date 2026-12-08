package api

import (
	"context"
	"net/http"
	"slices"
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
