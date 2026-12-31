package tui

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/malkafen/sx/internal/bracket"
)

func TestAltBracketBeforeControl(t *testing.T) {
	for _, key := range []string{"\r", "\t", "\x04", "\x7f", "Ж"} {
		raw := "\x1b[" + key
		t.Run(key, func(t *testing.T) {
			checkLoginReplay(t, loginInput(t, inputRecord(raw)), raw)
		})
	}
}

func TestLongDeviceReply(t *testing.T) {
	for _, prefix := range []string{"\x1b[?", "\x9b?", "\x1b[>"} {
		raw := prefix + strings.Repeat("1;", 32) + "5c"
		checkLoginReplay(t, loginInput(t, inputRecord("x"+raw+"y")), "xy")
		for i := 1; i < len(raw); i++ {
			if bracket.Tail([]byte(raw[:i])) != i {
				t.Fatalf("early release at %d", i)
			}
		}
	}
}

func TestAltTextAtDecoderDeadline(t *testing.T) {
	for _, key := range "]PX^_" {
		raw := "\x1b" + string(key) + "abc"
		t.Run(raw, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				if bracket.Tail([]byte(raw)) != len(raw) {
					t.Fatal("partial control exposed to a second timer")
				}
				p := bracket.Hold([]byte(raw))
				time.Sleep(51 * time.Millisecond)
				data := p.Resume([]byte(controlPaste))
				if string(data) == raw+controlPaste || len(data) == 0 {
					t.Fatal("expired key is still ambiguous")
				}
			})
			for _, delay := range []time.Duration{42, 60} {
				wire := readDelayed(t, raw, delay*time.Millisecond, controlPaste)
				if !strings.HasSuffix(wire, "\x1b[200~41\x1b[201~") {
					t.Fatal("missing paste")
				}
			}
		})
	}
}

func TestAltTextSplitTerminator(t *testing.T) {
	for _, key := range "]PX^_" {
		raw := "\x1b" + string(key) + "abc"
		synctest.Test(t, func(t *testing.T) {
			p := bracket.Hold([]byte(raw))
			if len(p.Resume([]byte{0x1b})) != 0 {
				t.Fatal("control ended early")
			}
			if d := time.Until(p.Deadline()); d != 250*time.Millisecond {
				t.Fatalf("standalone Escape waits %s", d)
			}
			if data := p.Resume([]byte{'\\'}); string(data) != raw+"\x1b\\" {
				t.Fatal("lost string terminator")
			}
		})
	}
}
