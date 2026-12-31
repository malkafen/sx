package tui

import (
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestPasteBeforePrefixAndBorder(t *testing.T) {
	for _, tc := range []struct {
		key    tea.KeyPressMsg
		status string
	}{
		{tea.KeyPressMsg{Code: tea.KeyEnter}, "no key ^B enter · ^B ? help"},
		{tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl}, "layout saving is off"},
	} {
		k := tc.key
		t.Run(k.String(), func(t *testing.T) {
			m, _ := guestModel(t)
			m.search(true)
			m.pasteInto(&m.filter)
			paste := m.pasting
			border := &borderDrag{}
			m.border = border
			if _, cmd := m.Update(k); cmd != nil || !m.typing || m.pasting != paste || m.border != border || m.status != "" {
				t.Fatal("submission reached key handling during paste")
			}
			m.Update(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
			if !m.prefix || m.border != nil {
				t.Fatal("prefix did not cancel the lost border drag")
			}
			m.Update(k)
			checkStatus(t, m, tc.status, true)
			if m.prefix || !m.brief || m.pasting != paste || !m.typing {
				t.Fatal("prefix command did not leave the pending paste in search")
			}
			m.ov = newHostForm("new host", m.tenant, "", config.Host{})
			m.pasting = nil
			f := m.ov.(*hostForm)
			m.pasteInto(&f.in[fName])
			m.prefix = true
			if _, cmd := m.Update(k); cmd != nil || m.ov != f || f.err != "" || f.focus != fName || !m.prefix {
				t.Fatal("prefix bypassed the paste guard in a form")
			}
		})
	}
}

func TestTinyFrameDispatch(t *testing.T) {
	for _, key := range []tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyEsc}, tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: 'q', Mod: tea.ModCtrl}} {
		k := key
		t.Run(k.String(), func(t *testing.T) {
			m, _ := guestModel(t)
			c := &confirm{yes: func(*model) tea.Cmd { t.Fatal("accepted hidden confirmation"); return nil }}
			m.ov = c
			sized(m, 17, 20)
			border := &borderDrag{}
			m.border = border
			m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 1, Y: 1})
			if m.border != border || m.down != nil {
				t.Fatal("hidden mouse press reached pointer handling")
			}
			m.Update(digitKey("y"))
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			if m.border != nil || m.ov != c || m.status != "" {
				t.Fatal("ignored key should drop only the border")
			}
			_, cmd := m.Update(k)
			if key.String() == "ctrl+q" {
				checkQuit(t, cmd)
				if m.ov != c {
					t.Fatal("quit went to confirmation")
				}
				return
			}
			checkStatus(t, m, "cancelled", false)
			if m.ov != nil {
				t.Fatal("hidden confirmation remained open")
			}
			if _, cmd := m.Update(k); cmd != nil || m.statusGen != 1 {
				t.Fatal("cancel key reached the hidden list")
			}
		})
	}
}

func TestKeyFinishesDragBeforeSessionInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, left, _ := mousePanes(t)
		copied := stubCopy(t)
		var in syncBuf
		left.scr.connect(&in)
		_, _ = left.scr.Write([]byte("hello"))
		m.selectAt(left, 0, 1)
		m.dragAt = point{4, 1}
		m.dragStep(false)
		gen := m.tickGen
		m.border = &borderDrag{}
		_, cmd := m.update(digitKey("x"))
		if m.drag != nil || m.ticking || m.tickGen != gen+1 || left.scr.hasSel() || m.border != nil {
			t.Fatal("lost release left selection or drag state")
		}
		if cmd == nil || cmd() != (copiedMsg{n: 5}) || *copied != "hello" {
			t.Fatalf("selection copied before input: %q", *copied)
		}
		synctest.Wait()
		in.take(t, "x")
	})
}

func TestPassthroughOverridesArmedPrefix(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, left, _ := mousePanes(t)
		var in syncBuf
		left.scr.connect(&in)
		left.passthrough = true
		for _, k := range []tea.KeyPressMsg{digitKey("H"), tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl}, tea.KeyPressMsg{Code: tea.KeyF12}} {
			m.prefix = true
			m.key(k)
			if m.prefix || left.passthrough != (k.Code != tea.KeyF12) {
				t.Fatalf("%s: prefix %v, passthrough %v", k, m.prefix, left.passthrough)
			}
		}
		checkStatus(t, m, "passthrough off", false)
		synctest.Wait()
		in.take(t, "H\x02")
	})
}

func TestFastResizeAndPrefixTails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, left, _ := mousePanes(t)
		var in syncBuf
		left.scr.connect(&in)
		m.key(tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
		m.key(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModCtrl})
		if w, _ := size(left); w != 21 || m.prefix || m.repeatTill.Sub(time.Now()) != resizeRepeat {
			t.Fatalf("prefixed resize: width %d, prefix %v, repeat %v", w, m.prefix, m.repeatTill)
		}
		m.key(digitKey("Р"))
		if w, _ := size(left); w != 16 || m.repeatTill.IsZero() {
			t.Fatalf("Cyrillic repeat: width %d, repeat %v", w, m.repeatTill)
		}
		m.key(digitKey("HHx"))
		if w, _ := size(left); w != 6 || !m.repeatTill.IsZero() {
			t.Fatalf("HHx: width %d, repeat %v", w, m.repeatTill)
		}
		m.key(digitKey("H"))
		m.prefix = true
		m.key(digitKey("ДДч"))
		if w, _ := size(left); w != 16 || m.prefix || !m.repeatTill.IsZero() {
			t.Fatalf("Cyrillic tail: width %d, prefix %v, repeat %v", w, m.prefix, m.repeatTill)
		}
		m.prefix = true
		m.key(digitKey("bc"))
		if m.prefix || m.conn != nil {
			t.Fatal("fast prefix tail started another command")
		}
		synctest.Wait()
		in.take(t, "xHч\x02c")
	})
}

func TestFastListSearchFromPendingOperator(t *testing.T) {
	m, _ := guestModel(t)
	for _, name := range []string{"db", "web"} {
		if err := app.AddHost(m.tenant, config.Host{Name: name, Host: name + ".example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	m.reload("web")
	m.listKey(digitKey("н"))
	if m.pending != "y" {
		t.Fatalf("Cyrillic operator: %q", m.pending)
	}
	m.listKey(digitKey("/web"))
	if m.pending != "" || !m.typing || !m.filter.Focused() || m.filter.Value() != "web" || m.cur != 0 || len(m.shown) != 1 || m.selected().Name != "web" {
		t.Fatalf("pending %q, typing %v, filter %q, shown %v", m.pending, m.typing, m.filter.Value(), m.shown)
	}
}
