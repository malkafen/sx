package tui

import (
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

func TestInterruptBeforeControl(t *testing.T) {
	for _, key := range "]PX^_O" {
		for _, next := range []string{"\x18", "\x1a", "\x1b\\", "\x07"} {
			raw := "\x1b" + string(key) + "x\x03" + next + "\r"
			m := loginInput(t, inputRecord("queued")+inputRecord(raw))
			if !m.conn.aborted || len(m.conn.typed) > 0 {
				t.Errorf("lost interrupt in %q", raw)
			}
		}
	}
}

func TestCursorReportAndF3(t *testing.T) {
	for _, raw := range []string{"\x1b[1;1R", "\x1b[1;20R", "\x1b[1;100R", "\x1b[01;01R", "\x1b[000001;012R"} {
		t.Run(raw, func(t *testing.T) {
			for cut := 1; cut < len(raw); cut++ {
				wire := readDelayed(t, raw[:cut], 23*time.Millisecond, raw[cut:])
				for e := range legacyEvents(t, strings.NewReader(wire)) {
					if _, ok := e.(uv.KeyPressEvent); ok {
						t.Fatalf("cursor report %q at %d became %v", raw, cut, e)
					}
				}
			}
			checkLoginReplay(t, loginInput(t, inputRecord("a"+raw+"b")), "ab")
		})
	}
	for _, raw := range []string{"\x1bOR", "\x1b[1;2R", "\x1b[1;3R", "\x1b[1;5R"} {
		checkLoginReplay(t, loginInput(t, inputRecord(raw)), raw)
	}
}

func TestAltConsoleBurst(t *testing.T) {
	for _, key := range "]PX^_" {
		for i := range 5 {
			raw := "\x1b" + string(key) + "abc"
			cmd := "\x1b[[" + string(rune('A'+i))
			want := []string{"\x1bOP", "\x1bOQ", "\x1bOR", "\x1bOS", "\x1b[15~"}[i]
			t.Run(raw+cmd, func(t *testing.T) { checkLoginReplay(t, loginInput(t, inputRecord(raw+cmd)), raw+want) })
		}
	}
}
