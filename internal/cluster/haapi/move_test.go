package haapi

import (
	"encoding/json"
	"testing"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
)

// D7: who may write each of a move's entries.
func TestMoveActors(t *testing.T) {
	data := func(phase, result string) json.RawMessage {
		b, _ := json.Marshal(MovingData{GuestID: "g", MoveID: "m", Phase: phase, Result: result})
		return b
	}
	for _, c := range []struct {
		typ, actor string
		data       json.RawMessage
		want       bool
	}{
		{clusterstate.TypeGuestMoving, "user:andy", data("started", ""), true},
		{clusterstate.TypeGuestMoving, ActorMove, data("started", ""), false},
		{clusterstate.TypeGuestMoving, "user:andy", data("ended", "aborted"), true},
		{clusterstate.TypeGuestMoving, ActorMove, data("ended", "aborted"), true},
		{clusterstate.TypeGuestMoving, ActorMove, data("ended", "completed"), true},
		{clusterstate.TypeGuestMoving, "user:andy", data("ended", "completed"), false},
		{clusterstate.TypeGuestMoving, ActorReplication, data("ended", "aborted"), false},
		{clusterstate.TypeGuestMoving, "user:andy", json.RawMessage(`{"guest_id":"g","origin":"x"}`), false},
		{clusterstate.TypeGuestOwner, ActorMove, json.RawMessage(`{}`), true},
		{clusterstate.TypeGuestOwner, "user:andy", json.RawMessage(`{}`), false},
		{clusterstate.TypeGuestActivated, ActorMove, json.RawMessage(`{}`), true},
		{clusterstate.TypeGuestActivated, "user:andy", json.RawMessage(`{}`), false},
		{clusterstate.TypeGuestReplication, ActorMove, json.RawMessage(`{}`), false},
	} {
		if got := ValidMoveActor(c.typ, c.actor, c.data); got != c.want {
			t.Errorf("%s by %s (%s): %v, want %v", c.typ, c.actor, c.data, got, c.want)
		}
	}
	for _, typ := range []string{clusterstate.TypeGuestMoving, clusterstate.TypeGuestOwner, clusterstate.TypeGuestActivated} {
		if !IsWriteType(typ) {
			t.Errorf("%s is not an ha-write type", typ)
		}
	}
	if IsWriteType(clusterstate.TypeGuestRemove) {
		t.Error("guest.remove is an ha-write type")
	}
}

// D7: the origin is never in the body; guest.owner's from is the writer.
func TestMoveEntries(t *testing.T) {
	e, err := Entry(clusterstate.TypeGuestOwner, json.RawMessage(`{"guest_id":"g","to":"b","reason":"move","move_id":"m","base":"skep-repl-4"}`), "a")
	if err != nil || e != (clusterstate.GuestOwner{GuestID: "g", From: "a", To: "b", Reason: "move", MoveID: "m", Base: "skep-repl-4"}) {
		t.Fatalf("%+v %v", e, err)
	}
	for _, c := range []struct{ typ, body string }{
		{clusterstate.TypeGuestOwner, `{"guest_id":"g","from":"x","to":"b","reason":"move","move_id":"m","base":"skep-repl-4"}`},
		{clusterstate.TypeGuestMoving, `{"guest_id":"g","move_id":"m","phase":"started","origin":"x"}`},
		{clusterstate.TypeGuestActivated, `{"guest_id":"g","move_id":"m","index":3}`},
	} {
		if _, err := Entry(c.typ, json.RawMessage(c.body), "a"); err == nil {
			t.Errorf("%s accepted %s", c.typ, c.body)
		}
	}
	e, err = Entry(clusterstate.TypeGuestMoving, json.RawMessage(`{"guest_id":"g","move_id":"m","phase":"ended","result":"aborted","detail":"x"}`), "a")
	if err != nil || e != (clusterstate.GuestMoving{GuestID: "g", MoveID: "m", Phase: "ended", Result: "aborted", Detail: "x"}) {
		t.Fatalf("%+v %v", e, err)
	}
	e, err = Entry(clusterstate.TypeGuestActivated, json.RawMessage(`{"guest_id":"g","move_id":"m"}`), "b")
	if err != nil || e != (clusterstate.GuestActivated{GuestID: "g", MoveID: "m"}) {
		t.Fatalf("%+v %v", e, err)
	}
}
