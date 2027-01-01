package tui

import (
	"strconv"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"

	"github.com/malkafen/sx/internal/app"
)

func TestLongAltTextBeforePaste(t *testing.T) {
	const paste = "\x9b200~Z42\x9b201~\r"
	for _, n := range []int{4094, 4095, 4096, 16384} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			prefix := "\x1b]" + strings.Repeat("x", n)
			checkLoginReplay(t, loginInput(t, inputRecord(prefix+paste)), prefix+"Z42\r")
			records := inputRecord(prefix[:4096]) + inputRecord(prefix[4096:]+"Л界🙂") + inputRecord(paste)
			checkLoginReplay(t, loginInput(t, records), prefix+"Л界🙂Z42\r")
		})
	}
}

func TestLongAltTextIntroducers(t *testing.T) {
	for _, first := range []string{"1", ";", "l", "L", "1234"} {
		t.Run(first, func(t *testing.T) {
			prefix := "\x1b]" + first + strings.Repeat("x", 4095)
			checkLoginReplay(t, loginInput(t, inputRecord(prefix+"\x9b200~A\x9b201~\r")), prefix+"A\r")
		})
	}
	for _, digit := range []string{"0", "9"} {
		t.Run("digits"+digit, func(t *testing.T) {
			prefix := "\x1b]" + strings.Repeat(digit, 4096)
			checkLoginReplay(t, loginInput(t, inputRecord(prefix+"\x9b200~A\x9b201~\r")), prefix+"A\r")
		})
	}
}

func TestLongReplyBeforePaste(t *testing.T) {
	for _, intro := range []string{"\x1b]52;c;", "\x1b];", "\x1b]l", "\x1b]L", "\x1bP>|"} {
		t.Run(intro, func(t *testing.T) {
			reply := intro + strings.Repeat("x", 8192) + "Мир界🙂"
			for _, end := range []string{"\x1b\\", "\x9c", "\x07"} {
				if end == "\x07" && intro == "\x1bP>|" {
					continue
				}
				input := inputRecord(reply[:4096]) + inputRecord(reply[4096:]) + inputRecord(end+"\x9b200~Z42\x9b201~\r")
				checkLoginReplay(t, loginInput(t, input), "Z42\r")
			}
		})
	}
}

func TestAltBeforeEitherPasteMarker(t *testing.T) {
	for _, prefix := range []string{"lМ", "LМ", ";М", strings.Repeat("9", 4096)} {
		for _, paste := range []string{"\x1b[200~A\x1b[201~", "\x9b200~A\x9b201~"} {
			t.Run(strconv.Itoa(len(prefix))+"/"+strconv.Itoa(len(paste)), func(t *testing.T) {
				text := "\x1b]" + prefix
				checkLoginReplay(t, loginInput(t, inputRecord(text)+inputRecord(paste)), text+"A")
			})
		}
	}
}

func TestLateOSCCommand(t *testing.T) {
	var c pasteControl
	c.kind = ']'
	for range 8192 {
		c.remember('0')
	}
	c.remember(';')
	for range 8192 {
		c.remember('x')
	}
	if len(c.typing) > 8195 || c.controlKey('\t') {
		t.Fatal("kept buffering an OSC reply")
	}
}

func TestLongExpiredAlt(t *testing.T) {
	text := "\x1b]l" + strings.Repeat("М", 2050)
	c := &connecting{s: &app.Session{}}
	m := &model{conn: c, ov: c, w: 80, h: 24, filter: newInput()}
	m.Update(uv.UnknownEvent(strings.ReplaceAll(text, "\x9c", "\xffs")))
	checkLoginReplay(t, m, text)
}

func TestLegacyTextLimit(t *testing.T) {
	text := "\x1b]" + strings.Repeat("x", typeAheadLimit)
	if !legacyTyping(text) || legacyTyping(text+"x") || legacyTyping("\x1bP"+text[2:]) {
		t.Fatal("wrong recovery limit")
	}
}

func TestAltBeforeSplitEscape(t *testing.T) {
	for _, first := range []string{"l", "L", ";"} {
		prefix := "\x1b]" + first + "М"
		for _, tail := range []string{controlPaste, "\x1bOP"} {
			for i := 0; i <= 2; i++ {
				t.Run(first+strconv.Itoa(i)+strconv.Itoa(len(tail)), func(t *testing.T) {
					want := prefix + "A"
					if tail == "\x1bOP" {
						want = prefix + tail
					}
					checkLoginReplay(t, loginInput(t, inputRecord(prefix+tail[:i])+inputRecord(tail[i:])), want)
				})
			}
		}
	}
}

func TestLongOSCNumber(t *testing.T) {
	prefix := "\x1b]" + strings.Repeat("9", 8192) + ";c;x\t"
	for _, end := range []string{"\x1b\\", "\x07", "\x9c"} {
		checkLoginReplay(t, loginInput(t, inputRecord(prefix)+inputRecord(end+controlPaste)), "A")
	}
}

func TestAltBeforeShortReport(t *testing.T) {
	const prefix = "\x1b]lМ"
	const report = "\x9b1;1R"
	input := inputRecord(prefix + report + "\x9b200~A\x9b201~")
	checkLoginReplay(t, loginInput(t, input), prefix+"A")
}
