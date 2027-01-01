package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/malkafen/sx/internal/config"
)

// fakeTmux answers like tmux with prefix $PFX and the b binding kept in $D/b.
const fakeTmux = `#!/bin/sh
case "$*" in
warmup) exit 0 ;;
"show -gv prefix") echo "$PFX" ;;
"show -gv prefix2") echo None ;;
"list-keys -T prefix b") [ -f "$D/b" ] || { echo "unknown key: b" >&2; exit 1; }; cat "$D/b" ;;
"list-keys -T prefix C-b") echo "bind-key -T prefix C-b send-prefix" ;;
"bind-key -T prefix b send-prefix") echo "bind-key -T prefix b send-prefix" > "$D/b"; echo bound >> "$D/binds" ;;
*) exit 1 ;;
esac
`

func stubTmuxVia(t *testing.T) string {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "tmux"), []byte(fakeTmux), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", d+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("D", d)
	t.Setenv("PFX", "C-b")
	// On macOS the first launch of a new executable can take the entire tmux deadline.
	if err := exec.CommandContext(t.Context(), "tmux", "warmup").Run(); err != nil {
		t.Fatalf("warm up fake tmux: %v", err)
	}
	return d
}

func TestTmuxVia(t *testing.T) {
	d := stubTmuxVia(t)
	pfx, _ := config.ParsePrefix("ctrl+b")

	t.Setenv("TMUX", "")
	if v := tmuxVia(pfx); v != "" {
		t.Fatalf("outside tmux: %q", v)
	}
	t.Setenv("TMUX", "/tmp/tmux-1/default,1,0")
	if v := tmuxVia(pfx); v != "b" {
		t.Fatalf("free b: %q", v)
	}
	if v := tmuxVia(pfx); v != "b" {
		t.Fatalf("bound b: %q", v)
	}
	if b, _ := os.ReadFile(filepath.Join(d, "binds")); string(b) != "bound\n" {
		t.Fatalf("binds: %q, want one", b)
	}
	if err := os.WriteFile(filepath.Join(d, "b"), []byte("bind-key -T prefix b list-buffers"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v := tmuxVia(pfx); v != "ctrl+b" {
		t.Fatalf("b taken: %q", v)
	}
	t.Setenv("PFX", "C-a")
	if v := tmuxVia(pfx); v != "" {
		t.Fatalf("other tmux prefix: %q", v)
	}

	m := &model{}
	for via, want := range map[string]string{"": "^B", "b": "^B b", "ctrl+b": "^B^B"} {
		if m.via = via; m.prefixHint() != want {
			t.Fatalf("hint for %q: %q, want %q", via, m.prefixHint(), want)
		}
	}
}

func TestNoInheritedTmuxProbe(t *testing.T) {
	if tmuxCheck(defaultPrefix) != nil {
		t.Fatal("TUI tests can start background probes against the caller's tmux")
	}
}
