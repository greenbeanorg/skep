package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/greenbeanorg/skep/internal/cluster/localapi"
	"github.com/greenbeanorg/skep/internal/cluster/memberapi"
)

// levelService is a socket that answers status, features and feature-level.
type levelService struct {
	mu   sync.Mutex
	got  []string
	body memberapi.FeatureLevelRequest
}

func (f *levelService) start(t *testing.T) string {
	path := filepath.Join(t.TempDir(), "l.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc(localapi.PathStatus, func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(localapi.Status{NodeID: agentNode, ClusterID: "7d1c2a9e-1b0f-4f3e-9a51-2c6b8e0d4f10", FeatureLevel: 1, MaxFeatureLevel: 1})
	})
	mux.HandleFunc(localapi.PathFeatures, func(w http.ResponseWriter, _ *http.Request) {
		f.mu.Lock()
		f.got = append(f.got, "features")
		f.mu.Unlock()
		json.NewEncoder(w).Encode(memberapi.FeaturesAnswer{FeatureLevel: 1, MaxFeatureLevel: 1, RaiseToMax: "unchanged: the cluster is at level 1 already",
			Members: []memberapi.MemberFeatures{{NodeID: agentNode, Name: "smith", MaxFeatureLevel: 1},
				{NodeID: "2a098aca-9d7a-4c10-9b79-3850c7acec79", Name: "star\u202e", Note: "does not know feature levels: upgrade it\x1b[2J"}}})
	})
	mux.HandleFunc(localapi.PathFeatureLevel, func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.got = append(f.got, "feature-level")
		json.NewDecoder(r.Body).Decode(&f.body)
		json.NewEncoder(w).Encode(memberapi.FeatureLevelResult{Before: 1, After: 1, ClusterID: "7d1c2a9e-1b0f-4f3e-9a51-2c6b8e0d4f10", Outcome: "unchanged"})
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return path
}

// D9, D10, D17, D23 (step 8g-1): root only; show prints the levels with
// other nodes' text cleaned; a raise asks for the cluster ID typed back (or
// -cluster-id), sends no actor, and is never sent unconfirmed.
func TestFeatureLevelCommand(t *testing.T) {
	w := newWorld(t)
	f := &levelService{}
	sock := f.start(t)
	for _, args := range [][]string{{"show"}, {"raise", "2"}} {
		if err := run(context.Background(), append([]string{"feature-level", args[0], "-socket", sock}, args[1:]...), w.env(1000)); err == nil || !strings.Contains(err.Error(), "must be run as root") {
			t.Fatalf("%v as a user: %v", args, err)
		}
	}
	if err := run(context.Background(), []string{"feature-level"}, w.env(0)); err == nil {
		t.Fatal("no subcommand")
	}
	if err := run(context.Background(), []string{"feature-level", "show", "-socket", sock, "-data-dir", w.dataDir}, w.env(0)); err != nil {
		t.Fatal(err)
	}
	out := w.out.String()
	if !strings.Contains(out, "Feature level:  1\n") || !strings.Contains(out, "smith  "+agentNode+"  supports up to 1") ||
		!strings.Contains(out, "star?  2a098aca-9d7a-4c10-9b79-3850c7acec79  unknown: does not know feature levels: upgrade it?[2J") ||
		!strings.Contains(out, "A raise to 1:  unchanged") || strings.ContainsAny(out, "\u202e\x1b") {
		t.Fatalf("show:\n%s", out)
	}
	for _, args := range [][]string{{"raise", "-socket", sock, "0"}, {"raise", "-socket", sock, "x"}, {"raise", "-socket", sock},
		{"raise", "-socket", sock, "2"}, {"raise", "-socket", sock, "-cluster-id", "1c6f4b63-8a1f-4d69-8e1c-4a2e7a1b0d22", "2"}} {
		if err := run(context.Background(), append([]string{"feature-level"}, args...), w.env(0)); err == nil {
			t.Fatalf("%v: accepted", args)
		}
	}
	w.tty = &fakeTTY{Reader: *strings.NewReader("wrong\n")}
	if err := run(context.Background(), []string{"feature-level", "raise", "-socket", sock, "1"}, w.env(0)); err == nil || !strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("a wrong ID typed: %v", err)
	}
	f.mu.Lock()
	if len(f.got) != 1 {
		t.Fatalf("calls %v", f.got)
	}
	f.mu.Unlock()
	w.out.Reset()
	w.tty = &fakeTTY{Reader: *strings.NewReader("7d1c2a9e-1b0f-4f3e-9a51-2c6b8e0d4f10\n")}
	if err := run(context.Background(), []string{"feature-level", "raise", "-socket", sock, "-data-dir", w.dataDir, "1"}, w.env(0)); err != nil {
		t.Fatal(err)
	}
	if f.body != (memberapi.FeatureLevelRequest{Level: 1}) || !strings.Contains(w.out.String(), "is at feature level 1 already: nothing was written") {
		t.Fatalf("sent %+v, printed %s", f.body, w.out.String())
	}
	if err := run(context.Background(), []string{"feature-level", "raise", "-socket", sock, "-data-dir", w.dataDir, "-cluster-id", "7d1c2a9e-1b0f-4f3e-9a51-2c6b8e0d4f10", "1"}, w.env(0)); err != nil {
		t.Fatal(err)
	}
}
