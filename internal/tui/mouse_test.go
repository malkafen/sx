package tui

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func mousePanes(t *testing.T) (*model, *pane, *pane) {
	t.Helper()
	left, right := mkPane("left.example.com", true, 0), mkPane("right.example.com", true, 0)
	t.Cleanup(left.scr.close)
	t.Cleanup(right.scr.close)
	tb := &tab{num: 1, root: &node{p: left}, focus: left}
	left.t = tb
	tb.split(left, right, true)
	return &model{w: 41, h: 6, active: 1, tabs: []*tab{tb}}, left, right
}

func TestHitTabAndOverlay(t *testing.T) {
	m, _, right := mousePanes(t)
	u := &menu{top: 2, items: make([]menuItem, 6)}
	none := target{-1, -1, -1, nil}
	for _, tc := range []struct {
		ov   overlay
		x, y int
		want target
	}{
		{nil, 1, 0, target{0, -1, -1, nil}},
		{nil, 4, 0, target{1, -1, -1, nil}},
		{nil, 20, 1, none},
		{nil, 21, 1, target{-1, -1, -1, right}},
		{u, 1, 0, none},
		{u, 1, 2, none},
		{u, 1, 3, target{-1, 2, -1, nil}},
		{u, 1, 5, target{-1, 4, -1, nil}},
		{u, 1, 6, none},
		{&menu{items: make([]menuItem, 1)}, 1, 4, none},
		{&text{}, 21, 1, none},
	} {
		m.ov = tc.ov
		if got := m.hit(tc.x, tc.y); got != tc.want {
			t.Errorf("%T (%d,%d): got %+v, want %+v", tc.ov, tc.x, tc.y, got, tc.want)
		}
	}
}

func TestHitHostRows(t *testing.T) {
	m := &model{w: 41, shown: make([]app.HostView, 6), top: 2}
	for _, tc := range []struct {
		height, y, host int
	}{
		{8, 2, -1}, {8, 3, 2}, {8, 4, -1},
		{12, 3, -1}, {12, 4, 2}, {12, 6, 4}, {12, 7, -1},
		{16, 7, 5}, {16, 8, -1},
	} {
		m.h = tc.height
		if got := m.hit(1, tc.y); got != (target{-1, -1, tc.host, nil}) {
			t.Errorf("height %d row %d: got %+v, want host %d", m.h, tc.y, got, tc.host)
		}
	}
}

func TestPointerStalePress(t *testing.T) {
	m, left, right := mousePanes(t)
	down := &point{1, 0}
	repeat := time.Unix(123, 0)
	m.mouseDrag, m.down, m.repeatTill = right, down, repeat
	m.border = &borderDrag{}
	m.pointer(pointerReport(tea.MouseWheelMsg{Button: tea.MouseWheelUp, X: 1, Y: 1}))
	if m.mouseDrag != right || m.down != down || m.repeatTill != repeat || m.border != nil {
		t.Fatal("wheel should end only the lost border drag")
	}
	m.border = &borderDrag{}
	m.pointer(pointerReport(tea.MouseClickMsg{Button: tea.MouseRight, X: 21, Y: 1}))
	if m.mouseDrag != nil || m.down != nil || m.border != nil || !m.repeatTill.IsZero() {
		t.Fatal("press left stale mouse state")
	}
	if m.tab().focus != left || m.drag != nil || right.scr.hasSel() {
		t.Fatal("right press focused or selected a pane")
	}
}

func TestPointerBorderDuringSelection(t *testing.T) {
	copied := stubCopy(t)
	m, left, right := mousePanes(t)
	_, _ = left.scr.Write([]byte("hello"))
	m.pointer(pointerReport(tea.MouseClickMsg{X: 0, Y: 1, Button: tea.MouseLeft}))
	m.pointer(pointerReport(tea.MouseMotionMsg{X: 2, Y: 1, Button: tea.MouseLeft}))
	right.scr.selLine(0)
	cmd := m.pointer(pointerReport(tea.MouseClickMsg{X: 20, Y: 1, Button: tea.MouseLeft}))
	if m.drag != nil || m.down != nil || left.scr.hasSel() || right.scr.hasSel() || m.border == nil {
		t.Fatal("border press did not end the selection and start resizing")
	}
	run(m, cmd)
	if *copied != "hel" {
		t.Fatalf("border press copied %q", *copied)
	}
	m.pointer(pointerReport(tea.MouseMotionMsg{X: 17, Y: 1, Button: tea.MouseLeft}))
	if w, _ := size(left); w != 17 || m.border == nil {
		t.Fatalf("motion: width %d, dragging %v", w, m.border != nil)
	}
	m.pointer(pointerReport(tea.MouseReleaseMsg{X: 19, Y: 1, Button: tea.MouseNone}))
	if w, _ := size(left); w != 19 || m.border != nil {
		t.Fatalf("release: width %d, dragging %v", w, m.border != nil)
	}
}

func TestPointerLostBorderRelease(t *testing.T) {
	m, left, right := mousePanes(t)
	_, _ = right.scr.Write([]byte(numbered(1, 12)))
	m.pointer(pointerReport(tea.MouseClickMsg{X: 20, Y: 1, Button: tea.MouseLeft}))
	m.pointer(pointerReport(tea.MouseWheelMsg{X: 22, Y: 1, Button: tea.MouseWheelUp}))
	checkPaneScroll(t, right, true, 3)
	if w, _ := size(left); w != 20 || m.border != nil {
		t.Fatalf("lost release: width %d, dragging %v", w, m.border != nil)
	}
}

func TestPointerBorderAfterTile(t *testing.T) {
	m, left, _ := mousePanes(t)
	m.pointer(pointerReport(tea.MouseClickMsg{X: 20, Y: 1, Button: tea.MouseLeft}))
	old := m.tab().root
	m.tab().tile()
	m.pointer(pointerReport(tea.MouseReleaseMsg{X: 12, Y: 1}))
	if w, _ := size(left); w != 20 || old.ratio != 0.5 || m.tab().root.ratio != 0.5 || m.border != nil {
		t.Fatal("release resized a split after retiling")
	}
}

func TestPointerDisabledMenuItem(t *testing.T) {
	u := &menu{items: []menuItem{{label: "first"}, {label: "disabled"}}}
	m := &model{w: 41, h: 10, ov: u}
	m.pointer(pointerReport(tea.MouseClickMsg{X: 1, Y: 3, Button: tea.MouseLeft}))
	cmd := m.pointer(pointerReport(tea.MouseReleaseMsg{X: 1, Y: 3}))
	if cmd != nil || m.ov != u || u.cur != 0 || m.down != nil {
		t.Fatal("disabled item ran, moved the cursor or kept the press")
	}
}

func TestPointerClickThreshold(t *testing.T) {
	for _, tc := range []struct {
		dx, dy, active int
	}{
		{-1, 0, 0}, {1, 0, 0}, {-2, 0, 1}, {2, 0, 1}, {0, 1, 1},
	} {
		m, _, _ := mousePanes(t)
		m.tenant, m.tab().tenant = "lab", "lab"
		m.pointer(pointerReport(tea.MouseClickMsg{X: 2, Y: 0, Button: tea.MouseLeft}))
		m.pointer(pointerReport(tea.MouseMotionMsg{X: 2 + tc.dx, Y: tc.dy, Button: tea.MouseLeft}))
		m.pointer(pointerReport(tea.MouseReleaseMsg{X: 2 + tc.dx, Y: tc.dy, Button: tea.MouseNone}))
		if m.down != nil || m.active != tc.active {
			t.Errorf("motion (%d,%d): down %v, tab %d, want tab %d", tc.dx, tc.dy, m.down, m.active, tc.active)
		}
	}
}

func TestClickAcrossTenantMenu(t *testing.T) {
	setup(t, "global", "lab")
	for _, tenant := range []string{"global", "lab"} {
		if err := app.AddHost(tenant, config.Host{Name: "web", Host: "web.example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	m := New(Options{Tenant: "global"}).(*model)
	sized(m, 88, 8)
	press := tea.MouseClickMsg{X: 5, Y: 3, Button: tea.MouseLeft}
	release := tea.MouseReleaseMsg(press)
	menuKey := tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl}
	check := func(want string, ov overlay) {
		t.Helper()
		if saved := config.CurrentTenant(""); m.tenant != want || saved != want || m.ov != ov {
			t.Fatalf("expected %q with %T, got %q with %T, saved %q", want, ov, m.tenant, m.ov, saved)
		}
	}

	m.Update(press)
	m.Update(menuKey)
	u, ok := m.ov.(*menu)
	if !ok || u.cur != 0 {
		t.Fatalf("expected the tenant menu with global selected, got %#v", m.ov)
	}
	m.Update(release)
	check("global", u)
	m.Update(press)
	m.Update(release)
	check("lab", nil)

	m.Update(menuKey)
	m.Update(press)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.Update(release)
	if !m.clickAt.IsZero() {
		t.Fatal("release after Esc started a double click on the host list")
	}
}

func TestTenantMenuScrollDuringClick(t *testing.T) {
	for _, keys := range []string{"jjj", "G"} {
		t.Run(keys, func(t *testing.T) {
			setup(t, "global", "lab")
			m := New(Options{Tenant: "global"}).(*model)
			sized(m, 88, 7)
			m.Update(tea.KeyPressMsg{Code: 't', Mod: tea.ModCtrl})
			m.View()
			u := m.ov.(*menu)
			press := tea.MouseClickMsg{X: 5, Y: 2, Button: tea.MouseLeft}
			release := tea.MouseReleaseMsg(press)
			if m.hit(press.X, press.Y).item != 0 {
				t.Fatal("expected global under the pointer")
			}
			m.Update(press)
			m.Update(digitKey(keys))
			m.View()
			if item := m.hit(press.X, press.Y).item; item <= 0 {
				t.Fatalf("menu did not scroll, item %d", item)
			}
			m.Update(release)
			if saved := config.CurrentTenant(""); m.ov != u || m.tenant != "global" || saved != "global" {
				t.Fatalf("release after scroll: overlay %T, tenant %q, saved %q", m.ov, m.tenant, saved)
			}
			m.Update(digitKey("g"))
			m.View()
			press.Y++
			m.Update(press)
			m.Update(tea.MouseReleaseMsg(press))
			if saved := config.CurrentTenant(""); m.ov != nil || m.tenant != "lab" || saved != "lab" {
				t.Fatalf("click on lab: overlay %T, tenant %q, saved %q", m.ov, m.tenant, saved)
			}
		})
	}
}
