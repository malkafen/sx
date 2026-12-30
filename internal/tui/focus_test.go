package tui

import (
	"testing"
	"testing/synctest"
)

func TestGuestFocusEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, guest, _ := mousePanes(t)
		host := mkPane("next.example.com", true, 0)
		t.Cleanup(host.scr.close)
		host.t = &tab{num: 2, root: &node{p: host}, focus: host}
		m.tabs = append(m.tabs, host.t)
		m.insertGuest(host.t, guest)
		host.t.focus = guest
		var guestIn, hostIn syncBuf
		guest.scr.connect(&guestIn)
		host.scr.connect(&hostIn)
		writeScreen(t, guest.scr, "\x1b[?1004h")
		writeScreen(t, host.scr, "\x1b[?1004h")
		check := func(wantGuest, wantHost string) {
			t.Helper()
			m.syncFocus()
			synctest.Wait()
			guestIn.take(t, wantGuest)
			hostIn.take(t, wantHost)
		}

		check("\x1b[I", "")
		m.active = 2
		check("", "")
		host.t.focus = host
		check("\x1b[O", "\x1b[I")
		host.t.focus = guest
		check("\x1b[I", "\x1b[O")
		m.dropGuest(host.t, guest)
		check("\x1b[O", "\x1b[I")
		m.active = 1
		check("\x1b[I", "\x1b[O")
	})
}

func TestFocusWithoutScreen(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, p, _ := mousePanes(t)
		var in syncBuf
		p.scr.connect(&in)
		writeScreen(t, p.scr, "\x1b[?1004h")
		for _, next := range []*pane{nil, {}} {
			m.tab().focus = p
			m.syncFocus()
			synctest.Wait()
			in.take(t, "\x1b[I")
			m.tab().focus = next
			m.syncFocus()
			synctest.Wait()
			in.take(t, "\x1b[O")
			if m.focused != nil {
				t.Fatal("kept focus without a screen")
			}
		}
	})
}
