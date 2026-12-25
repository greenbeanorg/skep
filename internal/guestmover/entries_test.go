package guestmover

import (
	"fmt"
	"testing"

	"github.com/greenbeanorg/skep/internal/cluster/haapi"
)

// Amendment 11: only a code proven to mean that nothing was written says so.
func TestNothingWritten(t *testing.T) {
	for code, want := range map[string]bool{
		"no_leader": true, "not_leader": true, "not_committed": true,
		"unavailable": false, "removed": false, "outcome_unknown": false, "internal_error": false, "joining": false, "": false, "a later code": false,
	} {
		if got := nothingWritten(fmt.Errorf("write: %w", &haapi.Error{HTTPStatus: 503, Code: code})); got != want {
			t.Errorf("%q: %v, want %v", code, got, want)
		}
	}
	if nothingWritten(haapi.ErrNoAnswer) {
		t.Error("no answer counts as nothing written")
	}
}
