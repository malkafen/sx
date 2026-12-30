package tui

import (
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"

	"github.com/malkafen/sx/internal/share"
)

func writeWhilePaused(t *testing.T, src *sharedScreen, text string) {
	t.Helper()
	src.mu.Lock()
	src.pause(true)
	src.mu.Unlock()
	writeScreen(t, src.screen, text)
	src.mu.Lock()
	src.pause(false)
	src.mu.Unlock()
}

func TestSharedScreenPendingControl(t *testing.T) {
	for _, tc := range []struct {
		name, end string
	}{
		{"insert line", "1L"},
		{"scroll down", "T"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScreen(12, 5)
			defer s.close()
			src, live := s.share(false), s.share(false)
			writeScreen(t, s, "visible")
			writeWhilePaused(t, src, "\x1b[")
			for i := range len(tc.end) {
				writeScreen(t, s, tc.end[i:i+1])
			}
			writeScreen(t, s, "\x1b[4;1Hnew")
			checkRows(t, src.Text(0).Lines, "", share.HiddenLine, "", "new")
			checkRows(t, live.Text(0).Lines, "", "visible", "", "new")
		})
	}
}

func TestSharedScreenRepeatAfterErase(t *testing.T) {
	s := newScreen(12, 5)
	defer s.close()
	src, live := s.share(false), s.share(false)
	writeWhilePaused(t, src, "Z")
	writeScreen(t, s, "\x1b[H\x1b[2K\x1b[L")
	if len(src.private) != 0 {
		t.Fatal("erased row still masked")
	}
	writeScreen(t, s, "\x1b[4b\r\nnew")
	checkRows(t, src.Text(0).Lines, share.HiddenLine, "new")
	checkRows(t, live.Text(0).Lines, "ZZZZ", "new")
}

func TestShareControlIndex(t *testing.T) {
	for _, tc := range []struct {
		name, setup    string
		index, escapeD shareOp
	}{
		{"main", "", shareStable, shareStable},
		{"vertical", "\x1b[2;4r", shareMove, shareMove},
		{"horizontal", "\x1b[?69h\x1b[2;9s", shareMove, shareMove},
		{"alternate", "\x1b[?1049h", shareIndex, shareMove},
		{"alternate region", "\x1b[?1049h\x1b[2;4r", shareMove, shareMove},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newScreen(12, 5)
			defer s.close()
			writeScreen(t, s, tc.setup)
			for _, c := range []byte{ansi.IND, ansi.LF, ansi.VT, ansi.FF} {
				if got := s.shareControl(parser.GroundState, parser.ExecuteAction, c); got != tc.index {
					t.Errorf("control %x: got %d, want %d", c, got, tc.index)
				}
			}
			if got := s.shareControl(parser.CsiParamState, parser.ExecuteAction, ansi.RI); got != shareMove {
				t.Errorf("reverse index during CSI: got %d", got)
			}
			for _, esc := range []struct {
				c    byte
				want shareOp
			}{
				{'D', tc.escapeD}, {'M', shareMove}, {'c', shareMove}, {'7', shareStable},
			} {
				if got := s.shareControl(parser.EscapeState, parser.DispatchAction, esc.c); got != esc.want {
					t.Errorf("ESC %c: got %d, want %d", esc.c, got, esc.want)
				}
			}
		})
	}
}

func TestShareControlCSI(t *testing.T) {
	s := newScreen(12, 5)
	defer s.close()
	for _, tc := range []struct {
		seq  string
		want shareOp
	}{
		{"r", shareBoundary}, {"s", shareBoundary},
		{"2r", shareBoundary}, {"2$r", shareStable},
		{"?69h", shareBoundary}, {"?69l", shareBoundary},
		{"4h", shareStable}, {"?2J", shareStable},
		{"J", shareStable}, {"1J", shareStable},
		{"2J", shareMove}, {"3J", shareMove},
		{"L", shareMove}, {"M", shareMove}, {"S", shareMove}, {"T", shareMove},
		{"4b", shareRepeat}, {"2K", shareStable},
	} {
		last := len(tc.seq) - 1
		for _, b := range []byte("\x1b[" + tc.seq[:last]) {
			s.scan.Advance(b)
		}
		state, c := s.scan.State(), tc.seq[last]
		action := s.scan.Advance(c)
		if got := s.shareControl(state, action, c); got != tc.want {
			t.Errorf("CSI %s: got %d, want %d", tc.seq, got, tc.want)
		}
	}
}
