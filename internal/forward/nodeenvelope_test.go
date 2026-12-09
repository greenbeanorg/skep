package forward

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
)

func (r *rig) nodePayload(method, uri string, body []byte) NodePayload {
	now := r.now.UnixMilli()
	return NodePayload{V: 1, ClusterID: clusterID, Origin: smithID, OriginKey: spki(r.smith), Target: starID, RequestID: "req-n",
		Method: method, Path: uri, BodySHA256: BodyHash(body), IssuedAt: now, ExpiresAt: now + Lifetime.Milliseconds(), Nonce: strings.Repeat("cd", 16)}
}

func (r *rig) nodeRequest(t *testing.T, signer Signer, p NodePayload, method, uri string) *http.Request {
	t.Helper()
	h, err := SealNode(p, signer)
	if err != nil {
		t.Fatal(err)
	}
	req := r.raw(r.smith, "", method, uri, nil)
	req.Header.Del(Header)
	req.Header.Set(NodeHeader, h)
	return req
}

func wantNodeRefusal(t *testing.T, name string, a *NodeAccepted, ref *Refusal, code string, verified bool) {
	t.Helper()
	if a != nil || ref == nil || ref.Code != code || ref.Verified != verified {
		t.Fatalf("%s: accepted %v, refusal %+v, want %s (verified %v)", name, a != nil, ref, code, verified)
	}
}

func pubOf(k *nodekey.Key) *ecdsa.PublicKey {
	leaf, _ := x509.ParseCertificate(k.Certificate().Certificate[0])
	pub, _ := leaf.PublicKey.(*ecdsa.PublicKey)
	return pub
}

// V1 (step 9a-2b): a node envelope signed with the user prefix, and a user
// envelope signed with the node prefix, never verify; the node payload has
// exactly its twelve fields and no user.
func TestNodeEnvelopePrefixes(t *testing.T) {
	r := newRig(t)
	uri := "/node/v1/replicas/" + userID
	p := r.nodePayload(http.MethodGet, uri, nil)
	raw, _ := json.Marshal(p)
	text := b64.EncodeToString(raw)
	// Signed over the user envelope's prefix.
	userSum := sha256.Sum256([]byte(signPrefix + text))
	sig, err := r.smith.Sign(userSum[:])
	if err != nil {
		t.Fatal(err)
	}
	h := Version + "." + text + "." + b64.EncodeToString(sig)
	env, code := ParseNode(h)
	if code != "" || env.Verify(pubOf(r.smith)) {
		t.Fatalf("a node envelope signed with the user prefix: code %q, verified", code)
	}
	req := r.raw(r.smith, "", http.MethodGet, uri, nil)
	req.Header.Del(Header)
	req.Header.Set(NodeHeader, h)
	a, ref := r.recv.CheckNode(req)
	wantNodeRefusal(t, "user prefix", a, ref, CodeBadEnvelope, false)
	// A user envelope signed over the node prefix.
	up := r.payload(http.MethodGet, "/api/v1/vms", nil)
	raw, _ = json.Marshal(up)
	text = b64.EncodeToString(raw)
	nodeSum := sha256.Sum256([]byte(nodeSignPrefix + text))
	sig, _ = r.smith.Sign(nodeSum[:])
	uenv, code := Parse(Version + "." + text + "." + b64.EncodeToString(sig))
	if code != "" || uenv.Verify(pubOf(r.smith)) {
		t.Fatalf("a user envelope signed with the node prefix: code %q, verified", code)
	}
	// A node payload parses only as a node payload; a user payload only as
	// a user payload (their field counts differ).
	good, _ := SealNode(p, r.smith)
	if _, code := Parse(good); code != CodeBadEnvelope {
		t.Fatalf("a node envelope parsed as a user envelope: %q", code)
	}
	ugood, _ := Seal(up, r.smith)
	if _, code := ParseNode(ugood); code != CodeBadEnvelope {
		t.Fatalf("a user envelope parsed as a node envelope: %q", code)
	}
	var fields map[string]any
	_ = json.Unmarshal(raw, &fields)
	nraw, _ := json.Marshal(p)
	var nfields map[string]any
	_ = json.Unmarshal(nraw, &nfields)
	if len(nfields) != nodePayloadFields || nfields["user_id"] != nil || nfields["epoch"] != nil || nfields["source_ip"] != nil || nfields["idempotency_key"] != nil {
		t.Fatalf("the node payload's fields: %v", nfields)
	}
}

// D5 (step 9a-2b): the node receiver's checks in order, each refusal with
// its code and whether the signature had verified; a request with both
// headers, or with the user envelope alone, is refused bad_envelope.
func TestNodeReceiverChecks(t *testing.T) {
	r := newRig(t)
	uri := "/node/v1/replicas/" + userID
	ok := func(name string, req *http.Request) {
		t.Helper()
		if a, ref := r.recv.CheckNode(req); ref != nil || a.Origin != smithID || a.Pin != r.smith.Pin() {
			t.Fatalf("%s: %+v %+v", name, a, ref)
		}
	}
	p := r.nodePayload(http.MethodGet, uri, nil)
	ok("good", r.nodeRequest(t, r.smith, p, http.MethodGet, uri))
	// The same envelope again: replay.
	a, ref := r.recv.CheckNode(r.nodeRequest(t, r.smith, p, http.MethodGet, uri))
	wantNodeRefusal(t, "replay", a, ref, CodeReplay, true)
	n := 0
	next := func() NodePayload {
		n++
		q := r.nodePayload(http.MethodGet, uri, nil)
		q.Nonce = strings.Repeat("e", 30) + string("0123456789abcdef"[n/16]) + string("0123456789abcdef"[n%16])
		return q
	}
	// The user envelope alone, and both headers.
	userOnly := r.request(t, r.smith, r.smith, r.payload(http.MethodGet, uri, nil), http.MethodGet, uri, nil)
	a, ref = r.recv.CheckNode(userOnly)
	wantNodeRefusal(t, "user envelope", a, ref, CodeBadEnvelope, false)
	both := r.nodeRequest(t, r.smith, next(), http.MethodGet, uri)
	both.Header.Set(Header, "v1.x.y")
	a, ref = r.recv.CheckNode(both)
	wantNodeRefusal(t, "both headers", a, ref, CodeBadEnvelope, false)
	// Not a usable peer's key.
	stranger := newKey(t, "00000000-0000-4000-8000-00000000ffff")
	req := r.nodeRequest(t, stranger, next(), http.MethodGet, uri)
	req.TLS = r.raw(stranger, "", http.MethodGet, uri, nil).TLS
	a, ref = r.recv.CheckNode(req)
	wantNodeRefusal(t, "stranger", a, ref, CodeNotMember, false)
	// Signed by another key than the connection's.
	req = r.nodeRequest(t, r.lang, next(), http.MethodGet, uri)
	a, ref = r.recv.CheckNode(req)
	wantNodeRefusal(t, "another key", a, ref, CodeBadEnvelope, false)
	// Origin not the connection's node.
	q := next()
	q.Origin = langID
	a, ref = r.recv.CheckNode(r.nodeRequest(t, r.smith, q, http.MethodGet, uri))
	wantNodeRefusal(t, "origin", a, ref, CodeBadEnvelope, false)
	// A path outside the node routes.
	q = next()
	q.Path = "/api/v1/vms"
	a, ref = r.recv.CheckNode(r.nodeRequest(t, r.smith, q, http.MethodGet, "/api/v1/vms"))
	wantNodeRefusal(t, "user path", a, ref, CodeBadEnvelope, true)
	// Another target.
	q = next()
	q.Target = langID
	a, ref = r.recv.CheckNode(r.nodeRequest(t, r.smith, q, http.MethodGet, uri))
	wantNodeRefusal(t, "target", a, ref, CodeWrongTarget, true)
	// Another path than the request's.
	q = next()
	a, ref = r.recv.CheckNode(r.nodeRequest(t, r.smith, q, http.MethodGet, uri+"/receive"))
	wantNodeRefusal(t, "path", a, ref, CodeBadEnvelope, true)
	// Expired.
	q = next()
	q.IssuedAt, q.ExpiresAt = q.IssuedAt-40000, q.ExpiresAt-40000
	a, ref = r.recv.CheckNode(r.nodeRequest(t, r.smith, q, http.MethodGet, uri))
	wantNodeRefusal(t, "expired", a, ref, CodeClock, true)
	ok("good again", r.nodeRequest(t, r.smith, next(), http.MethodGet, uri))
}

// The client's node request reaches a real node listener with a node
// envelope and nothing of a user.
func TestForwardNodeSendsNodeEnvelope(t *testing.T) {
	var got http.Header
	var gotRef *Refusal
	var rv *Receiver
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		_, gotRef = rv.CheckNode(r)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	})
	c, star, rg := originRig(t, h)
	rv = rg.recv
	res := c.ForwardNode(t.Context(), star, NodeRequest{Method: http.MethodGet, URI: "/node/v1/replicas/" + userID, RequestID: "req-z"})
	if res.Err != nil || res.Status != 200 || gotRef != nil {
		t.Fatalf("%+v %+v", res, gotRef)
	}
	if got.Get(NodeHeader) == "" || got.Get(Header) != "" || got.Get("Authorization") != "" || got.Get("Cookie") != "" {
		t.Fatalf("headers: %v", got)
	}
	_ = httptest.NewRecorder
}
