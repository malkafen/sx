package resurrect

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"filippo.io/age"
)

func newIdentity(t *testing.T) *age.X25519Identity {
	t.Helper()
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func diskKey(t *testing.T, path string) *age.X25519Identity {
	t.Helper()
	dir := filepath.Dir(path)
	checkDir(t, dir, filepath.Base(path))
	for _, tt := range []struct {
		path string
		mode os.FileMode
	}{{dir, 0o700}, {path, 0o600}} {
		st, err := os.Stat(tt.path)
		if err != nil {
			t.Fatal(err)
		}
		if got := st.Mode().Perm(); got != tt.mode {
			t.Fatalf("%s mode %o, want %o", tt.path, got, tt.mode)
		}
	}
	raw := string(readFile(t, path))
	id, err := age.ParseX25519Identity(strings.TrimSuffix(raw, "\n"))
	if err != nil || raw != id.String()+"\n" {
		t.Fatal("expected one newline-terminated identity")
	}
	return id
}

func checkEncrypted(t *testing.T, path string, id *age.X25519Identity, want *Snapshot) {
	t.Helper()
	r, err := age.Decrypt(bytes.NewReader(readFile(t, path)), id)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	var got Snapshot
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(&got, want) {
		t.Fatalf("%s: got %+v, want %+v", path, got, want)
	}
}

func TestConcurrentKeyCreation(t *testing.T) {
	s, c := newStore(t)
	const n = 16
	start := make(chan struct{})
	var ready, done sync.WaitGroup
	ready.Add(n)
	done.Add(n)
	var inputs [n]*Snapshot
	var paths [n]string
	var errs [n]error
	for i := range n {
		at := c.t.Add(time.Duration(i) * time.Second)
		store := &Store{Dir: s.Dir, KeyFile: s.KeyFile, Now: func() time.Time { return at }}
		paths[i] = snapshotPath(s, at)
		inputs[i] = sample()
		inputs[i].Tabs[0].Name = fmt.Sprintf("web%d", i)
		go func() {
			defer done.Done()
			ready.Done()
			<-start
			var wrote bool
			wrote, errs[i] = store.Save(inputs[i])
			if errs[i] == nil && !wrote {
				errs[i] = errors.New("no snapshot written")
			}
		}()
	}
	ready.Wait()
	close(start)
	done.Wait()
	id := diskKey(t, s.KeyFile)
	var names []string
	for i, path := range paths {
		if errs[i] != nil {
			t.Fatalf("store %d: %v", i, errs[i])
		}
		checkEncrypted(t, path, id, inputs[i])
		names = append(names, filepath.Base(path))
	}
	checkDir(t, s.Dir, names...)
}

func TestKeyChanges(t *testing.T) {
	for _, op := range []string{"replace", "rewrite", "remove"} {
		t.Run(op, func(t *testing.T) {
			s, c := newStore(t)
			checkSave(t, s, sample(), true)
			old := diskKey(t, s.KeyFile)
			next := newIdentity(t)
			data := []byte(next.String() + "\n")
			st, err := os.Stat(s.KeyFile)
			if err != nil {
				t.Fatal(err)
			}
			switch op {
			case "replace":
				if err := replaceFile(s.KeyFile, data); err != nil {
					t.Fatal(err)
				}
				err = os.Chtimes(s.KeyFile, st.ModTime(), st.ModTime())
			case "rewrite":
				writeFile(t, s.KeyFile, data)
				at := st.ModTime().Add(time.Hour)
				err = os.Chtimes(s.KeyFile, at, at)
			case "remove":
				err = os.Remove(s.KeyFile)
			}
			if err != nil {
				t.Fatal(err)
			}
			c.t = c.t.Add(time.Minute)
			in := sample()
			in.Active = 1
			checkSave(t, s, in, true)
			id := diskKey(t, s.KeyFile)
			if id.String() == old.String() || (op != "remove" && id.String() != next.String()) {
				t.Fatal("unexpected key after Save")
			}
			checkEncrypted(t, snapshotPath(s, c.t), id, in)
		})
	}
}

func TestKeyErrors(t *testing.T) {
	for _, tt := range []struct {
		name   string
		mode   os.FileMode
		broken bool
		want   string
	}{
		{"group", 0o640, false, " has mode 640, expected no group/other access"},
		{"other", 0o604, false, " has mode 604, expected no group/other access"},
		{"mode before parsing", 0o644, true, " has mode 644, expected no group/other access"},
		{"broken", 0o600, true, ": malformed secret key: mixed case"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, c := newStore(t)
			checkSave(t, s, sample(), true)
			path := snapshotPath(s, c.t)
			data := readFile(t, s.KeyFile)
			if tt.broken {
				data = []byte("Broken\n")
				writeFile(t, s.KeyFile, data)
			}
			if err := os.Chmod(s.KeyFile, tt.mode); err != nil {
				t.Fatal(err)
			}
			want := s.KeyFile + tt.want
			c.t = c.t.Add(time.Minute)
			in := sample()
			in.Active = 1
			if wrote, err := s.Save(in); wrote || err == nil || err.Error() != want {
				t.Fatalf("Save: %v, %v, want false, %q", wrote, err, want)
			}
			if got, err := s.Load(); got != nil || err == nil || err.Error() != want {
				t.Fatalf("Load: %+v, %v, want nil, %q", got, err, want)
			}
			checkDir(t, s.Dir, filepath.Base(path))
			checkDir(t, filepath.Dir(s.KeyFile), filepath.Base(s.KeyFile))
			if !bytes.Equal(readFile(t, s.KeyFile), data) {
				t.Fatal("invalid key overwritten")
			}
		})
	}
}

func TestUnusableKey(t *testing.T) {
	for _, tt := range []struct {
		name string
		want error
	}{
		{"directory", syscall.EISDIR},
		{"dangling symlink", os.ErrNotExist},
		{"unreadable", os.ErrPermission},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := newStore(t)
			dir := filepath.Dir(s.KeyFile)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			var err error
			switch tt.name {
			case "directory":
				err = os.Mkdir(s.KeyFile, 0o700)
			case "dangling symlink":
				err = os.Symlink("missing", s.KeyFile)
			case "unreadable":
				if os.Geteuid() == 0 {
					t.Skip("root can read mode 0000")
				}
				writeFile(t, s.KeyFile, []byte("broken"))
				err = os.Chmod(s.KeyFile, 0)
			}
			if err != nil {
				t.Fatal(err)
			}
			if wrote, err := s.Save(sample()); wrote || !errors.Is(err, tt.want) {
				t.Fatalf("Save: %v, %v, want false, %v", wrote, err, tt.want)
			}
			checkDir(t, dir, filepath.Base(s.KeyFile))
			if tt.name == "dangling symlink" {
				if dest, err := os.Readlink(s.KeyFile); err != nil || dest != "missing" {
					t.Fatalf("symlink: %q, %v", dest, err)
				}
			}
			if _, err := os.Stat(s.Dir); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("state directory after failure: %v", err)
			}
		})
	}
}

func TestDanglingKeyDir(t *testing.T) {
	s, _ := newStore(t)
	dir := filepath.Dir(s.KeyFile)
	if err := os.Symlink("missing", dir); err != nil {
		t.Fatal(err)
	}
	if wrote, err := s.Save(sample()); wrote || !errors.Is(err, os.ErrExist) {
		t.Fatalf("Save: %v, %v, want directory creation error", wrote, err)
	}
	if dest, err := os.Readlink(dir); err != nil || dest != "missing" {
		t.Fatalf("symlink: %q, %v", dest, err)
	}
	checkDir(t, filepath.Dir(dir), filepath.Base(dir))
}
