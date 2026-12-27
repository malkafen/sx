package tui

import (
	"strings"

	"github.com/malkafen/sx/internal/config"
)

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
	shortcut := "\n" + pfx.Key + "        "
	conflict := "prefix here. To restore the shortcut below, set\n" +
		"              prefix: ctrl+b in config.yaml and restart sx.\n              "
	if pfx.Key == "ctrl+q" {
		conflict = "prefix here\nctrl+c        "
	}
	hosts := strings.Replace(helpHosts, shortcut, shortcut+conflict, 1)
	parts := []string{hosts, hs}
	if session {
		parts[0], parts[1] = parts[1], parts[0]
	}
	end := helpEnd
	if pfx.Key == "ctrl+t" {
		end = strings.Replace(end, "(ctrl+t:", "(ctrl+t t:", 1)
	}
	return textLines(strings.Join(append(parts, end), "\n\n"))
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
