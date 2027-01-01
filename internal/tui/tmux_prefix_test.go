package tui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
)

const tmuxProbe = `#!/bin/sh
if [ "$1" = warmup ]; then exit 0; fi
printf '%s\000' "$@" >> "$LOG"
printf '\n' >> "$LOG"
case "$*" in
"show -gv prefix") answer=$FIRST ;;
"show -gv prefix2") answer=$SECOND ;;
"list-keys -T prefix b") answer=$BINDING ;;
"list-keys -T prefix C-Space") answer=$FALLBACK ;;
"bind-key -T prefix b send-prefix -2") answer=$BIND ;;
*) exit 2 ;;
esac
[ -n "$answer" ] || exit 1
printf '%s\n' "$answer"
`

func TestTmuxPrefixLookup(t *testing.T) {
	const (
		first    = "show -gv prefix"
		second   = "show -gv prefix2"
		lookup   = "list-keys -T prefix b"
		bind     = "bind-key -T prefix b send-prefix -2"
		fallback = "list-keys -T prefix C-Space"
		send     = "bind-key -T prefix b send-prefix"
		send2    = "bind-key -T prefix C-Space send-prefix -2"
	)
	for _, tc := range []struct {
		name, first, second, binding, bind, fallback, want string
		calls                                              []string
	}{
		{name: "show error", second: "C-Space", calls: []string{first}},
		{name: "second error", first: "C-a", calls: []string{first, second}},
		{name: "bind second", first: "None", second: "C-Space", bind: "ok",
			want: "b", calls: []string{first, second, lookup, bind}},
		{name: "already bound", first: "C-a", second: "C-Space", binding: send + " -2",
			want: "b", calls: []string{first, second, lookup}},
		{name: "bind failed", first: "C-a", second: "C-Space", fallback: send2,
			want: "ctrl+@", calls: []string{first, second, lookup, bind, fallback}},
		{name: "wrong binding", first: "C-a", second: "C-Space", binding: send, fallback: send2,
			want: "ctrl+@", calls: []string{first, second, lookup, fallback}},
		{name: "wrong fallback", first: "C-a", second: "C-Space", binding: send, fallback: "bind-key -T prefix C-Space send-prefix",
			calls: []string{first, second, lookup, fallback}},
		{name: "first match wins", first: "C-Space", second: "C-Space", binding: send + " -2", fallback: send2,
			calls: []string{first, lookup, fallback}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pfx, log := stubTmuxProbe(t)
			t.Setenv("FIRST", tc.first)
			t.Setenv("SECOND", tc.second)
			t.Setenv("BINDING", tc.binding)
			t.Setenv("BIND", tc.bind)
			t.Setenv("FALLBACK", tc.fallback)
			if got := tmuxVia(pfx); got != tc.want {
				t.Errorf("via %q, want %q", got, tc.want)
			}
			out, err := os.ReadFile(log)
			if err != nil {
				t.Fatal(err)
			}
			if want := tmuxTrace(tc.calls); string(out) != want {
				t.Errorf("commands %q, want %q", out, want)
			}
		})
	}
}

func stubTmuxProbe(t *testing.T) (config.Prefix, string) {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "tmux"), []byte(tmuxProbe), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", d)
	t.Setenv("TMUX", "test")
	log := filepath.Join(d, "log")
	t.Setenv("LOG", log)
	// On macOS the first launch of a new executable can take the entire tmux deadline.
	if err := exec.CommandContext(t.Context(), "tmux", "warmup").Run(); err != nil {
		t.Fatalf("warm up tmux probe: %v", err)
	}
	pfx, err := config.ParsePrefix("ctrl+@")
	if err != nil {
		t.Fatal(err)
	}
	return pfx, log
}

func tmuxTrace(calls []string) string {
	var b strings.Builder
	for _, call := range calls {
		b.WriteString(strings.ReplaceAll(call, " ", "\x00"))
		b.WriteString("\x00\n")
	}
	return b.String()
}
