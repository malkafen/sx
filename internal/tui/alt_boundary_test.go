package tui

import (
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
)

func TestAltBeforeReportOrPaste(t *testing.T) {
	for _, key := range "]PX^_" {
		for _, suffix := range []string{controlPaste, "\x1b[1;1R", "\x1b[?1;2c", "\x1b[1;2R", "\x1b[1;10R", "\x18d", "\x1az"} {
			prefix := "\x1b" + string(key) + "abc"
			want := prefix
			switch suffix {
			case controlPaste:
				want += "A"
			case "\x1b[1;2R", "\x18d", "\x1az":
				want += suffix
			}
			t.Run(prefix+suffix, func(t *testing.T) {
				raw := prefix + suffix
				for cut := 0; cut <= len(prefix); cut++ {
					checkLoginReplay(t, loginInput(t, inputRecord(raw[:cut])+inputRecord(raw[cut:])), want)
				}
			})
		}
	}
}

func TestDelayedAltO(t *testing.T) {
	for _, delay := range []time.Duration{24 * time.Millisecond, 39 * time.Millisecond, 90 * time.Millisecond} {
		wire := readDelayed(t, "\x1bO", delay, "abc")
		events := legacyEvents(t, strings.NewReader(wire))
		if <-events != (uv.KeyPressEvent{Code: 'o', Mod: uv.ModAlt | uv.ModShift}) {
			t.Fatalf("lost Alt+O before text at %v", delay)
		}
		for _, r := range "abc" {
			if got := <-events; got != (uv.KeyPressEvent{Code: r, Text: string(r)}) {
				t.Fatalf("expected %c got %v", r, got)
			}
		}
	}
}

func TestAltBeforePasteAcrossReads(t *testing.T) {
	for _, prefix := range []string{"\x1b^message", "\x1bXmessage", "\x1bPabc", "\x1b_abc"} {
		t.Run(prefix, func(t *testing.T) {
			for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
				raw := prefix + paste
				for cut := 0; cut <= len(raw); cut++ {
					checkLoginReplay(t, loginInput(t, inputRecord(raw[:cut])+inputRecord(raw[cut:])), prefix+"A")
				}
			}
		})
	}
}

func TestAltUnicodeBoundary(t *testing.T) {
	for _, key := range "]PX^_" {
		for _, text := range []string{"М", "aМ", "Маска", "a世", "aМ.\r", "aロ"} {
			prefix := "\x1b" + string(key) + text
			t.Run(prefix, func(t *testing.T) {
				for _, suffix := range []string{"", controlPaste, "\x1b[D"} {
					want := prefix + suffix
					if suffix == controlPaste {
						want = prefix + "A"
					}
					checkLoginReplay(t, loginInput(t, inputRecord(prefix+suffix)), want)
				}
			})
		}
	}
}
