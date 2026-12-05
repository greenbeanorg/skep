package auth_test

import (
	"context"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/internal/auth"
)

// Step 8g-2, D23 and D29 (k): skep-api is unchanged by a restore. After
// "db restore" and a start, its user copy takes the backup's users from
// the new cluster ID: a user made after the backup is gone, every session
// ends, and a user from the backup logs in with the backup's password.
func TestRestoreReplacesAPIUsers(t *testing.T) {
	f := newFixture(t)
	f.create(t, "root-admin", auth.RoleAdmin)
	early := f.create(t, "early", auth.RoleOperator)
	raw := f.node.Backup(t)
	old := f.node.ClusterID
	late := f.create(t, "late", auth.RoleOperator)
	f.addSession(t, early.ID, auth.CookieSession, "192.0.2.10")
	f.addSession(t, late.ID, auth.CookieSession, "192.0.2.11")
	f.node.Restore(t, raw)
	if f.node.ClusterID == old {
		t.Fatal("the cluster ID did not change")
	}
	ctx := context.Background()
	deadline := time.Now().Add(30 * time.Second)
	for {
		cs, err := f.store.CopyState(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if cs.ClusterID == f.node.ClusterID {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the copy still holds cluster %s", cs.ClusterID)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := f.store.UserByID(ctx, late.ID); err == nil {
		t.Fatal("the user made after the backup is still in the copy")
	}
	if _, err := f.store.UserByID(ctx, early.ID); err != nil {
		t.Fatalf("the backup's user: %v", err)
	}
	if f.sessions(t, early.ID) != 0 || f.sessions(t, late.ID) != 0 {
		t.Fatal("sessions survived the restore")
	}
	if _, err := f.authn.Login(ctx, auth.LoginRequest{Username: "early", Password: goodPassword, Kind: auth.CookieSession, SourceIP: "192.0.2.12"}); err != nil {
		t.Fatalf("login with the backup's password: %v", err)
	}
}
