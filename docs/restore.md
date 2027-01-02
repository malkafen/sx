# Restoring SSH tabs and panes after a restart

sx saves its tabs and panes, like tmux-resurrect with tmux-continuum, and brings them back
the next time it starts, also after a reboot. What is saved: every tab with its tenant, number,
name and zoom, the splits of its panes with their sizes, the focused pane and the shown tab,
and for each pane how to connect again: tenant, host or address, ssh options, a local shell,
the multi-input and passthrough marks. Passwords are never saved, screen contents only
with `restore_text: true` (below).

- When: 2 seconds after the tabs or panes change, every 30 minutes, on prefix `ctrl+s`
  (`layout saved`, or `layout unchanged`), and when sx stops (quit, the terminal closing with
  `detach: false`, SIGHUP, SIGTERM, SIGINT). Closing every tab and then quitting saves an empty layout.
  Quitting releases all pane screens, including those still waiting to reconnect.
  Detaching keeps the screens and scrollback in memory.
- Where: `~/.local/state/sx/resurrect/`, encrypted to the key `~/.config/sx/session.key`
  (created on the first save, 0600; without it nothing is restored). Old snapshots are
  deleted after 30 days or beyond 10 MB in all. The last saved or recovered
  layout is always kept, or the newest file before the first save or restore.
  If sx has to skip a damaged snapshot, the next save writes a fresh copy of the
  recovered layout before deleting old snapshots.
  Pruning protects the recovered layout even if a damaged file is dated in the future.
  After the clock moves backwards, new saves still sort after the previous layout.
  The time displayed in a pane is the actual save time.
  If the latest snapshot or key disappears, sx saves even an unchanged layout again.
- At start sx opens the saved tabs (`restored 2 tabs`) with every pane as
  `web1: not connected · r reconnect · enter close`, then logs into them one after another
  through the usual connecting window (`connecting to web2 (2/5)`; host key questions and
  the master password as usual): the panes of the shown tab first, then the other tabs of
  the current tenant by number, then those of the other tenants, each tab's panes left to
  right, top to bottom. The shown tab is shown again if sx starts in its tenant. Tabs of a
  tenant deleted since join the current tenant (its saved hosts there say `host not found`).
  A failed login leaves its pane that way and goes on with the next. Esc stops the remaining
  attempts, including at the host key or master password prompt.
  Local shells start again. At the end the status line says how it went:
  `restored 2 tabs · 3 of 3 panes connected`; it goes away after a few seconds, also when some
  panes did not connect.
- A saved host deleted or renamed since is not tried as an address: its pane says
  `web1: host not found · r reconnect · enter close`. This also applies to reconnecting
  a disconnected pane before restarting sx.
- A pane that ran a remote command (`sx web1 -- reboot`) is never run again by itself: `r`
  runs it on purpose.
- A target on the command line that starts sx (`sx web1`), and `sx` command lines given
  while the panes log in, open after the restored panes, one after another. If a window needs
  an answer, later requests wait until it closes. If a queued request switches to the
  host list, the usual 2-second save delay starts when the switch happens.
- Only one sx saves and restores: the one with the sessions (with detach, the background
  sx). A second sx, such as `sx` in a local shell of sx, does neither.

Saved text, off by default: with `restore_text: true` every save also keeps the last
`restore_lines` (100, at most 1000) lines of each pane, its scrollback and then its screen
(a full-screen program such as vim or a remote tmux as shown), with colours, encrypted in
the snapshot like the rest and never written anywhere else. It is what the screen showed,
so it can include secrets that were typed or shown there (a password echoed by mistake, a
token printed by a command): turn it on only if that is acceptable. A restored pane shows
its saved lines at once with a dim `── saved 2026-01-02 15:04 ──` line below; when it logs
in again they stay above the new prompt, in its scrollback. A pane that is not logged in again keeps its saved
lines for the next save as they were, so they survive further restarts. Periodic saves,
`ctrl+s` and the save when sx stops take the current text; a change of text alone does not
start the 2-second save. After `restore_text: false` new snapshots carry no text, saved
text is not shown, and the older snapshots with text go with the usual cleanup (30 days,
10 MB).

`config.yaml` keys: `restore: false` turns saving and restoring off (snapshots already
saved are kept), `restore_text: true` saves the panes' text, `restore_lines: 100` how many
lines per pane, `restore_interval: 30` the minutes between periodic saves (0: only on
changes, on `ctrl+s` and when sx stops; at most 10080), `restore_days: 30` and
`restore_max_mb: 10` how long and how much is kept.
