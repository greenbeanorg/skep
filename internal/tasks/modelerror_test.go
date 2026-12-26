package tasks_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/database"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// syncBuffer is a log the engine's workers write and the test reads.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// A handler's *models.Error, wrapped or not, is the task's error as a
// Failure would be (ADR 0014 amendment 12, section 7): its code, its message
// and, in the API, the details its code may show. The others are in the
// audit log only, and the whole error in the agent's log. A cancel, a
// shutdown and a timeout win over it.
func TestModelErrorIsTheTasksError(t *testing.T) {
	refusal := &models.Error{Code: models.CodeMoveRefused, Message: "the guest has snapshots",
		Details: map[string]any{"reason": "has_snapshots", "snapshots": []string{"tank/x@mine"}}}
	db := openDB(t, filepath.Join(t.TempDir(), "agent.db"))
	log := &syncBuffer{}
	e, err := tasks.New(tasks.Options{Store: database.NewTaskStore(db), Audit: database.NewAuditLog(db), NodeID: localNode(t, db),
		Workers: 4, QueueSize: 16, Logger: slog.New(slog.NewTextHandler(log, nil))})
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, db: db, engine: e, started: make(chan string, 16)}
	untilDone := func(ctx context.Context, task tasks.Task, with error) error {
		f.started <- task.ID
		<-ctx.Done()
		return errors.Join(refusal, with)
	}
	for _, d := range []tasks.Definition{
		{Type: "test.refused", Timeout: time.Minute, Run: func(context.Context, tasks.Task, tasks.Reporter) (any, error) {
			return nil, fmt.Errorf("while leaving /var/secret-path: %w", refusal)
		}},
		{Type: "test.failure_first", Timeout: time.Minute, Run: func(context.Context, tasks.Task, tasks.Reporter) (any, error) {
			return nil, errors.Join(refusal, &tasks.Failure{Code: "pool_missing", Message: "the pool does not exist"})
		}},
		// Stopped by its context, with a refusal beside it.
		{Type: "test.stopped", Cancellable: true, Timeout: time.Minute, Run: func(ctx context.Context, task tasks.Task, _ tasks.Reporter) (any, error) {
			return nil, untilDone(ctx, task, context.Canceled)
		}},
		{Type: "test.timed_out", Timeout: 20 * time.Millisecond, Run: func(ctx context.Context, task tasks.Task, _ tasks.Reporter) (any, error) {
			return nil, untilDone(ctx, task, nil)
		}},
		// A refusal of its own after a cancel request is its real outcome.
		{Type: "test.refused_after_cancel", Cancellable: true, Timeout: time.Minute, Run: func(ctx context.Context, task tasks.Task, _ tasks.Reporter) (any, error) {
			return nil, untilDone(ctx, task, nil)
		}},
	} {
		if err := e.Register(d); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantRefusal := func(name string, task tasks.Task) {
		t.Helper()
		got := task.Public().Error
		want := &models.TaskError{Code: models.CodeMoveRefused, Message: "the guest has snapshots", Details: map[string]any{"reason": "has_snapshots"}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the API shows %+v, want %+v", name, got, want)
		}
		var details string
		if err := db.QueryRow(`SELECT details FROM audit_log WHERE task_id = ? AND phase = 'finished'`, task.ID).Scan(&details); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(details, "tank/x@mine") || !strings.Contains(details, "has_snapshots") {
			t.Errorf("%s: the audit entry holds %s", name, details)
		}
	}
	cancel := func(typ string) string {
		t.Helper()
		task := f.submit(tasks.Request{Type: typ})
		f.waitStarted()
		if _, err := e.Cancel(context.Background(), task.ID, tasks.CancelRequest{Actor: andy}); err != nil {
			t.Fatal(err)
		}
		return task.ID
	}

	wantRefusal("a wrapped refusal", f.wait(f.submit(tasks.Request{Type: "test.refused"}).ID, models.TaskFailed))
	if !strings.Contains(log.String(), "while leaving /var/secret-path") {
		t.Error("the whole error is not in the log")
	}
	if got := f.wait(f.submit(tasks.Request{Type: "test.failure_first"}).ID, models.TaskFailed); got.ErrorCode != "pool_missing" {
		t.Errorf("a Failure beside it: %s", got.ErrorCode)
	}
	wantRefusal("a refusal after a cancel request", f.wait(cancel("test.refused_after_cancel"), models.TaskFailed))
	if got := f.wait(cancel("test.stopped"), models.TaskCancelled); got.ErrorCode != tasks.CodeCancelled || got.ErrorDetails["reason"] != nil {
		t.Errorf("beside a cancel: %s %v", got.ErrorCode, got.ErrorDetails)
	}
	if got := f.wait(f.submit(tasks.Request{Type: "test.timed_out"}).ID, models.TaskFailed); got.ErrorCode != tasks.CodeTimeout || got.ErrorDetails["reason"] != nil {
		t.Errorf("beside a timeout: %s %v", got.ErrorCode, got.ErrorDetails)
	}
	f.waitStarted()
	last := f.submit(tasks.Request{Type: "test.stopped"})
	f.waitStarted()
	sctx, scancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer scancel()
	if err := e.Shutdown(sctx); err != nil {
		t.Fatal(err)
	}
	if got := f.wait(last.ID, models.TaskInterrupted); got.ErrorCode != tasks.CodeAgentShutdown || got.ErrorDetails["reason"] != nil {
		t.Errorf("beside a shutdown: %s %v", got.ErrorCode, got.ErrorDetails)
	}
}
