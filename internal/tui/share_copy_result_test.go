package tui

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestShareCopyDelayedResult(t *testing.T) {
	for _, tc := range []struct {
		name, status string
		secondFails  bool
	}{
		{"late error", "copied: give it to the agent", false},
		{"late success", "copy failed: clipboard unavailable", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, mk := guestModel(t)
			web := mk("web", "app1")
			m.switchTab(m.tabIndex(web))
			startTestShare(t, m, web, nil)
			defer m.shareSrv.Close()

			copied, fail := "", !tc.secondFails
			prev := copyText
			t.Cleanup(func() { copyText = prev })
			copyText = func(text string) error {
				if fail {
					return errors.New("clipboard unavailable")
				}
				copied = text
				return nil
			}

			first := m.ov.(*shareInfo)
			want := first.agentText()
			old := runShareCopy(t, m, first.update(m, tea.KeyPressMsg{Code: tea.KeyEnter}))
			if m.ov != nil {
				t.Fatal("copy did not close the link dialog")
			}
			web.name = "second"
			m.shareMenu()
			next, ok := m.ov.(*shareInfo)
			if !ok || next == first {
				t.Fatal("link dialog did not reopen")
			}
			fail = tc.secondFails
			if !fail {
				want = next.agentText()
			}
			current := runShareCopy(t, m, next.update(m, digitKey("y")))
			m.Update(current)
			gen := m.statusGen
			m.Update(old)
			if m.statusGen != gen || m.status != tc.status || m.isErr != tc.secondFails {
				t.Fatalf("status %q, error %t, generation %d, want %q at %d", m.status, m.isErr, m.statusGen, tc.status, gen)
			}
			if copied != want || m.ov != nil {
				t.Fatal("wrong clipboard or dialog after applying the results")
			}
		})
	}
}

func TestShareCopyAfterSelection(t *testing.T) {
	m, mk := guestModel(t)
	web := mk("web", "app1")
	a := startTestShare(t, m, web, nil)
	defer m.shareSrv.Close()
	copied := stubCopy(t)
	old := runShareCopy(t, m, queueShareCopy(t, m, a, digitKey("c")))
	p := web.focus
	writeScreen(t, p.scr, "new")
	p.scr.selStart(0, 0)
	p.scr.selTo(0, 2)
	m.Update(copySel(p)())
	m.Update(old)
	if *copied != "new" || m.status != "copied 3 characters" || m.isErr {
		t.Fatalf("selection copy status %q", m.status)
	}
}

func TestShareCopyWhileRemoteCopyPending(t *testing.T) {
	m, mk := guestModel(t)
	web := mk("web", "app1")
	hidden := mk("db", "app1").focus
	m.switchTab(m.tabIndex(web))
	a := startTestShare(t, m, web, nil)
	defer m.shareSrv.Close()
	copied := stubCopy(t)
	msg := runShareCopy(t, m, queueShareCopy(t, m, a, digitKey("c")))
	writeScreen(t, hidden.scr, "\x1b]52;c;bmV3\a")
	m.Update(msg)
	if *copied != (&shareInfo{a: a}).agentText() || m.status != "copied: give it to the agent" || m.isErr {
		t.Fatalf("share copy status %q while OSC 52 pending", m.status)
	}
	run(m, m.copyRemote(hidden))
	if *copied != "new" || m.status != "copied 3 characters from db" {
		t.Fatalf("remote copy status %q", m.status)
	}
}
