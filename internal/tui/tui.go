// Package tui is the sx user interface: host list with fuzzy filter, forms,
// tenant and vault management. Each ssh session runs in a pane with a
// virtual terminal; the host list is the first tab, sx.
package tui

import (
	"context"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"weak"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/resurrect"
	"github.com/malkafen/sx/internal/server"
	"github.com/malkafen/sx/internal/share"
	"github.com/malkafen/sx/internal/sshconfig"
)

var (
	stBorder, stBorderOn, stBorderShare = borderStyles(profile)

	stTitle = lipgloss.NewStyle().Bold(uiBold).Foreground(uiColor(187, 11))
	stSel   = lipgloss.NewStyle().Bold(uiBold).Foreground(uiColor(255, 15)).Background(uiColor(238, 8))
	stDim   = lipgloss.NewStyle().Foreground(uiColor(245, 8))
	stErr   = lipgloss.NewStyle().Foreground(uiColor(174, 9))
	stHead  = lipgloss.NewStyle().Bold(uiBold).Foreground(uiColor(243, 8))
	stMark  = lipgloss.NewStyle().Bold(uiBold).Foreground(uiColor(144, 3))
	stOK    = lipgloss.NewStyle().Foreground(uiColor(108, 10))
	stKey   = lipgloss.NewStyle().Foreground(uiColor(187, 11))
	stBar   = lipgloss.NewStyle().Foreground(uiColor(252, 7)).Background(uiColor(236, 0))
	stTabOn = stBlock(cBarGrey)
	stTabSx = stBlock(cBarCopper)
)

// Bar blocks: dark bold text as in a tmux status line. Each colour names its
// 256- and 16-colour fallback, since the nearest 256-colour match of a copper
// is a dull red.
var (
	profile    = terminalProfile()
	complete   = lipgloss.Complete(profile)
	cBarText   = complete(lipgloss.Color("0"), lipgloss.Color("233"), lipgloss.Color("#111111"))
	cBarGrey   = complete(lipgloss.Color("7"), lipgloss.Color("102"), lipgloss.Color("#888888"))
	cBarCopper = complete(lipgloss.Color("3"), lipgloss.Color("173"), lipgloss.Color("#b07040"))
)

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

type model struct {
	probes   context.Context
	presets  []string
	groups   []string
	tenant   string
	tenants  []string
	listCfg  *config.HostsFile
	all      []app.HostView
	shown    []app.HostView
	nameMax  int
	addrMax  int
	cur      int
	top      int
	filter   textinput.Model
	pasting  *inputPaste
	bracket  *pasteDestination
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
	frame    tea.View    // the last frame drawn
	hold     *hold       // keeps frame on screen while resized panes redraw
	holdTick bool        // a holdTickMsg is on its way
	blurred  bool        // the outer terminal is unfocused
	away     bool        // detached: no terminal shows sx
	prefix   bool        // the prefix key was pressed: next key is a tab command
	pfx      config.Prefix
	via      string        // key after tmux's prefix that passes sx's on, see tmuxVia
	control  io.ReadWriter // see Options.Control
	ownerID  uint64        // zero for untagged control lines
	batch    *batch        // hosts still to open into panes
	picking  *batch        // choosing the host of a new pane in the list
	marked   []string      // hosts marked with space, opened together
	pending  string        // first key of dd or yy in the list
	yanked   *config.Host  // host copied by yy or dd, pasted by p
	retype   string        // address typed in the search line, put back if its login fails
	down     *point        // where the left button went down, until a drag or release
	uiPress  bool          // a local press owns motion and release even after its click is canceled
	clickAt  time.Time     // last click on a host, for a double click
	clickRow int           // the host of that click
	drag     *pane         // the pane whose text the held left button selects
	dragAt   point         // where the pointer of the drag is
	ticking  bool          // the drag scrolls its pane on ticks
	tickGen  int           // the ticks of the current scrolling, older ones stop
	clicks   int           // quick presses on the same pane cell: 2 word, 3 line
	pressTab weak.Pointer[tab]
	pressScr weak.Pointer[screen]
	pressPt  point     // the cell of the last of them
	pressAt  time.Time // and its time
	// statusGen counts setStatus calls; statusTimed is the one whose expiry
	// is scheduled
	statusGen, statusTimed int
	currentWarning         string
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

	loginCancelUntil time.Time
}

func (m *model) Init() tea.Cmd {
	if m.ov == nil && (m.start.Target != "" || m.redo != nil) {
		return tea.Batch(graphemeWidth, func() tea.Msg { return startMsg{} }, tmuxCheck(m.prefixKey()), readUptime, m.statsStart(), m.saveTick())
	}
	return tea.Batch(graphemeWidth, textinput.Blink, tmuxCheck(m.prefixKey()), readUptime, m.statsStart(), m.saveTick())
}

// detach asks the server to let the terminal go; sx keeps running.
func (m *model) detach() tea.Cmd {
	if m.control == nil {
		m.setStatus("no detach: detach: false in config.yaml", true)
		return nil
	}
	line := server.CtlDetach
	if m.ownerID != 0 {
		line += " " + strconv.FormatUint(m.ownerID, 10)
	}
	if _, err := io.WriteString(m.control, line+"\n"); err != nil {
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
// A shown tab of another tenant gives way to the host list. It reports a load error
// before a failure to remember the selection.
func (m *model) enterTenant(t string) error {
	m.selectTenant(t)
	saveErr := app.UseTenant(t)
	return m.reportCurrent(saveErr, m.reload(""))
}

func (m *model) selectTenant(t string) {
	if m.currentWarning != "" && strings.HasPrefix(m.status, m.currentWarning) {
		m.setStatus("", false)
	}
	m.currentWarning = ""
	if t != m.tenant {
		m.listCfg = nil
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
	m.cur, m.top = 0, 0
}

// reload reads the hosts of the active tenant. A read error is the status
// and is returned.
func (m *model) reload(name string) error {
	return m.reloadHosts(name, hostRename{})
}

func (m *model) reloadHosts(name string, rename hostRename) error {
	m.tenants = app.Tenants()
	cfg, err := app.LoadHostList(m.tenant, m.listCfg)
	if err != nil {
		if !os.IsNotExist(err) {
			_ = sshconfig.Sync()
		}
		m.setStatus(err.Error(), true)
		if m.listCfg != nil {
			return err
		}
	}
	m.setHostList(name, rename, cfg)
	return err
}

func (m *model) setHostList(name string, rename hostRename, cfg *config.HostsFile) {
	m.listCfg = cfg
	m.presets = nil
	var hs []app.HostView
	if cfg != nil {
		m.presets = slices.Sorted(maps.Keys(cfg.Presets))
		hs = app.HostViews(m.tenant, cfg)
	}
	groups := make(map[string]bool)
	for _, h := range hs {
		for _, g := range h.Groups {
			groups[g] = true
		}
	}
	m.groups = slices.Sorted(maps.Keys(groups))
	m.refreshMarks(hs, rename)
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
	m.clickAt = time.Time{}
	if m.ov == nil && m.tab() == nil {
		m.down = nil
	}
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
