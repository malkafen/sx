package resurrect

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPruneLimits(t *testing.T) {
	for _, tt := range []struct {
		name  string
		age   time.Duration
		size  int64
		first int
	}{
		{"unlimited", 0, 0, 0},
		{"exact age", 2 * time.Hour, 0, 1},
		{"exact total", 0, 14, 0},
		{"one byte over", 0, 13, 1},
		{"exact after age", 2 * time.Hour, 9, 1},
		{"size after age", 2 * time.Hour, 8, 2},
		{"all expired", time.Second, 0, 3},
		{"all oversized", 0, 1, 3},
		{"both", time.Second, 1, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s, c := newStore(t)
			s.MaxAge, s.MaxBytes = tt.age, tt.size
			ages := []time.Duration{2*time.Hour + time.Nanosecond, 2 * time.Hour, time.Hour, time.Minute}
			data := []string{"abcde", "fg", "hij", "klmn"}
			var names []string
			for i, age := range ages {
				path := snapshotPath(s, c.t.Add(-age))
				writeFile(t, path, []byte(data[i]))
				names = append(names, filepath.Base(path))
			}
			if err := s.Prune(); err != nil {
				t.Fatal(err)
			}
			checkDir(t, s.Dir, names[tt.first:]...)
			for i := tt.first; i < len(names); i++ {
				if got := string(readFile(t, filepath.Join(s.Dir, names[i]))); got != data[i] {
					t.Errorf("%s contains %q, want %q", names[i], got, data[i])
				}
			}
		})
	}
}

func TestPruneEmpty(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state directory after Prune: %v", err)
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	checkDir(t, s.Dir)
}

func TestPruneIgnoresOtherFiles(t *testing.T) {
	s, c := newStore(t)
	s.MaxBytes = 1
	path := snapshotPath(s, c.t)
	writeFile(t, path, []byte("newest"))
	writeFile(t, snapshotPath(s, c.t.Add(-time.Second)), []byte("old"))
	dir := snapshotPath(s, c.t.Add(-time.Hour))
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	link := snapshotPath(s, c.t.Add(-time.Minute))
	if err := os.Symlink("notes", link); err != nil {
		t.Fatal(err)
	}
	names := []string{
		"notes", "lock", "snap-bad.age", "snap-20250230T000000.000000000Z.age",
		"20250101T000000.000000000Z.age", "snap-20250101T000000.000000000Z",
		"other-20250101T000000.000000000Z.age", "snap-20250101T000000.000000000Z.tmp",
	}
	for _, name := range names {
		writeFile(t, filepath.Join(s.Dir, name), []byte(name))
	}
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if got := string(readFile(t, filepath.Join(s.Dir, name))); got != name {
			t.Errorf("%s contains %q", name, got)
		}
	}
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		t.Fatalf("directory: %v, %v", st, err)
	}
	if dest, err := os.Readlink(link); err != nil || dest != "notes" {
		t.Fatalf("symlink: %q, %v", dest, err)
	}
	if got := snaps(t, s); len(got) != 1 || got[0].path != path {
		t.Fatalf("remaining snapshots: %v", got)
	}
}

func TestPruneRemovalErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove files from a read-only directory")
	}
	s, c := newStore(t)
	s.MaxAge, s.MaxBytes = time.Hour, 1
	expired := snapshotPath(s, c.t.Add(-2*time.Hour))
	excess := snapshotPath(s, c.t.Add(-time.Minute))
	newest := snapshotPath(s, c.t)
	for _, path := range []string{expired, excess, newest} {
		writeFile(t, path, []byte("x"))
	}
	if err := os.Chmod(s.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Chmod(s.Dir, 0o700); err != nil {
			t.Error(err)
		}
	})
	err := s.Prune()
	want := "remove " + expired + ": permission denied\nremove " + excess + ": permission denied"
	if !errors.Is(err, os.ErrPermission) || err.Error() != want {
		t.Fatalf("Prune: %v, want %q", err, want)
	}
	checkDir(t, s.Dir, filepath.Base(expired), filepath.Base(excess), filepath.Base(newest))
}
