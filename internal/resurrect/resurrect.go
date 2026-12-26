// Package resurrect stores snapshots of the open tabs and panes (layout, the
// connect request of every pane, optionally its last lines) so that sx can
// bring them back when it starts.
//
// A snapshot is JSON encrypted with age to an X25519 identity kept in
// paths.SessionKey (0600, created on the first Save), apart from the
// snapshots in paths.ResurrectDir: snap-<UTC time>.age, written atomically,
// 0600. Load returns the newest one that decrypts and is valid; Prune drops
// snapshots older than MaxAge, then the oldest while all together exceed
// MaxBytes, never the newest. Only the holder of the flock on Dir/lock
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
	"sort"
	"strings"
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

	mu     sync.Mutex
	last   [sha256.Size]byte // content (without Saved) of the last saved or loaded snapshot
	has    bool
	id     *age.X25519Identity
	idStat os.FileInfo // KeyFile when id was read or created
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
	if s.has && h == s.last {
		return false, s.prune()
	}
	b, err := json.Marshal(snap)
	if err != nil {
		return false, err
	}
	id, err := s.key(true)
	if err != nil {
		return false, err
	}
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, id.Recipient())
	if err != nil {
		return false, err
	}
	if _, err := w.Write(b); err != nil {
		return false, err
	}
	if err := w.Close(); err != nil {
		return false, err
	}
	name := filepath.Join(s.Dir, prefix+snap.Saved.Format(timeLayout)+suffix)
	if err := fsutil.WriteAtomic(name, buf.Bytes(), 0o600); err != nil {
		return false, err
	}
	s.last, s.has = h, true
	return true, s.prune()
}

// Load returns the newest snapshot that decrypts and is valid; broken ones
// are skipped, not deleted. ErrNone if there is none.
func (s *Store) Load() (*Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.has = false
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
	for i := len(files) - 1; i >= 0; i-- {
		snap, err := s.read(files[i].path, id)
		if err != nil {
			continue
		}
		// Pruning protects only the newest file. A fallback needs a fresh
		// copy on the next save even if its content has not changed.
		if i == len(files)-1 {
			s.last, err = contentHash(snap)
			s.has = err == nil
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

type snapFile struct {
	path string
	at   time.Time
	size int64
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
		out = append(out, snapFile{filepath.Join(s.Dir, n), at, info.Size()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].at.Before(out[j].at) })
	return out, nil
}

// Prune deletes snapshots older than MaxAge, then the oldest while all
// together exceed MaxBytes; the newest is kept.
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
	var errs []error
	remove := func(f snapFile) {
		if err := os.Remove(f.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	keep := files[:0]
	cutoff := s.now().Add(-s.MaxAge)
	for i, f := range files {
		if s.MaxAge > 0 && i < len(files)-1 && f.at.Before(cutoff) {
			remove(f)
			continue
		}
		keep = append(keep, f)
	}
	if s.MaxBytes > 0 {
		var total int64
		for _, f := range keep {
			total += f.size
		}
		for len(keep) > 1 && total > s.MaxBytes {
			remove(keep[0])
			total -= keep[0].size
			keep = keep[1:]
		}
	}
	return errors.Join(errs...)
}
