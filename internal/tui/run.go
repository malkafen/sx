package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/resurrect"
	"github.com/malkafen/sx/internal/server"
)

// Options are the start parameters from the command line.
type Options struct {
	Preset string
	Tenant string   // existing or to be created after confirmation
	Filter string   // initial filter text
	Target string   // connect right away (saved host or address)
	Args   []string // ssh options and command for Target
	Name   string   // name for a new address
	Groups []string // groups for Target, see app.Request
	Prefix string   // session prefix key; "" is config.DefaultPrefix
	// Stats shows the load of the focused pane's host in the tab bar.
	Stats bool
	// Control connects the TUI to the sx server: it reads open requests
	// (server.CtlOpen) and whether a terminal shows it (server.CtlAttached,
	// server.CtlAway), and writes server.CtlDetach. nil: no server.
	Control io.ReadWriter `json:"-"`
	// Restore saves and brings back the tabs and panes; the caller holds
	// its lock. nil: nothing is read or written.
	Restore *resurrect.Store `json:"-"`
	// RestoreErr is shown at start when the snapshots could not be taken.
	RestoreErr error `json:"-"`
}

// openMsg is an open request of a later sx command line (sx -t lab web1).
type openMsg struct{ o Options }

// New returns the TUI model (exported for tests).
func New(o Options) tea.Model {
	m := &model{tenant: o.Tenant, start: o, w: 80, h: 24, control: o.Control, stats: o.Stats, noOSC52: !config.OSC52Enabled(), renumber: config.RenumberTabs(), toLast: config.CloseToLast()}
	app.ShareConnection = o.Stats
	if pfx, err := config.ParsePrefix(o.Prefix); err == nil {
		m.pfx = pfx
	}
	m.filter = textinput.New()
	m.filter.Prompt = "search: "
	m.filter.SetValue(o.Filter)
	m.search(false)
	_ = m.filter.Cursor.SetMode(cursor.CursorHide)
	if app.TenantExists(o.Tenant) {
		m.enterTenant(o.Tenant)
	} else {
		m.ov = &confirm{
			ttl:  "new tenant",
			text: []string{fmt.Sprintf("Tenant %q does not exist. Create it? [y/N]", o.Tenant)},
			yes: func(m *model) tea.Cmd {
				if err := app.CreateTenant(m.tenant); err != nil {
					m.setStatus(err.Error(), true)
					return tea.Quit
				}
				m.enterTenant(m.tenant)
				m.setStatus("created tenant "+m.tenant, false)
				return m.begin()
			},
			no: func(m *model) tea.Cmd { return tea.Quit },
		}
	}
	if o.RestoreErr != nil {
		m.setStatus("restore off: "+o.RestoreErr.Error(), true)
	}
	if o.Restore != nil {
		rs := config.RestoreSettings()
		m.restore, m.saver, m.every = o.Restore, &saver{}, rs.Interval
		if rs.Text {
			m.textLines = rs.Lines
		}
		m.sig = m.layoutSig()
		m.restoreAtStart()
	}
	return m
}

// Run starts the TUI.
func Run(o Options) error {
	m := New(o).(*model)
	probes, stopProbes := context.WithCancel(context.Background())
	defer stopProbes()
	m.probes = probes
	// Without mouse reports the terminal turns the wheel into arrow keys on
	// the alternate screen (tmux into its copy mode), which would reach ssh.
	out := newCursorOut(os.Stdout)
	defer out.restore()
	// The signals are handled here only: Bubble Tea's own handler would
	// race this one and can block the shutdown. In raw mode ctrl+c is a key.
	opts := []tea.ProgramOption{tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithReportFocus(), tea.WithOutput(out), tea.WithoutSignalHandler()}
	p := tea.NewProgram(m, opts...)
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(hup)
	done := make(chan struct{})
	go func() {
		select {
		case <-hup:
			stopProbes()
			p.Quit()
		case <-done:
		}
	}()
	if o.Control != nil {
		// Bubble Tea puts its terminal back in the mode it found when it
		// lets it go (see readControl): raw, or a ctrl+c typed while a
		// client attaches again would be a SIGINT.
		if st, err := term.MakeRaw(int(os.Stdin.Fd())); err == nil {
			defer func() { _ = term.Restore(int(os.Stdin.Fd()), st) }()
		}
		go readControl(o.Control, p)
	}
	final, err := p.Run()
	close(done)
	if m, ok := final.(*model); ok {
		if serr := m.saveNow(); serr != nil && err == nil {
			err = fmt.Errorf("layout not saved: %w", serr)
		}
		m.shutdown()
	}
	return err
}

func readControl(r io.Reader, p *tea.Program) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), server.CtlLineMax)
	away := false
	for sc.Scan() {
		switch sc.Text() {
		case server.CtlAway:
			if !away {
				// The renderer compares its frame 60 times a second even
				// when nothing changed; nobody sees it now.
				away = true
				_ = p.ReleaseTerminal()
				p.Send(awayMsg(true))
			}
			continue
		case server.CtlAttached:
			if away {
				away = false
				_ = p.RestoreTerminal()
				p.Send(awayMsg(false))
			}
			continue
		}
		if js, ok := strings.CutPrefix(sc.Text(), server.CtlOpen); ok {
			var o Options
			if json.Unmarshal([]byte(js), &o) == nil {
				p.Send(openMsg{o})
			}
		}
	}
}
