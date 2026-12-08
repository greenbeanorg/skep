package database

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

func TestReplicaStore(t *testing.T) {
	ctx := context.Background()
	db := migratedDB(t)
	s := NewReplicaStore(db)
	const g = "4d219062-9fe6-450d-a974-a22286376368"
	if _, ok, err := s.Replica(ctx, g); ok || err != nil {
		t.Fatalf("empty: %v %v", ok, err)
	}
	// ready needs a base and a definition; replacing needs pending.
	for _, bad := range []ReplicaRecord{
		{GuestID: g, Kind: "vm", State: models.ReplicaReady},
		{GuestID: g, Kind: "vm", State: models.ReplicaReplacing},
		{GuestID: g, Kind: "template", State: models.ReplicaReceiving},
		{GuestID: g, Kind: "vm", State: "lost"},
	} {
		if err := s.PutReplica(ctx, bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	base := models.ReplicaBase{Snapshot: "skep-repl-1", GUIDs: map[string]string{"": "1", "disk0": "2"}}
	at := time.Date(2026, 12, 7, 23, 0, 0, 0, time.UTC)
	r := ReplicaRecord{GuestID: g, Kind: "vm", State: models.ReplicaReady, Base: &base, Definition: json.RawMessage(`{"kind":"vm"}`),
		MACs: []string{"58:9c:fc:00:00:01"}, OriginNode: "n-1", ReceivedAt: at, Bytes: 212758736}
	if err := s.PutReplica(ctx, r); err != nil {
		t.Fatal(err)
	}
	r.State = models.ReplicaReplacing
	r.Pending = &ReplicaCopy{Base: models.ReplicaBase{Snapshot: "skep-repl-2", GUIDs: map[string]string{"": "3"}}, Definition: json.RawMessage(`{}`)}
	if err := s.PutReplica(ctx, r); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Replica(ctx, g)
	if err != nil || !ok || got.State != models.ReplicaReplacing || !got.Base.Same(base) || got.Pending.Base.Snapshot != "skep-repl-2" ||
		!got.ReceivedAt.Equal(at) || got.Bytes != 212758736 || got.MACs[0] != "58:9c:fc:00:00:01" {
		t.Fatalf("round trip = %+v, %v", got, err)
	}
	if list, err := s.Replicas(ctx); err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}
	if owner, err := s.GuestExists(ctx, g); err != nil || owner {
		t.Fatalf("GuestExists = %v, %v", owner, err)
	}
	if err := s.MACHeld(ctx, "58:9c:fc:00:00:01"); err != nil {
		t.Fatalf("MACHeld = %v", err)
	}
	if err := s.DeleteReplica(ctx, g); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Replica(ctx, g); ok {
		t.Fatal("not deleted")
	}
}
