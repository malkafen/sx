package tui

import (
	"strings"
	"sync"
	"testing"
	"testing/synctest"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/malkafen/sx/internal/config"
)

func TestLiveInputOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		writeScreen(t, p.scr, ansi.SetModeBracketedPaste)
		for _, c := range "a B!" {
			m.Update(decodeKey(t, string(c)))
		}
		writeScreen(t, p.scr, "\x1b[6n")
		m.Update(tea.KeyPressMsg{Text: "界", Mod: tea.ModAlt})
		m.Update(tea.PasteMsg{Content: "xy"})
		m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		var in strings.Builder
		p.scr.connect(&in)
		synctest.Wait()
		want := "a B!\x1b[1;1R\x1b界" + ansi.BracketedPasteStart + "xy" + ansi.BracketedPasteEnd + "\r"
		if in.String() != want {
			t.Fatal("live input lost bytes or changed order")
		}
		checkStatus(t, m, "", false)
	})
}

func TestLiveInputBlockBoundary(t *testing.T) {
	for _, free := range []int{0, 1, 2, 3} {
		synctest.Test(t, func(t *testing.T) {
			s := newScreen(8, 2)
			defer s.close()
			for range cap(s.q) - free {
				s.q <- nil
			}
			k := tea.KeyPressMsg{Text: strings.Repeat("a", inputBlock), Mod: tea.ModAlt}
			if s.key(k) != (free >= 3) {
				t.Fatalf("wrong acceptance with %d free blocks", free)
			}
			var in strings.Builder
			s.connect(&in)
			synctest.Wait()
			want := ""
			if free >= 3 {
				want = "\x1b" + k.Text
			}
			if in.String() != want {
				t.Fatalf("partial input with %d free blocks", free)
			}
		})
	}
}

type stalledInput struct {
	resume chan struct{}
	strings.Builder
}

func (w *stalledInput) Write(b []byte) (int, error) {
	<-w.resume
	return w.Builder.Write(b)
}

func TestLiveInputRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		w := &stalledInput{resume: make(chan struct{})}
		resume := sync.OnceFunc(func() { close(w.resume) })
		defer resume()
		p.scr.connect(w)
		m.Update(digitKey("first"))
		synctest.Wait()
		k := decodeKey(t, "x")
		for range cap(p.scr.q) - 1 {
			m.Update(k)
		}
		synctest.Wait()
		checkStatus(t, m, "", false)
		m.Update(k)
		checkStatus(t, m, "pane input full, Ctrl+C to resume", true)
		gen := m.statusGen
		cancel := decodeKey(t, "\x03")
		m.Update(cancel)
		checkStatus(t, m, "pane input full, Ctrl+C to resume", true)
		if m.statusGen != gen {
			t.Fatal("repeated warning scheduled another timer")
		}
		resume()
		synctest.Wait()
		before := "first" + strings.Repeat("x", cap(p.scr.q)-1)
		if w.String() != before {
			t.Fatal("lost accepted keys or forwarded a rejected key")
		}
		m.Update(statusExpireMsg{gen})
		for _, msg := range []tea.Msg{k, decodeKey(t, "\r"), decodeKey(t, "\n"),
			tea.PasteMsg{Content: "\n"}, tea.KeyPressMsg{Code: 'c', Mod: tea.ModAlt | tea.ModCtrl}} {
			m.Update(msg)
		}
		synctest.Wait()
		if w.String() != before {
			t.Fatal("input reached a partial command after drain")
		}
		checkStatus(t, m, "pane input full, Ctrl+C to resume", true)
		if !m.noteShown() {
			t.Fatal("expired warning did not reappear")
		}
		m.Update(cancel)
		m.Update(digitKey("ok"))
		m.Update(decodeKey(t, "\r"))
		synctest.Wait()
		if w.String() != before+"\x03ok\r" {
			t.Fatal("recovery did not interrupt the partial line before fresh input")
		}
		checkStatus(t, m, "", false)
	})
}

func TestLiveInputMouseAndReplies(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		for range cap(p.scr.q) {
			p.scr.q <- nil
		}
		up := tea.KeyPressMsg{Code: tea.KeyUp}
		p.wheelAlt(up)
		synctest.Wait()
		<-p.scr.q
		<-p.scr.q
		if !p.scr.key(digitKey("x")) {
			t.Fatal("dropped wheel events paused typing")
		}
		synctest.Wait()
		m.Update(tea.PasteMsg{Content: "y"})
		checkStatus(t, m, "pane input full, Ctrl+C to resume", true)
		var in strings.Builder
		p.scr.connect(&in)
		synctest.Wait()
		writeScreen(t, p.scr, "\x1b[5n\x1b[?1000h\x1b[?1006h")
		p.scr.sendMouse(pointerReport(tea.MouseClickMsg{Button: tea.MouseLeft}), 0, 0)
		p.wheelAlt(up)
		m.Update(decodeKey(t, "\r"))
		synctest.Wait()
		if in.String() != "x\x1b[0n\x1b[<0;1;1M"+strings.Repeat("\x1b[A", wheelStep) {
			t.Fatal("paused input swallowed terminal events or allowed submission")
		}
	})
}

func TestLiveInputLiteralPrefix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		for range cap(p.scr.q) - 1 {
			p.scr.q <- nil
		}
		m.Update(decodeKey(t, "a"))
		var in strings.Builder
		p.scr.connect(&in)
		synctest.Wait()
		m.pfx = config.Prefix{Key: "ctrl+j", Byte: 10}
		m.Update(decodeKey(t, "\n"))
		m.Update(decodeKey(t, "\n"))
		m.pfx = config.Prefix{Key: "ctrl+c", Byte: 3}
		m.Update(decodeKey(t, "\x03"))
		m.Update(decodeKey(t, "\x03"))
		m.Update(decodeKey(t, "x"))
		synctest.Wait()
		if in.String() != "\x03x" {
			t.Fatal("literal prefix submitted a partial line or failed to interrupt it")
		}
		checkStatus(t, m, "", false)
	})
}

func TestLiveInputFanOut(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, q := mousePanes(t)
		p.sync, q.sync = true, true
		for range cap(p.scr.q) - 1 {
			p.scr.q <- nil
		}
		m.Update(decodeKey(t, "a"))
		checkStatus(t, m, "pane input full, Ctrl+C to resume", true)
		var first, second strings.Builder
		p.scr.connect(&first)
		q.scr.connect(&second)
		synctest.Wait()
		m.Update(tea.PasteMsg{Content: "b"})
		m.Update(decodeKey(t, "\r"))
		synctest.Wait()
		if first.Len() != 0 || second.String() != "ab\r" {
			t.Fatal("a blocked target submitted partial input or stopped a healthy target")
		}
		m.Update(decodeKey(t, "\x03"))
		m.Update(decodeKey(t, "x"))
		synctest.Wait()
		if first.String() != "\x03x" || second.String() != "ab\r\x03x" {
			t.Fatal("synchronized input did not resume in order")
		}
	})
}

func TestLivePrefixBackpressure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		for range cap(p.scr.q) - 1 {
			p.scr.q <- nil
		}
		m.Update(decodeKey(t, "\x02"))
		m.Update(decodeKey(t, "\x02"))
		checkStatus(t, m, "pane input full, Ctrl+C to resume", true)
		var in strings.Builder
		p.scr.connect(&in)
		synctest.Wait()
		m.Update(decodeKey(t, "\r"))
		m.pfx = config.Prefix{Key: "ctrl+c", Byte: 3}
		m.Update(decodeKey(t, "\x03"))
		m.Update(decodeKey(t, "\x03"))
		checkStatus(t, m, "", false)
		synctest.Wait()
		if in.String() != "\x03" {
			t.Fatal("expected only the literal interrupt")
		}
	})
}

func (s *screen) send(t string) {
	s.key(tea.KeyPressMsg{Text: t})
}
