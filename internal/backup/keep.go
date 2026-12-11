package backup

import (
	"sort"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/pkg/models"
)

// Keep N (ADR 0014 B12.2, B12.3; step 9a-3c, D8). After a backup asked
// with keep N has renamed its file into place and synced the directory,
// the newest N of the guest's backup files stay and the older ones are
// removed. Only candidates are counted or removed: the regular files
// directly in <directory>/<guest ID>/ named *.skepbak whose header parses,
// names this guest, and whose name is exactly the one FileName gives the
// header's name, time and backup ID. A file at the directory's top level,
// another guest's file, a renamed file, a header that does not parse, a
// directory, a link, a .partial: never counted, never removed. Headers
// only are read. The file the task has just written always stays.

// candidate is one of keep N's candidates.
type candidate struct {
	name, backupID string
	created        time.Time
	bytes          int64
}

// applyKeep runs keep N in the guest's subdirectory g. It never fails the
// backup: what it could not do is in the result and the log.
func (s *Service) applyKeep(g *Dir, guestID, written string, keep int) *models.BackupKeep {
	out := &models.BackupKeep{Keep: keep, Removed: []models.BackupKeepRemoved{}}
	ents, err := g.Entries()
	if err != nil {
		out.Problem = "the guest's backup subdirectory could not be listed; nothing was removed: " + err.Error()
		s.log.Warn("backup: keep N: the guest's subdirectory could not be listed; nothing was removed",
			"directory", g.Path(), "error", err)
		return out
	}
	var cands []candidate
	for _, e := range ents {
		c, ok := keepCandidate(g, e, guestID)
		if !ok {
			out.LeftAlone++
			continue
		}
		cands = append(cands, c)
	}
	sort.Slice(cands, func(i, j int) bool {
		if !cands[i].created.Equal(cands[j].created) {
			return cands[i].created.After(cands[j].created)
		}
		return cands[i].backupID < cands[j].backupID
	})
	removed := false
	for i, c := range cands {
		if i < keep || c.name == written {
			continue
		}
		if err := g.RemoveBackup(c.name); err != nil {
			out.NotRemoved = append(out.NotRemoved, models.BackupKeepFailed{File: guestID + "/" + c.name, Error: err.Error()})
			s.log.Error("backup: keep N could not remove a backup file", "file", guestID+"/"+c.name, "error", err)
			continue
		}
		removed = true
		out.Removed = append(out.Removed, models.BackupKeepRemoved{File: guestID + "/" + c.name, BackupID: c.backupID, Bytes: c.bytes})
		s.log.Info("backup: keep N removed an older backup", "guest_id", guestID, "file", c.name, "backup_id", c.backupID, "keep", keep)
	}
	if removed {
		if err := g.Sync(); err != nil {
			s.log.Warn("backup: keep N: the subdirectory could not be synced", "directory", g.Path(), "error", err)
		}
	}
	return out
}

// keepCandidate reads one entry's header and says whether it is keep N's
// candidate.
func keepCandidate(g *Dir, e Entry, guestID string) (candidate, bool) {
	if !e.Regular || !strings.HasSuffix(e.Name, FileSuffix) || !fileRE.MatchString(e.Name) {
		return candidate{}, false
	}
	f, size, err := g.OpenFile(e.Name)
	if err != nil {
		return candidate{}, false
	}
	defer f.Close()
	h, err := ReadHeader(f)
	if err != nil || h.GuestID != guestID || h.BackupID == "" || FileName(h.Name, h.Created, h.BackupID) != e.Name {
		return candidate{}, false
	}
	return candidate{name: e.Name, backupID: h.BackupID, created: h.Created, bytes: size}, true
}
