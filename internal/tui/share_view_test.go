package tui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/share"
)

func TestSharedViewportAfterIdleResize(t *testing.T) {
	setup(t, "lab")
	m := twoTabs(t)
	p := m.tab().focus
	s := p.scr
	s.resize(120, 27)
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(s, "line %d\r\n", i)
	}
	fmt.Fprint(s, strings.Repeat("x", 39)+"界TAIL")
	m.startShare(m.tab(), p)
	defer m.shareSrv.Close()
	base := m.shares[0].sh.URL()
	type viewport struct {
		Cols, Rows int
		Cursor     *struct{ X, Y int }
		Lines      []string
	}
	check := func(w, h, x, y int) {
		t.Helper()
		var panes struct{ Panes []viewport }
		if get(t, base+"panes", &panes) != 200 || len(panes.Panes) != 1 || panes.Panes[0].Cols != w || panes.Panes[0].Rows != h {
			t.Errorf("pane dimensions: %+v", panes)
		}
		var view viewport
		if get(t, base+"screen", &view) != 200 || view.Cols != w || view.Rows != h || view.Cursor == nil || view.Cursor.X != x || view.Cursor.Y != y {
			t.Errorf("expected %dx%d with cursor %d,%d, got %+v", w, h, x, y, view)
		}
		expected := s.lines(false)
		for i, line := range expected {
			expected[i] = strings.TrimRight(ansi.Strip(line), " ")
		}
		if !slices.Equal(view.Lines, expected[:y+1]) {
			t.Errorf("viewport mismatch: %q", view.Lines)
		}
	}
	check(120, 27, 45, 20)
	s.resize(40, 9)
	check(40, 9, 39, 8)
	s.resize(120, 27)
	check(120, 27, 45, 20)
}

func TestSharedViewportKeepsHistoryAndMask(t *testing.T) {
	s := newScreen(20, 5)
	defer s.close()
	src := s.share(false)
	defer src.release()
	fmt.Fprint(s, "old\r\ntwo\r\nthree\r\nfour\r\n")
	s.mu.Lock()
	src.pause(true)
	s.mu.Unlock()
	fmt.Fprint(s, "private")
	s.mu.Lock()
	src.pause(false)
	s.mu.Unlock()
	fmt.Fprint(s, "\r\nvisible")
	before := src.Text(0)
	s.resize(8, 2)
	got := src.Text(math.MaxInt)
	if !slices.Equal(got.Lines, []string{share.HiddenLine, "visible"}) {
		t.Errorf("wrong viewport: %q", got.Lines)
	}
	if history := src.Text(0); history.Screen != before.Screen || history.First != before.First || !slices.Equal(history.Lines, before.Lines) {
		t.Errorf("history changed after clipping: %+v", history)
	}
	s.resize(20, 5)
	if restored := src.Text(0); !slices.Equal(restored.Lines, before.Lines) {
		t.Fatal("lost original grid")
	}
}

func TestSharedViewportOnExit(t *testing.T) {
	s := newScreen(20, 5)
	defer s.close()
	src := s.share(false)
	defer src.release()
	fmt.Fprint(s, "one\r\ntwo\r\nthree\r\nfour\r\nfive")
	before := src.Text(math.MaxInt)
	seq, wake := src.Wait()
	if before.Seq != seq || before.Rows != 5 || len(before.Lines) != 5 {
		t.Fatalf("initial viewport: %+v", before)
	}
	s.reserveStatus()
	after := src.Text(math.MaxInt)
	if after.Seq == seq || after.Rows != 4 || after.CurY != 3 {
		t.Errorf("exited viewport: %+v", after)
	}
	want := s.lines(false)
	for i, line := range want {
		want[i] = strings.TrimRight(ansi.Strip(line), " ")
	}
	if !slices.Equal(after.Lines, want) || !slices.Equal(after.Lines, before.Lines[1:]) {
		t.Errorf("output after exit: %q", after.Lines)
	}
	select {
	case <-wake:
	default:
		t.Error("exit did not wake a waiting reader")
	}
	next, again := src.Wait()
	s.reserveStatus()
	if next != after.Seq || src.Text(math.MaxInt).Seq != next {
		t.Error("redraw changed the sequence")
	}
	select {
	case <-again:
		t.Error("redraw woke a waiting reader")
	default:
	}
}
