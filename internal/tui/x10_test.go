package tui

import (
	"fmt"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/bracket"
)

func TestX10ReportBeforeReply(t *testing.T) {
	const reply = "\x1b[?2026;2$y"
	for _, xy := range []string{"\x9d!", "!\x9b", "\x98\x9f", "\x90\x9e", "!\xf0", "\x9bM"} {
		for _, head := range []string{"\x1b[M", "\x9bM"} {
			mouse := head + " " + xy
			t.Run(fmt.Sprintf("%x", mouse), func(t *testing.T) {
				checkLoginReplay(t, loginInput(t, inputRecord(mouse+reply+"z")), "z")
				for i := 1; i < len(mouse); i++ {
					if bracket.Tail([]byte(mouse[:i])) != i {
						t.Fatalf("released %d bytes early", i)
					}
					wire := readDelayed(t, mouse[:i], time.Millisecond, mouse[i:]+reply+"z")
					if wire != "\x1b[M "+xy+reply+"z" {
						t.Fatalf("changed mouse at %d: %x", i, wire)
					}
				}
			})
		}
	}
}
