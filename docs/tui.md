# SSH terminal UI and keyboard shortcuts

## Host list

| Key | Action |
|---|---|
| ↑ ↓ / `j` `k` | move in the list |
| ← → / `h` `l`, PgUp PgDn | a page up / down |
| `g` / `G`, Home / End | first / last host |
| `/` | search: filter by name, address, groups, note while you type, the best match first and selected; a word starting with `'` matches exactly, as a substring (`'prod web`: `prod` as is and `web` fuzzily, both must match); Enter goes back to the list with the filter, Esc clears it. A typed `[user@]host[:port] [-p ..] [-i ..] [-J ..] [@preset] [-n name] [+group ..]` (or a line with no match and no `'` word) connects on Enter, `-n` saving a new address under that name; the search line is cleared when the connection starts and comes back if the login fails |
| Enter | connect to the selected host. An exact host name ranks first, but moving to another row selects that host instead |
| `!` | a local shell (`$SHELL`, else `/bin/sh`) in a new tab; while choosing the host of a split, in the new pane |
| Space | mark hosts; Enter then opens all marked hosts as panes of one tab. Renaming a host or gateway keeps marks if the connection stays the same. Deleting a host clears its mark. Refreshing the list drops marks for missing hosts and changed connections, including local edits and changes to jumps |
| ctrl+a / ctrl+e / ctrl+d | add (without connecting) / edit / delete a host |
| ctrl+y | open a copy of the selected host in the edit form. Save the form to add it |
| `yy` / `dd` / `p` | vim-style: yank the host / delete it (confirm with `y`) and yank it / paste a copy of the yanked host into the current tenant |
| ctrl+p | set or delete the host password |
| Tab, shift+Tab | next / previous tenant. In the search line, Tab completes `@preset` and `+group` after a target |
| ctrl+t | switch, create or delete tenants, edit [connection defaults and presets](configuration.md#connection-defaults-and-presets), change or lock the master password |
| ctrl+x | import `~/.ssh/config`, add the Include to `~/.ssh/config`, diagnostics |
| F1, `?` | all keys. During search, `?` enters text and F1 opens help |
| Esc | close a window, clear the filter or unmark hosts. Otherwise return to the last tab viewed in this tenant, or stay on the list if there is none |
| ctrl+q / ctrl+c | quit sx. If sessions are open, confirm with `y` |

The configured prefix takes priority over host list shortcuts. For example,
with `prefix: ctrl+a`, Ctrl+A starts a prefix command. To add a host without
connecting, set `prefix: ctrl+b` in `config.yaml` and restart sx. F1 identifies
a shortcut taken by the prefix. With Ctrl+Q as prefix, use Ctrl+C to quit.

When space permits, the row below the frame stays blank so that clearing a previous
session leaves the bottom border intact. In shorter windows the frame can use
the last row, including its rightmost cell. The host list and dialogs need 18 columns
and 7 rows, plus one row when the tab bar is visible. Below that size, sx shows
`Enlarge window` and ignores keys and clicks on the hidden controls. You can
still use a session in a smaller window.

The list has the focus: letters do not filter, they are commands; press `/` first to type or
paste into the search line. Pasting with ctrl+v selects the best match just like typing.
While sx shows `reading clipboard…`, wait for the text before submitting or pasting again.
Tab can move to another form field while the paste goes to the original field.
Leaving search, changing tenants or closing the window cancels a pending paste.

Command keys also work in the Russian layout: a Russian letter gives the command of the QWERTY
key it is on (`о` is `j`, prefix `т` is `n`, `ж` is `;`, `н` answers yes); keys that type an
ASCII character in both layouts keep it (`/` is shift+`\` in the PC ЙЦУКЕН layout). This covers the host
list, the keys after the prefix, menus, confirmations, help, scroll mode and an exited pane;
text (the search line, forms, sessions) is kept as typed. For Ctrl combinations,
sx honors the physical key reported by the terminal and uses the Russian layout
mapping when that key is missing from a CSI-u report.

`p` saves the yanked host at once. It keeps the full name, including trailing punctuation,
unless the name is taken. In that case sx picks a free name (for example, `web1-2`).
Switch tenants with Tab first to copy a host into another tenant. sx selects the pasted host
and clears the filter only if it hides that host. The stored password is not copied, and a
jump host must exist in the target tenant. Press the two keys of
`dd` or `yy` consecutively. Clicking a host or using the wheel in the list cancels the
first key. The prefix also cancels it even if you then press Esc.
`dd` then `p` puts a deleted host back
(without its history). The register lives until sx exits.

Menus (ctrl+t tenants and vault, ctrl+x tools, the tab menu, the password menu) move with
↑ ↓ / `j` `k`, `g` / `G` jump to the first / last item, Enter chooses, Esc or `q` closes;
a menu longer than the window scrolls with the chosen item. If the menu scrolls while
you hold the mouse button, releasing it leaves the menu open.
Text windows (help, import, doctor) scroll with `j` `k`, PgUp PgDn (`b` `f`), ctrl+u ctrl+d
and `g` `G`.

The USED column shows "open" for a host with a live session in any tab, otherwise how long
ago its last session ended. A background session ending refreshes USED without moving
the selection.

The bottom border shows what Enter will do as you type. With hosts marked,
Enter always returns to the list first, even if the search has no matches.
The next Enter opens the marked hosts and ignores unfinished search options.
Esc clears an active filter first. Press Esc again to clear marks, then once
more to leave the pane picker if it is open.

Only Enter in the search field submits a typed address or command. A failed
login restores the full line for editing, including options for a saved host.
In the list, Enter and double-click use saved rows only. A double-click opens
only the clicked host and keeps the marks for Enter. A list refresh, including
a tenant or filter change, cancels a host click in progress. Clicking the
preset or group completion hint leaves the selection and search unchanged.
If a filter has no matches after a deletion or tenant switch, press `/` to edit
it or Esc to clear it.
After adding, copying or editing a host in the form, sx selects the saved host
and clears the filter if it hides that row.

If a selected host or one of its jump hosts has changed since the list was
loaded, sx refreshes the list and asks you to select again. This check covers
every marked route before the first login. It also checks names and jumps in the
current tenant for typed addresses, one-time presets and SSH options. A conflict keeps the typed
line so you can review it. Queued logins keep the checked routes.
If sx cannot reread the inventory, including when a loaded `hosts.yaml`
disappears, it keeps the list, filter and marks so you can retry after
restoring the file. This also applies when another session ends and sx
refreshes the list. A tenant opened without a `hosts.yaml` still accepts
a typed address for the first login. A missing tenant directory or a
broken link to the inventory blocks that login.
Adding, copying or pasting a host also stops if the tenant or a previously loaded
inventory disappears. Restore it and retry with the same form or yanked host.
If an inventory error is too wide for the status line, sx shortens the path
to `hosts.yaml` to show the cause. Widen the window to see the full path.

Type `web1 @vpn` in the search line to use a preset once. After a space and `@`,
Tab completes the first matching preset. For a new address such as `10.0.1.15 @vpn +web`,
the saved host keeps the preset by name. To assign or clear it later, use ctrl+e.
The preset field appears once the tenant has presets. Blank fields show inherited values.

When adding or editing a host, you can type or paste more than 512 characters
in a field. The form keeps long notes and full group lists, including when it
adds spaces between group names. Saving a host keeps leading and trailing
spaces in an unchanged note. The form trims them when you edit the note.

Type `web1 +` to see groups used by hosts in the current tenant. Keep typing to narrow
the list and press Tab to complete the first match. Groups already in the line are
skipped. Both `+prod +w` and `+prod,w` complete the second group. You can also type
a new group name in full.

When a new address has no matches, ctrl+a fills the form from the search line.
It keeps the name, groups, preset and SSH options `-l`, `-p`, `-i` and `-J`.
Explicit login and port options override those in the address. Use a saved
jump host by name or address, or `-J none` for a direct route. Save an unknown
jump host first. If you repeat an option or use an unsupported option
such as `-vJ` or `-o`, sx keeps the search line open for correction.
The form never runs a trailing command.

Open connection defaults and presets with ctrl+t. Ctrl+d deletes a saved preset.
Press Esc to cancel a new preset without saving it. If someone changes the same
settings while the menu or form is open, sx refuses to save or delete them.
Reopen the menu to review the latest values. Edits to other presets are kept.
If the tenant or a previously loaded `hosts.yaml` disappears, sx refuses to
open connection settings or save changes. Restore the directory or file and
retry. If the tenant had no `hosts.yaml` to begin with, saving creates it.

Ctrl+e reads the latest values for the selected host. If the host changed
while you were editing, sx keeps your form open and refuses to overwrite
the other edit. Close the form and reopen it with ctrl+e to see the changes.
Ctrl+d and `dd` check the saved host, its inherited settings and its host-specific
policy rule when you confirm deletion. If any changed, sx refreshes the list and
cancels the deletion.

In the add/edit form, press `k` or Russian `л` to select key authentication and
`p` or Russian `з` to select password authentication. Space and ←/→ toggle the
choice. The auth field ignores pasted text.
Esc asks to discard changes if the form was touched. In a short
window the form scrolls to keep the focused field and any validation error visible.
Separate SSH options with semicolons. Enter each option only once, regardless of case.
Put double quotes around a value containing a
semicolon or leading or trailing spaces, as in `SetEnv="LABEL=red;blue"; Compression=yes`.
The form displays tabs as spaces and preserves literal tabs in unchanged notes
and SSH options. If you edit a value containing tabs and the result still has
spaces, sx asks you to edit `hosts.yaml` to avoid silently replacing tabs.
Use YAML to add a literal tab or replace one with a space. The identity field
rejects tabs in hosts, connection defaults and presets.
Search, form fields and prompts scroll horizontally as you resize the window.
When typing at the end of a line, a flag emoji at the left edge scrolls out as a whole.
In narrow windows the list drops the host count before shortening the title.

## Connecting

How connecting works:

- During login, sx consumes prefix commands, including a repeated prefix. Text typed or
  pasted after the pair reaches the session once login succeeds.
- On the "connecting to …" screen, Esc or Ctrl+C cancels the login. If the vault rejects
  a remembered master password, sx prompts again only while that login is active.
  Unreachable hosts fail after 15s by default. A `ConnectTimeout` in the host's options,
  in `~/.ssh/config` or `-o ConnectTimeout=…` wins.
  A session whose host drops off the network ends after about 30s
  with the [default keepalive interval](cli.md#connection-keepalives) of 10 seconds.
  Its pane offers `r reconnect · enter close`.
- Over a live ControlMaster of your ssh configuration ssh logs no login, so the session opens
  at its first output; one silent for 15s is stopped with
  `no answer over the ControlMaster connection`: the master holds a connection to a host that
  is gone. `ssh -O exit <host>` closes that master.
- ssh questions (unknown host key `yes / no / fingerprint`, password, one-time codes) appear
  as TUI windows, one at a time: a question of another session waits until the shown one
  is answered. The text above the input wraps to show long host key fingerprints.
  Use PgUp and PgDn to read a question that spans several pages without moving the input.
  A question that comes while another window is open (a form, the master
  password) waits until it closes. A question closes if its session ends. After a successful
  login the session opens in a new tab, and a new address
  is saved right away, together with a `-J` foreign jump address (a single `[user@]host[:port]`,
  not a multi-hop list) as its own host. If a saved gateway changes or an edit
  to defaults or a preset changes the login before saving, sx keeps the
  session open but skips saving the new address. An existing host that
  starts matching during login must use the same route. sx also skips saving
  when a single jump alias would have to be stored as a literal address,
  for example a qualified alias from another tenant. For a multi-hop list,
  sx warns and saves only the address unless it would inherit a gateway.
  In that case sx leaves the inventory unchanged. Before offering or storing
  a manually typed password, sx checks that the saved route matches the login.
  When ssh asks the same question again (a wrong
  password or code), the window says `the previous answer was refused, try again`.
- Saved key paths cannot contain spaces, quotes, backslashes, `#` or ASCII control
  characters. For a path with spaces, start the TUI from your shell with
  `sx user@192.0.2.11 -i "/tmp/key dir/id"`. After login the session stays open
  and the status line explains why sx saved neither the new address nor its jump host.
  With several `-i` options, ssh receives every path. sx saves only the last key
  and skips saving the host if any path is unsupported.
- A failed login keeps you in the TUI with the error in the status line, and nothing is saved.
  When several marked hosts are opened, the failures are reported once all are tried: one in
  the status line, more in a `not connected` window with a line per host.
  Login errors stay in the status line until the next message. Other messages such as
  `saved …` and slips of the prefix keys (`no key ^B q`, `no tab 3`) disappear after
  3.5 seconds.
  While tabs are open a message shows for 3.5 seconds at the right end of the tab bar in place
  of the load, in plain muted text; a lasting error then stays there before the load (in the
  host list errors stay in its status line).
- A password typed by hand can be stored in the vault after the session with one key (`y`).
  If another window is open, offers to save passwords wait until it closes and any pending
  ssh questions are answered. If you change the host address before confirming, sx skips
  saving the password.

## Load

Load: the right end of the tab bar shows the uptime (`↑ 42m`, `↑ 5h`, from a day on `↑ 3d`) and
the CPU, memory and disk (`/`) use of the focused pane's host, read every 5 s, only for that
pane; the host list shows the uptime of this machine. A local shell reads `/proc` (on macOS the
system's own counters); an ssh session runs one
short command (`/proc/uptime`, `/proc/stat`, `/proc/meminfo`, `df -Pk /`) over its own connection: sx makes
every ssh session a ControlMaster on a socket in its runtime directory (or uses the
`ControlPath` of your ssh configuration), so there is no second login. Remote hosts
without `/proc` (macOS, BSD) show the disk only. Values from 70 % are yellow, from 90 % red. Prefix `i` hides
and shows the load; `stats: false` in `config.yaml` turns it off (and the ControlMaster with
it). While detached, sx starts no new pane samples, including the second reading
needed for CPU usage. With load enabled, reattaching samples the focused pane
immediately. With load disabled, sx still reads the focused pane's uptime once,
then every 5 minutes. It reads `⌨ cpu 12% mem 43% disk 71% ↑ 3d`; on a narrow terminal the load gives way. The
`⌨` is the prefix: grey, lit while the prefix is armed (the next key is a command).

When a program prints binary data, sx shows control characters in cells as
`�`. Combining marks and joined emoji stay together on screen and in copied
text even when they arrive in separate reads, provided the character keeps
the same width. With autowrap on, a wide character fills the final
two columns or moves to the next row if only one column remains. Copying
wrapped text skips that unused column.
On exit or detach, sx checks which job is in the
foreground before restoring terminal settings and autowrap. It skips cleanup
if the shell has already taken the terminal back. If both the screen and
standard error belong to another job, sx also skips the final redraw on quit.
Redirected diagnostics still go to their destination.

## Tabs and panes

Tabs: one sx runs many ssh sessions. The host list is the first tab, a small tab with its own
colour named after the current tenant; Enter on it opens every new session in its own tab. A tab bar appears at the top
while sessions are open, in calm tmux-like colours: dark text on copper for the tenant, on grey for
the current tab and the focused pane. Messages use pale yellow text and errors use red text.
When the tabs no longer fit, the bar follows the active tab. An ellipsis marks hidden tabs
or a shortened label. Each session
tab shows `Z` while zoomed and `✓` / `✗`
once every session of the tab has exited (success / failure). Tabs belong to the tenant they
were opened in: switching to another tenant (Tab in the host list, `ctrl+t`, prefix `t`) shows
only that tenant's tabs and numbers them on their own (`1`..`n` per tenant), while the tabs of
the other tenants keep running unseen; the tenant menu shows how many tabs each tenant has
(`lab (2 tabs)`), prefix `w` shows the tabs of all tenants as a tree to switch to any of them (both list the
tenants in alphabetical order, the current one marked `●`),
and a tenant with open tabs or panes cannot be deleted. If the tenant directory disappears
or is replaced while the delete prompt is open, sx cancels the deletion.
Review the current tenant before trying again. In a session all keys go to ssh
except the prefix (`ctrl+b` as in tmux; `prefix:` in `config.yaml` changes it; inside tmux
`ctrl+b b`, see [sx inside tmux](tmux.md#sx-inside-tmux)) followed by:

| Key | Action |
|---|---|
| `m` / `0` | show the host list in the tab named after the current tenant (sessions stay open) |
| `1`..`9` | tab N of the current tenant; numbers stay when other tabs close (`renumber_tabs: true` closes the gaps) |
| `c` | a new tab with a local shell |
| `d` | detach: sx and its sessions keep running; `sx` attaches again |
| `n` / `p` (→ / ←) | next / previous tab |
| `;` / Tab | last used tab, also of another tenant (again: back) |
| `,` | rename the tab |
| `%` / `"` | split: a new pane to the right / below; the host is chosen in the list (Space marks several). The split is cancelled if you switch to a session tab or the destination tab closes |
| ← ↓ ↑ → / `h` `j` `k` `l` | focus the pane in that direction, as in vim (with one pane ← → / `h` `l` switch tabs) |
| `ctrl` + ← ↓ ↑ → | resize the pane: move its border a cell that way, as in tmux |
| `alt` + ← ↓ ↑ → / `H` `J` `K` `L` | resize the pane by 5 cells |
| `o` | the next pane |
| `z` | zoom the pane to the whole tab and back |
| `x` | close the pane and its local or SSH session (confirm with `y`) |
| `&` | close the tab with all its local and SSH sessions |
| `s` / `a` | multi-input: mark the pane / all panes of the tab (again: unmark) |
| `g` | guest: show a pane of another tab, of any tenant, here on the right too (see [Guest panes](#guest-panes)) |
| `G` | the same guest list to pin the chosen pane in every session tab, also in new ones; choosing a pinned pane again unpins it |
| `A` | agent access: share the pane or tab read-only with an AI agent, link, pause, stop (see [Unison](#unison-you-type-the-agent-watches)) |
| F12 | passthrough for the focused pane; plain F12 turns it off |
| `[` / PgUp | scroll mode: the history of the pane (PgUp also goes a page up) |
| `w` | tabs of all tenants as a tree: choosing a tab of another tenant switches to it, a tenant line shows its host list |
| `i` | the load of the focused pane's host in the tab bar: on / off |
| `t` | tenants (as `ctrl+t` in the list): choosing or creating one shows its host list |
| `ctrl+s` | save the tabs and panes now (see [Restoring tabs after a restart](restore.md)) |
| the prefix again, `b` | send the prefix key itself to ssh, e.g. to a tmux with the same prefix run there (as tmux's `send-prefix`) |
| `?` | all keys |

Panes are parted by thin borders as in tmux; the border around the focused pane is green. Marked
hosts log in one after another, so ssh questions never overlap.

Resizing works as tmux's `resize-pane`: a resize key moves the nearest border of the focused
pane that lies that way, and more resize keys within 0.5 s need no prefix (`ctrl+b`, then
`ctrl+→` three times moves it three cells). A resize leaves the zoom. Or drag a border with the
left mouse button. Every pane keeps at least one cell; the sizes are saved with the layout. On
macOS `ctrl` + arrows switch Spaces by default: use `alt` + arrows or `H` `J` `K` `L` there.
Shrinking an idle shell clips its output. Enlarge it again to see the full lines and rows.
If output resumes in a shorter pane, rows above the visible area move into scrollback.
Focus changes reach remote programs that request them, such as tmux with `set -g focus-events on`.
When sx runs inside tmux, enable `focus-events` in that tmux too.

Multi-input: keys typed in a marked (`≡`) pane go to every marked pane of the tab, e.g. the same
command on several servers. An unmarked pane still gets only its own input. The tab shows
`≡` while it has marked panes. The `≡` beside the keyboard icon means the focused pane is
marked in this tab. It stays visible when zoomed because hidden marked panes still receive input.
On narrow terminals, sx shortens guest labels and status messages to keep this indicator visible.
During Unison reads, the tab bar reserves space for the focused mark and shortens
the sharing status if needed. On the narrowest displays, sx keeps `≡` for
broadcasting and adds `◉` for sharing when a second column is available.

### Guest panes

A pane can be shown in several tabs at once, e.g. an AI agent of tenant `global` next to the
servers of `app1` and `app3`: copy its instructions and paste them without switching tabs.
Prefix `g` lists the panes of the other tabs of all tenants as a tree in tenant and tab
order, the cursor at the focused guest, else at the pane shown last as a guest; Enter
shows the chosen one on the right of the tab (40 % of its width, the next guests below it).
The last item opens a local shell in a new tab and shows it here, e.g. to start a
new agent. Prefix `G` opens the same list to pin the chosen pane in every session tab, also
in tabs opened later (`⧉ pinned · from global 1 agent` on a guest, `⧉ pinned in every tab` on
its home tab); choosing a pinned pane again unpins it and takes it out of every other tab.
The list marks pinned panes with `⚑`. The pane stays in its own tab and keeps working there; it is the same session, so it
takes the size of the tab on screen: a program redraws after a resize, and sx keeps the last
picture until it has (at most 0.2 s, also across quick switches), so a switch does not blink.
Tabs with an unpinned guest are marked `⧉` (a pane pinned in every tab does not mark every
tab), and the tab bar shows where else the focused pane is (`⧉ from global 1 agent`,
`⧉ also in 2 tabs`). `x` on a guest
hides it from this tab only, as does Enter on a `✓` item in the `g` list; a pinned guest is
not hidden that way, unpin it by choosing it in the `G` list. Closing the pane in its own tab
removes it everywhere.
Multi-input, `&`, agent access to a tab and the saved layout
(see [Restore](restore.md)) take a tab's own panes only: a restart brings the panes back in
their own tabs, without guests or pins. With a guest focused, prefix `a` marks the
tab's own panes and reports `not this one`. Only the guest receives your input.

Passthrough: prefix F12 sends all keys, including the prefix, to the focused pane, useful for
tmux on the remote host. Plain F12 returns to sx keys. The setting follows the pane when you
focus another pane with the mouse; multi-input still applies. The tab shows `⇣` when its focused
pane has passthrough, and the bar shows `keys → web1 · F12 back`. It is ignored while a pane has
exited, and resumes if that pane reconnects. Enabling it leaves scroll mode; the mouse still
scrolls and selects as usual, but keys go to ssh even if the mouse enters scroll mode again.

The terminal recognizes Linux console F1–F5 and urxvt modified arrows and
Home/End. The xterm reports `CSI 3;2~` and `CSI 2;3~` send Shift+Delete and
Alt+Insert respectively. Keypad divide sends `/`. F13–F63 are not forwarded
to panes.

## Scrollback, mouse and clipboard

A bracketed paste goes to the focused input or pane. Pasting a shortcut does
not trigger that shortcut in sx. In a pane, escape sequences within pasted
text reach the remote application unchanged. Both seven-bit and eight-bit paste
markers are recognized immediately after an Alt key such as Alt+]. The pane also
receives up to 16 MiB of ordinary text typed between Alt+] and the paste.
The same bytes can begin a terminal reply. sx recognizes completed OSC
title and icon reports and treats a numeric OSC command followed by a
semicolon as a reply. A CRLF pair between Base64 lines in an OSC 52
clipboard reply stays out of the pane. If CR and LF span two reads, LF
must arrive less than 50 ms after CR. A lone CR can still mean Enter.
When the decoder cannot tell a control byte in a fragmented reply from
a key, sx allows 50 ms for a terminator. If the ambiguous tail exceeds
4096 bytes, sx skips it to keep large replies out of the pane. In the
legacy protocol, a sufficiently late reply can still look like typing.

Terminal hyperlinks keep the cursor aligned when a URL contains non-ASCII
characters. The displayed link may use percent escapes for these characters.

Scrollback: every pane keeps the last 1000 lines that scrolled off its screen (not those of
full-screen programs such as vim or less). In scroll mode, unless passthrough is on, no key goes to ssh: ↑ ↓ / `k` `j` move
a line, PgUp PgDn / `b` `f` / Space a page, `ctrl+u` `ctrl+d` half a page, `g` / Home the top,
`G` / End the bottom; `q`, Esc, Enter or `ctrl+c` return to the live screen. When keys arrive
together, `kkk` moves up three lines and `qecho` sends only `echo` to a live session.
New output does not move the view. The tab bar shows the focused pane's position
(`scroll 120/843`). Prefix commands still work. Scroll mode stays with its pane.

sx takes the mouse in every terminal, inside tmux or not. A click on a tab in the tab bar shows it, a click on a pane
focuses it, a drag on a border between panes resizes them, a click on a host selects it and a double click
on the same host without a list refresh connects (or opens it in the new
pane), and a click on a menu item (tenants, tools, tabs) chooses it. Opening or closing a dialog
cancels a click in progress. When the remote program
requests mouse reporting (for example tmux with `mouse on`, vim or htop), sx forwards mouse
events to it. Hold Alt while dragging or using the wheel to select text or scroll in sx instead;
sx's scroll mode also keeps the mouse for sx. Otherwise the wheel scrolls: the pane
under the pointer enters scroll mode and leaves it at the bottom, a full-screen program (vim,
less) gets ↑ ↓ instead, and the host list and help windows scroll. sx selects text in a pane
itself: drag with the left button; dragging past the top or bottom edge of the pane scrolls its
history, so lines that scrolled off can be selected too. Copying joins wrapped rows,
including spaces at the wrap, and keeps explicit line breaks even at the right edge.
Wrapped rows stay joined when a program scrolls the alternate screen, moves whole lines
or edits the start of a row. Replacing or erasing the character at the wrap breaks the join.
The release copies the selection to the
clipboard (through tmux's buffer, which tmux 3.2+ passes on to the terminal, or OSC 52 outside
tmux, and `pbcopy` / `wl-copy` / `xclip` / `xsel` when present) and drops the highlight. A
double click selects and copies a word, a triple click
a line. Only clicks in the same tab and pane count together.
If another job takes control of the terminal, sx skips OSC 52 for pending copies.
The other clipboard methods remain available.
The terminal's own selection is still there with its modifier: Shift-drag in tmux, xterm,
GNOME Terminal, Konsole and most Linux terminals, Option-drag in iTerm2, Fn-drag in Terminal.app
(or turn View › Allow Mouse Reporting off and on with Cmd-R).

Remote programs can also copy to the local clipboard with OSC 52, including vim/neovim yanks.
For remote tmux, set `set -g set-clipboard on`. sx ignores clipboard read requests and copies
larger than 1 MiB; set `osc52: false` in `config.yaml` to disable remote clipboard writes.

## Closing, reconnecting and detach

A local shell closes its pane on exit, including exit code 255.
When the remote shell exits its pane closes, and the last pane closes the tab. When the shown
tab closes, its neighbour is shown, the tab on its right (the last tab: the one on its left);
with `close_to_last: true` the tab of the tenant shown last before it (if none was shown yet, e.g. after a restore,
its neighbour). The host
list comes only when the tenant has no tabs left. A remote command (`-- cmd`) or a failure keeps
the pane with its output until Enter. The exit status has its own row. Use scroll mode to
read earlier output or to see the output in a one-row pane. A dropped connection (ssh exits
with 255 after login) also keeps the pane. The reconnect row at the bottom of the pane
always has a dark red background. A timeout shows
`web1: connection timed out · r reconnect · enter close` for 3.5 seconds, then
only `web1 · r reconnect · enter close` remains. Press `r` to reconnect in the same
pane with the same options. If the server refuses the connection, the same row shows
`web1: server refused the connection` alongside the keys for another 3.5 seconds.
These errors stay out of the tab bar and host list.

With detach enabled, sx runs in the background. Its private socket normally lives at
`$XDG_RUNTIME_DIR/sx/server.sock`. If the socket path is too long, sx uses a private
directory under `/tmp`, with a separate socket for each runtime directory.

Prefix `d` and closing the terminal both detach. Sessions, tabs and the unlocked vault stay. `sx`
attaches again from any terminal (another attached terminal is detached then). A terminal
that takes no output for 10 seconds (its connection hung) is detached too, so the sessions go
on and another terminal can attach. `sx web1`,
`sx -t lab` or `sx -f prod` with sx already running opens that in the running sx.
Sending SIGHUP, SIGTERM or SIGINT to an attached client restores the terminal
and leaves the server running. In raw mode, pressing Ctrl+C sends a key.
If two terminals start sx together, they share one server. Each explicit
filter, tenant or target is sent once. If the first client stalls during
startup, the other waits up to five seconds before reporting a timeout.
When you reattach with `-f` or sx uses an unknown host name as a filter, sx focuses
the list, selects the first match and scrolls to the top. Enter in the list never
submits the filter as an address. Press `/` to edit it.
Reattaching with just `sx` keeps the current selection and any search in progress.
Switching terminals cancels an unfinished bracketed paste and mouse drag.
An attached client preserves Alt+[ before a split eight-bit paste marker.
After Alt+], Alt+Shift+P, Alt+Shift+X, Alt+^ or Alt+_, sx keeps the typed
text and the following paste even if the terminal decoder times out between
them. This applies to both seven-bit and eight-bit paste markers.
Some terminals send the same first byte for Escape, Alt combinations and pasted
text. On those terminals, sx waits up to 250 ms after Escape or Alt+[ for a
paste marker. Ordinary typing after 20 ms counts as a separate key. A complete
Escape key report needs no wait. When Ctrl+C or Escape cancels a login,
sx ignores an immediately following Enter within 20 ms so it cannot open
another connection. With legacy input, an unfinished seven-bit SOS or PM
string can look like Alt+Shift+X or Alt+^ and ordinary text. sx keeps the
typed text before the next key or paste. Longer partial markers and partial UTF-8
sequences have a one-second deadline. When detach is enabled, sx discards a
paste over 16 MiB including its closing marker and shows a warning.
During login, sx queues up to 256 events and 16 MiB. If the queue overflows
or the pane cannot take the whole batch at login, sx skips the batch and
shows a warning so Enter cannot submit a partial command. The same applies
when a paste is interrupted or login completes mid-paste. The TUI clears
pending login input as soon as it processes a disconnect or client switch.
Input already sent to the pane stays there, including a partially typed line.

If a pane cannot take a key or a whole paste, sx warns you and pauses input to
that pane. The same applies to the original live panes if a paste is too large
or its destination changes before it ends. This prevents Enter from submitting
a truncated line. Once the pane can read again, press Ctrl+C to interrupt
the line and resume input, then retype the command. Other synchronized
panes continue to receive keys, including Ctrl+C. If Ctrl+C is your prefix,
press it twice to send the interrupt to the pane.

If you quit, detach, or lose the server right after startup, sx may wait briefly
for terminal replies. On detach or loss of the server it waits up to half a second
for synchronized output and device attributes replies. Once the main screen
returns, you can type the next shell command.

Quitting sx (ctrl+q on the host list) ends the server and all live sessions. Panes showing the output
of completed commands receive no further signals. sx started inside a local shell of sx
runs on its own, without the server. `detach: false` in `config.yaml` turns this off: then
closing the terminal (SIGHUP) closes the sessions without asking and restores the terminal; a
login still in progress is cancelled too, so its ssh does not outlive sx.

Sessions get `TERM=xterm-256color` whatever the outer terminal is (sx draws them itself), so
remote hosts without terminfo for e.g. `xterm-ghostty` still get colours and a terminal that `tput`, `less` and `vim` know.
A pane answers the ANSI operating status query (`CSI 5 n`) with `CSI 0 n`.
The cursor in a session and in the search line is the terminal's own, as in tmux: it keeps
the shape and blinking set in the terminal (e.g. a blinking bar), and a program in the session
may change its shape (`vim` in insert mode); the shape is reset when sx exits or detaches.

## Unison: you type, the agent watches

In Unison you and an AI agent work on the same session: you type the commands, the agent reads
what the screen shows, explains the output and suggests the next step. Every command is in
plain sight before it runs, which suits servers where a mistake is costly. Prefix `A` opens
the agent access menu:

- **share pane web1 with an agent** or **share tab 2 … with an agent, all its panes** (a pane
  split into that tab later joins). If the panes change while you choose what to share,
  the menu closes. Press prefix `A` again to choose from the current panes.
  The link dialog shows the command to give the agent. Enter, `c` or `y`
  copies the instructions and closes the dialog. Once a newer copy finishes,
  a delayed success or error message from this dialog cannot replace its status.

  ```
  Read-only view of my terminal in sx (lab: pane web1 in tab 2 web1): I type, you watch. Start with:
  curl -s http://127.0.0.1:41523/<token>/
  ```

- While anything is shared the tab bar shows a red `◉ AI` block on every tab and on the host
  list (`◉ AI reading` for 2 s after each request of the agent, `◉ AI paused`), the shared
  tab's label is red with `◉`, the borders of shared panes are red also where they appear as
  guests, and the tab menu marks it.
- For every share: the link again, **pause** / **resume** and **stop**. In the
  link dialog, `p` pauses an active share and resumes a paused one. The
  footer shows the next action. Paused, the agent gets
  423, also for a read already in progress. After resume, fresh output on a clean row is
  readable immediately. Rows written or changed during the pause read
  `[hidden: sharing was paused]`, including in scrollback. A partial line can stay masked
  after resume, and terminal operations that move rows can mask additional rows.
  Stop, closing the pane or tab, or quitting sx ends the share and its link (404). A
  reconnected pane stays shared. When a share ends, its link window closes and mouse control
  returns to sx. Shares do not come back after a restart. Detaching does not
  pause or stop them.

Access is read-only. The agent sends GET requests to the share URL for help
and a list of panes. Pane IDs stay the same when other panes close. With
multiple panes, the help examples use the first ID in the current list.

| Path | Answer |
|---|---|
| `…/<token>/` | help for the agent, the shared panes, the pause and the status codes |
| `panes` | `{shared, panes: [{pane, host, tab, state, cols, rows, seq}]}` |
| `screen?pane=N` | the live viewport after an idle resize or exit, excluding the exit status row (at least one output row): `lines`, `cursor`, `alt` (a full-screen program), `seq` |
| `lines?pane=N&n=200` | the last n lines of history (1000 kept per pane) and screen |
| `lines?pane=N&from=L` | lines from number L; `next` for the next call (lines before it are final, the rest is the live screen), `skipped` (left the history unread), `reset` (the pane started again) |
| `wait?pane=N&seq=S` | waits for the screen to change from `seq` S and stay quiet for `quiet` seconds (default 0.5), with a total `timeout` of 30 seconds by default. Returns `{seq, changed, state}` |

`wait` accepts finite, nonnegative seconds, including fractions. It caps
`timeout` at 120 seconds and `quiet` at 10 seconds. Invalid values return HTTP 400.

`pane=` may be left out while one pane is shared; `format=text` gives `screen` and `lines` as
plain text. A request with an `Origin` header (a web page) is refused. An unknown token while
sx runs is 404—other shares may still be live; when the last share ends sx closes the server,
so the agent then sees a refused connection.

The token is 128 random bits, one per share, never written to disk. By default sx listens on
`127.0.0.1` on a free port, so only this machine reaches it; an agent on another machine gets
it through a forwarded port (`ssh -R 41523:127.0.0.1:41523 agent-host`, the window shows the
command) or `share_listen` in `config.yaml`: `share_listen: 0.0.0.0:7777` (or an address of
one interface) makes it reachable from other machines over HTTPS with a key made when sx
starts listening; the command handed over pins it (`curl -sk --pinnedpubkey sha256//…`), so
nobody on the way reads the screen. Anyone with the link can read the shared panes until the
share ends: give it to the agent only. The agent sees whatever the screen shows, secrets
included: pause before showing one.
