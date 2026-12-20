# sx - design

A terminal UI and command line for SSH on Linux and macOS: one Go binary `sx` over the
system OpenSSH. It keeps hosts grouped into tenants, passwords in an encrypted vault and the
connection history; every successful login is saved. A person works in the TUI: a host list
with fuzzy search, sessions in tabs and panes. An AI agent or a script uses the same hosts
from the command line (`sx -l`, `sx run`, `sx cp`) and can read a session the person shares.

User documentation is `README.md` and `docs/`; this file is the idea of sx and how it works.

## Idea

sx is an SSH tool that a person and an AI agent use together: the same hosts, the same way to
reach each of them, the same sessions. Administrators still work on servers over ssh, and
agents are good at reading output, finding causes and suggesting the next step. On some
servers a mistake is very expensive, and there it matters to see every command before it
runs; on others an agent can just do the job. sx covers both without changing tools.

Plain tools do not fit this: tmux has sessions but no hosts, `~/.ssh/config` has hosts but no
search, groups or passwords, and an agent stops at the first ssh prompt.

sx works in three modes, chosen per host:

1. **The person works.** A host list with fuzzy search over names, addresses, groups and
   notes; Enter opens a session in a tab or a pane. Every successful login is saved, so the
   list builds itself; passwords stay in the vault.
2. **Unison: the person types, the agent watches.** The person shares a pane or a tab; the
   agent reads the screen and the history through a read-only link, explains the output and
   suggests commands, and the person runs them. Every command is visible on the screen
   before and while it runs. Sharing is explicit, shown in the tab bar, can be paused before
   a secret appears and stopped at any time. The mode for servers where a mistake is costly.
3. **The agent acts.** `sx run`, `sx cp` and `sx -l --json` give it the same hosts without a
   terminal, with jump hosts, keys and vault passwords applied for it; it never sees a
   password and nothing waits for input.

The person decides which hosts and secrets the agent's environment can reach, and so which
mode each host is in.

### What sx is not

- Not a tmux replacement: tabs, panes and detach are there to work with hosts.
- Not an SSH implementation: the system OpenSSH does the connecting, so `~/.ssh/config`,
  agents, keys and `ProxyJump` behave as usual.
- Not a security boundary between a person and an agent of the same user account: an agent
  with `SX_MASTER` can reach every host with a stored password, and tenants only keep hosts
  apart. Real limits are a separate user, no keys, no `SX_MASTER`.
- Not a team secret store or a bastion: one user, one machine.

### State

The features are complete for this idea and frozen. Work goes into reliability, correctness,
documentation and polish of what exists; a new feature needs a reason in terms of the three
modes above.

## Unison (agent access)

The person opts in per pane or tab, sees it, and the agent only reads.

- Prefix `A`: menu to share the focused pane or its tab (all panes, later splits join), and
  per share the link window, pause / resume, stop. Explicit only: detaching, a lost terminal
  or time change nothing; no expiry. Shares are not saved for restore.
- Indicator: a red (`#d75f5f`, 167, 1) `◉ AI` block first at the right end of the tab bar
  (also in the host list title without tabs): `reading` for 2 s after a request, `paused`; the
  shared tab's label red with `◉`; border cells next to a shared pane red, over the green
  focus; `◉ AI` in the tab menu.
- `internal/share`: one HTTP server per sx while any share exists, on `share_listen`
  (`127.0.0.1:0` by default). Off loopback TLS 1.3 with an ECDSA key made when it starts
  listening; the curl command pins its SPKI hash. Route `GET /{token}/{op...}`, 128-bit token
  per share compared in constant time, unknown token 404, paused 423, `Origin` 403, no CORS,
  `no-store`; the http.Server logs to nowhere (the TUI owns the terminal). Ops: help, `panes`,
  `screen`, `lines` (`n` or `from`, numbered as the scrollback: `next` is the first screen
  row), `wait` (seq, then quiet).
- `share.Source` is the pane's screen: `Text(from)` plain text under the screen's lock,
  `Wait()` the change counter (global `seqGen`, so a reconnected pane's screen never repeats a
  number) and a channel closed at the next change. The TUI hands each share its panes
  (`syncShares`, after every Update) with ids stable for the share; a reconnect keeps the id.
- Pause: each shared source masks rows under the terminal lock. Absolute line numbers
  keep the mask with rows as they scroll into history. Alternate screen rows are tracked
  separately. When a terminal operation makes row contents uncertain, mask the affected
  output conservatively. Fresh output on a clean row is readable immediately after resume.
  The server closes when the last share ends, so a refused connection means
  sharing has ended; 404 only covers an unknown token while sx runs.

## Start

```
sx [-t tenant] [--preset name] [-f filter] [-n name] [-g groups] [target [ssh options] [-- command]]
sx -l [--json] [-t tenant] [filter]
sx run [--dry-run|--diff] [-t tenant] [--preset name] [--json|--ndjson] [-T time] [-M size] [-P n] (target [ssh options] | -g groups | --regex pattern | --hosts names) [--and groups] [--exclude groups] -- command
sx cp [-t tenant] [--preset name] [-r] [-p] source... target

  -t, --tenant <t>   tenant (default: the last used one, else global);
                     a missing tenant is created after a confirmation in the TUI;
                     an empty or blank value is a usage error
  -f, --filter <q>   initial filter text
  -n, --name <name>  name to save a new address under (default: the address)
  -g, --groups <g>   comma-separated groups: a new address is saved with them, a
                     saved host gets the missing ones; only after a successful login
  target             exact saved name or explicit address (IP, user@host, host:port or -n):
                     connect at once, then open the TUI on that host
  -- command         with a target: run once without the TUI (no tty needed), exit with
                     ssh's code; new addresses are not saved; exit 2 if sx fails first;
                     the vault's master password: asked on a tty, else from SX_MASTER
                     (removed from sx's environment at start, never passed on)
  ssh options        -l user, -p port, -i key, -J jump (jump = host of the same tenant),
                     -o Key=Value (whitelist), anything else is passed to ssh as is
  -l, --list         print the tenant's hosts matching the filter (the TUI's fuzzy match on
                     name, address, groups, note; by name) and exit, no tty needed
  --json             with -l: an array of {tenant, alias, address, name, host, port, user,
                     identity, jump, auth, groups, note, options, last_used}
  -v, --version | -h, --help

sx run: the first word "run" (a host named run: sx -t t run). One target: as `target --
command`; --json collects stdout/stderr and prints [{host, exit, stdout, stderr,
duration_ms, timed_out, truncated, error, error_kind, stage, ssh_hint}]; --ndjson prints each object on a line when its
host is done. Output is held in fixed-size blocks and encoded incrementally; --ndjson
releases a host's blocks after writing it. -T time (30, 90s, 5m): SIGTERM to ssh when it runs out,
SIGKILL and closed pipes 2 s later, exit 124 (`timeout(1)`), output so far kept. -M size (65536, 64k, 1m): the first bytes of stdout and of stderr of a
host, cut at a UTF-8 character, the rest dropped while the command runs on. -g groups: the hosts in any of the groups, sorted by name, -P at a
time (10), no stdin by default, ssh questions refused, one master password for all (tty or SX_MASTER).
Captured runs of one target pass redirected stdin to ssh and leave terminal input alone.
JSON failure results include error_kind and stage. Exit 255 is ambiguous, so it is always
ssh_or_remote_exit; an optional, untrusted ssh_hint names an OpenSSH diagnostic found in the
first 4 KiB of unfiltered stderr.
Run-wide preparation failures keep stdout empty and end stderr with a JSON error.
--summary discards both streams, --only-failed drops successes on completion,
and --tail retains the last N lines per stream after hashing for --diff.
--script - reads stdin once (1 byte to 8 MiB), then gives each sh -s an independent
reader over the shared bytes, with ssh -T so RequestTTY cannot add a pty. Preview skips the read.
--dry-run resolves the same destinations and jumps without generating ssh_config,
calling ssh or unlocking the vault. Only explicit route fields are serialized.
Missing names never connect automatically. The TUI offers suggestions. For commands,
--regex selects full saved names with a Go regexp and uses group semantics.
--hosts selects exact names. --and requires all named groups, --exclude skips any
listed group. Every group in -g, --and and --exclude must have a saved host in the
tenant, or nothing runs. Preview and execution use the same sorted, deduplicated selection.
--diff groups results by SHA-256 of each complete output stream, exit code, timeout,
truncation and sx error. It buffers the retained output until all hosts finish.
Group preparation reuses the tenant settings and SSH base arguments within one invocation.
Every selected host, including vault askpass setup, must prepare successfully before any
remote command starts; preparation errors retain the failing host in diagnostics. Failures
after launch remain per-host results.
Lines prefixed "name | ". Exit 0 if all exited 0, else 1 (2: nothing ran). Usage error
(64): --json as a word of the command (a quoted command passes it on), or a long sx run
option (-json, --tenant, ...) among the ssh options of a target.
For sx run and the target shorthand, a trailing -- or a blank command exits 64
before ssh can open a login shell and run stdin.

sx cp: scp -F <generated ssh_config> -- <operands>, host:path (host without "/") resolved
like a target but only to saved hosts (the alias carries user, port, key, jump); one remote
host per copy; vault passwords through askpass as for ssh; exit: scp's (2: sx failed).
```

Without a tty (pipe, cron) the TUI exits with code 64; `-l`, `run`, `cp` and `-- command`
work without one.

## TUI

### Input and rendering

See [Host list](docs/tui.md#host-list) for the keys, search syntax, forms and menus.

- Route input to the overlay before interpreting commands. A command may arrive
  in the same key event as the following text. Translate Russian layout only for
  the command, then dispatch the remaining runes as typed. The prefix arrives as
  a control byte. Keep the form, prompt, session and search text unchanged.
- Only active search can submit a typed address. The list and double-click use
  saved rows. Preserve a copy of the submitted line so a failed
  login can restore the exact input, including one-off options.
- Drawing and hit testing share the height below the tab bar and the menu scroll
  offset. Drop horizontal rules at seven or eight rows. Below 18 columns
  or seven available rows, suspend list and overlay input until resize. Session
  panes have independent geometry.
- Measure names and addresses once per result set. Invalidate both widths in
  `apply`, including on tenant reload. Clamp at draw time so resize avoids a scan.

See [Connecting](docs/tui.md#connecting). During login
ssh already has a pty. Normally `Authenticated to` triggers the handoff. Explicit
logging flags that disable `CanWatchAuth` open the pane immediately. For a reused
ControlMaster see [Auto-save](#auto-save). Askpass serializes questions even from
running sessions. Feed buffered output into the new terminal before forwarding
live output. Keys arriving at login completion belong to the new session except
for the prefix and its command. Shutdown must cancel a pending login and clean up
its child process, askpass socket and log.

### Detach

dtach-style, so the TUI itself does not change: `sx` (TUI mode, `detach` not false in
config.yaml, not inside sx) is a client of a server on `RuntimeDir()/server.sock` (dir 0700,
socket 0600). Without one it starts `sx <args>` again with `SX_ROLE=server` in its own session
(setsid, stdio /dev/null) and dials it for up to 5 s. The server runs `sx <args>` with
`SX_ROLE=tui` and `SX_INSIDE=1` on a pty it owns; the TUI child reads its control socket on
fd 3 (a socketpair). Both roles unset `SX_ROLE` at once; `SX_INSIDE` stays, so sx in a local
shell runs without the server instead of attaching to itself.
- Client <-> server frames: type byte, uint32 length, payload. Client: hello (rows, cols, then
  an open request as JSON when the command line named a tenant, filter or target), data, size.
  Server: data, exit (int32 code of the TUI, the server is gone), detached (reason).
- One client at a time: a new hello detaches the previous client. On attach the client turns
  the TUI's terminal modes on (alternate screen, hidden cursor, cell-motion mouse with SGR,
  bracketed paste) and the server sets the pty size and sends SIGWINCH even for the same size,
  so bubbletea repaints everything. Without a client the output is dropped (the repaint covers
  it), except before the first client: kept (up to 1 MiB) so that an early error and the exit
  code (the server waits 5 s for a first client) still reach it.
- Control lines: TUI -> server `detach` (prefix `d`); server -> TUI `open <json>` (tui.Options),
  shown like the start options unless a window is open; an attach whose `open` line exceeds
  `CtlLineMax` (1 MiB, what the TUI reads) is refused before it replaces the client. `attached`
  / `away` tell the TUI when the first client comes or the last one goes. While away the TUI stops Bubble Tea's renderer
  (`ReleaseTerminal`, its 60 fps ticker compares the frame even when nothing changed) and
  reads no load; `attached` restarts both (`RestoreTerminal` repaints). The TUI makes its pty
  raw before Bubble Tea starts, so the release leaves it raw.
- The client is detached by prefix `d`, another client, or its terminal closing (it just
  exits); it resets the modes and says why. The TUI exiting ends the server.
- The server writes to the client under its lock, each write with a 10 s deadline: a client
  whose terminal hangs is dropped instead of stopping the TUI's output and every attach.

### Restore

See [Restoring tabs and panes](docs/restore.md) for settings, reconnect order and
saved text. Keep the following constraints in `internal/resurrect` and the TUI.

- Storage: `~/.local/state/sx/resurrect/snap-<UTC 20060102T150405.000000000Z>.age` (0600, dir
  0700, atomic writes; sorting by name = by time). JSON, `version: 1`, encrypted with age to an
  X25519 identity in `~/.config/sx/session.key` (0600, created on the first save, never
  overwritten by a concurrent sx), kept apart so a copy of the state directory alone cannot be
  read. A key with group/other access is refused; without a key nothing is restored.
- A save skips the write when the newest snapshot has the same content (ignoring the time).
  Restore takes the newest snapshot that decrypts and is valid. If it skips a broken file,
  the next save writes a fresh snapshot even when the layout is unchanged. After every save,
  including one that wrote nothing, sx deletes snapshots older than `restore_days` and then
  the oldest beyond `restore_max_mb` in total. It always keeps the newest file.
- With restore enabled, take the non-blocking flock on `resurrect/lock` just
  before `tui.Run`. Only the interactive process (the `SX_ROLE=tui` child when
  detached) owns the store. Hold the lock for its lifetime and exclude the store
  from open requests. Any lock failure disables both restore and saving. Stay
  silent on `ErrLocked`, otherwise show `restore off: <err>`.
- Validate each setting independently, default invalid values and clamp high
  values. Zero disables the periodic timer only for `restore_interval`.
- The key's directory is fsynced after the key is linked in place, before a snapshot is
  encrypted to it. The cached key is re-checked on every use (permissions, same file); a `Store`
  is safe for concurrent use.
- Build the layout before the first login. A restored pane has an empty screen
  and an inert `app.Restored` session. It can be closed, saved and retried but
  must never count as live. Rebuild parent links, focus, sync and passthrough.
- Tab tenant: `Tab.Tenant` (`omitempty`; older snapshots: the tenant of the first pane,
  `Tab.TenantOf`); `Valid` checks the numbers per tenant; `Active` and `ActiveTenant` name the
  shown tab, restored as shown only when sx starts in its tenant (older snapshots without
  `ActiveTenant`: the tab with that number in the current tenant). Tabs of a tenant that no
  longer exists join the current tenant with the next free numbers; their addresses and local
  shells connect in the current tenant, their saved hosts keep the old tenant and stay
  `host not found`.
- Use a serial reconnect batch that keeps the shown tab. Skip remote commands
  and panes closed in the meantime. Never reinterpret a missing saved host as
  an address, even on manual retry. A failure or cancellation leaves placeholders
  in place. Keep one summary for the batch, with a transient error on partial failure.
- Queue startup and subsequent open requests in order. Start with the startup
  target in its own tenant. After each login or request that opens nothing,
  drain the queue until another batch, login or prompt needs control. New requests
  cannot overtake queued ones.
- `Update` checks the layout signature after running queued requests, which may switch tabs.
  Pane output alone skips this check because the signature excludes screen contents.
- Debounce layout changes with a generation counter. Order asynchronous writes
  by sequence number so a late command cannot overwrite a newer snapshot. Restart
  the periodic timer on save. Report a background error once until it changes.
  Save synchronously after the program stops and before closing sessions.
  `tui.Run` owns signal handling via `tea.WithoutSignalHandler` because a competing
  Bubble Tea handler can block shutdown. Ctrl+C in raw mode remains a key.
- Persist `Retry()` without groups, plus `HasCommand`, `NamedHost`, focus, sync
  and passthrough, including exited and restored panes.
- Text (`restore_text`, off by default): the saves (not the signature, so text alone never
  starts the 2 s save) put each pane's last `restore_lines` lines in `Pane.Text`, oldest
  first: history, then the screen rows (the alternate screen when shown) without trailing
  blank rows, trailing blank cells (any style) cut, each cell through `safeCell`,
  `uv.Line.Render`; no cursor mark, no selection; under the screen mutex. A restored pane keeps the saved lines
  and their time (`Pane.TextAt`, zero = the snapshot's `Saved`) and saves them again as
  they are (also after `restore_lines` was lowered) instead of its screen, so they do not
  degrade over restarts; it shows them once, at its first relayout after the window size is
  known (vt does not reflow, a tiny screen would lose rows) (lines joined with `\r\n`, SGR reset) with a dim marker
  `── saved <local 2006-01-02 15:04> ──`. A reconnect writes the same into the new screen,
  sized as the old pane, before `Attach`, so the session's output follows below and the
  text ends up in the scrollback. With `restore_text` off nothing is saved or shown; old
  snapshots with text go by the usual pruning. The text exists only in the encrypted
  snapshot, never in logs or the status line.

### Tabs and panes

See [Tabs and panes](docs/tui.md#tabs-and-panes) for commands and indicators,
[Guest panes](docs/tui.md#guest-panes) for sharing a pane across tabs and
[Closing and reconnecting](docs/tui.md#closing-reconnecting-and-detach) for exit behavior.

#### Ownership and focus

- The opening tenant owns the tab regardless of later splits. Keep all tabs in
  `m.tabs`, but scope numbers, navigation, renumbering and the bar to the current
  tenant. Allocate the lowest free positive number. The menu spans all tenants.
- Entering a tenant clears foreign active and last tabs. Explicit cross-tenant
  tab switches retain the previous tab in `m.last` so switching back works.
  Background exits cannot change the tenant. A failed login without a pane can.
  A tenant with a tab or a pane in another tenant's tab cannot be deleted.
- Closing the last-switch target resets it to the list. On closing the visible
  tab, prefer the right neighbour unless `close_to_last` selects a surviving tab
  from `m.seen` in this tenant. Fall back to the neighbour, then the list. Keep
  the preceding seen tab as the new last-switch target.
- A guest is another leaf pointing at the same pane. `p.t` stays its home.
  Tiling preserves a right column for guests, initially 40% wide. Split later
  guests below the last. Apply pinned guests to new tabs as well.
  One pty can have only one size. Hidden layouts must leave a visible pane alone.
  Recompute geometry on activation for panes that have roamed, including after
  a close. Zoom hides other panes. A share follows the pane across tabs.
  A failed guest reconnect must keep the current tenant.
- Only owned panes count for multi-input, whole-tab closure, exit status, tab
  shares, snapshots and enumeration across tabs. Remove guest references before
  closing the pane. Drop a tab when it loses its last owned pane. A successful
  reconnect replaces guest references too, preserving focus, sync, passthrough
  and the shown guest tab. A failed reconnect leaves the old screen intact.
- Serialize batch logins so questions never overlap. Each live multi-input target
  encodes the same key for its own terminal mode. Passthrough on the focused live
  pane takes priority over the prefix and scroll keys, including after mouse scroll.
- On exit 255 after login keep the screen. Infer a short reason from the closing
  messages in the pty output and ssh log. A bare connection-closed line gives no reason.
- Closing a session (pane/tab `x`/`&`, quit) sends SIGHUP to ssh's process group so it shuts
  down the connection on its own; only if it is still around after ~500ms does sx SIGKILL the
  group. Before each signal sx checks whether the session has finished, because a later
  process may reuse the group ID. The kill runs in the background and callers only wait
  on the normal exit.

#### Layout and redraw

- Each pane owns a virtual terminal (`charmbracelet/x/vt`) sized to its area.
  A binary split stores the first child's share. Reserve a cell for each border,
  join borders on a cell grid and include diagonals when highlighting focus.
  Tile marked hosts in a grid with `ceil(sqrt(n))` columns.
- Resize the nearest ancestor split along the requested axis. Respect the
  recursive minimum of one cell per pane and border where space permits.
  Arm repeat even when no matching split exists. Preserve any text following
  a burst of resize keys. Each border cell belongs to one split. Stop dragging
  if the split disappears or a key or wheel reveals a lost release.
- Hold (`internal/tui/hold.go`): a program redraws after SIGWINCH, usually clearing first, so
  the frames in between blink. `relayout` of the active tab that resizes live panes keeps the
  last frame (`m.frame`, `m.hold`) until each of them has written since the resize and been
  quiet 15 ms, or wrote nothing for 50 ms (a shell), at most 200 ms; `holdTickMsg` checks every
  5 ms; repeated resizes keep the deadline of the first. Border drags, resize keys and window
  resizes use `resizePanes` without a hold and end an existing hold, so they do not lag behind a
  frame with the old geometry. Switching to a tab or list that needs no pane resized ends a hold.
- Serialize emulator parsing to bound CPU use under floods. Full ptys provide
  backpressure. A notification redraws the whole window, so coalesce visible
  updates at 10 ms and hidden ones at 200 ms or until the tab becomes visible.
- Use explicit colour fallbacks because nearest-colour conversion turns copper
  (`#b07040`, index 173) dull red. Generation counters keep stale timers from clearing newer messages.
  The pick hint survives expiry. Transient messages replace load without resizing
  the terminal. Persistent errors survive until replaced, unlike key slips.
- Cursor: the terminal's real one, so its own shape and blinking stay. A view puts an APC mark
  (`ESC _sxc;N ESC \`, N the DECSCUSR shape a pane asked for, 0 default) in the cursor cell
  (focused pane, focused text input); `View` turns the first into a position mark at the start
  of the frame, and the program's output (`cursorOut`) strips it and after each alternate-screen
  frame (it starts with `ESC[H`) sends shape, position and show, or leaves it hidden without a
  mark. The frame is drawn with the cursor hidden (else it flickers at the end of each redrawn
  line, the one typed into) and as one synchronized update (`ESC[?2026h` … `ESC[?2026l`). The
  shape is reset on exit and on detach.
- Local shell (`!` in the list or the split pick, prefix `c`): `$SHELL` (else `/bin/sh`) on its
  own pty as a session like ssh's (`Request.Local`): logged in at once, no askpass in its
  environment (ssh started in it asks on its own terminal), nothing saved, no history; label
  `local`. It ends like an interactive ssh session: exit closes the pane.
- ssh runs with `TERM=xterm-256color` (what the emulator understands), not the outer TERM.
- Robustness: cell content with non-graphic runes (C1 controls glued to a grapheme) becomes
  `\ufffd` before rendering, links with control characters are dropped; the emulator's query
  answers go to the pty through a bounded queue and are dropped when it is full, so a flood
  never blocks Write and the redraw. Every frame starts with DECAWM off (`ESC[?7l`; back on at
  exit and in the detach client's reset): graphemes whose width the terminal sees otherwise
  (spacing marks, jamo) would wrap a line and scroll the screen, and bubbletea does not repaint
  unchanged lines such as the tab bar.
- Keys: bubbletea key -> bytes through the emulator's encoder, so cursor-key and
  bracketed-paste modes follow the remote program.
- Focus reports: bubbletea and the detach client enable terminal focus reporting. After each
  update the active tab's focused pane receives focus, or blur when the terminal loses focus,
  the list or an overlay is shown, or another pane takes focus. The emulator sends events only
  when the remote program enabled DECSET 1004; a closed pane needs no blur.

See [tmux](docs/tmux.md#sx-inside-tmux) for nested prefixes. Detect a shared
prefix in the background. Preserve existing bindings and distinguish `prefix2`
when sending the outer prefix.

#### Sampling

See [Load](docs/tui.md#load) for the display and sampling intervals.

- Load in the tab bar (`internal/sysstat`, `tui/stats.go`): the uptime of the focused pane's
  host (in the host list: of this machine) comes with every sample and
  is extrapolated between them; with `stats` off or hidden the focused pane is sampled only
  for it: until it is known (at most 12 tries, 5 s apart: a new session's ControlMaster may
  not be up yet), then every 5 minutes. With `stats` on (config.yaml, default on; prefix `i` toggles) the focused pane is
  sampled every 5 s, other panes never. A local shell reads `/proc` and statfs(`/`); on macOS
  `host_statistics(HOST_CPU_LOAD_INFO)` (libSystem through a trampoline as in x/sys, no
  cgo) and the `vm.page_*` sysctls (available = free + external + purgeable + speculative). An ssh
  session gets `-o ControlMaster=auto -o ControlPath=<runtime>/cm-<random> -o
  ControlPersist=no` unless `ssh -G` reports a ControlPath of the user's; a sample is `ssh -F
  /dev/null -o ControlMaster=no -o ControlPath=… -o BatchMode=yes -T` with a fixed `sh -c`
  command that reads `/proc` (uptime, stat, meminfo) and `df`, only while the socket exists (no new connection, no
  login, 4 s timeout). CPU use needs two samples, so take the second after 1 s.

#### Scrollback, mouse and clipboard

See [Scrollback, mouse and clipboard](docs/tui.md#scrollback-mouse-and-clipboard)
for gestures, key bindings and clipboard configuration.

- Scrollback: after every write the lines the vt emulator moved to its main-screen
  scrollback (the alternate screen has its own, ignored) go into a ring of 1000 lines per pane,
  numbered by a running count. The ring keeps each line packed in a string (`hist.go`): a
  printable ASCII cell is one byte, a style is written only where it changes and links stay the
  emulator's strings (a long link on many lines is not copied into each), against over
  100 bytes per `uv.Cell` with pointers for the garbage collector to scan, about 20 times less
  memory for a full history; lines are unpacked only for the rows scroll mode shows, the
  selection and snapshots. Prefix `[` / PgUp enters a per-pane scroll mode whose view
  starts at a fixed line number, so new output does not move it; keys only scroll, `q`/Esc
  leaves. History lines are not re-wrapped on resize, only clipped or padded.
  A smaller pane shows a window on the main grid that includes the cursor row.
  The pty resizes immediately. The emulator keeps the grid until the next write,
  moving rows above that window into history before applying the new margins.
  The alternate screen and applications requesting in-band resize reports resize immediately.
  An exited pane reserves one row for the status. Its view follows the last nonblank row
  instead of the cursor, with the same line numbers for scrollback and mouse selection.
- Mouse wheel and selection: sx always enables mouse reports (cell motion, SGR); without them
  tmux turns the wheel into its own copy mode over sx's alternate screen, and other terminals
  (alternate scroll) into ↑ ↓ keys that would reach ssh and walk the remote shell history.
  When a pane's remote program enables mouse tracking (DEC modes 9, 1000, 1002 or 1003), sx
  forwards mouse events through the emulator's encoder, with pane-relative coordinates and
  modifiers. A press focuses the pane and binds motion and release to it, clamping coordinates
  at its edges; motion with a button held is forwarded (sx asks the terminal for cell motion only, so a remote mode 1003 gets no motion without a button). Alt and sx scroll mode keep the
  existing selection and wheel behaviour. Mode callbacks track the emulator's state.
  Keep wheel events local to the pane under the pointer. On an alternate screen
  without mouse tracking, send arrow keys only to that pane.
- A pane needs its own selection because tmux cannot see its history. Anchor
  both ends by absolute line and column so new output cannot move the selection.
  Use the same numbering for history and screen rows. Clamp columns to the pane.
  Keep scrolling on a timer when the pointer stops outside the pane, and reject
  stale ticks by generation. At the terminal bottom start on the final row because
  the pointer cannot move farther. Recover a missing release before processing the
  next press, wheel event or key. On release, capture the selected text before
  clearing the highlight. A click without a drag must not copy.
- Skip the second cell of wide characters. The emulator exposes no wrap flag.
  Record the wrap column by absolute line number when printable text advances
  to a new row. Distinguish control sequences and explicit breaks. Reconstruct
  spaces trimmed by scrollback when joining soft wraps, and trim trailing spaces
  at hard breaks and the selection end.
- Clear selection on input to the pane, screen changes, resize or close. Scrolling
  alone preserves it. For clicks outside panes use release coordinates and reject
  drags, allowing one cell of horizontal movement.
- Inside tmux use `load-buffer -w -` with a fallback to `load-buffer -`.
  Outside tmux send OSC 52 in one write. Bound external clipboard commands to 2 s.
  Validate remote OSC 52 selection and base64, ignore queries and clears, and cap
  the decoded data at 1 MiB. Queue only the latest copy with the output notification
  so the writer never blocks. Number local and remote copies at creation. Commands
  run concurrently and hidden panes deliver late, so stale copies must never win.

## Auto-save

- Every address that was logged into successfully is saved to the current tenant. No setting.
- "Logged in" = ssh reported `Authenticated to ...` (sx adds `-E <log> -o LogLevel=VERBOSE`; the
  log is 0600 in the runtime directory). Lines that only appear because of LogLevel=VERBOSE are
  hidden; everything else (host-key warnings, errors, banners) reaches the terminal unchanged.
  So a host is saved even if the session drops after login (`reboot`, exit 255), but not on
  access denied or an unreachable host. If the user set `-v/-q/-E/-y/LogLevel`, the criterion
  is an ssh exit code other than 255.
- Name = `-n` or the address (`192.0.2.41`; `192.0.2.41-2` if taken); rename with ctrl+e.
- Saved options: `-l`, `-p`, `-i`, `-J` (a host of the same tenant, or a single foreign
  `[user@]host[:port]` address, auto-saved as its own host too).
- If the address (user, host, port) is already saved and `-i`/`-J` do not contradict it, the
  saved host is used and no duplicate is created.
- Default `ConnectTimeout`: sx runs `ssh -G` once per connection (also used to detect a live
  ControlMaster) and adds `-o ConnectTimeout=15` only if that shows none is in effect, so a
  host's own option, the user's `-o`/`~/.ssh/config` always win; a failing `ssh -G` (old ssh)
  adds nothing. Not applied to a ProxyJump's own hop (its sub-ssh doesn't inherit `-o`).
- Default `ServerAliveInterval`: the same `ssh -G` decides whether a TUI session gets
  `-o ServerAliveInterval=10`, so a host gone from the network ends the session in about 30s
  (ssh's `ServerAliveCountMax` 3) with "connection lost (timeout)" instead of a frozen pane
  until the OS TCP timeout. `sx run` and `sx cp` do not get it.
- A live ControlMaster (socket from `ssh -G`'s `controlpath`) logs no "Authenticated to": an
  interactive session over it opens at its first output instead of at once, and one silent
  for `ConnectTimeout` (15s) is killed and reported as not logged in, since a master on a
  dead connection makes ssh wait forever. A session with a remote command still opens at once.
- A batch of several hosts collects the failures and reports them at its end: one in the
  status line, more in a `not connected` text window; a restore keeps its own summary.
- A password typed by hand at login is not saved right away; after ssh exits the TUI offers to
  store it in the vault (`y` stores the same password, no need to type it again).
- The host form has an `options` field (`K=V; K2=V2`, same whitelist).
- `-J` with a tenant host name is replaced with its alias; a foreign single address is saved
  as its own host (reusing a compatible one) and linked as `jump`; a multi-hop list (`a,b`) is
  passed through but not saved, with a warning in the status line; an ad-hoc address without
  a tenant jump runs without `-F` (the user's `~/.ssh/config` applies).

## Principles

1. **No SSH implementation.** `ssh` runs as a child process with an argv array.
2. **`~/.ssh/config` is not broken.** One `Include` line (with a backup and a TUI confirmation).
3. **No plaintext secrets on disk**, nor in argv, logs or the environment of ssh and its
   children (`SX_MASTER` is read and removed at start).
4. **No network** except the ssh that sx starts and the share server, which listens
   (on loopback by default) only while a share exists.
5. **No shell** on the local side.
6. Atomic writes (temp + fsync + rename), files 0600, directories 0700. Every
   read-modify-write of a hosts.yaml or the vault holds an exclusive `flock` on
   `~/.config/sx/.lock`, so several sx processes (a TUI, `sx run`, `sx cp`) never lose
   each other's changes.
7. The master password is typed in the TUI or, for `run`, `cp` and `-- command`, on the
   terminal; without one only `SX_MASTER`, removed from sx's environment at start. Never
   from arguments or stdin.

## Tenants

An independent space (for example `lc`, `lab`): its own hosts and history. The vault and the
master password are shared by all tenants.

```
~/.config/sx/
  config.yaml                 last tenant (no secrets)
  ssh_config                  all tenants (included from ~/.ssh/config)
  vault.age                   encrypted passwords of all tenants
  tenants/<t>/
    hosts.yaml                hosts (no secrets)
~/.local/state/sx/<t>/
  history.jsonl               connections (last use)
$XDG_RUNTIME_DIR/sx/          askpass sockets and ssh logs, 0700
```

- Choice at start: `-t` > last used (`config.yaml: current`) > `global`.
- Migration: if an old tenant `default` exists and `global` does not, `tenants/default` and
  `~/.local/state/sx/default` are renamed to `global` and `current` is updated. After that
  `default` is an ordinary name.
- Aliases in ssh_config: `lab.web1`; the short `web1` if the name is unique across tenants.
- Tenant names `[a-z0-9-]+`; host names `[A-Za-z0-9_-][A-Za-z0-9._-]*`.

## Connection presets

Tenant defaults and named presets in hosts.yaml let people and scripts use the same
login and jump chain for a new address or a saved host. `HostsFile.ResolveHost` merges
defaults, assigned preset and explicit host fields. Editing and auto-save keep the source
fields separate. Listing, alias generation and jump validation use resolved hosts.
A request can overlay one named preset, then explicit SSH arguments win. The name follows
the request through detach, retry and restore. A tenant's default jump exempts itself.
Password entries can include a binding to the login address in the encrypted vault.
A one-off login change disables password reuse and storage for that destination.

## Host model

```yaml
version: 1
hosts:
  - name: web1
    host: 10.0.1.15
    port: 22
    user: deploy
    identity: ~/.ssh/deploy_ed25519
    jump: bastion              # a host of the same tenant
    auth: key                  # key | password
    groups: [prod, web]
    note: nginx front
    options: {ServerAliveInterval: "30"}   # whitelisted ssh_config keys
```

`options` must not contain `ProxyCommand`, `LocalCommand`, `PermitLocalCommand`,
`KnownHostsCommand`, `Match`, `Include`.

`docs/hosts.example.yaml` and `docs/config.example.yaml` are commented examples; a config
test decodes them with known fields only, validates the hosts and checks that the config
example states the defaults, so a new or renamed key has to be added there.

## Passwords (vault + askpass)

- Vault: one shared `age` file (scrypt) `~/.config/sx/vault.age`, JSON
  `{"version":1,"tenants":{"<t>":{"<host>":"<pw>"}}}`. Created with the first stored password
  (or ctrl+t -> create vault). The master password has at least 12 characters, 3 attempts, is
  entered once (see principle 7) and kept in memory until sx exits (ctrl+t -> lock vault forgets
  it). The decrypted vault is cached for as long as the master password and the file (the same
  inode, mtime and size: another sx saving with rename may leave mtime and size as they were)
  are unchanged, one scrypt run per process instead of one per connection (~0.5 s CPU and
  256 MiB each); callers get a copy, a save replaces the cache, and every path that forgets the
  master password (lock vault, a refused master, a new vault) calls `vault.Forget`, so nothing
  decrypted outlives it: a decrypt or a save still in flight when `Forget` runs sees the
  changed generation and does not refill the cache. The scrypt workspace is given back to the OS right after the
  derivation, `PR_SET_DUMPABLE=0`.
  Passwords of deleted tenants/hosts are purged on the next vault write.
- askpass: `ssh` runs with `SSH_ASKPASS=<sx>`, `SSH_ASKPASS_REQUIRE=force`, `SX_ASKPASS_SOCK`,
  `SX_ASKPASS_TOKEN`. The `sx` binary started by ssh with these variables acts as the askpass
  client (not a subcommand). A stored password is given only to a password prompt that exactly
  matches `user@hostname`, once; other questions go to the TUI, or to `/dev/tty` for
  `run`, `cp` and `-- command`; without a terminal they are refused at once.

## Code layout

```
cmd/sx              start flags, askpass mode by env, TUI start; run.go, cp.go, -l and JSON
internal/app        connect (saved host or address, auto-save), add/edit/rm, tenants, vault
internal/tui        bubbletea: list, search, forms, menus, ssh prompts, tabs, panes, a
                    virtual terminal and scrollback per pane, shares, restore, load
internal/server     detach: the background server and the attaching client
internal/share      read-only HTTP access of an agent to shared panes
internal/resurrect  encrypted snapshots of tabs and panes
internal/config     tenants, host model, validation, atomic writes, locking
internal/sshconfig  ssh_config generation, Include, import
internal/vault      age storage
internal/askpass    askpass server and client
internal/runner     ssh on a pty, ssh option parsing, log watch (Authenticated to)
internal/sysstat    load of the local machine and of a host through the ControlMaster
internal/history    connection log
internal/paths, fsutil, secure, ttyio
```

## Not planned now

Features are frozen; these are ideas, not commitments:

- keys in the vault and a built-in ssh-agent; host key pinning
- scp/sftp from the TUI, tunnels
- tenant sync (git)

## Build and test

```
make                 # bin/sx (CGO_ENABLED=0, static)
make test vet cross  # unit tests, vet, linux/darwin amd64/arm64 (CI also: -race)
make it              # Docker integration: bastion (key) -> target (password), pty, TUI;
                     # tmux.py: a remote tmux (TMUX_VERSIONS, default "apt 3.7c 3.8":
                     # Debian's package and releases built from source) with prefix
                     # passthrough, mouse, OSC 52 and focus events;
                     # restore.py: tabs and panes back after a restart, restore: false
```

Without a local Go: `make GO="docker run --rm -u $(id -u) -v $PWD:/src -w /src
-e GOCACHE=/tmp/c -e GOMODCACHE=/tmp/m -e GOFLAGS=-buildvcs=false golang:1.25-alpine go"`.

## Risks

| Risk | Mitigation |
|---|---|
| Auto-save clutters the list | saved only after login; no duplicates by address; ctrl+d |
| An agent reaches too much | `SX_MASTER` gives every stored password and tenants do not restrict; keep production out of the agent's sx and share sessions read-only |
| sx binary replaced | root-owned install, checked by diagnostics |
| Master password brute force on vault.age | scrypt, at least 12 characters |
| OpenSSH < 8.4 | diagnostics; password hosts are not supported |
| askpass answers the wrong prompt | exact `user@hostname` match, once |
