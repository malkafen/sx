package tui

import (
	"errors"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestShareInfoScrollKeys(t *testing.T) {
	m := &model{w: 80, h: 20}
	page := m.overlayHeight()
	for _, tc := range []struct {
		msg       tea.Msg
		top, want int
	}{
		{tea.KeyPressMsg{Code: tea.KeyUp}, 0, 0},
		{tea.KeyPressMsg{Code: tea.KeyUp}, 3, 2},
		{digitKey("k"), 3, 2},
		{tea.KeyPressMsg{Code: 'k', Mod: tea.ModCtrl}, 3, 2},
		{tea.KeyPressMsg{Code: tea.KeyDown}, 3, 4},
		{digitKey("j"), 3, 4},
		{digitKey("о"), 3, 4},
		{tea.KeyPressMsg{Code: 'j', Mod: tea.ModCtrl}, 3, 4},
		{tea.KeyPressMsg{Code: tea.KeyPgUp}, 2, 0},
		{tea.KeyPressMsg{Code: tea.KeyPgUp}, page + 2, 2},
		{tea.KeyPressMsg{Code: tea.KeyPgDown}, 2, page + 2},
		{tea.KeyPressMsg{Code: tea.KeyHome}, 2, 0},
		{digitKey("g"), 2, 0},
		{tea.KeyPressMsg{Code: tea.KeyEnd}, 2, 1 << 30},
		{digitKey("G"), 2, 1 << 30},
		{digitKey("z"), 2, 2},
		{tea.PasteMsg{Content: "j"}, 2, 2},
		{tea.MouseClickMsg{}, 2, 2},
	} {
		info := &shareInfo{top: tc.top}
		m.ov = info
		if cmd := info.update(m, tc.msg); cmd != nil || m.ov != info || info.top != tc.want {
			t.Errorf("%v from %d: top %d, want %d, dialog %T", tc.msg, tc.top, info.top, tc.want, m.ov)
		}
	}
}

func TestShareInfoDismiss(t *testing.T) {
	m, mk := guestModel(t)
	a := startTestShare(t, m, mk("web", "app1"), nil)
	defer m.shareSrv.Close()
	for _, key := range []tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyEsc}, digitKey("q"), tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}} {
		info := &shareInfo{a: a}
		m.ov = info
		cmd := info.update(m, key)
		if m.ov != nil || cmd != nil || m.View().MouseMode != tea.MouseModeCellMotion {
			t.Fatalf("%s: dialog still open or mouse not restored", key)
		}
		if len(m.shares) != 1 || m.shares[0] != a || a.paused {
			t.Fatalf("%s changed the share", key)
		}
	}
}

func TestShareInfoStop(t *testing.T) {
	m, mk := guestModel(t)
	a := startTestShare(t, m, mk("web", "app1"), nil)
	defer m.shareSrv.Close()
	other := startTestShare(t, m, mk("db", "app1"), nil)
	info := &shareInfo{a: a}
	m.ov = info
	cmd := info.update(m, digitKey("s"))
	if cmd != nil || m.View().MouseMode != tea.MouseModeCellMotion || m.ov != nil {
		t.Fatal("stopping the share did not close the dialog and restore the mouse")
	}
	if len(m.shares) != 1 || m.shares[0] != other || m.status != "agent access ended: "+a.what() || m.isErr {
		t.Fatalf("after stop: %d shares, status %q", len(m.shares), m.status)
	}
}

func TestShareInfoStaleCopy(t *testing.T) {
	m, mk := guestModel(t)
	a := startTestShare(t, m, mk("web", "app1"), nil)
	defer m.shareSrv.Close()
	live := startTestShare(t, m, mk("db", "app1"), nil)
	copied := stubCopy(t)
	m.removeShare(a)
	before := clipSeq.Load()
	for _, key := range []tea.KeyPressMsg{tea.KeyPressMsg{Code: tea.KeyEnter}, digitKey("c"), digitKey("y")} {
		info := &shareInfo{a: a}
		m.ov = info
		cmd := info.update(m, key)
		if m.ov != nil || cmd != nil || m.View().MouseMode != tea.MouseModeCellMotion {
			t.Fatalf("%s: expected only mouse restoration", key)
		}
		if *copied != "" || clipSeq.Load() != before || len(m.shares) != 1 || m.shares[0] != live {
			t.Fatalf("%s queued a stale link", key)
		}
	}
}

func queueShareCopy(t *testing.T, m *model, a *agentShare, key tea.KeyPressMsg) tea.Cmd {
	t.Helper()
	info := &shareInfo{a: a}
	m.ov = info
	before, gen := clipSeq.Load(), m.statusGen
	cmd := info.update(m, key)
	if cmd == nil || m.ov != nil || clipSeq.Load() != before+1 || m.statusGen != gen {
		t.Fatalf("%s did not queue a copy and dismiss the dialog without changing status", key)
	}
	if m.View().MouseMode != tea.MouseModeCellMotion {
		t.Fatalf("%s: mouse reporting was not restored", key)
	}
	return cmd
}

func runShareCopy(t *testing.T, m *model, cmd tea.Cmd) applyMsg {
	t.Helper()
	gen := m.statusGen
	msg, ok := cmd().(applyMsg)
	if !ok || m.statusGen != gen {
		t.Fatal("copy must defer status changes to the update loop")
	}
	return msg
}

func TestShareInfoCopyOrder(t *testing.T) {
	m, mk := guestModel(t)
	web := mk("web", "app1")
	a := startTestShare(t, m, web, nil)
	defer m.shareSrv.Close()
	copied := stubCopy(t)
	first := queueShareCopy(t, m, a, tea.KeyPressMsg{Code: tea.KeyEnter})
	web.name = "second"
	next := queueShareCopy(t, m, a, digitKey("y"))
	want := (&shareInfo{a: a}).agentText()
	if *copied != "" {
		t.Fatal("copied before running the command")
	}
	web.name = "third"
	other := &confirm{ttl: "other"}
	m.ov = other
	apply := func(cmd tea.Cmd) {
		t.Helper()
		msg := runShareCopy(t, m, cmd)
		if *copied != want {
			t.Fatal("unexpected clipboard after the copy command")
		}
		m.Update(msg)
		if *copied != want || m.ov != other {
			t.Fatal("applying the copy result changed the clipboard or dialog")
		}
	}
	apply(next)
	if m.status != "copied: give it to the agent" || m.isErr {
		t.Fatalf("copy status %q", m.status)
	}
	m.setStatus("later", true)
	apply(first)
	if m.status != "later" || !m.isErr {
		t.Fatalf("older copy replaced the status with %q", m.status)
	}
}

func TestShareInfoCopyFailure(t *testing.T) {
	m, mk := guestModel(t)
	a := startTestShare(t, m, mk("web", "app1"), nil)
	defer m.shareSrv.Close()
	prev := copyText
	t.Cleanup(func() { copyText = prev })
	calls := 0
	copyText = func(string) error {
		calls++
		return errors.New("clipboard unavailable")
	}
	cmd := queueShareCopy(t, m, a, digitKey("c"))
	if calls != 0 {
		t.Fatal("copy ran while queuing")
	}
	msg := runShareCopy(t, m, cmd)
	if calls != 1 {
		t.Fatalf("copy calls before applying result: %d", calls)
	}
	m.Update(msg)
	if calls != 1 || m.ov != nil || !m.isErr || m.status != "copy failed: clipboard unavailable" {
		t.Fatalf("copy failure: overlay %T, status %q", m.ov, m.status)
	}
}
