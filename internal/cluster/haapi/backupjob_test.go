package haapi

import (
	"encoding/json"
	"testing"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
)

// V2 (step 9a-3c, D4): guest.backup_job takes user:NAME only, and its data
// is built strictly from guest_id, enabled and keep.
func TestBackupJobEntry(t *testing.T) {
	for actor, want := range map[string]bool{"user:andy": true, "skep:backup": false, ActorReplication: false, "system": false, "user:": false} {
		if ValidActor(clusterstate.TypeGuestBackupJob, actor) != want {
			t.Fatalf("actor %q: want %v", actor, want)
		}
	}
	d, err := Entry(clusterstate.TypeGuestBackupJob, json.RawMessage(`{"guest_id":"g","enabled":true,"keep":7}`), "node-a")
	if err != nil || d != (clusterstate.GuestBackupJob{GuestID: "g", Enabled: true, Keep: 7}) {
		t.Fatalf("entry: %+v %v", d, err)
	}
	for _, bad := range []string{`{"guest_id":"g","enabled":true,"keep":7,"origin":"x"}`, `{"guest_id":"g","enabled":"yes"}`, `{} {}`} {
		if _, err := Entry(clusterstate.TypeGuestBackupJob, json.RawMessage(bad), "node-a"); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	var a Answer
	if err := json.Unmarshal([]byte(`{"current":true,"guests":[{"id":"g","backup_job":{"keep":3},"later_field":1}]}`), &a); err != nil ||
		a.Guests[0].BackupJob == nil || a.Guests[0].BackupJob.Keep != 3 {
		t.Fatalf("answer: %+v %v", a, err)
	}
}
