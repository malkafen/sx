package tui

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"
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
	m.filter = newInput()
	m.filter.Prompt = "search: "
	m.filter.SetValue(o.Filter)
	m.search(false)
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
				m.tenantResult("created", m.tenant, m.enterTenant(m.tenant))
				return m.begin()
			},
			no: func(m *model) tea.Cmd { return tea.Quit },
		}
	}
	if o.RestoreErr != nil {
		m.restoreStatus("restore off: "+o.RestoreErr.Error(), true)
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
	control, err := m.prepareTerminal(os.Stdout)
	if err != nil {
		m.shutdown()
		return err
	}
	probes, stopProbes := context.WithCancel(context.Background())
	defer stopProbes()
	m.probes = probes
	// Bubble Tea sets VMIN when entering raw mode before the first Read.
	in := &pasteReader{File: os.Stdin, prepare: term.IsTerminal(int(os.Stdin.Fd()))}
	out := &terminalOutput{File: os.Stdout}
	p := newProgram(m, in, out)
	hup := make(chan os.Signal, 1)
	signal.Notify(hup, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(hup)
	defer out.restore()
	defer in.stop()
	done := make(chan struct{})
	go func() {
		select {
		case <-hup:
			stopProbes()
			p.Send(tea.Quit())
		case <-done:
		}
	}()
	if control != nil {
		go readControl(control, p)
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
	var input controlInput
	defer input.finish()
	away := false
	for sc.Scan() {
		line := sc.Text()
		switch line {
		case server.CtlPasteCanceled, server.CtlPasteOverflow:
			input.finish()
			p.Send(pasteLoss(line))
			continue
		case server.CtlAway:
			input.finish()
			if !away {
				away = true
				p.Send(awayMsg(true))
			}
			continue
		}
		if msg, ok := parseAttached(line); ok {
			input.finish()
			p.Send(attachSizeMsg(msg))
			if away {
				away = false
				p.Send(awayMsg(false))
			}
			p.Send(msg)
			continue
		}
		if data, ok := strings.CutPrefix(line, server.CtlInput); ok {
			if !input.send(p, data) {
				p.Send(tea.Quit())
				return
			}
			continue
		}
		if js, ok := strings.CutPrefix(line, server.CtlOpen); ok {
			sendOpen(p, js)
		}
	}
}

func pasteLoss(line string) tea.Msg {
	if line == server.CtlPasteOverflow {
		return pasteOverflowMsg{}
	}
	return pasteCanceledMsg{}
}

func sendOpen(p *tea.Program, js string) {
	var o Options
	if json.Unmarshal([]byte(js), &o) == nil {
		p.Send(openMsg{o})
	}
}

func parseAttached(line string) (attachedMsg, bool) {
	if line == server.CtlAttached {
		return attachedMsg{}, true
	}
	tag, ok := strings.CutPrefix(line, server.CtlAttached+" ")
	if !ok || strings.HasPrefix(tag, "0") {
		return attachedMsg{}, false
	}
	id, err := strconv.ParseUint(tag, 10, 64)
	return attachedMsg{id: id}, err == nil
}

// Bubble Tea reads TEA_TRACE from the process, even with WithEnvironment.
// Its input log includes keystrokes before password masking.
func newProgram(m tea.Model, in *pasteReader, out *terminalOutput) *tea.Program {
	if path := os.Getenv("TEA_TRACE"); path != "" {
		os.Unsetenv("TEA_TRACE")
		defer os.Setenv("TEA_TRACE", path)
	}
	// The signals are handled here only: Bubble Tea's own handler would
	// race this one and can block the shutdown. In raw mode ctrl+c is a key.
	out.input = in
	out.initial, _ = term.GetState(int(in.File.Fd()))
	in.beforeRestore = out.beforeRestore
	env := slices.DeleteFunc(os.Environ(), func(s string) bool { return strings.HasPrefix(s, "TMUX=") })
	return tea.NewProgram(m,
		tea.WithEnvironment(env),
		tea.WithColorProfile(colorprofile.TrueColor),
		tea.WithInput(in),
		tea.WithOutput(out),
		tea.WithFilter(func(model tea.Model, msg tea.Msg) tea.Msg {
			switch msg.(type) {
			case tea.QuitMsg, tea.InterruptMsg:
				in.quitting.Store(true)
			}
			return out.filterTerminal(model, msg)
		}),
		tea.WithoutSignalHandler(),
	)
}
