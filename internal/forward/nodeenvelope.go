package forward

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/coder/websocket"

	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/cluster/peerapi"
	"github.com/greenbeanorg/skep/internal/httpkit"
)

// The node envelope (ADR 0014 amendment 3; step 9a-2b, D4): a node asks
// another node on its own behalf, with no user. It has its own header, its
// own signing prefix and its own payload, and is accepted only on the node
// routes under NodePrefix; the user envelope (Header, Payload, Check) is
// unchanged.
const (
	// NodeHeader carries the node envelope.
	NodeHeader = "Skep-Node-Envelope"
	// NodePrefix is the path prefix of every node route.
	NodePrefix = "/node/v1/"
	// nodeSignPrefix is signed before the payload text. It differs from
	// signPrefix, so that neither envelope's signature verifies as the
	// other's.
	nodeSignPrefix = "skep-node-v1."
)

// NodePayload is the node envelope's content. Every field is required.
type NodePayload struct {
	V          int    `json:"v"`
	ClusterID  string `json:"cluster_id"`
	Origin     string `json:"origin"`
	OriginKey  string `json:"origin_key"`
	Target     string `json:"target"`
	RequestID  string `json:"request_id"`
	Method     string `json:"method"`
	Path       string `json:"path"`
	BodySHA256 string `json:"body_sha256"`
	IssuedAt   int64  `json:"issued_at"`
	ExpiresAt  int64  `json:"expires_at"`
	Nonce      string `json:"nonce"`
}

// nodePayloadFields is the number of JSON fields of NodePayload.
const nodePayloadFields = 12

func nodeSignedBytes(payloadText string) []byte {
	sum := sha256.Sum256([]byte(nodeSignPrefix + payloadText))
	return sum[:]
}

// SealNode encodes and signs a node payload: "v1.<payload>.<signature>".
func SealNode(p NodePayload, s Signer) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	text := b64.EncodeToString(raw)
	sig, err := s.Sign(nodeSignedBytes(text))
	if err != nil {
		return "", err
	}
	h := Version + "." + text + "." + b64.EncodeToString(sig)
	if len(h) > MaxHeader {
		return "", ErrTooLarge
	}
	return h, nil
}

// NodeEnvelope is a parsed node envelope whose signature has not been
// verified yet: nothing in Payload but V may be used before Verify.
type NodeEnvelope struct {
	Payload NodePayload
	Raw     string
	text    string
	sig     []byte
}

// ParseNode reads a node envelope header as Parse reads a user envelope:
// form, version, strict and bounded decoding, the field count.
func ParseNode(h string) (*NodeEnvelope, string) {
	if h == "" || len(h) > MaxHeader {
		return nil, CodeBadEnvelope
	}
	parts := strings.Split(h, ".")
	if len(parts) != 3 || parts[1] == "" || parts[2] == "" {
		return nil, CodeBadEnvelope
	}
	if parts[0] != Version {
		return nil, CodeVersion
	}
	raw, err := b64.DecodeString(parts[1])
	if err != nil {
		return nil, CodeBadEnvelope
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil {
		return nil, CodeBadEnvelope
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != nodePayloadFields {
		return nil, CodeBadEnvelope
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var p NodePayload
	if err := dec.Decode(&p); err != nil || dec.More() {
		return nil, CodeBadEnvelope
	}
	if p.V != 1 {
		return nil, CodeVersion
	}
	return &NodeEnvelope{Payload: p, Raw: h, text: parts[1], sig: sig}, ""
}

// Verify reports whether the signature was made with pub over this node
// envelope's payload.
func (e *NodeEnvelope) Verify(pub *ecdsa.PublicKey) bool {
	return pub != nil && ecdsa.VerifyASN1(pub, nodeSignedBytes(e.text), e.sig)
}

// ValidShape is the node payload's shapes: the IDs lower-case UUIDs, the
// request ID by httpkit's rule, GET or POST, a path under NodePrefix of at
// most 2048 bytes, the body hash and the nonce in hex, both times above 0.
func (p NodePayload) ValidShape() bool {
	for _, id := range []string{p.ClusterID, p.Origin, p.Target} {
		if !uuidRE.MatchString(id) {
			return false
		}
	}
	if !httpkit.ValidRequestID(p.RequestID) || (p.Method != http.MethodGet && p.Method != http.MethodPost) {
		return false
	}
	return strings.HasPrefix(p.Path, NodePrefix) && len(p.Path) <= maxPath && hex64RE.MatchString(p.BodySHA256) &&
		hex32RE.MatchString(p.Nonce) && p.IssuedAt > 0 && p.ExpiresAt > 0
}

// NodeAccepted is a node request that passed every check: its origin is a
// usable peer whose key signed it.
type NodeAccepted struct {
	Envelope *NodeEnvelope
	// Origin is the asking node; Pin is the API pin of the connection's
	// key.
	Origin string
	Pin    string
	Body   []byte
}

// CheckNode makes the node receiver's checks (D5), in this order, before
// anything reaches a handler: the connection's key is a usable peer's API
// pin; the request carries the node envelope and not the user's; its form,
// version and strict decoding; the signature with the connection's own key
// before anything in the payload is read; origin key, origin and cluster;
// shapes; target; method, path with query and body hash; then time and
// replay in the user envelope's per-origin cache, under the same start
// rule. There is no user step.
func (rv *Receiver) CheckNode(r *http.Request) (*NodeAccepted, *Refusal) {
	refuse := func(code, msg string) (*NodeAccepted, *Refusal) { return nil, &Refusal{Code: code, Message: msg} }
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return refuse(CodeNotMember, "no client certificate")
	}
	leaf := r.TLS.PeerCertificates[0]
	pin := nodekey.PinOfCertificate(leaf)
	peer, ok := rv.peers.ByAPIPin(pin)
	if !ok {
		return refuse(CodeNotMember, "this key is not the API key of a member this node accepts now")
	}
	a, _ := rv.peers.Current()
	if r.Header.Get(Header) != "" {
		return refuse(CodeBadEnvelope, "a node route takes the node envelope only, never a user envelope")
	}
	env, code := ParseNode(r.Header.Get(NodeHeader))
	if code != "" {
		return refuse(code, "the node envelope is missing, not of the form v1.<payload>.<signature>, or of another version")
	}
	pub, _ := leaf.PublicKey.(*ecdsa.PublicKey)
	if !env.Verify(pub) {
		return refuse(CodeBadEnvelope, "the node envelope's signature was not made with this connection's key")
	}
	p := env.Payload
	if p.OriginKey != base64.StdEncoding.EncodeToString(leaf.RawSubjectPublicKeyInfo) || p.Origin != peer.NodeID ||
		a.ClusterID == "" || p.ClusterID != a.ClusterID {
		return refuse(CodeBadEnvelope, "the node envelope's key, origin or cluster is not this connection's")
	}
	verified := func(code, msg string) (*NodeAccepted, *Refusal) {
		return nil, &Refusal{Code: code, Message: msg, Verified: true, Origin: p.Origin}
	}
	if !p.ValidShape() {
		return verified(CodeBadEnvelope, "a field of the node envelope does not have its shape")
	}
	if p.Target != a.NodeID {
		return verified(CodeWrongTarget, "the node envelope names another node than this one")
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, MaxBody+1))
	if p.Method != r.Method || p.Path != r.RequestURI || err != nil || len(body) > MaxBody || p.BodySHA256 != BodyHash(body) {
		return verified(CodeBadEnvelope, "the request's method, path or body is not the node envelope's")
	}
	now := rv.now().UnixMilli()
	if p.ExpiresAt-p.IssuedAt > Lifetime.Milliseconds() || p.ExpiresAt < p.IssuedAt || now >= p.ExpiresAt || p.IssuedAt > now+maxFutureMillis {
		return verified(CodeClock, "the node envelope has expired or was issued too far in the future by this node's clock")
	}
	if p.IssuedAt < rv.started {
		return verified(CodeBeforeStart, "the node envelope was issued before this node's skep-api started")
	}
	if code := rv.nonces.add(p.Origin, p.Nonce, p.ExpiresAt, now); code != "" {
		return verified(code, "the node envelope was seen before, or the replay cache is full")
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return &NodeAccepted{Envelope: env, Origin: p.Origin, Pin: pin, Body: body}, nil
}

// NodeRequest is a request a node makes on its own behalf (D8): a node
// route, no user.
type NodeRequest struct {
	Method string
	// URI is the path under NodePrefix with its query string.
	URI       string
	Body      []byte
	RequestID string
}

// prepareNode makes one attempt's URL, headers with a new node envelope,
// and pinned transport.
func (c *Client) prepareNode(p peerapi.Peer, req NodeRequest) (string, http.Header, *http.Transport, error) {
	return c.prepareWith(p, req.URI, func(a peerapi.PeersAnswer, originKey, nonce string, now int64, path string, key *nodekey.Key) (http.Header, error) {
		env, err := SealNode(NodePayload{V: 1, ClusterID: a.ClusterID, Origin: a.NodeID, OriginKey: originKey, Target: p.NodeID,
			RequestID: req.RequestID, Method: req.Method, Path: path, BodySHA256: BodyHash(req.Body),
			IssuedAt: now, ExpiresAt: now + Lifetime.Milliseconds(), Nonce: nonce}, key)
		if err != nil {
			return nil, err
		}
		h := http.Header{}
		h.Set(NodeHeader, env)
		if req.RequestID != "" {
			h.Set("X-Request-ID", req.RequestID)
		}
		if len(req.Body) > 0 {
			h.Set("Content-Type", "application/json")
		}
		return h, nil
	})
}

// ForwardNode sends a node request to a usable peer, a new handshake and a
// new envelope per attempt, and maps the outcome as Forward does. The
// caller has checked that the peer is usable and its clock.
func (c *Client) ForwardNode(ctx context.Context, p peerapi.Peer, req NodeRequest) Result {
	return c.run(ctx, p, req.Method, func(ctx context.Context) (int, http.Header, []byte, error) {
		u, h, tr, err := c.prepareNode(p, req)
		if err != nil {
			return 0, nil, nil, err
		}
		hr, err := http.NewRequestWithContext(ctx, req.Method, u, bytes.NewReader(req.Body))
		if err != nil {
			return 0, nil, nil, &notSentError{err}
		}
		hr.Header = h
		defer tr.CloseIdleConnections()
		resp, err := (&http.Client{Transport: tr, CheckRedirect: noRedirect}).Do(hr)
		if err != nil {
			return 0, nil, nil, sendError(err)
		}
		defer resp.Body.Close()
		body, err := readAnswer(resp.Body)
		if err != nil {
			return 0, nil, nil, err
		}
		return resp.StatusCode, resp.Header, body, nil
	})
}

// OpenNodeStream opens a WebSocket on a node route of a usable peer with a
// node envelope.
func (c *Client) OpenNodeStream(ctx context.Context, p peerapi.Peer, req NodeRequest) (*websocket.Conn, Result) {
	req.Method, req.Body = http.MethodGet, nil
	return c.openStream(ctx, p, func() (string, http.Header, *http.Transport, error) { return c.prepareNode(p, req) })
}
