package askpass

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestMatchPrompt(t *testing.T) {
	ok := []string{"deploy@10.0.0.1's password: ", "(deploy@10.0.0.1) Password:"}
	for _, p := range ok {
		if !MatchPrompt(p, "deploy", "10.0.0.1") {
			t.Errorf("should match %q", p)
		}
	}
	bad := []string{"Enter passphrase for key '/k':", "deploy@10.0.0.2's password:", "root@10.0.0.1's password:",
		"Verification code:", "x deploy@10.0.0.1's password:"}
	for _, p := range bad {
		if MatchPrompt(p, "deploy", "10.0.0.1") {
			t.Errorf("should not match %q", p)
		}
	}
}

func TestStartLongRuntimePath(t *testing.T) {
	t.Setenv("HOME", filepath.Join(t.TempDir(), strings.Repeat("h", 120)))
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("XDG_CACHE_HOME", "")
	if len(filepath.Join(paths.RuntimeDir(), "askpass-123456789", "s")) <= 103 {
		t.Fatal("test runtime path is not long enough")
	}
	s, err := Start(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if filepath.Dir(s.dir) != os.TempDir() {
		t.Errorf("socket directory %q is not under the temporary directory", s.dir)
	}
	if len(s.sock) > 103 {
		t.Errorf("socket path is too long: %d bytes", len(s.sock))
	}
	info, err := os.Stat(s.dir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("socket directory mode: %v, %v", info, err)
	}
	s.Close()
	if _, err := os.Stat(s.dir); !os.IsNotExist(err) {
		t.Errorf("socket directory remains after Close: %v", err)
	}
}

func TestStartShortRuntimePath(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	if len(filepath.Join(paths.RuntimeDir(), "askpass-123456789", "s")) > 103 {
		t.Skip("test runtime directory exceeds the portable socket path limit")
	}
	s, err := Start(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if filepath.Dir(s.dir) != paths.RuntimeDir() {
		t.Errorf("socket directory %q is outside runtime directory", s.dir)
	}
}
