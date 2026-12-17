package resurrect

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/config"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newStore(t *testing.T) (*Store, *clock) {
	t.Helper()
	root := t.TempDir()
	c := &clock{time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)}
	return &Store{Dir: filepath.Join(root, "state", "resurrect"), KeyFile: filepath.Join(root, "config", "session.key"), Now: c.now}, c
}

func sample() *Snapshot {
	return &Snapshot{Active: 2, Tabs: []Tab{
		{Num: 1, Name: "web1", Root: &Node{Pane: &Pane{Tenant: "lab", Target: "deploy@example.com", Focus: true}}},
		{Num: 2, Name: "db", Zoom: true, Root: &Node{Wide: true, Ratio: 0.3,
			A: &Node{Pane: &Pane{Tenant: "lab", Target: "192.0.2.10", Args: []string{"-p", "2222"}, Text: []string{"\x1b[1mok\x1b[m"}}},
			B: &Node{Ratio: 0.5,
				A: &Node{Pane: &Pane{Tenant: "lab", Local: true, Name: "shell"}},
				B: &Node{Pane: &Pane{Tenant: "lab", Target: "user@192.0.2.11", Command: true, Sync: true, Passthrough: true}},
			},
		}},
	}}
}

func snaps(t *testing.T, s *Store) []snapFile {
	t.Helper()
	f, err := s.list()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestNewStore(t *testing.T) {
	cfg, state := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", cfg)
	t.Setenv("XDG_STATE_HOME", state)
	s := NewStore(config.Restore{MaxBytes: 5, MaxAge: time.Hour})
	if s.Dir != filepath.Join(state, "sx", "resurrect") || s.KeyFile != filepath.Join(cfg, "sx", "session.key") ||
		s.MaxBytes != 5 || s.MaxAge != time.Hour {
		t.Fatalf("NewStore: %+v", s)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	s, c := newStore(t)
	in := sample()
	if ok, err := s.Save(in); err != nil || !ok {
		t.Fatalf("save: %v %v", ok, err)
	}
	if !in.Saved.Equal(c.t) || in.Version != Version {
		t.Fatalf("save did not set version and time: %+v", in)
	}
	files := snaps(t, s)
	if len(files) != 1 {
		t.Fatalf("files: %v", files)
	}
	st, _ := os.Stat(files[0].path)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot mode %o", st.Mode().Perm())
	}
	if st, _ := os.Stat(s.Dir); st.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %o", st.Mode().Perm())
	}
	if filepath.Base(files[0].path) != "snap-20260102T030405.000000006Z.age" {
		t.Fatalf("name %s", files[0].path)
	}
	raw, _ := os.ReadFile(files[0].path)
	for _, plain := range []string{"deploy@example.com", "192.0.2.10", "tenant"} {
		if bytes.Contains(raw, []byte(plain)) {
			t.Fatalf("snapshot contains plaintext %q", plain)
		}
	}

	out, err := (&Store{Dir: s.Dir, KeyFile: s.KeyFile}).Load()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Fatalf("round trip:\n%+v\n%+v", in, out)
	}
	if got := out.Tabs[1].Root.Panes(); len(got) != 3 || got[0].Target != "192.0.2.10" || !got[1].Local || got[2].Target != "user@192.0.2.11" {
		t.Fatalf("panes order: %+v", got)
	}
}

func TestSaveUnchanged(t *testing.T) {
	s, c := newStore(t)
	if ok, _ := s.Save(sample()); !ok {
		t.Fatal("first save wrote nothing")
	}
	c.t = c.t.Add(time.Minute)
	if ok, err := s.Save(sample()); ok || err != nil {
		t.Fatalf("unchanged save: %v %v", ok, err)
	}
	// After a restore an unchanged save writes nothing either.
	s2 := &Store{Dir: s.Dir, KeyFile: s.KeyFile, Now: c.now}
	if _, err := s2.Load(); err != nil {
		t.Fatal(err)
	}
	if ok, err := s2.Save(sample()); ok || err != nil {
		t.Fatalf("save after load: %v %v", ok, err)
	}
	changed := sample()
	changed.Active = 1
	if ok, err := s2.Save(changed); !ok || err != nil {
		t.Fatalf("changed save: %v %v", ok, err)
	}
	if n := len(snaps(t, s)); n != 2 {
		t.Fatalf("%d files, want 2", n)
	}
}

func TestLoadSkipsCorrupt(t *testing.T) {
	s, c := newStore(t)
	old := sample()
	if _, err := s.Save(old); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(time.Minute)
	bad := filepath.Join(s.Dir, "snap-"+c.t.Format(timeLayout)+".age")
	if err := os.WriteFile(bad, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.Dir, "notes.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load()
	if err != nil || !reflect.DeepEqual(got, old) {
		t.Fatalf("load: %v %+v", err, got)
	}
	if _, err := os.Stat(bad); err != nil {
		t.Fatal("corrupt snapshot was deleted")
	}
}

func TestSaveAfterFallback(t *testing.T) {
	for _, limit := range []string{"age", "size"} {
		t.Run(limit, func(t *testing.T) {
			s, c := newStore(t)
			if _, err := s.Save(sample()); err != nil {
				t.Fatal(err)
			}
			c.t = c.t.Add(time.Hour)
			bad := filepath.Join(s.Dir, "snap-"+c.t.Format(timeLayout)+".age")
			if err := os.WriteFile(bad, []byte("garbage"), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := s.Load()
			if err != nil {
				t.Fatal(err)
			}
			c.t = c.t.Add(time.Minute)
			if limit == "age" {
				s.MaxAge = time.Hour
			} else {
				s.MaxBytes = 1
			}
			if _, err := s.Save(got); err != nil {
				t.Fatal(err)
			}
			out, err := (&Store{Dir: s.Dir, KeyFile: s.KeyFile}).Load()
			if err != nil || !reflect.DeepEqual(out, got) {
				t.Fatalf("restore after pruning: %v %+v", err, out)
			}
			if ok, err := s.Save(got); ok || err != nil {
				t.Fatalf("unchanged save: %v %v", ok, err)
			}
		})
	}
}

func TestLoadNone(t *testing.T) {
	s, _ := newStore(t)
	if _, err := s.Load(); !errors.Is(err, ErrNone) {
		t.Fatalf("no dir: %v", err)
	}
	if _, err := s.Save(sample()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(s.KeyFile); err != nil {
		t.Fatal(err)
	}
	s2 := &Store{Dir: s.Dir, KeyFile: s.KeyFile}
	if _, err := s2.Load(); !errors.Is(err, ErrNone) {
		t.Fatalf("no key: %v", err)
	}
	if _, err := os.Stat(s.KeyFile); !os.IsNotExist(err) {
		t.Fatal("Load created a key")
	}
}

func TestKeyFile(t *testing.T) {
	s, c := newStore(t)
	if _, err := s.Save(sample()); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(s.KeyFile)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("key: %v %v", err, st)
	}
	if st, _ := os.Stat(filepath.Dir(s.KeyFile)); st.Mode().Perm() != 0o700 {
		t.Fatalf("key dir mode %o", st.Mode().Perm())
	}
	key, _ := os.ReadFile(s.KeyFile)
	if !strings.HasPrefix(string(key), "AGE-SECRET-KEY-") {
		t.Fatal("unexpected key format")
	}
	// A new store reuses the key and can read the old snapshot.
	s2 := &Store{Dir: s.Dir, KeyFile: s.KeyFile, Now: c.now}
	c.t = c.t.Add(time.Minute)
	changed := sample()
	changed.Active = 0
	if _, err := s2.Save(changed); err != nil {
		t.Fatal(err)
	}
	if key2, _ := os.ReadFile(s.KeyFile); !bytes.Equal(key, key2) {
		t.Fatal("key was replaced")
	}
	if got, err := s2.Load(); err != nil || got.Active != 0 {
		t.Fatalf("load: %v %+v", err, got)
	}
	// Losing the creation race reads the winner's key.
	s3 := &Store{Dir: s.Dir, KeyFile: s.KeyFile}
	id, _, err := s3.createKey()
	if err != nil || id.String() != strings.TrimSpace(string(key)) {
		t.Fatalf("createKey with existing key: %v", err)
	}
	// Group or other access: the key is not used.
	if err := os.Chmod(s.KeyFile, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Store{Dir: s.Dir, KeyFile: s.KeyFile}).Load(); err == nil || errors.Is(err, ErrNone) {
		t.Fatalf("load with 0644 key: %v", err)
	}
	if _, err := (&Store{Dir: s.Dir, KeyFile: s.KeyFile}).Save(sample()); err == nil {
		t.Fatal("save with 0644 key succeeded")
	}
}

func TestCachedKeyRevalidated(t *testing.T) {
	s, c := newStore(t)
	next := func(active int) *Snapshot {
		c.t = c.t.Add(time.Minute)
		snap := sample()
		snap.Active = active
		return snap
	}
	if _, err := s.Save(next(0)); err != nil {
		t.Fatal(err)
	}
	// Loosened permissions: the cached key is not used either.
	if err := os.Chmod(s.KeyFile, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(next(1)); err == nil {
		t.Fatal("save with 0644 key succeeded")
	}
	if err := os.Chmod(s.KeyFile, 0o600); err != nil {
		t.Fatal(err)
	}
	// A replaced key file is read again: the snapshot is encrypted to the new key.
	other := &Store{Dir: t.TempDir(), KeyFile: filepath.Join(t.TempDir(), "session.key")}
	if _, err := other.Save(sample()); err != nil {
		t.Fatal(err)
	}
	newKey, _ := os.ReadFile(other.KeyFile)
	if err := replaceFile(s.KeyFile, newKey); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(next(2)); err != nil {
		t.Fatal(err)
	}
	if got, err := (&Store{Dir: s.Dir, KeyFile: other.KeyFile}).Load(); err != nil || got.Active != 2 {
		t.Fatalf("load with the new key: %v %+v", err, got)
	}
	// A removed key file is not used from the cache.
	if err := os.Remove(s.KeyFile); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(); !errors.Is(err, ErrNone) {
		t.Fatalf("load without key: %v", err)
	}
}

// replaceFile replaces path by a new file (another inode), as an editor would.
func replaceFile(path string, b []byte) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func TestConcurrentSave(t *testing.T) {
	s, _ := newStore(t)
	s.MaxBytes = 1 << 20
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			snap := sample()
			snap.Active = i
			if _, err := s.Save(snap); err != nil {
				errs <- err
			}
			if _, err := s.Load(); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	if _, err := (&Store{Dir: s.Dir, KeyFile: s.KeyFile}).Load(); err != nil {
		t.Fatal(err)
	}
}

func TestPruneByAge(t *testing.T) {
	s, c := newStore(t)
	s.MaxAge = 24 * time.Hour
	for i := range 3 {
		snap := sample()
		snap.Active = i
		if _, err := s.Save(snap); err != nil {
			t.Fatal(err)
		}
		c.t = c.t.Add(20 * time.Hour)
	}
	// Times: 0h, 20h, 40h; now 60h: only 40h is younger than a day.
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	if f := snaps(t, s); len(f) != 1 || !f[0].at.Equal(c.t.Add(-20*time.Hour)) {
		t.Fatalf("after prune: %v", f)
	}
	// The newest is kept even when too old.
	c.t = c.t.Add(100 * time.Hour)
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	if n := len(snaps(t, s)); n != 1 {
		t.Fatalf("newest deleted: %d files", n)
	}
}

// TestUnchangedSavePrunes: a save that writes nothing still deletes the
// snapshots older than MaxAge.
func TestUnchangedSavePrunes(t *testing.T) {
	s, c := newStore(t)
	s.MaxAge = 24 * time.Hour
	old := sample()
	old.Active = 1
	if _, err := s.Save(old); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(time.Hour)
	if _, err := s.Save(sample()); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(48 * time.Hour)
	if ok, err := s.Save(sample()); ok || err != nil {
		t.Fatalf("unchanged save: %v %v", ok, err)
	}
	if f := snaps(t, s); len(f) != 1 || !f[0].at.Equal(c.t.Add(-48*time.Hour)) {
		t.Fatalf("after unchanged save: %v", f)
	}
}

func TestPruneBySize(t *testing.T) {
	s, c := newStore(t)
	for i := range 4 {
		snap := sample()
		snap.Active = i
		if _, err := s.Save(snap); err != nil {
			t.Fatal(err)
		}
		c.t = c.t.Add(time.Minute)
	}
	files := snaps(t, s)
	s.MaxBytes = files[2].size + files[3].size
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	got := snaps(t, s)
	if len(got) != 2 || got[0].path != files[2].path || got[1].path != files[3].path {
		t.Fatalf("after prune: %v", got)
	}
	s.MaxBytes = 1
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	if got := snaps(t, s); len(got) != 1 || got[0].path != files[3].path {
		t.Fatalf("newest not kept: %v", got)
	}
}

func TestLock(t *testing.T) {
	s, _ := newStore(t)
	release, err := s.Lock()
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(filepath.Join(s.Dir, "lock")); st.Mode().Perm() != 0o600 {
		t.Fatalf("lock mode %o", st.Mode().Perm())
	}
	other := &Store{Dir: s.Dir}
	if _, err := other.Lock(); !errors.Is(err, ErrLocked) {
		t.Fatalf("second lock: %v", err)
	}
	release()
	release()
	r2, err := other.Lock()
	if err != nil {
		t.Fatalf("lock after release: %v", err)
	}
	r2()
}

func TestValid(t *testing.T) {
	leaf := func() *Node { return &Node{Pane: &Pane{Tenant: "lab", Target: "web1"}} }
	if err := sampleValid(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]*Snapshot{
		"version":       {Version: 2},
		"tab number 0":  {Version: 1, Tabs: []Tab{{Num: 0, Root: leaf()}}},
		"duplicate tab": {Version: 1, Tabs: []Tab{{Num: 1, Root: leaf()}, {Num: 1, Root: leaf()}}},
		"no root":       {Version: 1, Tabs: []Tab{{Num: 1}}},
		"empty node":    {Version: 1, Tabs: []Tab{{Num: 1, Root: &Node{}}}},
		"one child":     {Version: 1, Tabs: []Tab{{Num: 1, Root: &Node{Ratio: 0.5, A: leaf()}}}},
		"leaf+child":    {Version: 1, Tabs: []Tab{{Num: 1, Root: &Node{Pane: &Pane{Target: "x"}, A: leaf(), B: leaf()}}}},
		"ratio 0":       {Version: 1, Tabs: []Tab{{Num: 1, Root: &Node{A: leaf(), B: leaf()}}}},
		"ratio 1":       {Version: 1, Tabs: []Tab{{Num: 1, Root: &Node{Ratio: 1, A: leaf(), B: leaf()}}}},
		"no target":     {Version: 1, Tabs: []Tab{{Num: 1, Root: &Node{Pane: &Pane{Tenant: "lab"}}}}},
		"deep":          {Version: 1, Tabs: []Tab{{Num: 1, Root: &Node{Ratio: 0.5, A: leaf(), B: &Node{Ratio: 0.5, A: leaf()}}}}},
	}
	for name, s := range bad {
		if s.Valid() == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func sampleValid() error {
	s := sample()
	s.Version = Version
	return s.Valid()
}
