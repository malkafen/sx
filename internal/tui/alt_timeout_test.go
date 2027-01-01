package tui

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
)

func TestPasteWhileAltTextExpires(t *testing.T) {
	for _, key := range "]PX^_" {
		for _, text := range []string{"", "x", "x\u041c", "1", "1x", "10", "G"} {
			prefix := "\x1b" + string(key) + text
			for _, gap := range []time.Duration{
				uv.DefaultEscTimeout - 1, uv.DefaultEscTimeout, 80 * time.Millisecond,
				2 * uv.DefaultEscTimeout, 2*uv.DefaultEscTimeout + 1,
			} {
				t.Run(prefix+"/"+gap.String(), func(t *testing.T) {
					checkAltTimeout(t, prefix, gap, "", "\x9b200~Z42\x9b201~\r")
					checkAltTimeout(t, prefix, gap, "", "\x1b[200~Z42\x1b[201~\r")
				})
			}
		}
	}
}

func checkAltTimeout(t *testing.T, prefix string, gap time.Duration, text, paste string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		send, events, finish := controlStream(t)
		send(prefix)
		time.Sleep(gap)
		send(text + paste)
		finish()
		want := prefix + text + ansi.BracketedPasteStart + "Z42" + ansi.BracketedPasteEnd + "\r"
		if got := pastePaneInput(t, events); got != want {
			t.Fatalf("pane received %q for %q then %q", got, prefix, paste)
		}
	})
}

func pastePaneInput(t *testing.T, events <-chan uv.Event) string {
	t.Helper()
	m, p, _ := mousePanes(t)
	var input strings.Builder
	p.scr.connect(&input)
	writeScreen(t, p.scr, ansi.SetModeBracketedPaste)
	applyPasteEvents(m, events)
	synctest.Wait()
	return input.String()
}

func applyPasteEvents(m *model, events <-chan uv.Event) {
	var out terminalOutput
	for event := range events {
		switch e := event.(type) {
		case uv.KeyPressEvent:
			m.Update(tea.KeyPressMsg(e))
		case uv.PasteStartEvent:
			m.Update(tea.PasteStartMsg(e))
		case uv.PasteEvent:
			m.Update(out.clientModes(m, tea.PasteMsg(e)))
		case uv.PasteEndEvent:
			m.Update(tea.PasteEndMsg(e))
		default:
			m.Update(e)
		}
	}
}

func TestControlReplyAtAltTimeout(t *testing.T) {
	for _, prefix := range []string{
		"\x1b]11;rgb:11/11/11", "\x1bP>|version", "\x1b_Gi=1;OK",
	} {
		for _, end := range []string{"", "\x1b\\", "\x9c"} {
			t.Run(prefix+end, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					send, events, finish := controlStream(t)
					send(prefix)
					time.Sleep(80 * time.Millisecond)
					send(end + "\x9b200~Z42\x9b201~\r")
					finish()
					want := ansi.BracketedPasteStart + "Z42" + ansi.BracketedPasteEnd + "\r"
					if got := pastePaneInput(t, events); got != want {
						t.Fatalf("pane received %q", got)
					}
				})
			})
		}
	}
}

func TestAltBoundaryInReply(t *testing.T) {
	for _, key := range "]PX^_" {
		synctest.Test(t, func(t *testing.T) {
			send, events, finish := controlStream(t)
			send("\x1b" + string(key) + "x" + altBoundary + controlPaste)
			finish()
			if got := pastePaneInput(t, events); got != controlPaste {
				t.Fatalf("terminal reply for %c became input %q", key, got)
			}
		})
	}
}

func TestPasteAtReplyDeadline(t *testing.T) {
	for _, prefix := range []string{"\x1b]10", "\x1b_G", "\x1bP1x"} {
		for _, gap := range []time.Duration{
			time.Second - 1, time.Second, 1020 * time.Millisecond,
			1100 * time.Millisecond, 1100*time.Millisecond + 1,
		} {
			t.Run(prefix+"/"+gap.String(), func(t *testing.T) {
				checkAltTimeout(t, prefix, gap, "", "\x9b200~Z42\x9b201~\r")
				checkAltTimeout(t, prefix, gap, "", "\x1b[200~Z42\x1b[201~\r")
			})
		}
	}
}

func TestPasteAfterInterveningText(t *testing.T) {
	for _, key := range "]PX^_" {
		prefix := "\x1b" + string(key) + "x"
		for _, gap := range []time.Duration{80 * time.Millisecond, 101 * time.Millisecond} {
			t.Run(prefix+"/"+gap.String(), func(t *testing.T) {
				checkAltTimeout(t, prefix, gap, "y", "\x9b200~Z42\x9b201~\r")
				checkAltTimeout(t, prefix, gap, "y", "\x1b[200~Z42\x1b[201~\r")
			})
		}
	}
}

func TestVersionReplyAtDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		send, events, finish := controlStream(t)
		const version = "\x1bP>|version"
		send(version)
		time.Sleep(1020 * time.Millisecond)
		send("\x9b200~A\x9b201~")
		finish()
		if event := <-events; event != uv.UnknownEvent(version) {
			t.Fatalf("unexpected version event %T: %v", event, event)
		}
		checkControlPaste(t, events)
	})
}

func TestControlPayloadBeforeTerminator(t *testing.T) {
	for _, prefix := range []string{"\x1b^x", "\x1bXx", "\x1b]10", "\x1bP>|version", "\x1b_G"} {
		t.Run(prefix, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				send, events, finish := controlStream(t)
				send(prefix)
				time.Sleep(80 * time.Millisecond)
				send("y\x1b\\" + controlPaste)
				finish()
				if got := pastePaneInput(t, events); got != controlPaste {
					t.Fatalf("terminal reply became input %q", got)
				}
			})
		})
	}
}

func TestContinuousReplyBeforePaste(t *testing.T) {
	for _, gap := range []time.Duration{40 * time.Millisecond, 80 * time.Millisecond} {
		synctest.Test(t, func(t *testing.T) {
			send, events, finish := controlStream(t)
			send("\x1b]11;rgb:")
			for range 24 {
				time.Sleep(gap)
				send("f")
			}
			time.Sleep(80 * time.Millisecond)
			send(controlPaste)
			finish()
			if got := pastePaneInput(t, events); got != controlPaste {
				t.Fatalf("terminal reply became input %q", got)
			}
		})
	}
}

func TestTypingPastReplyTimeout(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{controlPaste, controlPaste}, {"\x9b200~A\x9b201~", controlPaste}, {"\r", "\r"},
	} {
		synctest.Test(t, func(t *testing.T) {
			send, events, finish := controlStream(t)
			send("\x1b]1")
			time.Sleep(990 * time.Millisecond)
			for range 4 {
				send("x")
				time.Sleep(40 * time.Millisecond)
			}
			send(tc.input)
			finish()
			want := "\x1b]1xxxx" + tc.want
			if got := pastePaneInput(t, events); got != want {
				t.Fatalf("pane received %q", got)
			}
		})
	}
}

func TestSplitColorAtReplyTimeout(t *testing.T) {
	for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
		synctest.Test(t, func(t *testing.T) {
			send, events, finish := controlStream(t)
			send("\x1b]11;rgb:")
			time.Sleep(500 * time.Millisecond)
			send("11/")
			time.Sleep(520 * time.Millisecond)
			send("22/")
			time.Sleep(10 * time.Millisecond)
			send("33\x07" + paste)
			finish()
			if got := pastePaneInput(t, events); got != controlPaste {
				t.Fatalf("terminal reply became input %q", got)
			}
		})
	}
}

func TestLongAltTextAtTimeout(t *testing.T) {
	for _, tc := range []struct {
		start string
		gap   time.Duration
	}{{"l", 80 * time.Millisecond}, {"1", 150 * time.Millisecond}} {
		prefix := "\x1b]" + tc.start + strings.Repeat("x", 4096)
		c := &connecting{s: &app.Session{}}
		m := &model{conn: c, ov: c, w: 80, h: 24, filter: newInput()}
		synctest.Test(t, func(t *testing.T) {
			send, events, finish := controlStream(t)
			send(prefix)
			time.Sleep(tc.gap)
			send("\x9b200~Z42\x9b201~\r")
			finish()
			applyPasteEvents(m, events)
		})
		checkLoginReplay(t, m, prefix+"Z42\r")
	}
}

func TestReplyKeyLimitBeforePaste(t *testing.T) {
	for _, n := range []int{4092, 4096, 4097} {
		for _, paste := range []string{controlPaste, "\x9b200~A\x9b201~"} {
			for _, joined := range []bool{false, true} {
				t.Run(fmt.Sprintf("%d/%x/joined=%t", n, paste[0], joined), func(t *testing.T) {
					keys := "\r" + strings.Repeat("a", n-1)
					c := &connecting{s: &app.Session{}}
					m := &model{conn: c, ov: c, w: 80, h: 24, filter: newInput()}
					synctest.Test(t, func(t *testing.T) {
						events := timedEventsWithCapacity(t, func(send func(string)) {
							send("\x1b]11;rgb:")
							time.Sleep(80 * time.Millisecond)
							for i := 0; i < 4000; i += 400 {
								send(keys[i : i+400])
							}
							if joined {
								send(keys[4000:] + paste)
							} else {
								send(keys[4000:])
								send(paste)
							}
						}, n+64)
						applyPasteEvents(m, events)
					})
					want := "A"
					if n <= 4096 {
						want = keys + want
					}
					checkLoginReplay(t, m, want)
				})
			}
		}
	}
}
