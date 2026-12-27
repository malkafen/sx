package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestFrameShrinkKeepsCorner(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	t.Cleanup(m.shutdown)
	for _, height := range []int{7, 8, 9, 10, 11} {
		sized(m, 80, 24)
		m.View()
		sized(m, 80, height)
		view := m.View()
		// Bubble Tea erases any remaining rows after painting a shorter frame.
		frame := ansi.CursorHomePosition + strings.ReplaceAll(view, "\n", "\r\n") + ansi.EraseScreenBelow + ansi.CursorPosition(0, height)
		out, err := os.CreateTemp(t.TempDir(), "redraw")
		if err != nil {
			t.Fatal(err)
		}
		_, err = newCursorOut(out).Write([]byte(frame))
		out.Close()
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(out.Name())
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "\x1b_sx") {
			t.Fatal("internal mark reached the terminal")
		}
		s := newScreen(80, height)
		if _, err := s.Write(data); err != nil {
			t.Fatal(err)
		}
		rows := s.lines(false)
		s.close()
		border := strings.Count(strings.TrimSuffix(view, "\n"), "\n")
		if !strings.HasSuffix(ansi.Strip(rows[border]), "┘") {
			t.Errorf("height %d: %q", height, ansi.Strip(rows[border]))
		}
		if border < height-1 && !strings.Contains(string(data), ansi.EraseScreenBelow) {
			t.Error("did not clear below a shorter border")
		}
	}
}
