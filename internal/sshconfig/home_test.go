package sshconfig

import (
	"os"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestHomeWithParentComponent(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(root+"/child", 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", root+"/child/..")
	t.Run("home", func(t *testing.T) {
		testHome(t)
		if got := paths.Tilde(paths.UserSSHConfig()); got != "~/.ssh/config" {
			t.Fatalf("inconsistent test home: %q", got)
		}
	})
}
