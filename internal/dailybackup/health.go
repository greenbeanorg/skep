package dailybackup

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// maxNamed is how many guests the health check names (D22).
const maxNamed = 5

// Health is the check backup_jobs (D22): not critical, memory only. It
// names each guest whose daily backups failed at least once in a row, at
// most five, then how many more. A guest that waits is not named.
func (s *Service) Health(context.Context) string {
	type bad struct{ id, name, reason string }
	var list []bad
	s.mu.Lock()
	for id, p := range s.plan {
		if p.fails() < 1 {
			continue
		}
		reason := p.refusal
		if l := p.st.LastDaily; reason == "" || (l != nil && l.FinishedAt != nil && l.FinishedAt.After(p.refusedAt)) {
			if l != nil {
				reason = l.Reason
				if reason == "" {
					reason = l.ErrorCode
				}
			}
		}
		if reason == "" {
			reason = "unknown"
		}
		list = append(list, bad{id, p.name, reason})
	}
	s.mu.Unlock()
	if len(list) == 0 {
		return ""
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].name != list[j].name {
			return list[i].name < list[j].name
		}
		return list[i].id < list[j].id
	})
	var parts []string
	for i, b := range list {
		if i == maxNamed {
			parts = append(parts, fmt.Sprintf("and %d more", len(list)-maxNamed))
			break
		}
		name := b.name
		if name == "" {
			name = b.id
		}
		parts = append(parts, fmt.Sprintf("%s: the last daily backup failed (%s)", name, b.reason))
	}
	return "daily backups: " + strings.Join(parts, "; ")
}
