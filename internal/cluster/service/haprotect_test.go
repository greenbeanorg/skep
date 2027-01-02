package service

import (
	"strings"
	"testing"

	"github.com/greenbeanorg/skep/internal/cluster/clusterstate"
)

// D18: what makes an HA guest unprotected.
func TestWhyUnprotected(t *testing.T) {
	view := clusterstate.View{Members: []clusterstate.Member{{ID: "n2", Name: "star", State: clusterstate.StateMember},
		{ID: "n3", Name: "lang", State: clusterstate.StateJoining}}}
	ready := func(target string, ok bool, missing ...string) clusterstate.GuestSettings {
		return clusterstate.GuestSettings{Replication: &clusterstate.Replication{Target: target},
			ReplicaReady: []clusterstate.ReplicaReady{{Target: target, Ready: ok, MissingBridges: missing}}}
	}
	for want, c := range map[string]struct {
		s      clusterstate.GuestSettings
		voters int
	}{
		"":                        {ready("n2", true), 3},
		"not replicated":          {clusterstate.GuestSettings{}, 3},
		"lang is not a member":    {ready("n3", true), 3},
		"n9 is not a member":      {ready("n9", true), 3},
		"star is not ready":       {ready("n2", false), 3},
		"star lacks bridges":      {ready("n2", true, "bridge1"), 3},
		"2 voters and HA needs 3": {ready("n2", true), 2},
	} {
		got := whyUnprotected(clusterstate.HAGuest{Settings: c.s}, view, c.voters)
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("%q: got %q", want, got)
		}
	}
}
