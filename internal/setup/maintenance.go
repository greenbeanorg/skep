package setup

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// MaintenanceStatus is the agent's answer of its maintenance-get operation
// (ADR 0013 amendment 12): since when and by whom only while it is on.
type MaintenanceStatus struct {
	Enabled   bool       `json:"enabled"`
	Since     *time.Time `json:"since"`
	ChangedBy string     `json:"changed_by"`
}

// String is the state as skep-setup check prints it.
func (m MaintenanceStatus) String() string {
	if !m.Enabled {
		return "not in maintenance mode"
	}
	since := "an unknown time"
	if m.Since != nil {
		since = m.Since.UTC().Format(time.RFC3339)
	}
	return Clean(fmt.Sprintf("in maintenance mode since %s (by %s)", since, m.ChangedBy))
}

// Maintenance implements Agent.
func (s SocketAgent) Maintenance(ctx context.Context) (MaintenanceStatus, error) {
	var m MaintenanceStatus
	resp, err := s.get(ctx, "/maintenance")
	if err != nil {
		return m, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return m, &AgentError{Status: resp.StatusCode, Code: "", Message: "the maintenance mode cannot be read"}
	}
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&m)
	return m, err
}
