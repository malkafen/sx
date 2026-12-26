package resurrect

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type snapFile struct {
	path     string
	at       time.Time
	modified time.Time
	size     int64
}

// list returns the snapshot files, oldest first.
func (s *Store) list() ([]snapFile, error) {
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil, err
	}
	var out []snapFile
	for _, e := range ents {
		n := e.Name()
		if !e.Type().IsRegular() || !strings.HasPrefix(n, prefix) || !strings.HasSuffix(n, suffix) {
			continue
		}
		at, err := time.Parse(timeLayout, strings.TrimSuffix(strings.TrimPrefix(n, prefix), suffix))
		if err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, snapFile{filepath.Join(s.Dir, n), at, info.ModTime(), info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out, nil
}

// Prune deletes snapshots older than MaxAge, then the oldest while all
// together exceed MaxBytes; the current layout is kept, or the newest file before Load or Save.
func (s *Store) Prune() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prune()
}

func (s *Store) prune() error {
	files, err := s.list()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || len(files) == 0 {
		return err
	}
	// A damaged file can sort after the layout we just saved or recovered.
	for i, f := range files {
		if f.path == s.current {
			copy(files[i:], files[i+1:])
			files[len(files)-1] = f
			break
		}
	}
	keep, errs := s.pruneByAge(files)
	if s.MaxBytes > 0 {
		errs = s.pruneBySize(keep, errs)
	}
	return errors.Join(errs...)
}

func (s *Store) pruneByAge(files []snapFile) ([]snapFile, []error) {
	var errs []error
	keep := files[:0]
	cutoff := s.now().Add(-s.MaxAge)
	for i, f := range files {
		if s.MaxAge > 0 && i < len(files)-1 && (f.at.Before(cutoff) || f.modified.Before(cutoff)) {
			errs = removeSnapshot(errs, f)
			continue
		}
		keep = append(keep, f)
	}
	return keep, errs
}

func (s *Store) pruneBySize(keep []snapFile, errs []error) []error {
	var total int64
	for _, f := range keep {
		total += f.size
	}
	for len(keep) > 1 && total > s.MaxBytes {
		errs = removeSnapshot(errs, keep[0])
		total -= keep[0].size
		keep = keep[1:]
	}
	return errs
}

func removeSnapshot(errs []error, f snapFile) []error {
	if err := os.Remove(f.path); err != nil && !errors.Is(err, os.ErrNotExist) {
		errs = append(errs, err)
	}
	return errs
}
