package haapi

import (
	"encoding/json"
	"testing"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
)

// D1: guest.ha takes user:NAME; skep:ha may only turn it off; the data is
// read strictly.
func TestGuestHAEntry(t *testing.T) {
	on, off := json.RawMessage(`{"guest_id":"g","on":true}`), json.RawMessage(`{"guest_id":"g","on":false}`)
	for _, c := range []struct {
		actor string
		data  json.RawMessage
		want  bool
	}{
		{"user:andy", on, true}, {"user:andy", off, true}, {ActorHA, off, true}, {ActorHA, on, false},
		{ActorMove, off, false}, {ActorReplication, off, false}, {"system", off, false}, {"user:", on, false},
		{ActorHA, json.RawMessage(`{"guest_id":"g","on":false,"x":1}`), false},
	} {
		got := ValidActor(clusterstate.TypeGuestHA, c.actor) && ValidMoveActor(clusterstate.TypeGuestHA, c.actor, c.data)
		if got != c.want {
			t.Fatalf("actor %q data %s: %v, want %v", c.actor, c.data, got, c.want)
		}
	}
	d, err := Entry(clusterstate.TypeGuestHA, on, "node-a")
	if err != nil || d != (clusterstate.GuestHA{GuestID: "g", On: true}) {
		t.Fatalf("entry: %+v %v", d, err)
	}
	for _, bad := range []string{`{"guest_id":"g","on":true,"origin":"x"}`, `{"guest_id":"g","on":"yes"}`, `{} {}`} {
		if _, err := Entry(clusterstate.TypeGuestHA, json.RawMessage(bad), "node-a"); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
	var a Answer
	if err := json.Unmarshal([]byte(`{"epoch":2,"guests":[{"id":"g","ha":{"on":true}},{"id":"h"}]}`), &a); err != nil ||
		a.Epoch != 2 || !a.Guests[0].HighlyAvailable() || a.Guests[1].HighlyAvailable() {
		t.Fatalf("answer: %+v %v", a, err)
	}
}
