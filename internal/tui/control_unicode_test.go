package tui

import (
	"testing"
)

func TestExplicitControlNotTyping(t *testing.T) {
	for _, intro := range []string{"\x9e", "\x98", "\x9f", "\x9d11;", "\x90>|"} {
		for _, body := range []string{"body", "Мир", "aМabc"} {
			checkLoginReplay(t, loginInput(t, inputRecord(intro+body)), "")
			checkLoginReplay(t, loginInput(t, inputRecord(intro+body+controlPaste)), "A")
		}
	}
}
func TestUnicodeTerminalReply(t *testing.T) {
	for _, intro := range []string{"\x1b]11;", "\x1bX", "\x1b^", "\x1bP>|", "\x1b_Gi=1;"} {
		t.Run(intro, func(t *testing.T) {
			raw := intro + "Мир" + "\x1b\\" + controlPaste
			for cut := 1; cut < len(raw); cut++ {
				checkLoginReplay(t, loginInput(t, inputRecord(raw[:cut])+inputRecord(raw[cut:])), "A")
			}
		})
	}
}
