// Package tui is the sx user interface: host list with fuzzy filter, forms,
// tenant and vault management. Each ssh session runs in a pane with a
// virtual terminal; the host list is the first tab, sx.
package tui

import (
	"bufio"
	"encoding/json"
	"errors"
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
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/resurrect"
	"github.com/malkafen/sx/internal/server"
	"github.com/malkafen/sx/internal/share"
	"github.com/malkafen/sx/internal/vault"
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

func stBlock(bg lipgloss.TerminalColor) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(cBarText).Background(bg)
}

func keyHints(s string) string {
	parts := strings.Split(s, " · ")
	for i, p := range parts {
		k, rest, ok := strings.Cut(p, " ")
		if !ok {
			parts[i] = stDim.Render(p)
			continue
		}
		parts[i] = stKey.Render(k) + stDim.Render(" "+rest)
	}
	return strings.Join(parts, stBorder.Render(" · "))
}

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
		m.filter.SetValue(o.Target)
		m.apply()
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
	if m.restoring() || m.openWait || len(m.opens) > 0 {
		m.opens = append(m.opens, o)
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
	if o.Target == "" || o.Filter != "" {
		m.switchTab(0)
	}
	if o.Filter != "" {
		m.filter.SetValue(o.Filter)
		m.apply()
	}
	m.start = o
	return m.startTarget()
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

func (m *model) search(on bool) {
	m.typing = on
	if on {
		m.filter.PromptStyle = stMark
		m.filter.Placeholder = "type to filter, or user@host[:port] [-p ..] [-i ..] [-J ..] [+group] and enter"
		m.filter.Focus()
		return
	}
	m.filter.PromptStyle = stDim
	m.filter.Placeholder = "/ to filter or to type user@host"
	m.filter.Blur()
}

type completion struct {
	kind    string
	matches []string
	suffix  string
}

func (m *model) searchCompletion() completion {
	if !m.typing {
		return completion{}
	}
	line := m.filter.Value()
	i := strings.LastIndexByte(line, ' ')
	if i <= 0 || i+1 == len(line) {
		return completion{}
	}
	word := line[i+1:]
	mark, prefix := word[:1], word[1:]
	if (mark != "@" && mark != "+") || strings.Contains(line, " -- ") || app.ExactQuery(line) {
		return completion{}
	}
	fields := strings.Fields(line[:i])
	if len(fields) == 0 {
		return completion{}
	}
	kind, names := "preset", m.presets
	var used []string
	if mark == "+" {
		kind, names = "group", m.groups
		if j := strings.LastIndexByte(word, ','); j >= 0 {
			fields = append(fields, word[:j])
			prefix = word[j+1:]
		}
		var r app.Request
		_, used, _, _ = r.SplitLine(fields[1:])
	}
	c := completion{kind: kind}
	for _, name := range names {
		if strings.HasPrefix(name, prefix) && !slices.Contains(used, name) {
			if len(c.matches) == 0 {
				c.suffix = name[len(prefix):]
			}
			c.matches = append(c.matches, mark+name)
		}
	}
	return c
}

func (m *model) searchConnects() bool {
	q := strings.TrimSpace(m.filter.Value())
	return m.typing && len(m.marked) == 0 && q != "" && !app.ExactQuery(q) &&
		(len(m.shown) == 0 || strings.ContainsAny(q, "@ "))
}

// searchKey handles a key typed in the search line; done is false for the
// keys that work as in the list. Enter goes back to the list with the
// filter, or connects when the line is an address.
func (m *model) searchKey(k tea.KeyMsg) (cmd tea.Cmd, done bool) {
	if k.String() == "tab" {
		if c := m.searchCompletion(); c.kind != "" {
			if len(c.matches) == 0 {
				m.setStatus("no matching "+c.kind, true)
				return nil, true
			}
			m.filter.SetValue(m.filter.Value() + c.suffix + " ")
			m.filter.CursorEnd()
			m.apply()
			return nil, true
		}
	}
	switch k.String() {
	case "ctrl+v":
		return m.pasteInto(&m.filter), true
	case "enter":
		if m.searchConnects() {
			return m.enter(), true
		}
		m.search(false)
		return nil, true
	case "esc":
		m.filter.SetValue("")
		m.apply()
		m.search(false)
		return nil, true
	case "up", "down", "ctrl+k", "ctrl+j", "pgup", "pgdown", "tab", "shift+tab", "f1", "ctrl+q", "ctrl+c",
		"ctrl+a", "ctrl+e", "ctrl+y", "ctrl+d", "ctrl+p", "ctrl+t", "ctrl+x":
		return nil, false
	}
	return m.updateFilter(k), true
}

func (m *model) updateFilter(msg tea.Msg) tea.Cmd {
	old := m.filter.Value()
	var cmd tea.Cmd
	m.filter, cmd = m.filter.Update(msg)
	if m.filter.Value() != old {
		m.cur, m.top = 0, 0
		m.apply()
	}
	return cmd
}

func (m *model) formSeed() (config.Host, error) {
	q := strings.Fields(m.filter.Value())
	if len(q) == 0 || len(m.shown) > 0 || app.ExactQuery(m.filter.Value()) {
		return config.Host{}, nil
	}
	return app.DraftHost(m.tenant, q[0], q[1:])
}

// clearFilter empties the search line when a connection starts, so that the
// list and the picker open clean afterwards; the cursor stays on host.
func (m *model) clearFilter(host string) {
	m.filter.SetValue("")
	m.apply()
	m.search(false)
	for i, h := range m.shown {
		if h.Name == host {
			m.cur = i
		}
	}
}

// restoreFilter puts the address of a failed login back into the empty
// search line and opens it, so that a typo can be fixed.
func (m *model) restoreFilter() {
	q := m.retype
	m.retype = ""
	if q != "" && m.filter.Value() == "" && m.picking == nil {
		m.filter.SetValue(q)
		m.apply()
		m.search(true)
	}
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

// deleteConfirm asks to delete host h; with yank the deleted host goes to
// the register, so p puts it back.
func (m *model) deleteConfirm(h *app.HostView, yank bool) overlay {
	name, host := h.Name, h.Host
	return &confirm{ttl: "delete", text: []string{fmt.Sprintf("Delete host %s (%s)? [y/N]", name, app.Addr(&host))},
		yes: func(m *model) tea.Cmd {
			if err := app.RemoveHost(m.tenant, name); err != nil && !app.IsWarning(err) {
				m.setErr(err)
			} else {
				m.search(false)
				m.marked = slices.DeleteFunc(m.marked, func(x string) bool { return x == name })
				if yank {
					m.yank(h.Stored)
				}
				m.setStatus("deleted "+name, false)
				if err != nil {
					m.setErr(err)
				}
			}
			m.reload("")
			return m.prune()
		}}
}

func (m *model) isMarked(name string) bool {
	for _, x := range m.marked {
		if x == name {
			return true
		}
	}
	return false
}

func (m *model) askPassword(t, host string) tea.Cmd {
	p := newPrompt("password of "+host, "password for "+host, true)
	p.submit = func(m *model, v string) tea.Cmd {
		if v == "" {
			p.err = "empty password"
			return nil
		}
		m.close(p)
		return m.storePassword(t, host, v)
	}
	m.ov = p
	return textinput.Blink
}

// storePassword saves a host password, creating the vault if needed.
func (m *model) storePassword(t, host, pw string) tea.Cmd {
	return m.withMaster("store password of "+host,
		func(master string) error { return app.SetPassword(t, master, host, pw) },
		func(m *model, err error) tea.Cmd {
			if err != nil && !app.IsWarning(err) {
				m.setStatus("password not stored: "+err.Error(), true)
				return nil
			}
			m.reload(host)
			m.setStatus("password of "+host+" stored in the vault", false)
			if err != nil {
				m.setErr(err)
			}
			return nil
		})
}

// passwordMenu: set or delete the stored password of a host (ctrl+p).
func (m *model) passwordMenu(host string) tea.Cmd {
	t := m.tenant
	if !app.VaultExists() {
		return m.askPassword(t, host)
	}
	var master string
	var has bool
	return m.askMaster("password of "+host, func(pw string) error {
		var err error
		has, err = app.HasPassword(t, pw, host)
		master = pw
		return err
	}, func(m *model, err error) tea.Cmd {
		if err != nil {
			m.setStatus("password of "+host+": "+err.Error(), true)
			return nil
		}
		items := []menuItem{{"set password", func(m *model) tea.Cmd {
			p := newPrompt("password of "+host, "password for "+host, true)
			p.submit = func(m *model, v string) tea.Cmd {
				if v == "" {
					p.err = "empty password"
					return nil
				}
				p.busy = true
				return func() tea.Msg {
					err := app.SetPassword(t, master, host, v)
					return applyMsg(func(m *model) tea.Cmd {
						m.close(p)
						m.reload(host)
						if err != nil && !app.IsWarning(err) {
							m.setStatus("password not stored: "+err.Error(), true)
						} else {
							m.setStatus("password of "+host+" stored", false)
						}
						return nil
					})
				}
			}
			m.ov = p
			return textinput.Blink
		}}}
		if has {
			items = append(items, menuItem{"delete stored password", func(m *model) tea.Cmd {
				return background(func() error { return app.DeletePassword(t, master, host) },
					func(m *model, err error) tea.Cmd {
						if err != nil {
							m.setStatus(err.Error(), true)
						} else {
							m.setStatus("password of "+host+" deleted", false)
						}
						return nil
					})
			}})
		}
		items = append(items, menuItem{"cancel", func(m *model) tea.Cmd { return nil }})
		m.ov = &menu{ttl: "password of " + host, items: items}
		return nil
	})
}

// background runs op off the UI goroutine and passes its error to done.
func background(op func() error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	return func() tea.Msg {
		err := op()
		return applyMsg(func(m *model) tea.Cmd { return done(m, err) })
	}
}

// errCancelled is what askMaster reports when its prompt is closed.
var errCancelled = errors.New("cancelled")

// askMaster runs op with the master password in the background: the
// remembered one, or one typed by the user (3 attempts), which is then
// remembered until sx exits. done gets op's final error.
func (m *model) askMaster(title string, op func(master string) error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	if m.master != "" {
		master := m.master
		return background(func() error { return op(master) }, func(m *model, err error) tea.Cmd {
			if errors.Is(err, vault.ErrBadPassword) || errors.Is(err, vault.ErrNoVault) {
				m.master = ""
				vault.Forget()
				if app.VaultExists() {
					return m.askMaster(title, op, done)
				}
			}
			return done(m, err)
		})
	}
	attempts := 0
	var open func(m *model, errText string) tea.Cmd
	open = func(m *model, errText string) tea.Cmd {
		p := newPrompt(title, "master password", true)
		p.err = errText
		p.cancel = func(m *model) tea.Cmd { return done(m, errCancelled) }
		p.submit = func(m *model, v string) tea.Cmd {
			if v == "" {
				p.err = "empty password"
				return nil
			}
			p.busy = true
			return func() tea.Msg {
				err := op(v)
				return applyMsg(func(m *model) tea.Cmd {
					m.close(p)
					if errors.Is(err, vault.ErrBadPassword) {
						attempts++
						if attempts < app.MaxMasterAttempts {
							return open(m, fmt.Sprintf("wrong master password, attempts left: %d", app.MaxMasterAttempts-attempts))
						}
					} else if !errors.Is(err, vault.ErrNoVault) {
						m.master = v
					}
					return done(m, err)
				})
			}
		}
		m.ov = p
		return textinput.Blink
	}
	return open(m, "")
}

// newMaster asks for a new master password twice and runs op with it.
func (m *model) newMaster(title string, op func(master string) error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	p1 := newPrompt(title, fmt.Sprintf("new master password for all tenants (min %d chars)", vault.MinMasterLen), true)
	p1.cancel = func(m *model) tea.Cmd { return done(m, errCancelled) }
	p1.submit = func(m *model, first string) tea.Cmd {
		if err := vault.ValidateMaster(first); err != nil {
			p1.err = err.Error()
			return nil
		}
		p2 := newPrompt(title, "repeat master password", true)
		p2.cancel = p1.cancel
		p2.submit = func(m *model, second string) tea.Cmd {
			if second != first {
				m.close(p2)
				p1.err = "passwords do not match"
				m.ov = p1
				return nil
			}
			p2.busy = true
			return background(func() error { return op(first) }, func(m *model, err error) tea.Cmd {
				m.close(p2)
				if err == nil {
					m.master = first
				}
				return done(m, err)
			})
		}
		m.ov = p2
		return textinput.Blink
	}
	m.ov = p1
	return textinput.Blink
}

// withMaster uses the existing vault or creates it.
func (m *model) withMaster(title string, op func(master string) error, done func(m *model, err error) tea.Cmd) tea.Cmd {
	if app.VaultExists() {
		return m.askMaster(title, op, done)
	}
	m.master = ""
	vault.Forget()
	return m.newMaster(title+" · new vault", op, done)
}

// prune drops stored passwords of deleted hosts and tenants if the master
// password is known; otherwise this happens on the next vault change.
func (m *model) prune() tea.Cmd {
	if m.master == "" || !app.VaultExists() {
		return nil
	}
	master := m.master
	return func() tea.Msg { _ = app.PruneVault(master); return nil }
}

// showTenant enters tenant t and shows its host list, also from a session
// tab (prefix t).
func (m *model) showTenant(t string) {
	m.enterTenant(t)
	if m.active != 0 {
		m.switchTab(0)
	}
}

func (m *model) tenantMenu() overlay {
	u := &menu{ttl: "tenants"}
	for _, t := range m.tenants {
		t := t
		label := "  " + t
		if t == m.tenant {
			label = "● " + t
			u.cur = len(u.items)
		}
		switch n := len(tabsOf(m.tabs, t)); n {
		case 0:
		case 1:
			label += " (1 tab)"
		default:
			label += fmt.Sprintf(" (%d tabs)", n)
		}
		u.items = append(u.items, menuItem{label, func(m *model) tea.Cmd {
			m.showTenant(t)
			m.setStatus("tenant "+t, false)
			return nil
		}})
	}
	u.items = append(u.items, menuItem{"+ new tenant…", func(m *model) tea.Cmd {
		p := newPrompt("new tenant", "name [a-z0-9-]", false)
		p.submit = func(m *model, v string) tea.Cmd {
			v = strings.TrimSpace(v)
			if err := app.CreateTenant(v); err != nil {
				p.err = err.Error()
				return nil
			}
			m.close(p)
			m.showTenant(v)
			m.setStatus("created tenant "+v, false)
			return nil
		}
		m.ov = p
		return textinput.Blink
	}})
	cur := m.tenant
	if app.VaultExists() {
		u.items = append(u.items, menuItem{"change master password…", func(m *model) tea.Cmd {
			var old string
			return m.askMaster("change master password", func(pw string) error {
				old = pw
				return app.CheckMaster(pw)
			}, func(m *model, err error) tea.Cmd {
				if err != nil {
					m.setStatus(err.Error(), true)
					return nil
				}
				return m.newMaster("change master password", func(n string) error {
					return app.ChangeMaster(old, n)
				}, func(m *model, err error) tea.Cmd {
					if err != nil {
						m.setStatus("master password not changed: "+err.Error(), true)
					} else {
						m.setStatus("master password changed", false)
					}
					return nil
				})
			})
		}})
		if m.master != "" {
			u.items = append(u.items, menuItem{"lock vault (forget the master password)", func(m *model) tea.Cmd {
				m.master = ""
				vault.Forget()
				m.setStatus("vault locked", false)
				return nil
			}})
		}
	} else {
		u.items = append(u.items, menuItem{"create vault…", func(m *model) tea.Cmd {
			return m.newMaster("create vault", app.CreateVault,
				func(m *model, err error) tea.Cmd {
					if err != nil {
						m.setStatus("vault not created: "+err.Error(), true)
					} else {
						m.setStatus("vault created", false)
					}
					return nil
				})
		}})
	}
	u.items = append(u.items, menuItem{"connection defaults & presets…", func(m *model) tea.Cmd {
		return m.connectionMenu()
	}})
	u.items = append(u.items, menuItem{"delete tenant " + cur + "…", func(m *model) tea.Cmd {
		if n := m.tabsUsing(cur); n > 0 {
			what := fmt.Sprintf("%d open tabs: close them first", n)
			if n == 1 {
				what = "an open tab: close it first"
			}
			m.setStatus("tenant "+cur+" has "+what, true)
			return nil
		}
		m.ov = &confirm{ttl: "delete tenant",
			text: []string{fmt.Sprintf("Delete tenant %s with all its hosts, passwords and history? [y/N]", cur)},
			yes: func(m *model) tea.Cmd {
				if err := app.RemoveTenant(cur); err != nil && !app.IsWarning(err) {
					m.setErr(err)
					return nil
				}
				next := config.DefaultTenant
				if ts := app.Tenants(); len(ts) > 0 && cur == config.DefaultTenant {
					next = ts[0]
				}
				if !app.TenantExists(next) {
					if err := app.CreateTenant(next); err != nil {
						m.setErr(err)
					}
				}
				m.enterTenant(next)
				m.setStatus("deleted tenant "+cur, false)
				return m.prune()
			}}
		return nil
	}})
	return u
}

func (m *model) toolsMenu() overlay {
	t := m.tenant
	u := &menu{ttl: "tools"}
	u.items = append(u.items, menuItem{"import hosts from ~/.ssh/config into " + t, func(m *model) tea.Cmd {
		res, err := app.ImportSSHConfig(t, "")
		if err != nil && !app.IsWarning(err) {
			m.setErr(err)
			return nil
		}
		m.reload("")
		lines := []string{fmt.Sprintf("added %d, skipped %d", len(res.Added), len(res.Skipped))}
		if len(res.Added) > 0 {
			lines = append(lines, "added: "+strings.Join(res.Added, ", "))
		}
		for _, sk := range res.Skipped {
			lines = append(lines, "skipped: "+sk.Name+" ("+sk.Reason+")")
		}
		for _, w := range res.Warnings {
			lines = append(lines, "warning: "+w)
		}
		if err != nil {
			lines = append(lines, err.Error())
		}
		m.ov = &text{ttl: "import", lines: lines}
		return nil
	}})
	if app.HasInclude() {
		u.items = append(u.items, menuItem{"remove Include from ~/.ssh/config", func(m *model) tea.Cmd {
			m.ov = &confirm{ttl: "Include", text: []string{"Remove the line", "  " + app.IncludeLine(), "from ~/.ssh/config? `ssh lab.web1` stops working. [y/N]"},
				yes: func(m *model) tea.Cmd {
					if err := app.RemoveInclude(); err != nil {
						m.setErr(err)
					} else {
						m.setStatus("Include removed from ~/.ssh/config", false)
					}
					return nil
				}}
			return nil
		}})
	} else {
		u.items = append(u.items, menuItem{"add Include to ~/.ssh/config", func(m *model) tea.Cmd {
			m.ov = &confirm{ttl: "Include", text: []string{
				"Add at the top of ~/.ssh/config (a backup is made):", "  " + app.IncludeLine(),
				"Then plain ssh, scp and rsync know sx hosts (ssh " + t + ".web1). [y/N]"},
				yes: func(m *model) tea.Cmd {
					backup, err := app.AddInclude()
					switch {
					case err != nil:
						m.setErr(err)
					case backup != "":
						m.setStatus("Include added; backup "+backup, false)
					default:
						m.setStatus("Include added to ~/.ssh/config", false)
					}
					return nil
				}}
			return nil
		}})
	}
	u.items = append(u.items, menuItem{"doctor", func(m *model) tea.Cmd {
		var lines []string
		for _, c := range app.Doctor() {
			mark := stOK.Render("ok  ")
			if !c.OK {
				mark = stErr.Render("warn")
			}
			lines = append(lines, fmt.Sprintf("%s %-12s %s", mark, c.Name, c.Detail))
		}
		m.ov = &text{ttl: "doctor", lines: lines}
		return nil
	}})
	return u
}

// helpLines orders the help: the section of the current context comes first.
// via is tmuxVia: inside a tmux with the same prefix the help says how to
// type it.
func helpLines(session bool, pfx config.Prefix, via string) []string {
	hs := helpSession
	if pfx.Key == "ctrl+s" { // the prefix twice wins
		hs = strings.Replace(hs, "  ctrl+s      save the tabs and panes now; sx brings them back at start\n", "", 1)
	}
	hs = strings.ReplaceAll(hs, "ctrl+\\", pfx.Key)
	if via != "" {
		hs = strings.Replace(hs, "\nIn a session", "\nInside tmux, which takes "+pfx.Key+" too, type it as "+pfx.Key+" "+via+".\nIn a session", 1)
	}
	parts := []string{helpHosts, hs}
	if session {
		parts[0], parts[1] = parts[1], parts[0]
	}
	return textLines(strings.Join(append(parts, helpEnd), "\n\n"))
}

const helpHosts = `↑↓ j k        move in the list
← → h l       a page up / down (also pgup pgdn)
g G           first / last host (also home end)
/             search: fuzzy filter by name, address, groups, note, shown
              while typing; enter back to the list with the filter, esc clears it.
              'word matches exactly: 'prod web is "prod" as is and web fuzzily.
              An address ([user@]host[:port] [-p port] [-i key] [-J jump])
              and enter connects to it and saves it; +prod +web after it
              set its groups (added to a saved host)
              @preset selects a preset. Tab completes @presets and +groups
enter         connect to the selected host
!             a local shell ($SHELL) in a new tab (in a pane when splitting)
ctrl+a        add a host (saved without connecting)
ctrl+e        edit the selected host
ctrl+y        copy the selected host
ctrl+d        delete the selected host
yy            yank (copy) the selected host
dd            delete the selected host (confirm with y) and yank it
p             paste the yanked host into the current tenant under a free name
ctrl+p        set / delete the stored password of the host
tab shift+tab next / previous tenant
ctrl+t        tenants, connection defaults & presets, vault master password
ctrl+x        tools: import ~/.ssh/config, Include in ~/.ssh/config, doctor
f1, ?         this help (? not in the search line)
esc           clear the filter / unmark / close / return to the last tab
ctrl+q        quit (asks before closing live sessions)

menus (tenants, tools, tabs): ↑↓ j k move, g G first / last, enter choose,
esc q close; windows like this one: j k, pgup pgdn, ctrl+u ctrl+d, g G

space         mark hosts; enter opens the marked ones as panes of one tab

mouse: click a tab, a pane, a host (twice: connect) or a menu item; the
wheel scrolls; a drag in a pane selects text and copies it on release
(past the top or bottom edge it scrolls the pane's history), a double
click a word, a triple click a line. If the remote program uses the mouse,
it receives mouse events; alt+drag selects sx text, alt+wheel scrolls sx.
The terminal's own selection needs
its modifier: shift+drag (option+drag in iTerm2, fn+drag in Terminal.app)`

const helpSession = `Tabs: every session opens in its own tab; the host list is the first tab, sx.
Tabs belong to their tenant: another tenant shows its own tabs, the others keep running.
In a session all keys go to ssh, except the prefix ctrl+\ followed by:
  m 0         the sx tab: host list (enter there opens another tab)
  1 … 9       tab 1 … 9
  c           a new tab with a local shell ($SHELL)
  d           detach: sx and its sessions keep running, sx attaches again
  n p         next / previous tab
  ; tab       the previously shown tab (again: back)
  w           tabs of all tenants as a tree: a tab enters its tenant
  t           tenants: switch (shows its host list), create; vault password
  ,           rename the tab
  % "         split: a new pane right / below, the host is chosen in the list
  i           the load (cpu, memory, disk) of the pane's host in the tab bar
  ← ↓ ↑ →     focus the pane that way, also h j k l (one pane: ← → tabs)
  ctrl+←↓↑→   resize the pane a cell that way; alt+←↓↑→ or H J K L: 5 cells;
              more resize keys within 0.5 s need no prefix; or drag a border
  o           the next pane
  z           zoom the pane to the whole tab and back
  x           close the pane (ends its ssh session)
  &           close the tab with all its panes
  s / a       multi-input: mark the pane / all panes; keys go to all marked
  g           guest: show a pane of another tab (any tenant) here on the right,
              it keeps running in its tab too (⧉); x on a guest hides it here
  G           the same list: pin the chosen pane in every tab (also new ones);
              choose a pinned pane again to unpin it
  A           agent access: share the pane or the tab read-only with an AI
              agent (a link to give it), pause, stop; red ◉ AI while shared
  f12         passthrough for this pane: keys go to ssh; plain f12 returns
  [ pgup      scroll mode: history of the pane (↑↓ j k, pgup pgdn,
              ctrl+u ctrl+d, g G); q esc enter leave it
  ctrl+s      save the tabs and panes now; sx brings them back at start
  ctrl+\ / b  send ctrl+\ to the session, e.g. to a tmux run in it
  ?           this help`

const helpEnd = `Any address you log in to is saved to the current tenant.
Passwords of all tenants are kept in one vault; its master password is
asked once and remembered until sx exits (ctrl+t: lock vault).`

// Keep one row below the frame when the full list fits without it.
func (m *model) frameHeight() int {
	h := m.h
	if m.hasTabs() {
		h--
	}
	if h > 9 {
		h--
	}
	return h
}

func (m *model) frameTooSmall() bool {
	return m.sized && (m.tab() == nil || m.ov != nil) && (m.w < 18 || m.frameHeight() < 7)
}

func (m *model) overlayHeight() int { return max(4, m.frameHeight()-3) }

func (m *model) listHeight() int { return max(1, m.frameHeight()-8) }

func (m *model) listRules() bool { return m.frameHeight() >= 9 }

func ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// openHostNames are the hosts of the current tenant with a live (not yet
// exited) session pane in any tab.
func (m *model) openHostNames() map[string]bool {
	open := map[string]bool{}
	for _, p := range m.allPanes() {
		if !p.done && p.s.Tenant() == m.tenant && p.s.Host != "" {
			open[p.s.Host] = true
		}
	}
	return open
}

// usedCell renders the USED column: "open" for a host with a live session,
// otherwise how long ago its last session ended.
func usedCell(isOpen bool, lastUsed time.Time) string {
	if isOpen {
		return stMark.Render(fmt.Sprintf("%8s", "open"))
	}
	return fmt.Sprintf("%8s", ago(lastUsed))
}

func pad(s string, w int) string {
	s = ansi.Truncate(s, w, "…")
	if n := lipgloss.Width(s); n < w {
		s += strings.Repeat(" ", w-n)
	}
	return s
}

// frame draws the box: title on the top border, hints on the bottom one.
func frame(w int, title, right string, body []string, hints string) string {
	inner := max(10, w-4)
	if lipgloss.Width(title)+lipgloss.Width(right)+6 > w {
		right = ""
		title = ansi.Truncate(title, inner, "…")
	}
	top := stBorder.Render("┌ ") + title + " "
	if right != "" {
		right = " " + stDim.Render(right) + stBorder.Render(" ┐")
	} else {
		right = stBorder.Render("┐")
	}
	fill := w - lipgloss.Width(top) - lipgloss.Width(right)
	side := stBorder.Render("│")
	var b strings.Builder
	b.WriteString(top + stBorder.Render(strings.Repeat("─", max(0, fill))) + right + "\n")
	for _, l := range body {
		b.WriteString(side + " " + pad(l, inner) + " " + side + "\n")
	}
	hints = ansi.Truncate(keyHints(hints), w-4, "…")
	bottom := stBorder.Render("└ ") + hints + " "
	b.WriteString(bottom + stBorder.Render(strings.Repeat("─", max(0, w-lipgloss.Width(bottom)-1))+"┘"))
	return b.String()
}

func (m *model) View() string {
	if m.hold != nil {
		return m.hold.frame
	}
	v := m.view()
	// Bubble Tea erases from the final cell when a frame gets shorter.
	// With autowrap off, that cell is the corner of a full-width border.
	if (m.tab() == nil || m.ov != nil) && strings.Count(v, "\n")+1 < m.h {
		v += "\n"
	}
	m.frame = withCursor(v)
	return m.frame
}

func (m *model) view() string {
	if m.frameTooSmall() {
		return ansi.Truncate("Enlarge window", m.w, "")
	}
	if !m.hasTabs() {
		return m.listView()
	}
	if t := m.tab(); t != nil && m.ov == nil {
		return m.tabBar() + "\n" + strings.Join(m.render(t), "\n")
	}
	return m.tabBar() + "\n" + m.listView()
}

func (m *model) listView() string {
	w := max(18, m.w)
	inner := w - 4
	title := stTitle.Render("sx") + stDim.Render(" · tenant: ") + stMark.Render(m.tenant)
	if mark := m.shareMark(); mark != "" && !m.hasTabs() {
		title += " " + mark
	}
	var body []string
	if m.ov != nil {
		h := m.overlayHeight()
		ov := m.ov.view(inner, h)
		for len(ov) < h {
			ov = append(ov, "")
		}
		body = append(body, ov[:h]...)
		body = append(body, m.statusLine())
		return frame(w, title+stDim.Render(" · ")+stTitle.Render(m.ov.title()), "", body, m.ov.hints())
	}
	setInputWidth(&m.filter, inner-lipgloss.Width(m.filter.Prompt)-1)
	rule := stBorder.Render(strings.Repeat("─", inner))
	body = append(body, inputView(m.filter))
	rules := m.listRules()
	if rules {
		body = append(body, rule)
	}
	n := m.listHeight()
	if m.cur < m.top {
		m.top = m.cur
	}
	if m.cur >= m.top+n {
		m.top = m.cur - n + 1
	}
	m.top = max(0, min(m.top, len(m.shown)-n))
	if m.nameMax == 0 {
		m.nameMax, m.addrMax = 8, 12
		for i := range m.shown {
			h := &m.shown[i]
			m.nameMax = max(m.nameMax, lipgloss.Width(h.Name))
			m.addrMax = max(m.addrMax, lipgloss.Width(app.Addr(&h.Host)))
		}
	}
	nameW, addrW := min(m.nameMax, inner/3), min(m.addrMax, inner/3)
	rest := max(0, inner-2-nameW-addrW-4-9)
	body = append(body, stHead.Render("  "+pad("NAME", nameW)+"  "+pad("ADDRESS", addrW)+"  "+pad("GROUPS", rest)+" "+fmt.Sprintf("%8s", "USED")))
	list := len(body)
	open := m.openHostNames()
	for i := m.top; i < m.top+n; i++ {
		if i >= len(m.shown) {
			body = append(body, "")
			continue
		}
		h := m.shown[i]
		row := pad(h.Name, nameW) + "  " + pad(app.Addr(&h.Host), addrW) + "  " + pad(strings.Join(h.Groups, ","), rest) + " " + usedCell(open[h.Name], h.LastUsed)
		mark := "  "
		if m.isMarked(h.Name) {
			mark = stMark.Render("● ")
		}
		switch {
		case i == m.cur && mark != "  ":
			body = append(body, stSel.Render(pad("● "+ansi.Strip(row), inner)))
		case i == m.cur:
			body = append(body, stSel.Render(pad("▸ "+ansi.Strip(row), inner)))
		default:
			body = append(body, mark+row)
		}
	}
	connects := m.searchConnects()
	if len(m.all) == 0 && m.filter.Value() == "" {
		body[list] = stDim.Render("  no hosts yet: press /, type user@host and enter, or ctrl+a")
	} else if len(m.shown) == 0 && !connects {
		body[list] = stDim.Render("  no match")
	} else if len(m.shown) == 0 {
		body[list] = stDim.Render("  no match: enter connects to \"" + strings.Fields(m.filter.Value())[0] + "\"")
	}
	if c := m.searchCompletion(); len(c.matches) > 0 {
		body[list] = stMark.Render("  "+strings.Join(c.matches, "  ")) + stDim.Render("  · tab complete")
	}
	if rules {
		body = append(body, rule)
	}
	body = append(body, m.detail(), m.statusLine())
	right := fmt.Sprintf("%d hosts", len(m.all))
	if len(m.all) == 1 {
		right = "1 host"
	}
	if len(m.shown) != len(m.all) {
		right = fmt.Sprintf("%d/%d hosts", len(m.shown), len(m.all))
	}
	hints := "enter connect · / search · space mark"
	if m.filter.Value() != "" {
		hints += " · esc clear"
	} else if m.lastSeenTab() > 0 {
		hints += " · esc last tab"
	}
	hints += " · ^q quit · f1 help · ^a add · ^e edit · ^t tenants"
	if len(m.shown) == 0 && m.filter.Value() != "" {
		hints = "/ search · esc clear · ^q quit"
	}
	if n := len(m.marked); n > 0 {
		right = fmt.Sprintf("%d marked · ", n) + right
		hints = fmt.Sprintf("enter open %d in panes · space mark · esc unmark", n)
	}
	if m.picking != nil {
		title += stDim.Render(" · ") + stTitle.Render("new pane in "+m.picking.t.name)
		if len(m.marked) == 0 {
			hints = "enter open in the pane · space mark several · ! local shell · esc back"
		}
	}
	if m.typing {
		if connects {
			hints = "enter connect · esc clear"
		} else {
			hints = "enter back to the list · ↑↓ move · esc clear"
		}
	}
	return frame(w, title, right, body, hints)
}

func (m *model) detail() string {
	h := m.selected()
	if h == nil {
		return ""
	}
	port := h.Port
	if port == 0 {
		port = 22
	}
	addr := h.Host.Host + fmt.Sprintf(":%d", port)
	if h.Host.User != "" {
		addr = h.Host.User + "@" + addr
	}
	auth := h.Auth
	if auth == "" {
		auth = "key"
	}
	if h.Identity != "" {
		auth += " " + h.Identity
	}
	sep := stDim.Render(" · ")
	s := stTitle.Render(h.Name) + sep + addr
	if h.Jump != "" {
		s += sep + stDim.Render("via ") + h.Jump
	}
	if h.Preset != "" {
		s += sep + stMark.Render("@"+h.Preset)
	}
	s += sep + stDim.Render("auth ") + auth
	if h.Note != "" {
		s += sep + stDim.Render(h.Note)
	}
	return s
}

func (m *model) statusLine() string {
	if m.pasting != nil {
		return stDim.Render("reading clipboard…")
	}
	if m.status == "" || (m.ov != nil && m.statusGen <= m.ovGen) || m.noteShown() {
		return ""
	}
	if m.isErr {
		return stErr.Render(m.status)
	}
	return stOK.Render(m.status)
}
