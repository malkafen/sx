package resurrect

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"
)

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func checkDir(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, want) {
		t.Fatalf("%s contains %q, want %q", dir, got, want)
	}
}

func snapshotPath(s *Store, at time.Time) string {
	return filepath.Join(s.Dir, "snap-"+at.UTC().Format(timeLayout)+".age")
}

func checkSave(t *testing.T, s *Store, snap *Snapshot, want bool) {
	t.Helper()
	if wrote, err := s.Save(snap); err != nil || wrote != want {
		t.Fatalf("Save: %v, %v, want %v, nil", wrote, err, want)
	}
}

func checkNone(t *testing.T, s *Store) {
	t.Helper()
	if got, err := s.Load(); got != nil || !errors.Is(err, ErrNone) || err.Error() != "no saved session" {
		t.Fatalf("Load: %+v, %v, want nil, ErrNone", got, err)
	}
}

func encrypt(t *testing.T, id *age.X25519Identity, doc string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, id.Recipient())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(doc)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSaveContent(t *testing.T) {
	s, c := newStore(t)
	s.MaxAge = time.Hour
	in := sample()
	checkSave(t, s, in, true)
	c.t = c.t.Add(time.Minute)
	in.Tabs[1].Root.A.Pane.TextAt = c.t
	checkSave(t, s, in, true)
	files := snaps(t, s)
	if len(files) != 2 {
		t.Fatalf("after text timestamp change: %v", files)
	}
	last := files[1].path
	raw := readFile(t, last)
	c.t = c.t.Add(2 * time.Hour)
	checkSave(t, s, in, false)
	if in.Saved != c.t || in.Version != Version {
		t.Fatalf("unchanged Save: version %d, saved %v", in.Version, in.Saved)
	}
	checkDir(t, s.Dir, filepath.Base(last))

	fresh := &Store{Dir: s.Dir, KeyFile: s.KeyFile, Now: c.now}
	got, err := fresh.Load()
	if err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(time.Minute)
	checkSave(t, fresh, got, false)
	checkDir(t, s.Dir, filepath.Base(last))
	if !bytes.Equal(raw, readFile(t, last)) {
		t.Fatal("unchanged content rewrote the snapshot")
	}
}

func TestSaveAfterBadNewest(t *testing.T) {
	s, c := newStore(t)
	in := sample()
	checkSave(t, s, in, true)
	c.t = c.t.Add(time.Minute)
	bad := snapshotPath(s, c.t)
	writeFile(t, bad, []byte("broken"))
	got, err := s.Load()
	if err != nil || !reflect.DeepEqual(got, in) {
		t.Fatalf("fallback: %+v, %v", got, err)
	}
	c.t = c.t.Add(time.Minute)
	checkSave(t, s, got, true)
	checkDir(t, s.Dir, filepath.Base(snapshotPath(s, in.Saved)), filepath.Base(bad), filepath.Base(snapshotPath(s, c.t)))
	out, err := (&Store{Dir: s.Dir, KeyFile: s.KeyFile}).Load()
	if err != nil || !reflect.DeepEqual(out, got) {
		t.Fatalf("new copy: %+v, %v", out, err)
	}
}

func TestLoadEmpty(t *testing.T) {
	s, c := newStore(t)
	checkNone(t, s)
	if _, err := os.Stat(s.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state directory after Load: %v", err)
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	checkNone(t, s)
	writeFile(t, snapshotPath(s, c.t), []byte("broken"))
	checkNone(t, s)
	if _, err := os.Stat(s.KeyFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("key after Load: %v", err)
	}
}

func TestLoadSkipsBadFiles(t *testing.T) {
	id := newIdentity(t)
	const valid = `{"version":1,"tabs":[]}`
	data := encrypt(t, id, valid)
	for _, tt := range []struct {
		name string
		data []byte
	}{
		{"truncated", data[:len(data)-1]},
		{"foreign", encrypt(t, newIdentity(t), valid)},
		{"invalid JSON", encrypt(t, id, "{")},
		{"unsupported", encrypt(t, id, `{"version":2,"tabs":[]}`)},
		{"missing root", encrypt(t, id, `{"version":1,"tabs":[{"num":1}]}`)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, c := newStore(t)
			writeFile(t, s.KeyFile, []byte(id.String()+"\n"))
			good := sample()
			checkSave(t, s, good, true)
			bad := snapshotPath(s, c.t.Add(time.Second))
			writeFile(t, bad, tt.data)
			got, err := s.Load()
			if err != nil || !reflect.DeepEqual(got, good) {
				t.Fatalf("fallback: %+v, %v", got, err)
			}
			if err := os.Remove(snapshotPath(s, good.Saved)); err != nil {
				t.Fatal(err)
			}
			checkNone(t, s)
			if !bytes.Equal(readFile(t, bad), tt.data) {
				t.Fatal("Load changed the skipped file")
			}
		})
	}
}

func TestLoadUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read mode 0000")
	}
	s, c := newStore(t)
	good := sample()
	checkSave(t, s, good, true)
	c.t = c.t.Add(time.Minute)
	latest := sample()
	latest.Active = 1
	checkSave(t, s, latest, true)
	path := snapshotPath(s, c.t)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load(); err != nil || !reflect.DeepEqual(got, good) {
		t.Fatalf("fallback: %+v, %v", got, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Load(); err != nil || !reflect.DeepEqual(got, latest) {
		t.Fatalf("after chmod: %+v, %v", got, err)
	}
}

func TestDirIsFile(t *testing.T) {
	s, _ := newStore(t)
	writeFile(t, s.Dir, []byte("keep"))
	if release, err := s.Lock(); release != nil || !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("Lock: %v", err)
	}
	if got, err := s.Load(); got != nil || !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("Load: %+v, %v", got, err)
	}
	if err := s.Prune(); !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("Prune: %v", err)
	}
	if wrote, err := s.Save(sample()); wrote || !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("Save: %v, %v", wrote, err)
	}
	if string(readFile(t, s.Dir)) != "keep" {
		t.Fatal("state path overwritten")
	}
	checkDir(t, filepath.Dir(s.KeyFile), filepath.Base(s.KeyFile))
}

func TestLockIsDir(t *testing.T) {
	s, _ := newStore(t)
	if err := os.MkdirAll(filepath.Join(s.Dir, "lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if release, err := s.Lock(); release != nil || !errors.Is(err, syscall.EISDIR) {
		t.Fatalf("Lock: %v", err)
	}
}

func TestLockOldRelease(t *testing.T) {
	s, _ := newStore(t)
	release, err := s.Lock()
	if err != nil {
		t.Fatal(err)
	}
	release()
	other := &Store{Dir: s.Dir}
	unlock, err := other.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	release()
	if free, err := s.Lock(); free != nil || !errors.Is(err, ErrLocked) || err.Error() != "saved session is used by another sx" {
		t.Fatalf("Lock after stale release: %v, want ErrLocked", err)
	}
}

func TestSaveRetry(t *testing.T) {
	s, c := newStore(t)
	path := snapshotPath(s, c.t)
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if wrote, err := s.Save(sample()); wrote || !errors.Is(err, os.ErrExist) {
		t.Fatalf("Save: %v, %v", wrote, err)
	}
	checkDir(t, s.Dir, filepath.Base(path))
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	checkSave(t, s, sample(), true)
	if _, err := s.Load(); err != nil {
		t.Fatal(err)
	}
}

func TestSaveJSONErrors(t *testing.T) {
	at := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	_, timeErr := json.Marshal(&struct{ Saved time.Time }{at})
	if timeErr == nil {
		t.Fatal("expected invalid year")
	}
	for _, tt := range []struct {
		name  string
		ratio float64
		want  string
	}{
		{"ratio before saved", math.NaN(), "json: unsupported value: NaN"},
		{"saved", 0.5, timeErr.Error()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, c := newStore(t)
			c.t = at
			in := sample()
			in.Tabs[1].Root.Ratio = tt.ratio
			if wrote, err := s.Save(in); wrote || err == nil || err.Error() != tt.want {
				t.Fatalf("Save: %v, %v, want false, %q", wrote, err, tt.want)
			}
			if in.Version != Version || in.Saved != c.t {
				t.Fatalf("version %d, saved %v", in.Version, in.Saved)
			}
			for _, path := range []string{s.Dir, s.KeyFile} {
				if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("Stat(%s): %v", path, err)
				}
			}
		})
	}
}
