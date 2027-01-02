package sshconfig

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/paths"
)

func TestIncludeEditsWaitBeforeReading(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func() error
		want string
	}{
		{"add", func() error { _, err := AddInclude(); return err }, includePrefix + "# updated\n"},
		{"remove", RemoveInclude, "# updated\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testHome(t)
			path := paths.UserSSHConfig()
			writeFile(t, path, "# original\n")
			dir, err := os.Open(filepath.Dir(path))
			if err != nil {
				t.Fatal(err)
			}
			defer dir.Close()
			if err := unix.Flock(int(dir.Fd()), unix.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- tc.edit() }()
			select {
			case err := <-done:
				t.Fatalf("edited while locked: %v", err)
			case <-time.After(75 * time.Millisecond):
			}
			writeFile(t, path, includePrefix+"# updated\n")
			if err := unix.Flock(int(dir.Fd()), unix.LOCK_UN); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			checkFile(t, path, tc.want)
		})
	}
}
