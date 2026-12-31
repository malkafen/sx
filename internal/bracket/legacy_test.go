package bracket

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func TestLegacyAltDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := Hold([]byte("\x1b\x1b[1"))
		end := time.Now().Add(JoinWait)
		for range 4 {
			time.Sleep(200 * time.Millisecond)
			if len(p.Resume([]byte("0"))) > 0 || !p.Deadline().Equal(end) {
				t.Fatal("fragment changed the total deadline")
			}
		}
		time.Sleep(time.Until(end))
		if string(p.Resume([]byte("A"))) != Escape+"A" {
			t.Fatal("expired control captured later typing")
		}
	})
}

func TestLegacyAltLateInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, tc := range []struct{ start, next, want string }{
			{"\x1b", "\x1b[A", Escape + "\x1b[A"},
			{"\x1b\x1b", "x", Escape + Escape + "x"},
			{"\x1b\x1b", "[27u", Escape + Escape},
			{"\x1b\x1b", "[200~", Escape + ansi.BracketedPasteStart},
			{"\x1b\x1b[", "200~", Escape + ansi.BracketedPasteStart},
		} {
			p := Hold([]byte(tc.start))
			p.AllowLegacyAlt()
			time.Sleep(altWait)
			if string(p.Resume([]byte(tc.next))) != tc.want || !p.Deadline().IsZero() {
				t.Error("late input changed an independent Escape")
			}
		}
	})
}

func TestLegacyTypingAfterEscape(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, key := range []string{"\x1b", "\x1b["} {
			for _, text := range []string{"?", "?1", ">", ">0;1"} {
				p := Hold([]byte(key))
				time.Sleep(40 * time.Millisecond)
				next := "\x1b["[len(key):] + text
				got := p.Resume([]byte(next))
				time.Sleep(JoinWait)
				got = append(got, p.Expire()...)
				if string(got) != string(Expired([]byte(key)))+next {
					t.Errorf("lost typing after %q: %q", key, got)
				}
			}
		}
	})
}
