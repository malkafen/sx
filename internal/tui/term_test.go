package tui

import (
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuf) take(t *testing.T, want string) {
	t.Helper()
	for i := 0; i < 100; i++ {
		b.mu.Lock()
		got := b.b.String()
		if got == want {
			b.b.Reset()
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	t.Fatalf("sent %q, want %q", b.b.String(), want)
}

func TestScreenKeysFollowModes(t *testing.T) {
	s := newScreen(20, 3)
	defer s.close()
	var in syncBuf
	s.connect(&in)

	s.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("ls")})
	s.key(tea.KeyMsg{Type: tea.KeyEnter})
	s.key(tea.KeyMsg{Type: tea.KeyCtrlC})
	s.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("b"), Alt: true})
	in.take(t, "ls\r\x03\x1bb")

	s.key(tea.KeyMsg{Type: tea.KeyUp})
	in.take(t, "\x1b[A")
	_, _ = s.Write([]byte("\x1b[?1h\x1b[?2004h")) // application cursor keys, bracketed paste
	s.key(tea.KeyMsg{Type: tea.KeyUp})
	in.take(t, "\x1bOA")
	s.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x y"), Paste: true})
	in.take(t, "\x1b[200~x y\x1b[201~")

	_, _ = s.Write([]byte("\x1b[6n")) // cursor position query is answered
	in.take(t, "\x1b[1;1R")
}

func TestScreenLines(t *testing.T) {
	s := newScreen(10, 3)
	defer s.close()
	s.connect(&syncBuf{})
	_, _ = s.Write([]byte("hello\r\n\x1b[31mred\x1b[0m"))
	got := s.lines(true)
	if len(got) != 3 || ansi.Strip(got[0]) != "hello" || ansi.Strip(got[1]) != "red " || !strings.Contains(got[1], "7m ") {
		t.Fatalf("%q", got)
	}
	s.resize(20, 5)
	if got := s.lines(false); len(got) != 5 || strings.Contains(got[1], "7m") {
		t.Fatalf("after resize: %q", got)
	}
}
