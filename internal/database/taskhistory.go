package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// resourceHistory is the newest tasks of one type on one resource. The
// index tasks_resource holds (resource_type, resource_id, rowid), and a
// rowid only grows, so ORDER BY rowid DESC walks one resource's entries
// newest first without a sort and LIMIT ends the walk: the lookup reads
// that resource's rows, never the whole table (step 9a-2c, D1).
const resourceHistory = `SELECT ` + taskColumns + ` FROM tasks
	WHERE resource_type = ? AND resource_id = ? AND type = ?`

// ResourceTasks returns up to limit tasks of type typ on a resource,
// newest first.
func (s *TaskStore) ResourceTasks(ctx context.Context, resourceType, resourceID, typ string, limit int) ([]tasks.Task, error) {
	if limit < 1 {
		return nil, errors.New("database: a resource history needs a limit")
	}
	rows, err := s.db.QueryContext(ctx, resourceHistory+` ORDER BY rowid DESC LIMIT ?`, resourceType, resourceID, typ, limit)
	if err != nil {
		return nil, fmt.Errorf("database: resource tasks: %w", err)
	}
	defer rows.Close()
	var out []tasks.Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("database: resource tasks: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("database: resource tasks: %w", err)
	}
	return out, nil
}

// LastSucceeded returns the newest succeeded task of type typ on a
// resource, if any. It walks the same index, reading the newer tasks of
// that resource first.
func (s *TaskStore) LastSucceeded(ctx context.Context, resourceType, resourceID, typ string) (tasks.Task, bool, error) {
	return getTask(ctx, s.db, `resource_type = ? AND resource_id = ? AND type = ? AND status = ? ORDER BY rowid DESC LIMIT 1`,
		resourceType, resourceID, typ, string(models.TaskSucceeded))
}
