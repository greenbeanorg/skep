package localapi

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/cluster/clusterbackup"
	"github.com/greenbeanorg/skep/internal/peercred"
)

// D11: root alone; no query; its own limit.
func TestBackupOperation(t *testing.T) {
	h := NewHandler(fakeBackend{}, HandlerOptions{APIUID: apiUID})
	if rec := call(h, http.MethodGet, PathBackup, &peercred.Cred{UID: 0}); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"state":"cw=="`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := call(h, http.MethodGet, PathBackup, &peercred.Cred{UID: apiUID}); rec.Code != http.StatusForbidden {
		t.Fatalf("as skep: %d", rec.Code)
	}
	if rec := call(h, http.MethodGet, PathBackup+"?x=1", &peercred.Cred{UID: 0}); rec.Code != http.StatusBadRequest {
		t.Fatalf("with a query: %d", rec.Code)
	}
	if BackupTimeout != 60*time.Second || WriteTimeout <= BackupTimeout {
		t.Fatalf("limits: %s, write %s", BackupTimeout, WriteTimeout)
	}
}

// The client reads at most MaxDocument; one byte more is an error, and an
// answer of exactly that length is read whole.
func TestBackupClientLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	size := clusterbackup.MaxDocument + 1
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := bytes.Repeat([]byte("x"), 1<<20)
		for n := size; n > 0; n -= len(chunk) {
			w.Write(chunk[:min(n, len(chunk))])
		}
	})}
	go srv.Serve(ln)
	defer srv.Close()
	if _, err := NewClient(path).Backup(context.Background()); err == nil || errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "longer than") {
		t.Fatalf("%v", err)
	}
	size = clusterbackup.MaxDocument
	if b, err := NewClient(path).Backup(context.Background()); err != nil || len(b) != size {
		t.Fatalf("%d %v", len(b), err)
	}
}
