package tui

import (
	"strconv"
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

func numbered(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		if i > from {
			b.WriteString("\r\n")
		}
		b.WriteString(strconv.Itoa(i))
	}
	return b.String()
}

func TestScreenHistory(t *testing.T) {
	s := newScreen(10, 10)
	defer s.close()
	s.connect(&syncBuf{})
	_, _ = s.Write([]byte("\x1b[31mred\x1b[0m\r\n" + numbered(1, 200)))
	row := func(y int) string { return strings.TrimSpace(ansi.Strip(s.lines(false)[y])) }

	s.setScroll(true)
	if on, off, n, page := s.scrollPos(); !on || off != 0 || n != 191 || page != 9 || row(9) != "200" {
		t.Fatalf("enter: %v %d %d %d %q", on, off, n, page, row(9))
	}
	s.scrollBy(9)
	if row(0) != "182" || row(9) != "191" {
		t.Fatalf("page up: %q", s.lines(false))
	}
	_, _ = s.Write([]byte("\r\n" + numbered(201, 202))) // new output does not move the view
	if _, off, _, _ := s.scrollPos(); row(0) != "182" || row(9) != "191" || off != 11 {
		t.Fatalf("frozen: %d %q", off, s.lines(false))
	}
	s.scrollBy(1 << 30)
	if got := s.lines(false)[0]; ansi.Strip(got) != "red" || !strings.Contains(got, "31m") || row(1) != "1" {
		t.Fatalf("top: %q", got)
	}
	s.setScroll(false)
	if row(9) != "202" || row(0) != "193" {
		t.Fatalf("live: %q", s.lines(false))
	}

	_, _ = s.Write([]byte("\r\n" + numbered(203, 6000))) // bounded
	s.setScroll(true)
	s.scrollBy(1 << 30)
	if _, off, n, _ := s.scrollPos(); n != histMax || off != histMax || row(0) != strconv.Itoa(6000-10-histMax+1) {
		t.Fatalf("bounded: %d %d %q", off, n, row(0))
	}
	s.resize(2, 1) // narrower and lower than the history lines
	if got := s.lines(false); len(got) != 1 || ansi.Strip(got[0]) != "99" {
		t.Fatalf("small: %q", got)
	}
}

func TestScreenAltScreenKeepsNoHistory(t *testing.T) {
	s := newScreen(10, 5)
	defer s.close()
	s.connect(&syncBuf{})
	_, _ = s.Write([]byte("\x1b[?1049h" + numbered(1, 50) + "\x1b[2J\x1b[?1049l"))
	if _, _, n, _ := s.scrollPos(); n != 0 {
		t.Fatalf("alternate screen added %d lines", n)
	}
}
