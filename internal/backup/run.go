package backup

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/greenbeanorg/skep/internal/agentproto"
	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/internal/replication"
	"github.com/greenbeanorg/skep/internal/tasks"
	"github.com/greenbeanorg/skep/pkg/models"
)

// parts is the datasets of a guest in the file's order: its top, then its
// ZFS disks by slot.
func parts(def replication.Definition, pool string) []models.BackupDataset {
	out := []models.BackupDataset{{Role: "root", Type: "filesystem", Pool: pool}}
	var slots []int
	if def.VM != nil {
		for _, d := range def.VM.Disks {
			if d.Media == "" {
				slots = append(slots, d.Slot)
			}
		}
	}
	slices.Sort(slots)
	for _, n := range slots {
		out = append(out, models.BackupDataset{Role: "disk" + strconv.Itoa(n), Type: "volume", Pool: pool})
	}
	return out
}

func guestName(def replication.Definition) string {
	if def.VM != nil {
		return def.VM.Name
	}
	if def.Container != nil {
		return def.Container.Name
	}
	return ""
}

// runBackup is guest.backup (D9).
func (s *Service) runBackup(ctx context.Context, task tasks.Task, report tasks.Reporter) (any, error) {
	var p models.BackupRequest
	if err := json.Unmarshal(task.Payload, &p); err != nil {
		return nil, err
	}
	sess, err := s.register(p.GuestID, task.ID, models.BackupRefused)
	if err != nil {
		return nil, failure(err)
	}
	defer s.unregister(p.GuestID, sess)
	if s.o.Ops.Backup == nil {
		return nil, failure(models.BackupRefused(models.ReasonInvalid, "backups are not available on this host", nil))
	}
	start := s.o.Now().UTC().Truncate(time.Second)
	def, pool, err := s.backupable(ctx, p, refuseBackup)
	if err != nil {
		return nil, failure(err)
	}
	d, err := s.open()
	if err != nil {
		return nil, failure(dirRefusal(err, models.BackupRefused))
	}
	defer d.Close()
	g, err := d.GuestDir(p.GuestID)
	if err != nil {
		return nil, failure(dirRefusal(err, models.BackupRefused))
	}
	defer g.Close()
	s.removePartials(g)

	owner := hostops.Owner{Kind: p.Kind, ID: p.GuestID}
	report.Progress("taking the backup snapshot", nil)
	if err := s.o.Ops.Backup.TakeBackupSnapshot(ctx, pool, owner, task.ID); err != nil {
		s.dropSnapshot(pool, owner, task.ID)
		return nil, s.step("take the backup snapshot", err)
	}
	defer s.dropSnapshot(pool, owner, task.ID)
	list := parts(def, pool)
	var need int64
	for _, ds := range list {
		n, err := s.o.Ops.Backup.BackupSendSize(ctx, pool, owner, RelOf(ds.Role), task.ID)
		if err != nil {
			return nil, s.step("size the stream of "+ds.Role, err)
		}
		need += n
	}
	free, err := d.FreeBytes()
	if err != nil {
		return nil, s.step("read the directory's free space", err)
	}
	if need > free {
		return nil, failure(models.BackupRefused(models.ReasonNoSpace, "the backup needs "+strconv.FormatInt(need, 10)+
			" bytes and the backup directory has "+strconv.FormatInt(free, 10)+" free", map[string]any{"needed_bytes": need, "free_bytes": free}))
	}
	rawDef, err := json.Marshal(def)
	if err != nil {
		return nil, err
	}
	name := FileName(guestName(def), start, task.ID)
	hdr := Header{Format: Format, BackupID: task.ID, GuestID: p.GuestID, Kind: p.Kind, Name: guestName(def), Created: start,
		NodeID: s.o.NodeID, NodeName: s.o.NodeName, Version: agentproto.BuildID(), Snapshot: hostops.BackupPrefix + task.ID,
		Datasets: list, Definition: rawDef}
	written, size, err := s.write(ctx, g, name, hdr, pool, owner, task.ID, report)
	if err != nil {
		return nil, err
	}
	s.log.Info("guest backed up", "guest_id", p.GuestID, "file", name, "bytes", size)
	res := models.BackupResult{BackupID: task.ID, GuestID: p.GuestID, File: p.GuestID + "/" + name, SizeBytes: size,
		Datasets: written, Seconds: s.o.Now().Sub(start).Seconds()}
	if p.Keep > 0 {
		// Keep N (step 9a-3c, D8): after the file is in place and the
		// directory synced; whatever it does, the backup has succeeded.
		report.Progress("keep N", map[string]any{"keep": p.Keep})
		res.Keep = s.applyKeep(g, p.GuestID, name, p.Keep)
	}
	return res, nil
}

// write writes the file as <name>.partial, makes it durable and renames
// it into place; on any failure the .partial is removed.
func (s *Service) write(ctx context.Context, g *Dir, name string, hdr Header, pool string, owner hostops.Owner, id string,
	report tasks.Reporter) ([]models.BackupDataset, int64, error) {
	partial := name + PartialSuffix
	f, err := g.Create(partial)
	if err != nil {
		return nil, 0, s.step("create the file", err)
	}
	done := false
	defer func() {
		if !done {
			f.Close()
			if err := g.RemovePartial(partial); err != nil {
				s.log.Error("backup: could not remove the unfinished file", "file", partial, "error", err)
			}
		}
	}()
	bw := bufio.NewWriterSize(f, 1<<20)
	cw := &countWriter{w: bw}
	w, err := NewWriter(cw, hdr)
	if err != nil {
		return nil, 0, s.step("write the header", err)
	}
	out := slices.Clone(hdr.Datasets)
	for i, ds := range hdr.Datasets {
		report.Progress("writing "+ds.Role, map[string]any{"part": i + 1, "parts": len(hdr.Datasets)})
		n, err := w.WritePart(PartHeader{Role: ds.Role, Type: ds.Type}, func(wr io.Writer) error {
			return s.o.Ops.Backup.BackupSend(ctx, pool, owner, RelOf(ds.Role), id, wr)
		})
		if err != nil {
			return nil, 0, s.step("write "+ds.Role, err)
		}
		out[i].Bytes = n
	}
	if err := w.Close(); err != nil {
		return nil, 0, s.step("write the trailer", err)
	}
	if err := bw.Flush(); err != nil {
		return nil, 0, s.step("write the file", err)
	}
	if err := f.Sync(); err != nil {
		return nil, 0, s.step("sync the file", err)
	}
	if err := f.Close(); err != nil {
		return nil, 0, s.step("close the file", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if err := g.Rename(partial, name); err != nil {
		return nil, 0, s.step("rename the file into place", err)
	}
	done = true
	if err := g.Sync(); err != nil {
		return nil, 0, s.step("sync the directory", err)
	}
	return out, cw.n, nil
}

type countWriter struct {
	w io.Writer
	n int64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// dropSnapshot destroys the backup snapshot, with its own context: the
// task's may be why it runs.
func (s *Service) dropSnapshot(pool string, owner hostops.Owner, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()
	if err := s.o.Ops.Backup.DropBackupSnapshot(ctx, pool, owner, id); err != nil {
		s.log.Error("backup: could not destroy the backup snapshot; the agent's next start destroys it",
			"guest_id", owner.ID, "backup_id", id, "error", err)
	}
}

// removePartials removes the guest's .partial files an earlier run left
// (D9): the agent's own, in the guest's subdirectory.
func (s *Service) removePartials(g *Dir) {
	ents, err := g.Entries()
	if err != nil {
		s.log.Warn("backup: could not list the guest's backup subdirectory", "directory", g.Path(), "error", err)
		return
	}
	for _, e := range ents {
		if e.Regular && strings.HasSuffix(e.Name, FileSuffix+PartialSuffix) && partialRE.MatchString(e.Name) {
			if err := g.RemovePartial(e.Name); err != nil {
				s.log.Warn("backup: could not remove an unfinished file", "file", e.Name, "error", err)
			} else {
				s.log.Info("backup: removed an unfinished file of an earlier backup", "file", e.Name)
			}
		}
	}
}
