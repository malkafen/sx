package resurrect

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"

	"github.com/malkafen/sx/internal/fsutil"
)

// key returns the identity; with create a missing key file is created. The
// permissions are checked on every call, and the cached identity is dropped
// when the file was replaced, changed or removed. Called with mu held.
func (s *Store) key(create bool) (*age.X25519Identity, error) {
	if s.id != nil {
		if fsutil.CheckPerm(s.KeyFile) == nil {
			if st, err := os.Stat(s.KeyFile); err == nil && sameFile(st, s.idStat) {
				return s.id, nil
			}
		}
		s.id, s.idStat = nil, nil
		s.has = false
	}
	id, st, err := s.readKey()
	if errors.Is(err, os.ErrNotExist) && create {
		id, st, err = s.createKey()
	}
	if err != nil {
		return nil, err
	}
	s.id, s.idStat = id, st
	return id, nil
}

func sameFile(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && a.Mode() == b.Mode()
}

func (s *Store) readKey() (*age.X25519Identity, os.FileInfo, error) {
	if err := fsutil.CheckPerm(s.KeyFile); err != nil {
		return nil, nil, err
	}
	f, err := os.Open(s.KeyFile)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, err
	}
	id, err := age.ParseX25519Identity(strings.TrimSpace(string(b)))
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", s.KeyFile, err)
	}
	return id, st, nil
}

// createKey writes a new key to a temp file and links it in place, which
// fails if the key exists: a concurrent sx never overwrites the other's key
// nor sees it half-written. Losing the race reads the winner's key.
func (s *Store) createKey() (*age.X25519Identity, os.FileInfo, error) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		return nil, nil, err
	}
	dir := filepath.Dir(s.KeyFile)
	if err := fsutil.EnsureDir(dir); err != nil {
		return nil, nil, err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(s.KeyFile)+".tmp-*")
	if err != nil {
		return nil, nil, err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	st, err := writeAndCloseKey(f, id)
	if err != nil {
		return nil, nil, err
	}
	if err := os.Link(tmp, s.KeyFile); err != nil {
		if errors.Is(err, os.ErrExist) {
			return s.readKey()
		}
		return nil, nil, err
	}
	// The link must be durable before snapshots encrypted to it are written.
	if err := syncKeyDir(dir); err != nil {
		return nil, nil, err
	}
	return id, st, nil
}

func writeAndCloseKey(f *os.File, id *age.X25519Identity) (os.FileInfo, error) {
	err := f.Chmod(0o600)
	if err == nil {
		_, err = f.WriteString(id.String() + "\n")
	}
	if err == nil {
		err = f.Sync()
	}
	var st os.FileInfo
	if err == nil {
		st, err = f.Stat()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return st, err
}

func syncKeyDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}
