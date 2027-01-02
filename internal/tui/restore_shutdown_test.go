package tui

import (
	"testing"
	"testing/synctest"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/malkafen/sx/internal/resurrect"
)

func TestShutdownReleasesScreens(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	restored := func() *pane {
		p := m.restoredPane(&resurrect.Pane{Tenant: "lab", Local: true}, time.Time{})
		m.placePane(p, nil).focus = p
		return p
	}
	old, idle := restored(), restored()
	m.batch = &batch{redo: old, n: 1}
	live := openLocalPane(t, m)
	checkScreenReleased(t, old)
	if live.scr.closed || idle.scr.closed {
		t.Fatal("replacement closed another pane")
	}
	m.shutdown()
	checkScreenReleased(t, idle)
	checkScreenReleased(t, live)
	m.closePane(idle)
}

func checkScreenReleased(t *testing.T, p *pane) {
	t.Helper()
	select {
	case <-p.gone:
	default:
		t.Error("pane watcher not stopped")
	}
	if !p.scr.closed {
		t.Error("pane screen left open")
		return
	}
	select {
	case _, ok := <-p.scr.q:
		if ok {
			t.Error("input queue still open")
		}
	case <-time.After(waitLimit):
		t.Fatal("input reader not stopped")
	}
}

func TestShutdownDuringOutputDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := &model{w: 40, h: 6}
		p := m.restoredPane(&resurrect.Pane{Tenant: "lab", Local: true}, time.Time{})
		m.placePane(p, nil).focus = p
		p.scr.changed <- struct{}{}
		result := make(chan tea.Msg, 1)
		go func() { result <- p.watchAfter(time.Hour)() }()
		synctest.Wait()
		m.shutdown()
		synctest.Wait()
		select {
		case msg := <-result:
			if msg != nil {
				t.Fatal("pane delivered output after shutdown")
			}
		default:
			t.Fatal("pane watcher still waiting")
		}
	})
}

// teatest keeps a signal handler and its model alive after Quit. Bubble Tea's
// pending timers also retain the initial model until they fire.
func runRestore(t *testing.T, m *model, tabs ...string) *model {
	t.Helper()
	tm := testScreen(t)
	var out syncBuf
	tm.readOutput = func() []byte {
		out.mu.Lock()
		defer out.mu.Unlock()
		b := []byte(out.b.String())
		out.b.Reset()
		return b
	}
	initial := &struct{ tea.Model }{m}
	w, h := tm.screen.Width(), tm.screen.Height()
	program := tea.NewProgram(initial, tea.WithInput(nil), tea.WithoutSignalHandler(),
		tea.WithOutput(&out), tea.WithWindowSize(w, h))
	done := make(chan struct{})
	var final tea.Model
	var err error
	go func() {
		defer close(done)
		final, err = program.Run()
		initial.Model = nil
	}()
	stop := func() {
		program.Quit()
		select {
		case <-done:
		case <-time.After(waitLimit):
			t.Fatal("restore program did not stop")
		}
	}
	t.Cleanup(func() {
		stop()
		m.shutdown()
		for _, p := range m.allPanes() {
			checkScreenReleased(t, p)
		}
	})
	program.Send(tea.WindowSizeMsg{Width: w, Height: h})
	waitAll(t, tm, tabs...)
	stop()
	if err != nil {
		t.Fatal(err)
	}
	return final.(*model)
}
