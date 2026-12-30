package tui

import (
	"math/rand"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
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
	for end := time.Now().Add(waitLimit); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		b.mu.Lock()
		got := b.b.String()
		if got == want {
			b.b.Reset()
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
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

func TestScreenFocusMode(t *testing.T) {
	s := newScreen(20, 3)
	defer s.close()
	var in syncBuf
	s.connect(&in)

	s.focus(true)
	s.focus(false)
	_, _ = s.Write([]byte("\x1b[?1004h"))
	s.focus(true)
	in.take(t, "\x1b[I")
	s.focus(false)
	in.take(t, "\x1b[O")
	_, _ = s.Write([]byte("\x1b[?1004l"))
	s.focus(false)
	s.focus(true)
	_, _ = s.Write([]byte("\x1b[?1004h"))
	s.focus(true)
	in.take(t, "\x1b[I")
}

func TestScreenLines(t *testing.T) {
	s := newScreen(10, 3)
	defer s.close()
	s.connect(&syncBuf{})
	_, _ = s.Write([]byte("hello\r\n\x1b[31mred\x1b[0m"))
	got := s.lines(true)
	if len(got) != 3 || ansi.Strip(got[0]) != "hello" || ansi.Strip(got[1]) != "red " || !strings.Contains(got[1], cellMark(0)+" ") {
		t.Fatalf("%q", got)
	}
	_, _ = s.Write([]byte("\x1b[6 q")) // steady bar
	if got := s.lines(true); !strings.Contains(got[1], cellMark(6)+" ") {
		t.Fatalf("shape: %q", got)
	}
	s.resize(20, 5)
	if got := s.lines(false); len(got) != 5 || strings.Contains(got[1], "\x1b_") {
		t.Fatalf("after resize: %q", got)
	}
}

// TestScreenTail: the last n lines of history and screen, oldest first,
// styled, without trailing spaces or the blank rows below the text; on the
// alternate screen its rows follow the history.
func TestScreenTail(t *testing.T) {
	s := newScreen(10, 4)
	defer s.close()
	s.connect(&syncBuf{})
	_, _ = s.Write([]byte("\x1b[31mred\x1b[0m  \r\n" + numbered(2, 6) + "  \r\n"))
	_, _ = s.Write([]byte("\x1b[1;1H\x1b[7m\x1b[0m")) // a moved cursor is no mark
	got := s.tail(100)
	if len(got) != 6 || !strings.Contains(got[0], "\x1b[31m") || ansi.Strip(got[0]) != "red" {
		t.Fatalf("%q", got)
	}
	if strings.Join(got[1:], " ") != "2 3 4 5 6" {
		t.Fatalf("%q", got)
	}
	if got := s.tail(3); strings.Join(got, " ") != "4 5 6" {
		t.Fatalf("last 3: %q", got)
	}
	if got := s.tail(1); strings.Join(got, " ") != "6" {
		t.Fatalf("last 1: %q", got)
	}
	_, _ = s.Write([]byte("\x1b[?1049h\x1b[2;1Hvim"))
	if got := s.tail(4); strings.Join(got, "|") != "2|3||vim" {
		t.Fatalf("alternate screen: %q", got)
	}
}

// TestScreenTailStyledBlanks: trailing spaces with a background colour are
// cut, and a row that is only such spaces counts as blank.
func TestScreenTailStyledBlanks(t *testing.T) {
	s := newScreen(10, 4)
	defer s.close()
	s.connect(&syncBuf{})
	_, _ = s.Write([]byte("ab\x1b[44m   \x1b[m\r\n\x1b[41m      \x1b[m"))
	got := s.tail(10)
	if len(got) != 1 || ansi.Strip(got[0]) != "ab" || strings.Contains(got[0], "44") {
		t.Fatalf("%q", got)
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

func TestScreenResizeKeepsOutput(t *testing.T) {
	s := newScreen(40, 5)
	defer s.close()
	_, _ = s.Write([]byte("history\r\nfirst-line-last-part\r\n\x1b[31mred\x1b[m\r\n3\r\n4\r\nlast line with text"))
	want, cursor := s.lines(true), s.vt.CursorPosition()
	s.resize(10, 3)
	if got := s.lines(false); len(got) != 3 || got[2] != "last line" {
		t.Fatalf("small: %q", got)
	}
	s.resize(6, 4)
	s.resize(40, 5)
	if got := s.lines(true); !slices.Equal(got, want) || cursor != s.vt.CursorPosition() {
		t.Fatalf("restored: %q, want %q", got, want)
	}
	s.setScroll(true)
	s.scrollBy(1)
	if got := s.lines(false); got[0] != "history" || got[1] != "first-line-last-part" {
		t.Fatalf("history: %q", got)
	}
}

func TestScreenResizeWithOutput(t *testing.T) {
	s := newScreen(40, 5)
	defer s.close()
	_, _ = s.Write([]byte("first-line-last-part\r\n" + numbered(2, 5)))
	s.resize(10, 3)
	_, _ = s.Write([]byte("!\r\n6"))
	if got := s.lines(false); strings.Join(got, "|") != "4|5!|6" {
		t.Fatalf("live: %q", got)
	}
	s.resize(40, 5)
	if got := s.tail(10); strings.Join(got, "|") != "first-line-last-part|2|3|4|5!|6" {
		t.Fatalf("tail: %q", got)
	}
}

func TestScreenResizeAltAndReports(t *testing.T) {
	s := newScreen(20, 5)
	defer s.close()
	var in syncBuf
	s.connect(&in)
	_, _ = s.Write([]byte("\x1b[?1049h" + numbered(1, 5) + ansi.SetModeInBandResize))
	in.take(t, ansi.InBandResize(5, 20, 0, 0))
	s.resize(10, 3)
	in.take(t, ansi.InBandResize(3, 10, 0, 0))
	_, _ = s.Write([]byte("\x1b[?1049l"))
	if n := s.scrollPos().total; n != 0 {
		t.Fatalf("alternate screen added %d lines", n)
	}
}

func TestScreenResizeWideCell(t *testing.T) {
	s := newScreen(8, 2)
	defer s.close()
	_, _ = s.Write([]byte("ab界\r\n"))
	s.resize(3, 2)
	if got := s.lines(false); got[0] != "ab" {
		t.Fatalf("partial wide cell: %q", got)
	}
	s.resize(8, 2)
	if got := s.lines(false); got[0] != "ab界" {
		t.Fatalf("restored: %q", got)
	}
}

func TestScreenHistory(t *testing.T) {
	s := newScreen(10, 10)
	defer s.close()
	s.connect(&syncBuf{})
	_, _ = s.Write([]byte("\x1b[31mred\x1b[0m\r\n" + numbered(1, 200)))
	row := func(y int) string { return strings.TrimSpace(ansi.Strip(s.lines(false)[y])) }

	s.setScroll(true)
	if pos := s.scrollPos(); !pos.on || pos.offset != 0 || pos.total != 191 || pos.page != 9 || row(9) != "200" {
		t.Fatalf("enter: %v %d %d %d %q", pos.on, pos.offset, pos.total, pos.page, row(9))
	}
	s.scrollBy(9)
	if row(0) != "182" || row(9) != "191" {
		t.Fatalf("page up: %q", s.lines(false))
	}
	_, _ = s.Write([]byte("\r\n" + numbered(201, 202))) // new output does not move the view
	if off := s.scrollPos().offset; row(0) != "182" || row(9) != "191" || off != 11 {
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
	oldest := strconv.Itoa(6000 - 10 - histMax + 1)
	if pos := s.scrollPos(); pos.total != histMax || pos.offset != histMax || row(0) != oldest {
		t.Fatalf("bounded: %d %d %q", pos.offset, pos.total, row(0))
	}
	s.resize(2, 1) // narrower and lower than the history lines
	if got := s.lines(false); len(got) != 1 || ansi.Strip(got[0]) != oldest[:2] {
		t.Fatalf("small: %q", got)
	}
}

func TestScreenAltScreenKeepsNoHistory(t *testing.T) {
	s := newScreen(10, 5)
	defer s.close()
	s.connect(&syncBuf{})
	_, _ = s.Write([]byte("\x1b[?1049h" + numbered(1, 50) + "\x1b[2J\x1b[?1049l"))
	if n := s.scrollPos().total; n != 0 {
		t.Fatalf("alternate screen added %d lines", n)
	}
}

func TestScreenSelection(t *testing.T) {
	s := newScreen(10, 3)
	defer s.close()
	s.connect(&syncBuf{})
	_, _ = s.Write([]byte("one\r\ntwo  x  \r\n三四z\r\nfour\r\nfive"))
	s.setScroll(true)
	s.scrollBy(2) // lines 0-2: two of history, one of the screen
	s.selStart(0, 1)
	if s.hasSel() || s.selText() != "" {
		t.Fatal("a press alone selected")
	}
	want := "ne\ntwo  x\n三四"
	for _, col := range []int{2, 3} { // 四 and its right half
		s.selTo(2, col)
		if got := s.selText(); got != want {
			t.Fatalf("to column %d: %q", col, got)
		}
	}
	s.selStart(2, 2)
	s.selTo(0, 1) // backwards
	if got := s.selText(); got != want {
		t.Fatalf("reversed: %q", got)
	}
	if !strings.Contains(s.lines(false)[1], "48;5;238m") {
		t.Fatalf("not highlighted: %q", s.lines(false))
	}

	s.setScroll(false)
	_, _ = s.Write([]byte("\r\nsix")) // three in history, the selection stays on its text
	if got := s.selText(); got != want {
		t.Fatalf("after output: %q", got)
	}
	if l := s.lines(false); strings.Contains(strings.Join(l, ""), "48;5;238m") {
		t.Fatalf("highlight moved with the output: %q", l)
	}

	if !s.selWord(0, 1) || s.selText() != "four" {
		t.Fatalf("word: %q", s.selText())
	}
	if !strings.Contains(s.lines(false)[0], "48;5;238m") {
		t.Fatalf("word not highlighted: %q", s.lines(false))
	}
	if s.selWord(0, 6) || s.hasSel() {
		t.Fatal("a click on a space selected a word")
	}
	s.selLine(2)
	if s.selText() != "six" {
		t.Fatalf("line: %q", s.selText())
	}
	_, _ = s.Write([]byte("\x1b[?1049h"))
	if s.hasSel() {
		t.Fatal("the alternate screen kept the selection")
	}
	s.selLine(0)
	s.resize(12, 3)
	if s.hasSel() {
		t.Fatal("a resize kept the selection")
	}
}

// TestSelectionWrapped copies a line the screen wrapped, in history and on
// the screen, as one line; a line that ends short keeps its newline.
func TestSelectionWrapped(t *testing.T) {
	s := newScreen(10, 3)
	defer s.close()
	s.connect(&syncBuf{})
	long := "0123456789abcdefghijABCDE"
	_, _ = s.Write([]byte("x\r\n" + long + "\r\nend"))
	s.setScroll(true)
	s.scrollBy(2) // x and 0123456789 of history, abcdefghij
	s.selStart(0, 0)
	s.setScroll(false) // abcdefghij, ABCDE, end
	s.selTo(2, 2)
	if got, want := s.selText(), "x\n"+long+"\nend"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSelectionLineBreaks(t *testing.T) {
	for _, tc := range []struct {
		first, next, want string
	}{
		{"0123456789", "\r\nSECOND", "0123456789\nSECOND"},
		{"012345678 ", "SECOND", "012345678 SECOND"},
		{"01234567  \x1b[", "31mSECOND\x1b[m", "01234567  SECOND"},
		{"0123456789", "\x1b[2;1HSECOND", "0123456789\nSECOND"},
		{"012345678 日", "本", "012345678 日本"},
	} {
		s := newScreen(10, 2)
		defer s.close()
		_, _ = s.Write([]byte(tc.first))
		_, _ = s.Write([]byte(tc.next))
		s.selStart(0, 0)
		s.selTo(1, 5)
		if got := s.selText(); got != tc.want {
			t.Errorf("screen: got %q, want %q", got, tc.want)
		}
		_, _ = s.Write([]byte("\r\nthird\r\nfourth"))
		if got := s.selText(); got != tc.want {
			t.Errorf("history: got %q, want %q", got, tc.want)
		}
	}
}

func TestSelectionWrapsAfterScroll(t *testing.T) {
	s := newScreen(10, 2)
	defer s.close()
	_, _ = s.Write([]byte(strings.Repeat("012345678 SECOND\r\n", histMax+1) + "0123456789\r\nend"))
	if n := len(s.wrapped); n > histMax+2 {
		t.Fatalf("kept %d wrap markers", n)
	}
	s.setScroll(true)
	s.scrollBy(2)
	s.selStart(0, 0)
	s.setScroll(false)
	s.selTo(1, 2)
	if got, want := s.selText(), "012345678 SECOND\n0123456789\nend"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSelectionAfterClear(t *testing.T) {
	s := newScreen(10, 4)
	defer s.close()
	_, _ = s.Write([]byte("\r\n\r\n012345678 SECOND\x1b[2J\x1b[H\r\nend"))
	s.setScroll(true)
	s.scrollBy(2)
	s.selStart(0, 0)
	s.selTo(3, 2)
	if got, want := s.selText(), "012345678 SECOND\n\nend"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSelectionIgnoreStaleWrapAfterResize(t *testing.T) {
	s := newScreen(20, 4)
	defer s.close()
	_, _ = s.Write([]byte("01234567890123456789SECOND"))
	s.resize(10, 4)
	_, _ = s.Write([]byte("!"))
	s.selStart(0, 0)
	s.selTo(1, 9)
	if got, want := s.selText(), "0123456789\nSECOND!"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSelectionClearLineDropsWrap(t *testing.T) {
	s := newScreen(10, 4)
	defer s.close()
	_, _ = s.Write([]byte("0123456789SECOND"))
	_, _ = s.Write([]byte("\x1b[1;1H\x1b[2K"))
	s.selStart(0, 0)
	s.selTo(1, 9)
	if got, want := s.selText(), "\nSECOND"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestWrapTrackingKeepsEmulatorOutput(t *testing.T) {
	s := newScreen(10, 4)
	defer s.close()
	ref := vt.NewEmulator(10, 4)
	defer ref.Close()
	for _, chunk := range []string{"a\u0301棋😊\x1b[3", "1m色\x1b[m\r\n", "👩‍🚀日\xe6", "\x9c\xac語", "\x1b]0;日本語\x07🇯🇵"} {
		_, _ = s.Write([]byte(chunk))
		_, _ = ref.Write([]byte(chunk))
		if s.vt.Render() != ref.Render() || s.vt.CursorPosition() != ref.CursorPosition() {
			t.Fatalf("after %q: got %q, want %q", chunk, s.vt.Render(), ref.Render())
		}
	}
}

// TestSelectionShortAndWide covers the highlight past the end of a short
// history line and a selection starting on the right half of a wide
// character.
func TestSelectionShortAndWide(t *testing.T) {
	s := newScreen(20, 3)
	defer s.close()
	_, _ = s.Write([]byte("12\r\n日本語 end\r\n3\r\n4\r\n5"))
	s.setScroll(true)
	s.scrollBy(2)
	s.selStart(0, 10)
	s.selTo(0, 12)
	if l := s.lines(false)[0]; !strings.HasPrefix(l, "12        \x1b[48;5;238m") {
		t.Fatalf("highlight of a short history line not at column 10: %q", l)
	}
	s.selStart(1, 1)
	s.selTo(1, 5)
	if got := s.selText(); got != "日本語" {
		t.Fatalf("wide start: %q", got)
	}
}

// TestBinaryOutput: cat of random data reaches the real terminal without
// control characters (NEL, IND would scroll it and push the tab bar out)
// and without lines wider than the pane.
func TestBinaryOutput(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	sgr := regexp.MustCompile("\x1b\\[[0-9;:]*m|\x1b\\]8;[^\x1b\x07]*(\x1b\\\\|\x07)")
	for range 20 {
		s := newScreen(80, 24)
		b := make([]byte, 64<<10)
		r.Read(b)
		s.Write(b)
		for _, l := range s.lines(false) {
			if w := ansi.StringWidth(l); w > 80 {
				t.Fatalf("line %d wide: %q", w, l)
			}
			if i := strings.IndexFunc(sgr.ReplaceAllString(l, ""), unicode.IsControl); i >= 0 {
				t.Fatalf("control character in %q", l)
			}
		}
		s.close()
	}
	for in, want := range map[string]string{
		"a\u0085": "\ufffd", "x\u0084": "\ufffd", "\u202e": "\ufffd", "\U000e0001": "\ufffd", // NEL, IND, bidi, tag
		"\ue0b0": "\ue0b0", "é": "é", "👩\u200d💻": "👩\u200d💻", // a Nerd Font glyph, a mark, a ZWJ sequence
	} {
		c := uv.Cell{Content: in, Width: 1}
		if safeCell(&c); c.Content != want {
			t.Errorf("safeCell(%q) = %q, want %q", in, c.Content, want)
		}
	}
}

// TestQueryFlood: answers to a flood of terminal queries that ssh does not
// take do not stop the output.
func TestQueryFlood(t *testing.T) {
	s := newScreen(80, 24)
	defer s.close()
	done := make(chan struct{})
	go func() {
		s.Write([]byte(strings.Repeat("\x1b[c\x1b[6n", 20000)))
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(waitLimit):
		t.Fatal("Write blocked on unread answers")
	}
}
