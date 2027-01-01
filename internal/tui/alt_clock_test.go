package tui

import (
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/malkafen/sx/internal/bracket"
)

// On a real clock the first escape timer can fire strictly after its
// deadline. A synthetic clock always reaches that deadline exactly.
func TestAltOnRealClock(t *testing.T) {
	for _, tc := range []struct{ prefix, key, ending string }{
		{"\x1b]1", "x", "\r"}, {"\x1b]1", "x", controlPaste},
		{"\x1b]1", "9", controlPaste}, {"\x1b_G", "x", controlPaste},
		{"\x1bP1x", "x", controlPaste},
	} {
		t.Run("typing/"+tc.prefix+tc.key+tc.ending, func(t *testing.T) {
			t.Parallel()
			got := timedPaneInput(t, func(send func(string)) {
				send(tc.prefix)
				for range 17 {
					time.Sleep(65 * time.Millisecond)
					send(tc.key)
				}
				time.Sleep(65 * time.Millisecond)
				send(tc.ending)
			})
			if want := tc.prefix + strings.Repeat(tc.key, 17) + tc.ending; got != want {
				t.Fatalf("pane received %q, want %q", got, want)
			}
		})
	}
	for _, prefix := range []string{"\x1b]11;rgb:", "\x1b_Gi=3;", "\x1bP>|version"} {
		t.Run("reply/"+prefix, func(t *testing.T) {
			t.Parallel()
			got := timedPaneInput(t, func(send func(string)) {
				send(prefix)
				for range 24 {
					time.Sleep(80 * time.Millisecond)
					send("f")
				}
				time.Sleep(80 * time.Millisecond)
				send(controlPaste)
			})
			if got != controlPaste {
				t.Fatalf("terminal reply became input %q", got)
			}
		})
	}
	t.Run("split UTF-8", func(t *testing.T) {
		t.Parallel()
		got := timedPaneInput(t, func(send func(string)) {
			send("\x1b]1")
			time.Sleep(1200 * time.Millisecond)
			p := bracket.Hold([]byte{0xd0})
			send(string(p.Resume([]byte{0x9c})))
			send("\r")
		})
		if got != "\x1b]1\u041c\r" {
			t.Fatalf("pane received %q", got)
		}
	})
}

func timedEvents(t *testing.T, run func(func(string))) <-chan uv.Event {
	t.Helper()
	return timedEventsWithCapacity(t, run, 128)
}

func timedEventsWithCapacity(t *testing.T, run func(func(string)), capacity int) <-chan uv.Event {
	t.Helper()
	r, w := io.Pipe()
	defer w.Close()
	events := make(chan uv.Event, capacity)
	done := make(chan error, 1)
	go func() {
		err := uv.NewTerminalReader(r, "xterm").StreamEvents(t.Context(), events)
		close(events)
		done <- err
	}()
	var enc pasteReader
	run(func(s string) {
		t.Helper()
		if _, err := w.Write(enc.encode(nil, []byte(s))); err != nil {
			t.Fatal(err)
		}
	})
	w.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	return events
}

func timedPaneInput(t *testing.T, run func(func(string))) string {
	t.Helper()
	events := timedEvents(t, run)
	var got string
	synctest.Test(t, func(t *testing.T) {
		got = pastePaneInput(t, events)
	})
	return got
}

func TestAltCombinedRead(t *testing.T) {
	for _, tc := range []struct{ name, prefix, tail, want string }{
		{"dcs-key", "\x1bP1", "x", "\x1bP1x"},
		{"osc-color", "\x1b]11;rgb:", "11/22/33", ""},
		{"osc-header", "\x1b]11", ";rgb:11/22/33", ""},
		{"version", "\x1bP>|version", "1.0", ""},
		{"graphics", "\x1b_Gi=1", ";OK", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
				for _, gap := range []time.Duration{80 * time.Millisecond, 150 * time.Millisecond} {
					testAltReads(t, gap, tc.want+controlPaste, tc.prefix, tc.tail+paste)
					testAltReads(t, gap, tc.want+controlPaste, tc.prefix, tc.tail, paste)
				}
			}
		})
	}
}

func TestAltThenCancelKey(t *testing.T) {
	for _, key := range "]PX^_" {
		prefix := "\x1b" + string(key) + strings.Repeat("x", 63)
		t.Run(string(key), func(t *testing.T) {
			for _, gap := range []time.Duration{80 * time.Millisecond, 150 * time.Millisecond} {
				testAltReads(t, gap, prefix+"\x18", prefix, "\x18")
				testAltReads(t, gap, prefix+"\x18"+controlPaste, prefix, "\x18"+controlPaste)
			}
		})
	}
}

func TestAltTailThenCancelKey(t *testing.T) {
	for _, tc := range []struct{ name, prefix, tail, want string }{
		{"dcs-key", "\x1bP1", "x", "\x1bP1x\x18"},
		{"osc-key", "\x1b]1", "x", "\x1b]1x\x18"},
		{"osc-color", "\x1b]11;rgb:", "11/22/33", ""},
		{"graphics", "\x1b_Gi=1", ";OK", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
				want := tc.want + controlPaste
				testAltReads(t, 80*time.Millisecond, want, tc.prefix, tc.tail+"\x18"+paste)
				testAltReads(t, 80*time.Millisecond, want, tc.prefix, tc.tail, "\x18"+paste)
			}
		})
	}
}

func testAltReads(t *testing.T, gap time.Duration, want string, reads ...string) {
	t.Helper()
	run := func(send func(string)) {
		send(reads[0])
		time.Sleep(gap)
		for _, read := range reads[1:] {
			send(read)
		}
	}
	t.Run("synthetic/"+gap.String(), func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			if got := pastePaneInput(t, timedEvents(t, run)); got != want {
				t.Fatalf("reads %q produced %q, want %q", reads, got, want)
			}
		})
	})
	t.Run("real/"+gap.String(), func(t *testing.T) {
		t.Parallel()
		if got := timedPaneInput(t, run); got != want {
			t.Fatalf("reads %q produced %q, want %q", reads, got, want)
		}
	})
}
