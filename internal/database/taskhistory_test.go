package database

import (
	"context"
	"strings"
	"testing"
)

// Step 9a-2c, D1: a guest's newest tasks come newest first from the index
// tasks_resource, without a sort and without reading other resources'
// rows; the newest succeeded one is found past newer failures.
func TestResourceTasksNewestFirst(t *testing.T) {
	ctx := context.Background()
	db := migratedDB(t)
	store := NewTaskStore(db)
	g1, g2 := [2]string{"replication", "g-1"}, [2]string{"replication", "g-2"}
	addTask(t, db, "a-old-ok", "succeeded", "2026-12-01T00:00:00.000Z", g1, 0)
	addTask(t, db, "b-other", "succeeded", "2026-12-01T00:00:01.000Z", g2, 0)
	addTask(t, db, "c-fail", "failed", "2026-12-01T00:00:02.000Z", g1, 0)
	addTask(t, db, "d-cancel", "cancelled", "2026-12-01T00:00:03.000Z", g1, 0)
	addTask(t, db, "e-run", "running", "", g1, 0)
	// insertTask's type is x.y; it stands for guest.replicate.

	got, err := store.ResourceTasks(ctx, "replication", "g-1", "x.y", 3)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, x := range got {
		ids = append(ids, x.ID)
	}
	if strings.Join(ids, " ") != "e-run d-cancel c-fail" {
		t.Fatalf("newest first: %v", ids)
	}
	last, ok, err := store.LastSucceeded(ctx, "replication", "g-1", "x.y")
	if err != nil || !ok || last.ID != "a-old-ok" {
		t.Fatalf("last succeeded = %q %v %v", last.ID, ok, err)
	}
	if _, ok, _ := store.LastSucceeded(ctx, "replication", "g-3", "x.y"); ok {
		t.Fatal("a resource with no task has a succeeded one")
	}
	if _, err := store.ResourceTasks(ctx, "replication", "g-1", "x.y", 0); err == nil {
		t.Fatal("no limit was accepted")
	}

	// The plan: the index, and no temporary B-tree for the order.
	rows, err := db.QueryContext(ctx, `EXPLAIN QUERY PLAN `+resourceHistory+` ORDER BY rowid DESC LIMIT ?`, "replication", "g-1", "x.y", 3)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		plan = append(plan, detail)
	}
	p := strings.Join(plan, "; ")
	if !strings.Contains(p, "USING INDEX tasks_resource") || strings.Contains(p, "TEMP B-TREE") {
		t.Fatalf("query plan: %s", p)
	}
}
