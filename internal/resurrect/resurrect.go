// Package resurrect stores snapshots of the open tabs and panes (layout, the
// connect request of every pane, optionally its last lines) so that sx can
// bring them back when it starts.
//
// A snapshot is JSON encrypted with age to an X25519 identity kept in
// paths.SessionKey (0600, created on the first Save), apart from the
// snapshots in paths.ResurrectDir: snap-<ordered UTC timestamp>.age, written atomically,
// 0600. Load returns the newest one that decrypts and is valid; Prune drops
// snapshots older than MaxAge, then the oldest while all together exceed
// MaxBytes, protecting the last saved or recovered layout (the newest file
// before the first Save or Load). Only the holder of the flock on Dir/lock
// restores and saves, so a second sx does neither.
package resurrect

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"filippo.io/age"
	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

var (
	// ErrNone: there is no readable snapshot.
	ErrNone = errors.New("no saved session")
	// ErrLocked: another sx holds the lock.
	ErrLocked = errors.New("saved session is used by another sx")
)

// Store keeps snapshots in Dir, encrypted with the key in KeyFile. It is safe
// for concurrent use; the fields must not change after the first call.
type Store struct {
	Dir      string           // paths.ResurrectDir()
	KeyFile  string           // paths.SessionKey()
	MaxBytes int64            // 0: no size limit
	MaxAge   time.Duration    // 0: no age limit
	Now      func() time.Time // nil: time.Now (tests)

	mu      sync.Mutex
	last    [sha256.Size]byte // content (without Saved) of the last saved or loaded snapshot
	has     bool
	current string
	id      *age.X25519Identity
	idStat  os.FileInfo // KeyFile when id was read or created
	loaded  bool
	file    os.FileInfo
}

// NewStore returns a store at the default paths with r's limits.
func NewStore(r config.Restore) *Store {
	return &Store{Dir: paths.ResurrectDir(), KeyFile: paths.SessionKey(), MaxBytes: r.MaxBytes, MaxAge: r.MaxAge}
}

const (
	prefix     = "snap-"
	suffix     = ".age"
	timeLayout = "20060102T150405.000000000Z"
)

func (s *Store) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// Lock takes the non-blocking exclusive lock on Dir/lock for the life of the
// process; release closes it.
func (s *Store) Lock() (release func(), err error) {
	if err := fsutil.EnsureDir(s.Dir); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrLocked
		}
		return nil, err
	}
	var once sync.Once
	return func() { once.Do(func() { f.Close() }) }, nil
}

// Save writes snap (setting Version and Saved) unless the newest snapshot
// has the same content. It returns whether it wrote a snapshot and prunes
// the older ones in either case.
func (s *Store) Save(snap *Snapshot) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap.Version = Version
	snap.Saved = s.now().UTC()
	h, err := contentHash(snap)
	if err != nil {
		return false, err
	}
	if s.has && h == s.last && s.intact() {
		return false, s.prune()
	}
	data, err := s.encode(snap)
	if err != nil {
		return false, err
	}
	name, err := s.nextPath(snap.Saved)
	if err != nil {
		return false, err
	}
	if err := fsutil.WriteAtomic(name, data, 0o600); err != nil {
		return false, err
	}
	s.last = h
	s.remember(name)
	return true, s.prune()
}

func (s *Store) encode(snap *Snapshot) ([]byte, error) {
	b, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	id, err := s.key(true)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, id.Recipient())
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(b); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Load returns the newest snapshot that decrypts and is valid; broken ones
// are skipped, not deleted. ErrNone if there is none.
func (s *Store) Load() (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.has = false
	s.current = ""
	s.loaded = true
	files, err := s.list()
	if err != nil || len(files) == 0 {
		if err == nil || errors.Is(err, os.ErrNotExist) {
			err = ErrNone
		}
		return nil, err
	}
	id, err := s.key(false)
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNone
	}
	if err != nil {
		return nil, err
	}
	return s.loadNewest(files, id)
}

func (s *Store) loadNewest(files []snapFile, id age.Identity) (*Snapshot, error) {
	for i := len(files) - 1; i >= 0; i-- {
		snap, err := s.read(files[i].path, id)
		if err != nil {
			continue
		}
		s.current = files[i].path
		// A fallback needs a fresh copy even if its content has not changed.
		if i == len(files)-1 {
			s.last, err = contentHash(snap)
			if err == nil {
				s.remember(files[i].path)
			}
		}
		return snap, nil
	}
	return nil, ErrNone
}

func (s *Store) read(path string, id age.Identity) (*Snapshot, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	r, err := age.Decrypt(bytes.NewReader(b), id)
	if err != nil {
		return nil, err
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	var snap Snapshot
	if err := json.Unmarshal(plain, &snap); err != nil {
		return nil, err
	}
	if err := snap.Valid(); err != nil {
		return nil, err
	}
	return &snap, nil
}

// Keep filenames ordered across clock corrections without changing the
// actual save time in the encrypted layout.
func (s *Store) nextPath(at time.Time) (string, error) {
	if s.loaded || s.has {
		files, err := s.list()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if len(files) > 0 && !at.After(files[len(files)-1].at) {
			at = files[len(files)-1].at.Add(time.Nanosecond)
			if at.Year() > 9999 {
				return "", errors.New("snapshot timestamp out of range")
			}
		}
	}
	return filepath.Join(s.Dir, prefix+at.Format(timeLayout)+suffix), nil
}

func (s *Store) remember(path string) {
	s.current = path
	s.file, _ = os.Stat(path)
	s.has = s.file != nil
}

func (s *Store) intact() bool {
	st, err := os.Stat(s.current)
	if err != nil || !sameFile(st, s.file) {
		return false
	}
	id := s.id
	current, err := s.key(false)
	return err == nil && id == current
}
