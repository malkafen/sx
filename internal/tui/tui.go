// Package tui is the sx user interface: host list with fuzzy filter, forms,
// tenant and vault management. Each ssh session runs in a pane with a
// virtual terminal; the host list is the first tab, sx.
package tui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/resurrect"
	"github.com/malkafen/sx/internal/server"
	"github.com/malkafen/sx/internal/share"
	"github.com/malkafen/sx/internal/sshconfig"
)

var (
	stBorder = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))
	// the borders of the focused pane, green as in tmux
	stBorderOn = lipgloss.NewStyle().Foreground(lipgloss.Color("114"))
	stTitle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("187"))
	stSel      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("255")).Background(lipgloss.Color("238"))
	stDim      = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	stErr      = lipgloss.NewStyle().Foreground(lipgloss.Color("174"))
	stHead     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("243"))
	stMark     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("144"))
	stOK       = lipgloss.NewStyle().Foreground(lipgloss.Color("108"))
	stKey      = lipgloss.NewStyle().Foreground(lipgloss.Color("187"))
	stBar      = lipgloss.NewStyle().Foreground(lipgloss.Color("252")).Background(lipgloss.Color("236"))
	stTabOn    = stBlock(cBarGrey)
	stTabSx    = stBlock(cBarCopper)
)

// Bar blocks: dark bold text as in a tmux status line. Each colour names its
// 256- and 16-colour fallback, since the nearest 256-colour match of a copper
// is a dull red.
var (
	cBarText   = lipgloss.CompleteColor{TrueColor: "#111111", ANSI256: "233", ANSI: "0"}
	cBarGrey   = lipgloss.CompleteColor{TrueColor: "#888888", ANSI256: "102", ANSI: "7"}
	cBarCopper = lipgloss.CompleteColor{TrueColor: "#b07040", ANSI256: "173", ANSI: "3"}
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

var defaultPrefix, _ = config.ParsePrefix(config.DefaultPrefix)

// prefixKey is the session prefix: Options.Prefix or the default.
func (m *model) prefixKey() config.Prefix {
	if m.pfx.Key == "" {
		return defaultPrefix
	}
	return m.pfx
}

// prefixHint is how to type the prefix: ^B, or ^B b inside a tmux that
// takes ^B too.
func (m *model) prefixHint() string {
	l := m.prefixKey().Label()
	switch m.via {
	case "":
		return l
	case m.prefixKey().Key:
		return l + l
	}
	return l + " " + m.via
}

// Run starts the TUI.
func Run(o Options) error {
	m := New(o)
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

type model struct {
	presets  []string
	groups   []string
	tenant   string
	tenants  []string
	all      []app.HostView
	shown    []app.HostView
	nameMax  int
	addrMax  int
	cur      int
	top      int
	filter   textinput.Model
	pasting  *inputPaste
	typing   bool // keys go to the search line (after /), else they move in the list
	status   string
	isErr    bool
	brief    bool // the error goes away like an informational status, see setSlip
	w, h     int
	sized    bool // a tea.WindowSizeMsg came: w, h are the window's, not the defaults
	ov       overlay
	start    Options
	master   string      // remembered master password of the vault
	conn     *connecting // login in progress
	asks     []sshAsk    // ssh questions not answered yet, the shown one first
	offers   []*confirm  // pending offers to store manually typed passwords
	renumber bool        // tabs are numbered 1..n without gaps (renumber_tabs)
	toLast   bool        // a closed tab gives way to the tab shown before it (close_to_last)
	tabs     []*tab      // session tabs 1..n; tab 0 is the host list
	active   int         // shown tab
	last     int         // previously shown tab
	seen     []*tab      // session tabs in the order they were last shown, the latest last
	focused  *pane       // pane last sent a focus event
	guest    *pane       // the pane last shown as a guest, first in the menu of prefix g
	pinned   []*pane     // guests shown in every session tab
	frame    string      // the last frame drawn
	hold     *hold       // keeps frame on screen while resized panes redraw
	holdTick bool        // a holdTickMsg is on its way
	blurred  bool        // the outer terminal is unfocused
	away     bool        // detached: no terminal shows sx
	prefix   bool        // the prefix key was pressed: next key is a tab command
	pfx      config.Prefix
	via      string        // key after tmux's prefix that passes sx's on, see tmuxVia
	control  io.ReadWriter // see Options.Control
	batch    *batch        // hosts still to open into panes
	picking  *batch        // choosing the host of a new pane in the list
	marked   []string      // hosts marked with space, opened together
	pending  string        // first key of dd or yy in the list
	yanked   *config.Host  // host copied by yy or dd, pasted by p
	retype   string        // address typed in the search line, put back if its login fails
	down     *point        // where the left button went down, until a drag or release
	clickAt  time.Time     // last click on a host, for a double click
	clickRow int           // the host of that click
	drag     *pane         // the pane whose text the held left button selects
	dragAt   point         // where the pointer of the drag is
	ticking  bool          // the drag scrolls its pane on ticks
	tickGen  int           // the ticks of the current scrolling, older ones stop
	clicks   int           // quick presses on the same pane cell: 2 word, 3 line
	pressPt  point         // the cell of the last of them
	pressAt  time.Time     // and its time
	// statusGen counts setStatus calls; statusTimed is the one whose expiry
	// is scheduled
	statusGen, statusTimed int
	// noteDone is the newest status whose time in the tab bar is over
	noteDone int
	// ovGen is statusGen when the overlay was opened: older statuses belong
	// to the host list and are not shown in the overlay
	ovGen int
	// stats: the load of the focused pane's host is shown, see stats.go;
	// statsGen stops the ticks of an earlier stats on
	stats    bool
	statsGen int
	noOSC52  bool
	uptime   string // of this machine (the host list), "" unknown

	mouseDrag   *pane // the pane receiving a forwarded drag
	mouseButton tea.MouseButton
	border      *borderDrag // the border between panes the left button moves
	repeatTill  time.Time   // until then a resize key needs no prefix

	// restore: see restore.go; nil without Options.Restore
	restore *resurrect.Store
	saver   *saver
	every   time.Duration // restore_interval, 0: no periodic saves
	redo    *batch        // reconnects of the restored panes, once started
	opens   []Options     // open requests waiting for the restore
	sig     string        // layout last saved or scheduled to be
	saveErr string        // the last error of a background save
	// saveGen: the debounced save in flight; everyGen: the periodic one;
	// saveSeq numbers the snapshots handed to saver
	saveGen, everyGen, saveSeq int
	// textLines: restore_lines with restore_text, 0: no text saved or shown
	textLines int
	// openWait: queued requests wait for a window to close, see nextOpen
	openWait bool

	shares   []*agentShare // see share.go
	shareSrv *share.Server // nil until the first share
}

type startMsg struct{}

func (m *model) Init() tea.Cmd {
	if m.ov == nil && (m.start.Target != "" || m.redo != nil) {
		return tea.Batch(func() tea.Msg { return startMsg{} }, tmuxCheck(m.prefixKey()), readUptime, m.statsStart(), m.saveTick())
	}
	return tea.Batch(textinput.Blink, tmuxCheck(m.prefixKey()), readUptime, m.statsStart(), m.saveTick())
}

func (m *model) startTarget() tea.Cmd {
	if m.start.Target == "" {
		return nil
	}
	o := m.start
	m.start.Target = ""
	if o.Tenant != "" && o.Tenant != m.tenant && app.TenantExists(o.Tenant) {
		m.enterTenant(o.Tenant) // a failed reconnect of a restore may have left another one
	}
	if names, missing := app.Suggestions(o.Target, o.Name, m.all); missing {
		m.setStatus(fmt.Sprintf("host %q not found; use user@%s for a new address", o.Target, o.Target), true)
		if o.Preset != "" && len(names) > 0 {
			u := &menu{ttl: "connect with @" + o.Preset}
			for _, name := range names {
				u.items = append(u.items, menuItem{name, func(m *model) tea.Cmd {
					return m.connect(app.Request{Tenant: m.tenant, Target: name, Preset: o.Preset, Args: o.Args, Groups: o.Groups})
				}})
			}
			m.ov = u
			return nil
		}
		m.showFilter(o.Target)
		return nil
	}
	return m.connect(app.Request{Tenant: m.tenant, Target: o.Target, SavedOnly: o.Name == "" && !app.ExplicitAddress(o.Target), Preset: o.Preset, Args: o.Args, Name: o.Name, Groups: o.Groups})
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

// openRequest shows what a later sx command line asked for: its tenant,
// filter and target, as at the start. During a restore and while earlier
// requests wait it waits in line, see nextOpen.
func (m *model) openRequest(o Options) tea.Cmd {
	if m.restoring() || m.openWait || len(m.opens) > 0 || m.ov != nil || m.conn != nil {
		m.opens = append(m.opens, o)
		m.openWait = true
		return m.nextOpen()
	}
	return m.openNow(o)
}

func (m *model) openNow(o Options) tea.Cmd {
	if m.ov != nil {
		m.setStatus("sx "+o.Target+": close the open window first", true)
		return nil
	}
	if o.Tenant != "" && o.Tenant != m.tenant {
		if !app.TenantExists(o.Tenant) {
			tenant := o.Tenant
			m.ov = &confirm{
				ttl:  "new tenant",
				text: []string{fmt.Sprintf("Tenant %q does not exist. Create it? [y/N]", tenant)},
				yes: func(m *model) tea.Cmd {
					if err := app.CreateTenant(tenant); err != nil {
						m.setStatus(err.Error(), true)
						return nil
					}
					m.enterTenant(tenant)
					m.setStatus("created tenant "+tenant, false)
					return m.openNow(o)
				},
			}
			return nil
		}
		m.enterTenant(o.Tenant)
	}
	if o.Filter != "" {
		m.showFilter(o.Filter)
	} else if o.Target == "" {
		m.switchTab(0)
	}
	m.start = o
	return m.startTarget()
}

func (m *model) showFilter(q string) {
	m.switchTab(0)
	m.filter.SetValue(q)
	m.search(false)
	m.cur, m.top = 0, 0
	m.apply()
}

// detach asks the server to let the terminal go; sx keeps running.
func (m *model) detach() tea.Cmd {
	if m.control == nil {
		m.setStatus("no detach: detach: false in config.yaml", true)
		return nil
	}
	if _, err := io.WriteString(m.control, server.CtlDetach+"\n"); err != nil {
		m.setStatus("detach: "+err.Error(), true)
	}
	return nil
}

func (m *model) setStatus(s string, isErr bool) {
	m.status, m.isErr, m.brief = s, isErr, false
	m.statusGen++
}

// setSlip shows an error about a mistyped key: it goes away after statusTTL
// like an informational status.
func (m *model) setSlip(s string) {
	m.setStatus(s, true)
	m.brief = true
}

func (m *model) setErr(err error) { m.setStatus(err.Error(), !app.IsWarning(err)) }

// close removes overlay o if it is the open one.
func (m *model) close(o overlay) {
	if m.ov == o {
		m.ov = nil
	}
}

// enterTenant makes t the active tenant and remembers it for the next start.
// A shown tab of another tenant gives way to the host list.
func (m *model) enterTenant(t string) {
	if t != m.tenant {
		m.search(false)
	}
	m.tenant = t
	if x := m.tab(); x != nil && x.tenant != t {
		m.active = 0
	}
	if m.last > 0 && m.last <= len(m.tabs) && m.tabs[m.last-1].tenant != t {
		m.last = 0
	}
	m.marked = nil
	m.tenants = app.Tenants()
	_ = app.UseTenant(t)
	m.cur, m.top = 0, 0
	m.reload("")
}

func (m *model) reload(name string) {
	m.tenants = app.Tenants()
	hs, err := app.Hosts(m.tenant)
	if err != nil {
		_ = sshconfig.SyncWithout(m.tenant)
		m.setStatus(err.Error(), true)
	}
	m.presets = nil
	if cfg, err := config.LoadHosts(m.tenant); err == nil {
		m.presets = slices.Sorted(maps.Keys(cfg.Presets))
	}
	groups := make(map[string]bool)
	for _, h := range hs {
		for _, g := range h.Groups {
			groups[g] = true
		}
	}
	m.groups = slices.Sorted(maps.Keys(groups))
	m.all = hs
	m.apply()
	if name != "" {
		for i, h := range m.shown {
			if h.Name == name {
				m.cur = i
			}
		}
	}
}

func (m *model) apply() {
	q := strings.TrimSpace(m.filter.Value())
	m.shown = app.Filter(q, m.all)
	m.nameMax, m.addrMax = 0, 0
	if q != "" {
		for i := range m.shown {
			if m.shown[i].Name == q {
				h := m.shown[i]
				copy(m.shown[1:], m.shown[:i])
				m.shown[0] = h
				break
			}
		}
	}
	m.cur = max(0, min(m.cur, len(m.shown)-1))
}

func (m *model) selected() *app.HostView {
	if m.cur < len(m.shown) {
		return &m.shown[m.cur]
	}
	return nil
}

// statusTTL is how long an informational status or a slip stays, and any
// status takes the tab bar of a session tab; another error stays until the
// next status.
const statusTTL = 3500 * time.Millisecond

// statusExpireMsg clears the status if it is still the gen-th one.
type statusExpireMsg struct{ gen int }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	defer m.syncFocus()
	defer m.cancelStalePaste()
	if e, ok := msg.(statusExpireMsg); ok {
		m.noteDone = max(m.noteDone, e.gen)
		if e.gen == m.statusGen && (!m.isErr || m.brief) && m.picking == nil {
			m.status = ""
		}
		return m, nil
	}
	if cmd, ok := m.statsUpdate(msg); ok {
		return m, cmd
	}
	gen, hadOv := m.statusGen, m.ov != nil
	cmd, ok := m.saveUpdate(msg)
	if !ok {
		_, cmd = m.update(msg)
	}
	if u, ok := m.ov.(*menu); ok && u.valid != nil && !u.valid() {
		m.close(u)
		m.hold, m.down = nil, nil
	}
	if c := m.statsFocus(); c != nil {
		cmd = tea.Batch(cmd, c)
	}
	if c := m.syncShares(); c != nil {
		cmd = tea.Batch(cmd, c)
	}
	m.showAsk()
	if m.ov == nil && m.conn == nil && len(m.offers) != 0 {
		m.ov = m.offers[0]
		m.offers = slices.Delete(m.offers, 0, 1)
	}
	queued := m.openWait && m.ov == nil
	if queued {
		cmd = tea.Batch(cmd, m.nextOpen())
	}
	// Output alone never changes the layout, but a queued request can switch tabs.
	if _, output := msg.(paneOutputMsg); !output || queued {
		if c := m.saveCheck(); c != nil {
			cmd = tea.Batch(cmd, c)
		}
	}
	if !hadOv && m.ov != nil {
		m.ovGen = gen
	}
	if m.hold != nil && !m.holdTick {
		m.holdTick = true
		cmd = tea.Batch(cmd, tea.Tick(holdStep, func(time.Time) tea.Msg { return holdTickMsg{} }))
	}
	if m.status != "" && m.statusGen != m.statusTimed {
		gen := m.statusGen
		m.statusTimed = gen
		cmd = tea.Batch(cmd, tea.Tick(statusTTL, func(time.Time) tea.Msg { return statusExpireMsg{gen} }))
	}
	return m, cmd
}

func (m *model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.FocusMsg:
		m.blurred = false
		return m, nil
	case tea.BlurMsg:
		m.blurred = true
		return m, nil
	case tea.WindowSizeMsg:
		m.w, m.h, m.sized = msg.Width, msg.Height, true
		m.hold = nil // the held frame has the old geometry
		m.down, m.clickAt = nil, time.Time{}
		if m.frameTooSmall() {
			m.prefix, m.pending = false, ""
		}
		w, h := m.sessionSize()
		if m.conn != nil && m.conn.s != nil {
			m.conn.s.Resize(h, w)
		}
		for _, t := range m.tabs {
			m.resizePanes(t)
		}
		return m, nil
	case holdTickMsg:
		m.holdTick = false
		if m.hold != nil && m.hold.done(time.Now()) {
			m.hold = nil
		}
		return m, nil
	case openMsg:
		return m, m.openRequest(msg.o)
	case paneOutputMsg:
		return m, m.paneOutput(msg.p)
	case connEventMsg:
		return m, m.connEvent(msg)
	case connTickMsg:
		if m.conn != nil && m.conn == msg.c {
			return m, m.conn.tick()
		}
		return m, nil
	case applyMsg:
		return m, msg(m)
	case startMsg:
		return m, m.begin()
	case tmuxMsg:
		m.via = msg.via
		return m, nil
	case tea.MouseMsg:
		if m.frameTooSmall() {
			return m, nil
		}
		return m, m.pointer(msg)
	case dragTickMsg:
		if m.drag != nil && msg.gen == m.tickGen {
			return m, m.dragStep(true)
		}
		return m, nil
	case shareReadMsg:
		return m, tea.Batch(m.watchReads(), tea.Tick(readLit, func(time.Time) tea.Msg { return shareTickMsg{} }))
	case shareTickMsg:
		return m, nil
	case copiedMsg:
		if msg.err != nil {
			m.setStatus("copy failed: "+msg.err.Error(), true)
		} else {
			status := fmt.Sprintf("copied %d characters", msg.n)
			if msg.label != "" {
				status += " from " + msg.label
			}
			m.setStatus(status, false)
		}
		return m, nil
	case tea.KeyMsg:
		if m.pasting != nil && (m.ov != nil || !m.prefix) && (msg.Type == tea.KeyEnter || msg.Type == tea.KeyCtrlS) {
			return m, nil
		}
		m.border = nil // its release was lost
		if m.frameTooSmall() {
			key := qwerty(msg).String()
			switch {
			case m.ov != nil && (msg.Type == tea.KeyEsc || msg.Type == tea.KeyCtrlC || key == "esc" || key == "ctrl+c"):
				return m, m.ov.update(m, msg)
			case msg.Type == tea.KeyCtrlQ || key == "ctrl+q":
				return m, m.quit()
			}
			return m, nil
		}
		if m.drag != nil {
			// the release was lost, e.g. over tmux's status line
			done := m.endDrag()
			_, cmd := m.update(msg)
			return m, tea.Batch(done, cmd)
		}
	}
	if m.ov != nil {
		return m, m.ov.update(m, msg)
	}
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, m.updateFilter(msg)
	}
	return m, m.key(k)
}

func (m *model) key(k tea.KeyMsg) tea.Cmd {
	if t := m.tab(); t != nil && t.focus != nil && t.focus.passthrough && !t.focus.done {
		m.prefix = false
		if k.String() == "f12" {
			t.focus.passthrough = false
			m.setStatus("passthrough off", false)
			return nil
		}
		return m.sessionKey(t, k)
	}
	if rs, rest := resizes(qwerty(k)); rs != nil && (m.prefix || time.Now().Before(m.repeatTill)) {
		m.prefix = false
		m.resizeKey(m.tab(), rs)
		if rest == nil {
			return nil
		}
		m.repeatTill = time.Time{}
		return m.key(tea.KeyMsg{Type: tea.KeyRunes, Runes: k.Runes[len(k.Runes)-len(rest):]}) // as typed: it may be text
	}
	m.repeatTill = time.Time{}
	if m.prefix {
		return m.prefixedKey(k)
	}
	if k.String() == m.prefixKey().Key {
		m.prefix = true
		return nil
	}
	if t := m.tab(); t != nil {
		return m.sessionKey(t, k)
	}
	return m.listKey(k)
}

func (m *model) prefixedKey(k tea.KeyMsg) tea.Cmd {
	m.prefix = false
	if k.Type == tea.KeyRunes && len(k.Runes) > 1 && !k.Paste {
		// typed quickly after the prefix: "bc" is the command b, then c
		first := tea.KeyMsg{Type: tea.KeyRunes, Runes: k.Runes[:1], Alt: k.Alt}
		cmd := m.prefixCmd(qwerty(first))
		_, rest := m.update(tea.KeyMsg{Type: tea.KeyRunes, Runes: k.Runes[1:], Alt: k.Alt})
		return tea.Batch(cmd, rest)
	}
	return m.prefixCmd(qwerty(k))
}

func (m *model) listKey(k tea.KeyMsg) tea.Cmd {
	if !m.typing && k.Type == tea.KeyRunes && len(k.Runes) > 1 && !k.Paste {
		// fast typing arrives as one key: "/web" opens the search with "web"
		var cmds []tea.Cmd
		for _, r := range k.Runes {
			_, cmd := m.update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}, Alt: k.Alt})
			cmds = append(cmds, cmd)
		}
		return tea.Batch(cmds...)
	}
	if m.typing {
		if cmd, done := m.searchKey(k); done {
			return cmd
		}
	} else {
		k = qwerty(k)
	}
	return m.listCommand(k)
}

func (m *model) listCommand(k tea.KeyMsg) tea.Cmd {
	h := m.selected()
	op := m.pending
	m.pending = ""
	switch key := k.String(); key {
	case "d", "y":
		if op != k.String() {
			m.pending = k.String()
			return nil
		}
		if h == nil {
			return nil
		}
		if op == "y" {
			m.yank(h.Stored)
			m.setStatus("yanked "+h.Name+": p pastes a copy", false)
			return nil
		}
		m.ov = m.deleteConfirm(h, true)
		return nil
	case "p":
		return m.paste()
	case "!":
		return m.openLocal()
	case "ctrl+q", "ctrl+c":
		return m.quit()
	case "/":
		m.search(true)
		return nil
	case "esc":
		switch {
		case m.filter.Value() != "":
			m.filter.SetValue("")
			m.apply()
		case len(m.marked) > 0:
			m.marked = nil
		case m.picking != nil:
			m.cancelPick()
		default:
			m.switchTab(m.lastSeenTab())
		}
		return nil
	case " ":
		if h != nil {
			m.toggleMark(h.Name)
			m.cur = min(max(0, len(m.shown)-1), m.cur+1)
		}
		return nil
	case "up", "k", "ctrl+k":
		m.cur = max(0, m.cur-1)
		return nil
	case "down", "j", "ctrl+j":
		m.cur = min(max(0, len(m.shown)-1), m.cur+1)
		return nil
	case "pgup", "left", "h":
		m.cur = max(0, m.cur-m.listHeight())
		return nil
	case "pgdown", "right", "l":
		m.cur = max(0, min(len(m.shown)-1, m.cur+m.listHeight()))
		return nil
	case "home", "g":
		m.cur = 0
		return nil
	case "end", "G":
		m.cur = max(0, len(m.shown)-1)
		return nil
	case "tab", "shift+tab":
		d := 1
		if k.String() == "shift+tab" {
			d = -1
		}
		if t := app.NextTenant(m.tenant, d); t != m.tenant {
			m.enterTenant(t)
			m.setStatus("tenant "+t, false)
		}
		return nil
	case "enter":
		return m.enter()
	default:
		return m.listAction(key, h)
	}
}

func (m *model) listAction(key string, h *app.HostView) tea.Cmd {
	switch key {
	case "ctrl+a":
		h, err := m.formSeed()
		if err != nil {
			m.setErr(err)
			return nil
		}
		m.ov = newHostForm("new host · "+m.tenant, m.tenant, "", h)
		return textinput.Blink
	case "ctrl+e":
		if h == nil {
			return nil
		}
		m.ov = newHostForm("edit "+h.Name, m.tenant, h.Name, h.Stored)
		return textinput.Blink
	case "ctrl+y":
		if h == nil {
			return nil
		}
		c := h.Stored
		c.Name = app.CopyName(m.tenant, h.Name)
		m.ov = newHostForm("copy of "+h.Name, m.tenant, "", c)
		return textinput.Blink
	case "ctrl+d":
		if h == nil {
			return nil
		}
		m.ov = m.deleteConfirm(h, false)
		return nil
	case "ctrl+p":
		if h == nil {
			return nil
		}
		return m.passwordMenu(h.Name)
	case "ctrl+t":
		m.ov = m.tenantMenu()
		return nil
	case "ctrl+x":
		m.ov = m.toolsMenu()
		return nil
	case "?", "f1":
		m.ov = &text{ttl: "keys", lines: helpLines(false, m.prefixKey(), m.via)}
		return nil
	}
	return nil
}

// enter connects to the marked hosts, the selected host or the address
// in the filter; in the pick mode into a new pane of the tab.
func (m *model) enter() tea.Cmd {
	var reqs []app.Request
	m.retype = ""
	if len(m.marked) > 0 {
		for _, name := range m.marked {
			reqs = append(reqs, app.Request{Tenant: m.tenant, Target: name, SavedOnly: true})
		}
		m.marked = nil
	} else if r := m.target(); r != nil {
		if !r.SavedOnly {
			name, gs, rest, err := r.SplitLine(r.Args)
			if err != nil {
				m.setErr(err)
				return nil
			}
			r.Name, r.Groups, r.Args = name, gs, rest
			m.retype = m.filter.Value()
		}
		reqs = []app.Request{*r}
	} else {
		return nil
	}
	m.clearFilter(reqs[0].Target)
	var t *tab
	wide := false
	if pk := m.picking; pk != nil {
		m.picking = nil
		m.setStatus("", false)
		if m.tabIndex(pk.t) > 0 {
			t, wide = pk.t, pk.wide
		}
	}
	return m.open(reqs, t, wide)
}

// openLocal opens a local shell: in a new tab, or in the pick mode as a
// new pane of that tab.
func (m *model) openLocal() tea.Cmd {
	var t *tab
	wide := false
	if pk := m.picking; pk != nil {
		m.picking = nil
		m.setStatus("", false)
		if m.tabIndex(pk.t) > 0 {
			t, wide = pk.t, pk.wide
		}
	}
	return m.open([]app.Request{{Tenant: m.tenant, Local: true}}, t, wide)
}

// target is the selected host or the address in the filter.
func (m *model) target() *app.Request {
	if m.searchConnects() {
		fields := strings.Fields(m.filter.Value())
		return &app.Request{Tenant: m.tenant, Target: fields[0], Args: fields[1:]}
	}
	if h := m.selected(); h != nil {
		return &app.Request{Tenant: m.tenant, Target: h.Name, SavedOnly: true}
	}
	return nil
}

func (m *model) toggleMark(name string) {
	for i, x := range m.marked {
		if x == name {
			m.marked = append(m.marked[:i], m.marked[i+1:]...)
			return
		}
	}
	m.marked = append(m.marked, name)
}

// yank puts a copy of h into the register that p pastes from.
func (m *model) yank(h config.Host) {
	h.Groups = slices.Clone(h.Groups)
	h.Options = maps.Clone(h.Options)
	m.yanked = &h
}

// paste adds the yanked host to the current tenant under a free name; the
// stored password is not copied.
func (m *model) paste() tea.Cmd {
	if m.yanked == nil {
		m.setStatus("nothing to paste: yy copies the selected host", true)
		return nil
	}
	h := *m.yanked
	h.Name = app.CopyName(m.tenant, h.Name)
	err := app.AddHost(m.tenant, h)
	if err != nil && !app.IsWarning(err) {
		m.setErr(err)
		return nil
	}
	m.reload(h.Name)
	m.setStatus("pasted "+h.Name, false)
	if err != nil {
		m.setErr(err)
	}
	return nil
}

func (m *model) isMarked(name string) bool {
	for _, x := range m.marked {
		if x == name {
			return true
		}
	}
	return false
}
