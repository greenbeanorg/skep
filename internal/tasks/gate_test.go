package tasks_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// The gate (ADR 0014 amendment 6, review fix G2): a request it refuses
// creates no task and is audited as a denial; one it lets through is
// accepted as before.
func TestGate(t *testing.T) {
	ctx := context.Background()
	db := openDB(t, filepath.Join(t.TempDir(), "agent.db"))
	refuse := &models.Error{Code: models.CodeResourceBusy, Message: "not settled", Details: map[string]any{"task_id": "t-1"}}
	var asked []string
	e, err := tasks.New(tasks.Options{Store: database.NewTaskStore(db), Audit: database.NewAuditLog(db), NodeID: localNode(t, db),
		Workers: 1, QueueSize: 4, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Gate: func(_ context.Context, req tasks.Request) error {
			asked = append(asked, req.ResourceID)
			if req.ResourceID == "g-1" {
				return refuse
			}
			return nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Register(tasks.Definition{Type: "test.ok", Timeout: time.Minute,
		Run: func(context.Context, tasks.Task, tasks.Reporter) (any, error) { return nil, nil }}); err != nil {
		t.Fatal(err)
	}
	if err := e.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = e.Shutdown(sctx)
	})
	_, created, err := e.Submit(ctx, tasks.Request{Type: "test.ok", ResourceType: "vm", ResourceID: "g-1", Actor: andy})
	if !errors.Is(err, refuse) || created {
		t.Fatalf("refused: created %v, %v", created, err)
	}
	if _, created, err := e.Submit(ctx, tasks.Request{Type: "test.ok", ResourceType: "vm", ResourceID: "g-2", Actor: andy}); err != nil || !created {
		t.Fatalf("let through: created %v, %v", created, err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM tasks WHERE resource_id = 'g-1'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d tasks of the refused resource (%v)", n, err)
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM audit_log WHERE action = 'test.ok' AND phase = 'requested' AND outcome = 'denied' AND resource_id = 'g-1'`).
		Scan(&n); err != nil || n != 1 {
		t.Errorf("%d denials audited (%v)", n, err)
	}
	if len(asked) != 2 {
		t.Errorf("the gate was asked %v", asked)
	}
}
