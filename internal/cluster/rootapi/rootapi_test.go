package rootapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
	"github.com/greenbeanorg/skep/internal/cluster/lease"
)

const node = "0a0a0a0a-0000-4000-8000-0000000000aa"

func good() map[string]any {
	return map[string]any{"held": true, "remaining_ms": 31000, "length_ms": 35000, "cluster_id": "c", "node_id": node,
		"feature_level": 2, "reason": "", "message": ""}
}

func TestParseLease(t *testing.T) {
	parse := func(m map[string]any) (haapi.Lease, error) {
		b, _ := json.Marshal(m)
		return parseLease(b, node)
	}
	if l, err := parse(good()); err != nil || !l.Held || l.RemainingMS != 31000 || l.ClusterID != "c" {
		t.Fatalf("a good answer: %+v %v", l, err)
	}
	// What skep-cluster writes is what is read: the same fields.
	b, _ := json.Marshal(haapi.Lease{LengthMS: 35000, NodeID: node, Reason: "level", Message: "m"})
	if l, err := parseLease(b, node); err != nil || l.Held || l.Reason != "level" {
		t.Fatalf("an answer without a lease: %+v %v", l, err)
	}
	for field := range good() {
		m := good()
		delete(m, field)
		if _, err := parse(m); err == nil {
			t.Errorf("without %s: believed", field)
		}
		m[field] = nil
		if _, err := parse(m); err == nil {
			t.Errorf("%s null: believed", field)
		}
	}
	for name, change := range map[string]map[string]any{
		"unknown field":          {"extra": 1},
		"negative time":          {"remaining_ms": -1},
		"too long":               {"remaining_ms": 35001},
		"overflow":               {"remaining_ms": int64(1) << 62},
		"not a number":           {"remaining_ms": "31000"},
		"a fraction":             {"remaining_ms": 1.5},
		"no length":              {"length_ms": 0},
		"a longer length":        {"length_ms": 35001},
		"another node":           {"node_id": "x"},
		"held with a reason":     {"reason": "level"},
		"not held, time left":    {"held": false, "reason": "level"},
		"not held, no reason":    {"held": false, "remaining_ms": 0},
		"not held, unknown word": {"held": false, "remaining_ms": 0, "reason": "because"},
	} {
		m := good()
		for k, v := range change {
			m[k] = v
		}
		if l, err := parse(m); err == nil {
			t.Errorf("%s: believed: %+v", name, l)
		}
	}
	whole, _ := json.Marshal(good())
	for _, s := range []string{"", "null", "[]", string(whole) + "{}", string(whole) + "x"} {
		if _, err := parseLease([]byte(s), node); err == nil {
			t.Errorf("%.40q: believed", s)
		}
	}
	if _, err := parseLease(bytes.ReplaceAll(whole, []byte(node), nil), ""); err == nil {
		t.Error("an agent without a node ID believed an answer")
	}
}

func TestLimitsAreTheLeases(t *testing.T) {
	if MaxLease != lease.Length {
		t.Errorf("the agent believes %v, a lease is %v", MaxLease, lease.Length)
	}
}

// server serves body on a Unix socket and counts the bytes it was sent.
func server(t *testing.T, h http.HandlerFunc) (path string, got *atomic.Int64) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "c.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	got = &atomic.Int64{}
	srv := &http.Server{Handler: h, ErrorLog: slog.NewLogLogger(slog.NewTextHandler(io.Discard, nil), slog.LevelError)}
	go func() { _ = srv.Serve(counting{ln, got}) }()
	t.Cleanup(func() { srv.Close() })
	return path, got
}

type counting struct {
	net.Listener
	n *atomic.Int64
}

func (c counting) Accept() (net.Conn, error) {
	conn, err := c.Listener.Accept()
	return countConn{conn, c.n}, err
}

type countConn struct {
	net.Conn
	n *atomic.Int64
}

func (c countConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.n.Add(int64(n))
	return n, err
}

func self() (uint32, error) { return uint32(os.Getuid()), nil }

func TestClient(t *testing.T) {
	ctx := context.Background()
	answer := func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == haapi.PathLease {
			_ = json.NewEncoder(w).Encode(good())
			return
		}
		if r.URL.RawQuery != "" {
			t.Errorf("ha-read asked with a wait: %s", r.URL.RawQuery)
		}
		_ = json.NewEncoder(w).Encode(haapi.Answer{NodeID: node, Confirmed: true, Current: true, Guests: []haapi.Guest{{ID: "g"}}})
	}
	path, got := server(t, answer)
	c := New(Options{Socket: path, NodeID: node, lookup: self})
	if l, err := c.Lease(ctx); err != nil || !l.Held {
		t.Errorf("lease: %+v %v", l, err)
	}
	if a, err := c.Read(ctx); err != nil || !a.Confirmed || len(a.Guests) != 1 {
		t.Errorf("ha-read: %+v %v", a, err)
	}
	other := New(Options{Socket: path, NodeID: "another", lookup: self})
	if _, err := other.Lease(ctx); !errors.Is(err, ErrAnswer) {
		t.Errorf("a lease of another node: %v", err)
	}
	if _, err := other.Read(ctx); !errors.Is(err, ErrAnswer) {
		t.Errorf("an ha-read of another node: %v", err)
	}

	// Another UID than the account's: never believed, and no byte is sent.
	before := got.Load()
	var log bytes.Buffer
	uid := uint32(os.Getuid()) + 1
	looked := 0
	wrong := New(Options{Socket: path, NodeID: node, Logger: slog.New(slog.NewTextHandler(&log, nil)), lookup: func() (uint32, error) {
		if looked++; looked == 1 {
			return 0, errors.New("no such user")
		}
		return uid, nil
	}})
	for range 3 {
		if _, err := wrong.Lease(ctx); !errors.Is(err, ErrPeer) {
			t.Errorf("a server of another UID: %v", err)
		}
		if _, err := wrong.Read(ctx); !errors.Is(err, ErrPeer) {
			t.Errorf("a server of another UID, ha-read: %v", err)
		}
	}
	time.Sleep(50 * time.Millisecond)
	if n := got.Load(); n != before {
		t.Errorf("%d bytes were sent to a server that is not believed", n-before)
	}
	if looked != 2 {
		t.Errorf("the account was looked up %d times; while it fails, and once more", looked)
	}
	if n := strings.Count(log.String(), "not believed"); n != 2 { // unknown account, then another UID
		t.Errorf("%d log lines:\n%s", n, log.String())
	}
	// In dev mode the agent's own UID is accepted besides.
	dev := New(Options{Socket: path, NodeID: node, DevMode: true, lookup: func() (uint32, error) { return 0, errors.New("none") }})
	if _, err := dev.Lease(ctx); err != nil {
		t.Errorf("dev mode: %v", err)
	}
}

func TestClientWithoutAnAnswer(t *testing.T) {
	ctx := context.Background()
	if _, err := New(Options{Socket: filepath.Join(t.TempDir(), "none"), NodeID: node, lookup: self}).Lease(ctx); !errors.Is(err, ErrNoAnswer) {
		t.Errorf("no socket: %v", err)
	}
	for name, c := range map[string]struct {
		h    http.HandlerFunc
		want error
	}{
		"forbidden": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(403) }, ErrNoAnswer},
		"redirect":  {func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/x", http.StatusFound) }, ErrNoAnswer},
		"too long":  {func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(bytes.Repeat([]byte(" "), 20<<10)) }, ErrAnswer},
	} {
		path, _ := server(t, c.h)
		if _, err := New(Options{Socket: path, NodeID: node, lookup: self}).Lease(ctx); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	path, _ := server(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	began := time.Now()
	if _, err := New(Options{Socket: path, NodeID: node, lookup: self}).Lease(ctx); !errors.Is(err, ErrNoAnswer) {
		t.Errorf("a silent server: %v", err)
	}
	if took := time.Since(began); took < LeaseLimit || took > LeaseLimit+time.Second {
		t.Errorf("a silent server was waited for %v", took)
	}
}
