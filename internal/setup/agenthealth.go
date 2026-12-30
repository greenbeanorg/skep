package setup

import (
	"context"
	"encoding/json"
	"io"
	"sort"

	"github.com/greenbeanorg/skep/pkg/models"
)

// AgentHealth is the agent's health as setup reads it: the document's
// status and the checks that report a problem, by name. The checks'
// texts are not read: setup decides from names and the critical flag
// alone (step 8f-2 fix round, F1).
type AgentHealth struct {
	Status   string
	Problems []HealthProblem // sorted by name
}

// HealthProblem is one check of the agent that reports a problem.
type HealthProblem struct {
	Name     string
	Critical bool
}

// DegradedOnlyByAcceptedChecks reports whether the health is degraded
// by checks an upgrade accepts and nothing else: the status is degraded,
// and every check that reports a problem is the maintenance check or the
// backup check (review fix J2), not critical.
func (h AgentHealth) DegradedOnlyByAcceptedChecks() bool {
	if h.Status != models.HealthDegraded || len(h.Problems) == 0 {
		return false
	}
	for _, p := range h.Problems {
		if !acceptedCheck(p.Name) || p.Critical {
			return false
		}
	}
	return true
}

// acceptedCheck reports whether a failing agent check, not critical,
// leaves an upgrade complete: maintenance mode stays across it (D19 of
// step 8f-2), a backup directory that fails its check refuses only the
// node's backups and restores (ADR 0014 amendment 5), and set-aside
// copies wait for an administrator's discard (amendment 6, D16). The three
// checks of HA (amendment 13) name a setting, a guest that stays stopped,
// and a mark that waits for root; an upgrade changes none of them.
func acceptedCheck(name string) bool {
	switch name {
	case models.CheckMaintenance, models.CheckBackup, models.CheckSetAside,
		models.CheckHAWatchdog, models.CheckGuestElsewhere, models.CheckHAFlag:
		return true
	}
	return false
}

// Health implements Agent.
func (s SocketAgent) Health(ctx context.Context) (AgentHealth, error) {
	resp, err := s.get(ctx, "/health")
	if err != nil {
		return AgentHealth{}, err
	}
	defer resp.Body.Close()
	// Only the fields setup decides from; a check's "error" text is
	// deliberately not decoded.
	var doc struct {
		Status string `json:"status"`
		Checks map[string]struct {
			Status   string `json:"status"`
			Critical bool   `json:"critical"`
		} `json:"checks"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return AgentHealth{}, err
	}
	h := AgentHealth{Status: doc.Status}
	for name, c := range doc.Checks {
		if c.Status != models.HealthOK {
			h.Problems = append(h.Problems, HealthProblem{Name: name, Critical: c.Critical})
		}
	}
	sort.Slice(h.Problems, func(i, j int) bool { return h.Problems[i].Name < h.Problems[j].Name })
	return h, nil
}
