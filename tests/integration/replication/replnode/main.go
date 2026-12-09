// Command replnode is the step 9a-2b lab's driver for the node envelope
// (ADR 0014 amendment 3): it signs node envelopes (and, for the
// cross-refusal, a user envelope) with the API node key of the host it
// runs on (read in place, as the skep account; the key is never copied or
// printed), and sends one request per case to a target's node listener
// (port 8445), printing the status, the refusal header and one line. It
// is not shipped.
//
//	sudo -u skep ./replnode -target 10.79.20.82:8445 -target-pin sha256:... \
//	    -target-id ID -origin-id ID -cluster-id ID -guest GUEST_ID [-user admin]
//
// With -replicas it only reads this host's replica records from the
// agent's socket (as root) and prints them as JSON: the lab hosts have no
// sqlite3.
//
//	sudo ./replnode -replicas
//
// With -discard ID it asks this host's agent (as root, on its socket) to
// discard its replica of guest ID, the agent's own guest.replica.discard,
// and waits for the task to end (review run of step 9a-2b, case I). The
// case "node envelope on the discard route" sends POST
// /node/v1/replicas/{guest}/discard with a node envelope (case J); pick
// it with -only "discard route".
//
//	sudo ./replnode -discard GUEST_ID
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/internal/agentclient"
	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/cluster/nodekey"
	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/forward"
	"github.com/greenbeanorg/skep/pkg/models"
)

func main() {
	var (
		target    = flag.String("target", "", "the target's node listener, ip:8445")
		targetPin = flag.String("target-pin", "", "the target's registered API pin")
		targetID  = flag.String("target-id", "", "the target's node ID")
		originID  = flag.String("origin-id", "", "this host's node ID")
		clusterID = flag.String("cluster-id", "", "the cluster ID")
		guest     = flag.String("guest", "", "the guest ID whose replica is asked")
		user      = flag.String("user", "admin", "the user whose ID and epoch the user envelope carries")
		keyDir    = flag.String("key-dir", "/var/db/skep/api/nodekey", "this host's API node key directory")
		dbPath    = flag.String("db", "/var/db/skep/api/api.db", "this host's api.db, opened read-only")
		only      = flag.String("only", "", "run the cases whose names contain this text")
		replicas  = flag.Bool("replicas", false, "only print this host's replica records (read from the agent's socket, as root)")
		discard   = flag.String("discard", "", "only ask this host's agent to discard its replica of this guest ID (as root), and wait for the task")
	)
	flag.Parse()
	if *discard != "" {
		if err := discardReplica(*discard); err != nil {
			fmt.Fprintln(os.Stderr, "replnode:", err)
			os.Exit(1)
		}
		return
	}
	if *replicas {
		if err := printReplicas(); err != nil {
			fmt.Fprintln(os.Stderr, "replnode:", err)
			os.Exit(1)
		}
		return
	}
	if err := run(*target, *targetPin, *targetID, *originID, *clusterID, *guest, *user, *keyDir, *dbPath, *only); err != nil {
		fmt.Fprintln(os.Stderr, "replnode:", err)
		os.Exit(1)
	}
}

type probe struct {
	key                         *nodekey.Key
	spki                        string
	target, pin                 string
	targetID, originID, cluster string
	userID                      string
	epoch                       uint64
	rid                         string
}

func run(target, pin, targetID, originID, clusterID, guest, user, keyDir, dbPath, only string) error {
	if target == "" || pin == "" || targetID == "" || originID == "" || clusterID == "" || guest == "" {
		return errors.New("-target, -target-pin, -target-id, -origin-id, -cluster-id and -guest are needed")
	}
	key, err := nodekey.Load(keyDir)
	if err != nil {
		return err
	}
	der, err := key.PublicKeyDER()
	if err != nil {
		return err
	}
	ctx := context.Background()
	db, err := database.OpenReadOnly(ctx, dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	p := &probe{key: key, spki: base64.StdEncoding.EncodeToString(der), target: target, pin: pin, targetID: targetID, originID: originID, cluster: clusterID}
	if err := db.QueryRowContext(ctx, `SELECT id, credential_epoch FROM users WHERE username = ?`, user).Scan(&p.userID, &p.epoch); err != nil {
		return fmt.Errorf("user %s: %w", user, err)
	}
	fmt.Printf("replnode: this host's API pin %s, target %s, guest %s\n", key.Pin(), target, guest)
	replica := "/node/v1/replicas/" + guest
	vms := "/api/v1/vms"
	validNode, err := forward.SealNode(p.node("GET", replica, 0), key)
	if err != nil {
		return err
	}
	type c struct {
		name, want string
		send       func() (int, string, string, error)
	}
	nodeOnly := func(uri, env string) func() (int, string, string, error) {
		return func() (int, string, string, error) {
			return p.send("GET", uri, map[string]string{forward.NodeHeader: env})
		}
	}
	cases := []c{
		{"node envelope on the replica route", "200, or 403 not_owner/not_target by the cluster state", nodeOnly(replica, validNode)},
		{"the same node envelope again", "replay", nodeOnly(replica, validNode)},
		{"node envelope issued 60 s ago", "clock", func() (int, string, string, error) {
			e, _ := forward.SealNode(p.node("GET", replica, -60000), key)
			return p.send("GET", replica, map[string]string{forward.NodeHeader: e})
		}},
		{"a user envelope on the replica route", "bad_envelope", func() (int, string, string, error) {
			e, _ := forward.Seal(p.user("GET", replica), key)
			return p.send("GET", replica, map[string]string{forward.Header: e})
		}},
		{"both envelopes on the replica route", "bad_envelope", func() (int, string, string, error) {
			n, _ := forward.SealNode(p.node("GET", replica, 0), key)
			u, _ := forward.Seal(p.user("GET", replica), key)
			return p.send("GET", replica, map[string]string{forward.NodeHeader: n, forward.Header: u})
		}},
		{"a node envelope on GET /api/v1/vms", "bad_envelope", func() (int, string, string, error) {
			e, _ := forward.SealNode(p.node("GET", vms, 0), key)
			return p.send("GET", vms, map[string]string{forward.NodeHeader: e})
		}},
		{"node envelope on the discard route", "202 or 200 none, or 403 not_owner/not_target by the cluster state", func() (int, string, string, error) {
			uri := replica + "/discard"
			e, _ := forward.SealNode(p.node("POST", uri, 0), key)
			return p.send("POST", uri, map[string]string{forward.NodeHeader: e})
		}},
		{"a node envelope signed for another guest", "bad_envelope", func() (int, string, string, error) {
			e, _ := forward.SealNode(p.node("GET", "/node/v1/replicas/00000000-0000-4000-8000-000000000000", 0), key)
			return p.send("GET", replica, map[string]string{forward.NodeHeader: e})
		}},
	}
	tag := make([]byte, 3)
	_, _ = rand.Read(tag)
	fmt.Println("| Case | Expected | Status | Skep-Forward-Refusal | X-Request-ID | Line |")
	fmt.Println("|---|---|---|---|---|---|")
	for i, x := range cases {
		if only != "" && !strings.Contains(x.name, only) {
			continue
		}
		p.rid = fmt.Sprintf("replnode-%x-%d", tag, i)
		status, refusal, line, err := x.send()
		if err != nil {
			fmt.Printf("| %s | %s | - | - | %s | %s |\n", x.name, x.want, p.rid, oneLine(err.Error()))
			continue
		}
		fmt.Printf("| %s | %s | %d | %s | %s | %s |\n", x.name, x.want, status, refusal, p.rid, oneLine(line))
	}
	return nil
}

const agentSocket = "/var/run/skep/agent.sock"

// agent returns a client of this host's agent with the lab's caller.
func agent() (context.Context, *agentclient.Client, error) {
	ctx := agentproto.WithCaller(context.Background(), agentproto.Caller{ActorID: "lab-9a2b", ActorName: "lab-9a2b", RequestID: "replnode"})
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", agentSocket)
	}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://agent"+agentproto.Prefix+"/health", nil)
	resp, err := (&http.Client{Transport: tr, Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		return ctx, nil, err
	}
	resp.Body.Close()
	c, err := agentclient.New(agentclient.Options{SocketPath: agentSocket, Build: resp.Header.Get(agentproto.HeaderAgentVersion), RequestTimeout: 30 * time.Second})
	return ctx, c, err
}

// discardReplica submits guest.replica.discard on this host's agent and
// prints the task when it has ended.
func discardReplica(guestID string) error {
	ctx, c, err := agent()
	if err != nil {
		return err
	}
	t, err := c.DiscardReplica(ctx, guestID)
	if err != nil {
		return err
	}
	fmt.Printf("guest.replica.discard %s: task %s submitted\n", guestID, t.ID)
	deadline := time.Now().Add(5 * time.Minute)
	for {
		d, err := c.Task(ctx, t.ID)
		if err == nil && d.Status.Terminal() {
			b, _ := json.Marshal(d.Task)
			fmt.Println(string(b))
			if d.Status != models.TaskSucceeded {
				return fmt.Errorf("the task ended %s", d.Status)
			}
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the task did not end within 5 minutes")
		}
		time.Sleep(time.Second)
	}
}

// printReplicas prints the agent's replica records, one JSON line each.
func printReplicas() error {
	ctx, c, err := agent()
	if err != nil {
		return err
	}
	list, err := c.Replicas(ctx)
	if err != nil {
		return err
	}
	if len(list.Items) == 0 {
		fmt.Println("no replica records")
	}
	for _, r := range list.Items {
		b, _ := json.Marshal(struct {
			GuestID        string              `json:"guest_id"`
			Kind           string              `json:"kind"`
			State          string              `json:"state"`
			Base           *models.ReplicaBase `json:"base"`
			OriginNode     string              `json:"origin_node"`
			Bytes          int64               `json:"bytes"`
			MissingBridges []string            `json:"missing_bridges"`
		}{r.GuestID, r.Kind, r.State, r.Base, r.OriginNode, r.Bytes, r.MissingBridges})
		fmt.Println(string(b))
	}
	return nil
}

func nonce() string {
	n := make([]byte, 16)
	_, _ = rand.Read(n)
	return hex.EncodeToString(n)
}

// node is a valid node payload for method and uri, issued shift ms from now.
func (p *probe) node(method, uri string, shift int64) forward.NodePayload {
	n := nonce()
	now := time.Now().UnixMilli() + shift
	return forward.NodePayload{V: 1, ClusterID: p.cluster, Origin: p.originID, OriginKey: p.spki, Target: p.targetID,
		RequestID: "replnode-" + n[:8], Method: method, Path: uri, BodySHA256: forward.BodyHash(nil),
		IssuedAt: now, ExpiresAt: now + forward.Lifetime.Milliseconds(), Nonce: n}
}

// user is a valid user payload for method and uri, issued now.
func (p *probe) user(method, uri string) forward.Payload {
	n := nonce()
	now := time.Now().UnixMilli()
	return forward.Payload{V: 1, ClusterID: p.cluster, Origin: p.originID, OriginKey: p.spki, Target: p.targetID, UserID: p.userID,
		Epoch: p.epoch, RequestID: "replnode-" + n[:8], Method: method, Path: uri, BodySHA256: forward.BodyHash(nil),
		IssuedAt: now, ExpiresAt: now + forward.Lifetime.Milliseconds(), Nonce: n}
}

// send makes one request with a new connection, presenting this host's
// API node key and accepting the target only by its API pin.
func (p *probe) send(method, uri string, headers map[string]string) (int, string, string, error) {
	conf := &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}, InsecureSkipVerify: true,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return p.key.Certificate(), nil },
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || nodekey.PinOfCertificate(cs.PeerCertificates[0]) != p.pin {
				return errors.New("the target's key is not its API pin")
			}
			return nil
		}}
	tr := &http.Transport{TLSClientConfig: conf, DisableKeepAlives: true, TLSNextProto: map[string]func(string, *tls.Conn) http.RoundTripper{}}
	defer tr.CloseIdleConnections()
	req, err := http.NewRequest(method, "https://"+p.target+uri, bytes.NewReader(nil))
	if err != nil {
		return 0, "", "", err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("X-Request-ID", p.rid)
	resp, err := (&http.Client{Transport: tr, Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return 0, "", "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode, resp.Header.Get(forward.RefusalHeader), string(b), nil
}

func oneLine(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\n", " "), "|", "/")
	if len(s) > 160 {
		s = s[:160] + "..."
	}
	return s
}
