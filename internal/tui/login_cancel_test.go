package tui

import (
	"strings"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func checkLoginReplay(t *testing.T, m *model, want string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		c := m.conn
		m.endConn(c)
		s := newScreen(80, 24)
		defer s.close()
		var received strings.Builder
		s.connect(&received)
		m.replayTypeAhead(c, s)
		synctest.Wait()
		if received.String() != want || c.typed != nil || c.typedErr != "" || c.typedBytes != 0 {
			t.Fatal("unexpected login replay or retained input")
		}
	})
}

func TestLoginPasteDisconnect(t *testing.T) {
	start := "attached 1\n" + inputRecord("a"+ansi.BracketedPasteStart)
	const cancel = "paste-canceled\n"
	for _, tc := range []struct {
		name, records, want string
		lost                bool
	}{
		{"before away", cancel, "", true},
		{"detached", cancel + "away\n", "", true},
		{"away with open paste", "away\n", "", true},
		{"before enter", cancel + inputRecord("\r"), "", true},
		{"reattach", cancel + "away\nattached 2\n" + inputRecord("b\r"), "b\r", false},
		{"takeover", cancel + "attached 2\n" + inputRecord("b\r"), "b\r", false},
		{"empty", inputRecord(ansi.BracketedPasteEnd + "\r"), "a\r", false},
		{"literal", inputRecord(cancel + ansi.BracketedPasteEnd + "\r"), "a" + cancel + "\r", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := loginInput(t, start+tc.records)
			if m.bracket != nil || (m.conn.typedErr != "") != tc.lost || m.isErr != tc.lost {
				t.Error("wrong paste outcome before login")
			}
			checkLoginReplay(t, m, tc.want)
		})
	}
}

func TestLoginPasteResize(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
		end              bool
	}{
		{"rejected before end", "b", "", false},
		{"rejected before enter", "b", "", true},
		{"empty before end", "", "a", false},
		{"empty before enter", "", "a\r", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &connecting{s: &app.Session{}}
			m := &model{conn: c, ov: c, w: 80, h: 24}
			m.Update(tea.KeyPressMsg{Code: 'a', Text: "a"})
			m.Update(tea.PasteStartMsg{})
			m.Update(tea.WindowSizeMsg{Width: 8, Height: 2})
			m.Update(tea.PasteMsg{Content: tc.text})
			if tc.end {
				m.Update(tea.PasteEndMsg{})
				m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
				m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			}
			if m.isErr != (tc.text != "") || (c.typedErr != "") != m.isErr {
				t.Error("incorrect warning on resize")
			}
			checkLoginReplay(t, m, tc.want)
		})
	}
}

func TestLoginRejectedPasteOwner(t *testing.T) {
	for _, fromLogin := range []bool{true, false} {
		c := &connecting{s: &app.Session{}}
		m := &model{conn: c, ov: c}
		field := newPrompt("key", "value", true)
		m.routeInput(tea.KeyPressMsg{Code: 'a', Text: "a"})
		if !fromLogin {
			m.ov = field
		}
		m.routeInput(tea.PasteStartMsg{})
		m.ov = c
		if fromLogin {
			m.ov = field
		}
		m.routeInput(tea.PasteMsg{Content: "b"})
		m.routeInput(tea.PasteEndMsg{})
		if field.in.Value() != "" || m.isErr != fromLogin {
			t.Fatal("rejected paste affected the wrong destination")
		}
		m.ov = c
		m.routeInput(tea.KeyPressMsg{Code: tea.KeyEnter})
		want := "a\r"
		if fromLogin {
			want = ""
		}
		checkLoginReplay(t, m, want)
	}
}

func TestLoginPrefixConsumesPaste(t *testing.T) {
	paste := ansi.BracketedPasteStart + "b" + ansi.BracketedPasteEnd
	for _, tc := range []struct{ before, want string }{{"a", ""}, {"", "c\r"}} {
		m := loginInput(t, inputRecord(tc.before+"\x02"+paste+"c\r"))
		checkLoginReplay(t, m, tc.want)
	}
}

func TestLoginAwayAfterCompleteInput(t *testing.T) {
	for _, text := range []string{"a", "a\x02", "a" + ansi.BracketedPasteStart + "b" + ansi.BracketedPasteEnd + "\r"} {
		m := loginInput(t, "attached 1\n"+inputRecord(text)+"away\n")
		if m.conn.aborted || m.conn.prefix || m.conn.typedBytes != 0 || m.conn.typed != nil {
			t.Error("disconnect must drop pending input without aborting login")
		}
		checkLoginReplay(t, m, "")
	}
}

func TestLoginPrefixPair(t *testing.T) {
	const command = "echo OK\r"
	paste := ansi.BracketedPasteStart + "echo OK" + ansi.BracketedPasteEnd
	for _, tc := range []struct{ name, records string }{
		{"pair", inputRecord("\x02\x02" + command)},
		{"split", inputRecord("\x02") + inputRecord("\x02"+command)},
		{"paste", inputRecord("\x02\x02" + paste + "\r")},
		{"alias", inputRecord("\x02b" + command)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkLoginReplay(t, loginInput(t, tc.records), command)
		})
	}
}

func TestCustomLoginPrefixPair(t *testing.T) {
	pfx, err := config.ParsePrefix("ctrl+a")
	if err != nil {
		t.Fatal(err)
	}
	c := &connecting{s: &app.Session{}}
	m := &model{pfx: pfx, conn: c, ov: c}
	for _, key := range []string{"\x01", "\x01", "x", "\r"} {
		c.update(m, decodeKey(t, key))
	}
	checkLoginReplay(t, m, "x\r")
}
