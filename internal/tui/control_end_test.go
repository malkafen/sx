package tui

import (
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/malkafen/sx/internal/bracket"
)

func TestEmptyControlBeforePaste(t *testing.T) {
	for _, head := range []string{"\x98", "\x9e", "\x9f", "\x90", "\x9d"} {
		t.Run(fmt.Sprintf("%x", head), func(t *testing.T) {
			for _, end := range []string{"", "\x1b[?2026;2$y", "\x1b[1;1R", "\x1b\\"} {
				t.Run(fmt.Sprintf("%x", end), func(t *testing.T) {
					checkLoginReplay(t, loginInput(t, inputRecord(head+end+controlPaste)), "A")
				})
			}
		})
	}
}

func TestAltBeforeLineFeed(t *testing.T) {
	for _, key := range "]PX^_" {
		raw := "\x1b" + string(key) + "abc\n"
		t.Run(raw, func(t *testing.T) {
			checkLoginReplay(t, loginInput(t, inputRecord(raw+controlPaste+"\r")), raw+"A\r")
		})
	}
}

func TestSplitControlEnd(t *testing.T) {
	for _, head := range []string{"\x1b]11;rgb:01/01/01", "\x1bP>|version", "\x1b_Gi=1;OK", "\x9d11;rgb:00/00/00", "\x90>|version", "\x9fGi=1;OK"} {
		t.Run(fmt.Sprintf("%x", head), func(t *testing.T) {
			wire := readDelayed(t, head+"\x1b", 33*time.Millisecond, "\\")
			for e := range legacyEvents(t, strings.NewReader(wire)) {
				if _, ok := e.(uv.KeyPressEvent); ok {
					t.Fatalf("terminator became %v", e)
				}
			}
			checkLoginReplay(t, loginInput(t, inputRecord("a"+head+"\x1b[27u\\b")), "ab")
		})
	}
}

func TestShortCursorReply(t *testing.T) {
	for _, pos := range []string{"1;1R", "01;01R", "1;10R"} {
		data := "x\x9b" + pos + "y"
		checkLoginReplay(t, loginInput(t, inputRecord(data)), "xy")
		for i := 1; i < len(data); i++ {
			if got := readDelayed(t, data[:i], time.Millisecond, data[i:]); got != "x\x1b[?"+pos+"y" {
				t.Fatalf("split %d changed cursor report to %q", i, got)
			}
		}
	}
	checkLoginReplay(t, loginInput(t, inputRecord("Û1;1R")), "Û1;1R")
}

func TestSplitCursorPosition(t *testing.T) {
	for _, raw := range []string{"\x1b[24;80R", "\x1b[2;3R", "\x1b[137;3R", "\x9b24;80R"} {
		t.Run(fmt.Sprintf("%x", raw), func(t *testing.T) {
			for cut := 1; cut < len(raw); cut++ {
				wire := readDelayed(t, raw[:cut], 23*time.Millisecond, raw[cut:])
				for e := range legacyEvents(t, strings.NewReader(wire)) {
					if _, ok := e.(uv.KeyPressEvent); ok {
						t.Fatalf("reply split at %d produced %v", cut, e)
					}
				}
			}
			checkLoginReplay(t, loginInput(t, inputRecord("a"+raw+"b")), "ab")
		})
	}
}

func TestSplitModifiedF3(t *testing.T) {
	for mod := '2'; mod <= '8'; mod++ {
		raw := "\x1b[1;" + string(mod) + "R"
		if got := readDelayed(t, raw[:2], 23*time.Millisecond, raw[2:]); got != raw {
			t.Errorf("modified F3 %q became %q", raw, got)
		}
	}
}

func TestAltBracketPunctuation(t *testing.T) {
	for _, text := range []string{";", ";abc", ":abc", "a;b", "x;11;rgb"} {
		raw := "\x1b]" + text
		t.Run(text, func(t *testing.T) {
			checkLoginReplay(t, loginInput(t, inputRecord(raw)), raw)
			checkLoginReplay(t, loginInput(t, inputRecord("\x1b]")+inputRecord(text)), raw)
		})
	}
	for _, raw := range []string{"\x1b];ignored\x07", "\x1b];ignored\x1b\\", "\x1b]11;rgb:00/00/00\x07"} {
		checkLoginReplay(t, loginInput(t, inputRecord(raw+"a")), "a")
	}
}

func TestAltAtReaderTimeout(t *testing.T) {
	for _, key := range "]XP^_" {
		raw := "\x1b" + string(key)
		t.Run(raw, func(t *testing.T) {
			var r pasteReader
			prefix := r.encode(nil, []byte(raw))
			r.control.last = time.Now().Add(-uv.DefaultEscTimeout)
			suffix := r.encode(nil, []byte("Мир"+controlPaste))
			both := legacyEvents(t, strings.NewReader(string(prefix)+string(suffix)))
			var decoder uv.EventDecoder
			_, alt := decoder.Decode([]byte(raw))
			if got := <-both; got != alt {
				t.Fatalf("held key became %v", got)
			}
			for _, events := range []<-chan uv.Event{both, legacyEvents(t, strings.NewReader(string(suffix)))} {
				for _, code := range "Мир" {
					if got := <-events; got != (uv.KeyPressEvent{Code: code, Text: string(code)}) {
						t.Fatalf("expected %c, got %#v", code, got)
					}
				}
				if <-events != (uv.PasteStartEvent{}) || <-events != (uv.PasteEvent{Content: "41"}) || <-events != (uv.PasteEndEvent{}) || len(events) != 0 {
					t.Fatal("paste changed at timeout")
				}
			}
		})
	}
}

func TestAltPBeforeInvalidDCS(t *testing.T) {
	for _, text := range []string{"-1arg", "éa", "Мир", "?+4cmd", "foo", "a-b", "1.2a", "-a", "aМ"} {
		raw := "\x1bP" + text
		t.Run(text, func(t *testing.T) {
			for _, end := range []string{"\r", controlPaste} {
				want := raw + end
				if end == controlPaste {
					want = raw + "A"
				}
				checkLoginReplay(t, loginInput(t, inputRecord(raw+end)), want)
				checkLoginReplay(t, loginInput(t, inputRecord("\x1bP")+inputRecord(text+end)), want)
			}
		})
	}
}

func TestShortModeReply(t *testing.T) {
	for _, reply := range []string{"\x9b?2026;2$y", "\x9b?1;2c", "\x9b>4;2m"} {
		for i := 1; i < len(reply); i++ {
			if bracket.Tail([]byte(reply[:i])) != i {
				t.Fatalf("reply prefix released at %d", i)
			}
			if wire := readDelayed(t, reply[:i], time.Millisecond, reply[i:]); wire != reply {
				t.Fatalf("split %d changed reply", i)
			}
		}
		checkLoginReplay(t, loginInput(t, inputRecord("a"+reply+"b")), "ab")
	}
}

func TestBeginIsNotText(t *testing.T) {
	checkLoginReplay(t, loginInput(t, inputRecord("x\x1b[Ey")), "xy")
}

func TestSlowShortControlReply(t *testing.T) {
	for _, head := range []string{"\x9d11;rgb:", "\x90>|", "\x9fGi=1;", "\x98", "\x9e"} {
		t.Run(fmt.Sprintf("%x", head), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				send, events, finish := controlStream(t)
				send(head)
				time.Sleep(200 * time.Millisecond)
				send("Мир\x1b")
				time.Sleep(90 * time.Millisecond)
				send("\\z")
				finish()
				if got := <-events; got != (uv.KeyPressEvent{Code: 'z', Text: "z"}) || len(events) != 0 {
					t.Fatalf("control string changed typing: %v", got)
				}
			})
		})
	}
}

func TestInvalidDCSReleasesEnter(t *testing.T) {
	for _, text := range []string{"-1arg", "?+4cmd", "1.2a"} {
		t.Run(text, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				send, events, finish := controlStream(t)
				defer finish()
				send("\x1bP" + text + "\r")
				time.Sleep(2 * uv.DefaultEscTimeout)
				synctest.Wait()
				var enters int
				for len(events) > 0 {
					if e, ok := (<-events).(uv.KeyPressEvent); ok && e.Code == uv.KeyEnter {
						enters++
					}
				}
				if enters != 1 {
					t.Fatalf("received %d Enter events", enters)
				}
			})
		})
	}
}
