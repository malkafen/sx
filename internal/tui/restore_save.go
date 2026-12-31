package tui

import (
	"encoding/json"
	"sync"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/malkafen/sx/internal/resurrect"
)

// saveDelay is how long a changed layout waits before it is saved, so a
// burst of changes is written once.
const saveDelay = 2 * time.Second

type saveDueMsg struct{ gen int }
type saveTickMsg struct{ gen int }
type layoutSavedMsg struct {
	changed bool
	err     error
	manual  bool
}

// saver keeps the writes in the order their snapshots were built: an older
// snapshot whose write comes late is dropped.
type saver struct {
	mu   sync.Mutex
	done int
}

func (sv *saver) save(st *resurrect.Store, snap *resurrect.Snapshot, seq int) (bool, error) {
	sv.mu.Lock()
	defer sv.mu.Unlock()
	if seq < sv.done {
		return false, nil
	}
	sv.done = seq
	return st.Save(snap)
}

// layoutSig is the signature of the saved layout, to notice a change; the
// panes' text is not part of it.
func (m *model) layoutSig() string {
	b, _ := json.Marshal(m.snapshot())
	return string(b)
}

func (m *model) saveCheck() tea.Cmd {
	if m.restore == nil {
		return nil
	}
	sig := m.layoutSig()
	if sig == m.sig {
		return nil
	}
	m.sig = sig
	m.saveGen++
	gen := m.saveGen
	return tea.Tick(saveDelay, func(time.Time) tea.Msg { return saveDueMsg{gen} })
}

// saveTick is the next periodic save, nil when they are off.
func (m *model) saveTick() tea.Cmd {
	if m.restore == nil || m.every <= 0 {
		return nil
	}
	m.everyGen++
	gen := m.everyGen
	return tea.Tick(m.every, func(time.Time) tea.Msg { return saveTickMsg{gen} })
}

// save writes the layout in the background; every save starts the period
// of the periodic one again.
func (m *model) save(manual bool) tea.Cmd {
	if m.restore == nil {
		if manual {
			m.setSlip("layout saving is off")
		}
		return nil
	}
	st, sv, snap := m.restore, m.saver, m.snapshotText()
	m.saveSeq++
	seq := m.saveSeq
	return tea.Batch(func() tea.Msg {
		changed, err := sv.save(st, snap, seq)
		return layoutSavedMsg{changed, err, manual}
	}, m.saveTick())
}

// saveNow writes the layout at once, when sx stops.
func (m *model) saveNow() error {
	if m.restore == nil {
		return nil
	}
	m.saveSeq++
	_, err := m.saver.save(m.restore, m.snapshotText(), m.saveSeq)
	return err
}

func (m *model) saveUpdate(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case saveDueMsg:
		if msg.gen != m.saveGen {
			return nil, true
		}
		return m.save(false), true
	case saveTickMsg:
		if msg.gen != m.everyGen {
			return nil, true
		}
		return m.save(false), true
	case layoutSavedMsg:
		m.reportLayoutSave(msg)
		return nil, true
	}
	return nil, false
}

func (m *model) reportLayoutSave(msg layoutSavedMsg) {
	if msg.err != nil {
		// a failing background save reports once, not every time
		if e := msg.err.Error(); msg.manual || e != m.saveErr {
			m.saveErr = e
			m.setStatus("layout not saved: "+e, true)
		}
		return
	}
	m.saveErr = ""
	if !msg.manual {
		return
	}
	if msg.changed {
		m.setStatus("layout saved", false)
	} else {
		m.setStatus("layout unchanged", false)
	}
}
