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
	"fmt"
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

// Version of the snapshot format.
const Version = 1

var (
	// ErrNone: there is no readable snapshot.
	ErrNone = errors.New("no saved session")
	// ErrLocked: another sx holds the lock.
	ErrLocked = errors.New("saved session is used by another sx")
)

// Snapshot is the saved state of all tabs.
type Snapshot struct {
	Version int       `json:"version"`
	Saved   time.Time `json:"saved"`
	Active  int       `json:"active,omitempty"` // number (Tab.Num) of the shown tab, 0 = host list
	// ActiveTenant is the tenant of the shown tab; "": older snapshots,
	// whose numbers are unique across tenants
	ActiveTenant string `json:"active_tenant,omitempty"`
	Tabs         []Tab  `json:"tabs"`
}

// Tab is one tab and its pane tree; Num is unique within its tenant.
type Tab struct {
	Num    int    `json:"num"`
	Name   string `json:"name"`
	Tenant string `json:"tenant,omitempty"` // "": the tenant of the first pane (older snapshots)
	Zoom   bool   `json:"zoom,omitempty"`
	Root   *Node  `json:"root"`
}

// TenantOf is the tenant the tab belongs to.
func (t *Tab) TenantOf() string {
	if t.Tenant != "" {
		return t.Tenant
	}
	if ps := t.Root.Panes(); len(ps) > 0 {
		return ps[0].Tenant
	}
	return ""
}

// Node is a leaf (Pane != nil) or a split of A and B: side by side when Wide, else A above B; Ratio is A's share.
type Node struct {
	Pane  *Pane   `json:"pane,omitempty"`
	Wide  bool    `json:"wide,omitempty"`
	Ratio float64 `json:"ratio,omitempty"`
	A     *Node   `json:"a,omitempty"`
	B     *Node   `json:"b,omitempty"`
}

// Pane is the connect request of one session.
type Pane struct {
	Preset      string    `json:"preset,omitempty"`
	Tenant      string    `json:"tenant"`
	Target      string    `json:"target,omitempty"`
	Args        []string  `json:"args,omitempty"`
	Name        string    `json:"name,omitempty"`
	Local       bool      `json:"local,omitempty"`
	Saved       bool      `json:"saved,omitempty"`   // Target named a saved host: not retried as an address
	Command     bool      `json:"command,omitempty"` // runs a remote command: not reconnected by itself
	Focus       bool      `json:"focus,omitempty"`
	Sync        bool      `json:"sync,omitempty"`
	Passthrough bool      `json:"passthrough,omitempty"`
	Text        []string  `json:"text,omitempty"`   // last lines, oldest first, with SGR styling
	TextAt      time.Time `json:"text_at,omitzero"` // when Text was captured; zero: Snapshot.Saved
}

// Panes returns the leaves left to right, top to bottom.
func (n *Node) Panes() []*Pane {
	if n == nil {
		return nil
	}
	if n.Pane != nil {
		return []*Pane{n.Pane}
	}
	return append(n.A.Panes(), n.B.Panes()...)
}

func (n *Node) valid() error {
	switch {
	case n == nil:
		return errors.New("missing node")
	case n.Pane != nil:
		if n.A != nil || n.B != nil {
			return errors.New("pane with children")
		}
		if n.Pane.Target == "" && !n.Pane.Local {
			return errors.New("pane without target")
		}
		return nil
	case n.A == nil || n.B == nil:
		return errors.New("split without both children")
	case !(n.Ratio > 0 && n.Ratio < 1):
		return fmt.Errorf("split ratio %v out of (0,1)", n.Ratio)
	}
	if err := n.A.valid(); err != nil {
		return err
	}
	return n.B.valid()
}

// Valid checks the version and every tab's tree.
func (s *Snapshot) Valid() error {
	if s.Version != Version {
		return fmt.Errorf("unsupported snapshot version %d", s.Version)
	}
	type key struct {
		tenant string
		num    int
	}
	seen := map[key]bool{}
	for _, t := range s.Tabs {
		k := key{t.TenantOf(), t.Num}
		if t.Num < 1 || seen[k] {
			return fmt.Errorf("bad or duplicate tab number %d", t.Num)
		}
		seen[k] = true
		if err := t.Root.valid(); err != nil {
			return fmt.Errorf("tab %d: %w", t.Num, err)
		}
	}
	return nil
}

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

// key returns the identity; with create a missing key file is created. The
// permissions are checked on every call, and the cached identity is dropped
// when the file was replaced, changed or removed. Called with mu held.
func (s *Store) key(create bool) (*age.X25519Identity, error) {
	if s.id != nil {
		if fsutil.CheckPerm(s.KeyFile) == nil {
			if st, err := os.Stat(s.KeyFile); err == nil && sameKeyFile(st, s.idStat) {
				return s.id, nil
			}
		}
		s.id, s.idStat = nil, nil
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

func sameKeyFile(a, b os.FileInfo) bool {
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
	err = f.Chmod(0o600)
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
	d, err := os.Open(dir)
	if err != nil {
		return nil, nil, err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, nil, err
	}
	return id, st, nil
}

func contentHash(snap *Snapshot) ([sha256.Size]byte, error) {
	c := *snap
	c.Saved = time.Time{}
	b, err := json.Marshal(&c)
	return sha256.Sum256(b), err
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
