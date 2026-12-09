package backup

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/greenbeanorg/skep/internal/hostops"
	"github.com/greenbeanorg/skep/pkg/models"
)

// found is one backup file and its header.
type found struct {
	file models.BackupFile
	hdr  Header
}

// List lists the backup files the directory holds (D12): only headers are
// read.
func (s *Service) List(ctx context.Context) (models.BackupList, error) {
	out := models.BackupList{NodeID: s.o.NodeID, NodeName: s.o.NodeName, Configured: s.o.Directory != "",
		Items: []models.BackupFile{}, Unfinished: []models.UnfinishedBackup{}}
	if !out.Configured {
		return out, nil
	}
	d, err := s.open()
	c := s.LastCheck()
	out.Directory = &c
	if err != nil {
		return out, nil
	}
	defer d.Close()
	files, unfinished := s.scan(ctx, d)
	for _, f := range files {
		out.Items = append(out.Items, f.file)
	}
	out.Unfinished = append(out.Unfinished, unfinished...)
	return out, nil
}

// scan reads the directory's top level and each per-guest subdirectory,
// one level, and marks duplicates.
func (s *Service) scan(ctx context.Context, d *Dir) ([]found, []models.UnfinishedBackup) {
	var files []found
	unfinished := []models.UnfinishedBackup{}
	var walk func(dir *Dir, prefix string, top bool)
	walk = func(dir *Dir, prefix string, top bool) {
		ents, err := dir.Entries()
		if err != nil {
			s.log.Warn("backup: could not list a directory", "directory", dir.Path(), "error", err)
			return
		}
		for _, e := range ents {
			if ctx.Err() != nil {
				return
			}
			rel := path.Join(prefix, e.Name)
			switch {
			case e.Dir && top && hostops.ValidID(e.Name):
				sub, err := dir.Sub(e.Name)
				if err != nil {
					s.log.Warn("backup: skipped a subdirectory that is not safe", "directory", rel, "error", err)
					continue
				}
				walk(sub, rel, false)
				sub.Close()
			case e.Regular && strings.HasSuffix(e.Name, FileSuffix+PartialSuffix):
				unfinished = append(unfinished, models.UnfinishedBackup{Path: rel, SizeBytes: e.Size, Modified: e.Modified})
			case e.Regular && strings.HasSuffix(e.Name, FileSuffix):
				files = append(files, readEntry(dir, e, rel))
			}
		}
	}
	walk(d, "", true)
	ids := map[string]int{}
	for _, f := range files {
		if f.file.BackupID != "" {
			ids[f.file.BackupID]++
		}
	}
	for i := range files {
		files[i].file.Duplicate = ids[files[i].file.BackupID] > 1
	}
	sort.Slice(files, func(i, j int) bool { return files[i].file.Path < files[j].file.Path })
	sort.Slice(unfinished, func(i, j int) bool { return unfinished[i].Path < unfinished[j].Path })
	return files, unfinished
}

func readEntry(dir *Dir, e Entry, rel string) found {
	out := found{file: models.BackupFile{Path: rel, SizeBytes: e.Size, Modified: e.Modified}}
	f, size, err := dir.OpenFile(e.Name)
	if err != nil {
		out.file.Error = err.Error()
		return out
	}
	defer f.Close()
	out.file.SizeBytes = size
	h, err := ReadHeader(f)
	if err != nil {
		out.file.Error = err.Error()
		return out
	}
	created := h.Created
	out.hdr = h
	out.file.BackupID, out.file.GuestID, out.file.Kind, out.file.Name = h.BackupID, h.GuestID, h.Kind, h.Name
	out.file.Created, out.file.NodeID, out.file.NodeName, out.file.Version = &created, h.NodeID, h.NodeName, h.Version
	out.file.Snapshot, out.file.Datasets = h.Snapshot, h.Datasets
	return out
}

// find finds the backup with the ID: none is 404, two are duplicate
// (D15).
func (s *Service) find(ctx context.Context, d *Dir, backupID string) (found, error) {
	files, _ := s.scan(ctx, d)
	var hits []found
	for _, f := range files {
		if f.file.BackupID == backupID {
			hits = append(hits, f)
		}
	}
	switch len(hits) {
	case 0:
		return found{}, fmt.Errorf("no backup %s in the backup directory %s: %w", backupID, d.Path(), models.ErrNotFound)
	case 1:
		return hits[0], nil
	}
	var paths []string
	for _, h := range hits {
		paths = append(paths, h.file.Path)
	}
	return found{}, models.RestoreRefused(models.ReasonDuplicate, "more than one file holds the backup "+backupID+" ("+
		strings.Join(paths, ", ")+"); keep one", map[string]any{"backup_id": backupID, "files": paths})
}

// openRel opens a file by its path relative to the directory: at the top
// or one subdirectory down.
func openRel(d *Dir, rel string) (*Dir, string, error) {
	dir, name := path.Split(rel)
	dir = strings.TrimSuffix(dir, "/")
	if dir == "" {
		return nil, name, nil
	}
	sub, err := d.Sub(dir)
	return sub, name, err
}
