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

```
┌ sx · tenant: lab ───────────────────────────── 3 hosts ┐
│ search: web█                                            │
│ ─────────────────────────────────────────────────────── │
│   NAME        ADDRESS               GROUPS        USED  │
│ ▸ web1        deploy@10.0.1.15      prod,web   2m ago   │
│   web2        deploy@10.0.1.16      prod,web   1d ago   │
│ ─────────────────────────────────────────────────────── │
│ web1 · deploy@10.0.1.15:22 · via bastion · auth key     │
└ enter connect · / search · ^a add · ^e edit · f1 help ──┘
```

| Key | Action |
|---|---|
| ↑ ↓ / `j` `k` | move in the list (the list has the focus; letters are commands, not filter text) |
| ← → / `h` `l`, PgUp PgDn | a page up / down |
| `g` / `G`, Home / End | first / last host |
| `/` | search line: fuzzy filter by name, address, groups, note, applied while typing; a word starting with `'` turns the line into words that must all match, `'word` as a case-insensitive substring, the rest fuzzily (`app.Filter`), and such a line is never an address; Enter returns to the list with the filter, Esc clears it and returns. A line `[user@]host[:port] [-p ..] [-i ..] [-J ..] [@preset] [-n name] [+group ..]` (with `@` or a space, or with no match) connects on Enter and is saved; `+prod +web` (or `+prod,web`) among the ssh options are groups and `-n name` the name of a new address, not ssh arguments, as `-g` and `-n` on the command line (`app.Request.SplitLine`). The search line is cleared when the connection starts (the list and the pick mode open empty afterwards) and comes back, open, if the login fails |
| Enter | in the list, connect to marked hosts or the selected row with `SavedOnly`. Double-click uses the same path. Only Enter in active search submits the line as a connection request |
| ctrl+a | "new host" form: name, address, port, user, key, jump, groups, note, auth, password - **saves without connecting** |
| ctrl+e | the same form for the selected host (rename, change address, key, groups) |
| ctrl+d | delete the host (confirm with `y`) |
| ctrl+p | set / delete the host password (shared vault) |
| ctrl+y | copy the host (duplicate in the form) |
| `yy` / `dd` / `p` | vim-style register in memory: yank the host / delete it (confirm with `y`) and yank it / paste a copy into the current tenant right away, under a free name (`CopyName`), without the stored password |
| Tab / shift+Tab | next / previous tenant |
| ctrl+t | tenants, connection defaults and presets, vault and master password |
| ctrl+x | tools: import `~/.ssh/config`, add the Include to `~/.ssh/config`, diagnostics (doctor) |
| F1, ? | key help (`?` not in the search line) |
| Esc | close a form / clear the filter / unmark / return to the last viewed tab of the current tenant |
| ctrl+q / ctrl+c | quit sx from the host list or search line |

Every menu overlay (tenants, tools, tabs, password) uses the same keys: ↑ ↓ / `j` `k` /
ctrl+k ctrl+j / shift+Tab Tab move (wrapping), `g` `G` / Home End first / last, Enter
chooses, Esc / `q` closes; a longer menu than the window scrolls to keep the chosen item
shown (`menu.top`, also for mouse clicks). Text overlays (help, import, doctor) scroll like the pane scroll
mode: `j` `k`, PgUp PgDn / `b` `f` / ctrl+b ctrl+f, ctrl+u ctrl+d half a page, `g` `G`;
Esc, `q`, Enter close. Forms keep letters as text.

The host list omits its horizontal rules when the frame has seven or eight rows.
Rendering and mouse hit testing use the same height below the tab bar. Below
18 columns or seven available rows the list and overlays wait for a resize
with keyboard and mouse input disabled. Session panes keep their own geometry.

Russian layout (`qwerty`, `layout.go`): a command key with ЙЦУКЕН letters is read as the
QWERTY keys they are on (`ruKeys`: letters, shifted too, and `х ъ ж э б ю`; `ё` and keys that
give ASCII in both layouts stay). It is applied where a key is a command: the list outside
the search line, after the prefix (also the resize keys; the rest of a fast-typed key goes
on as typed), menus, confirmations, text overlays, scroll mode and an exited pane; never to
the search line, forms, prompts or session input. The prefix itself (ctrl+и) arrives as its
control byte from the terminal, so it needs nothing.

The host list measures name and address widths once per result set. `apply` resets
both measurements whenever it replaces the matches, including on a tenant reload.
Each draw limits the full widths to the current window so resizing needs no rescan.

The USED column is "open" for a host with a live session in any tab (any pane whose ssh has
not exited yet), even before that session ends and is written to history; otherwise it is how
long ago the last recorded session for that host ended.

The form always starts focused on `name` (first field); `auth` is a key/password
toggle, not free text (space, arrows, `k`/`p`); Esc on a touched form asks to
discard changes; a failed save refocuses the offending field.

Connecting has two stages:
1. A "connecting to X… Ns" screen (spinner, last line of ssh output, Esc cancels). ssh already
   runs on sx's own pty; every ssh question (host key `yes/no/fingerprint`, password,
   keyboard-interactive, OTP) arrives through askpass and is shown as a TUI window.
2. After `Authenticated to` the session opens in a new tab: buffered output (the banner) is
   fed to the tab's virtual terminal, keys and window size are forwarded. A new address is
   saved at this moment, not at the end of the session.

A failed login does not leave the TUI: the error goes to the status line. The tab opens at
once (no waiting screen) if the user passed `-v/-q/-E/-y/LogLevel` or a live ControlMaster
  socket exists for the host (`ssh -G` -> `controlpath`).
When sx stops (quit, SIGHUP, SIGTERM) while a login is in progress, the login is cancelled like
Esc, so its ssh does not outlive sx and its askpass socket and `-E` log are removed.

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

Like tmux-resurrect + tmux-continuum: sx saves the tabs (tenant, number, name, zoom), the pane tree of
each tab (splits, ratios, focus) and every pane's connect request (tenant, target, ssh args,
local shell), optionally its last lines, and brings them back at start (`internal/resurrect`).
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
- Lock: a non-blocking flock on `resurrect/lock`, held for the life of the process. Only the
  holder restores and saves; a second sx (`detach: false`, or sx in a local shell) does neither.
- config.yaml: `restore` (default true), `restore_text` (false), `restore_lines` (100, 1..1000),
  `restore_interval` (minutes, 30, at most 10080; 0 = only on exit and on demand),
  `restore_max_mb` (10, at most 10240), `restore_days` (30, at most 3650). Absent, negative,
  zero (except `restore_interval: 0`) or ill-typed values take the default, each key on its own;
  larger values are cut to the maximum.
- The key's directory is fsynced after the key is linked in place, before a snapshot is
  encrypted to it. The cached key is re-checked on every use (permissions, same file); a `Store`
  is safe for concurrent use.
- Owner: `cmd/sx` locks the store right before `tui.Run`, so only the interactive TUI
  (with detach the `SX_ROLE=tui` child, not the client or the server; not `run`, `cp`,
  `-- cmd`, askpass) and only with `restore` on; it passes it as `tui.Options.Restore`
  (`json:"-"`: not in open requests). `ErrLocked`: no restore, no saving, silently; other
  errors: the same with `restore off: <err>` in the status line.
- Restore at start (`tui.New`, so before any session tab): the newest snapshot gives its tabs
  (number, name, zoom, tree with ratios and parent links, focus, the shown tab) with
  *restored panes*: exited panes (`done`) with an empty screen and a placeholder session
  (`app.Restored`: label, retry, tenant and command from the request; close, cancel, resize,
  finish, sample, output do nothing), `name: not connected · r reconnect · enter close`,
  not live (quit, the "open" column). Sync and passthrough come back. Status `restored N tabs`.
- Tab tenant: `Tab.Tenant` (`omitempty`; older snapshots: the tenant of the first pane,
  `Tab.TenantOf`); `Valid` checks the numbers per tenant; `Active` and `ActiveTenant` name the
  shown tab, restored as shown only when sx starts in its tenant (older snapshots without
  `ActiveTenant`: the tab with that number in the current tenant). Tabs of a tenant that no
  longer exists join the current tenant with the next free numbers; their addresses and local
  shells connect in the current tenant, their saved hosts keep the old tenant and stay
  `host not found`.
- Then a batch reconnects them (`batch.queue`, `keep`: the shown tab stays): the shown tab's
  panes, then the other tabs of the current tenant by number, then the other tenants' tabs,
  each tab's panes in tree order; the usual connecting
  window with `(i/n)`, ssh questions and the master password. After the login the session takes
  the pane's place as for `r` (no `X reconnected` per pane); a failure, a Prepare error or Esc
  leaves restored panes. A pane with a remote command is skipped (`r` runs it); a pane whose
  tab closed meanwhile too (not counted). A pane saved with `saved: true` (its target named a
  saved host, `Session.NamedHost`) whose tenant has no such host any more is not tried as an
  address, also not by `r` until the host is back: `name: host not found · r reconnect ·
  enter close`. At the end the status says
  `restored N tabs · C of Q panes connected` (an error when C < Q, cleared after `statusTTL`
  as a slip; command panes are not queued). The start target and open requests that arrive
  meanwhile are queued (`m.opens`) and opened afterwards, the start target first in its own
  tenant; after every finished login, and after a request that connects nothing (an ambiguous target), the next one goes while
  no batch and no login runs. Requests arriving while the queue is not empty join it.
- `Update` checks the layout signature after running queued requests, which may switch tabs.
  Pane output alone skips this check because the signature excludes screen contents.
- Saving (all in `Update`, the write in a `tea.Cmd`, ordered by a sequence number so a late
  older write is dropped): 2 s after an update that changed the layout's signature (JSON of the
  snapshot; a generation counter keeps one save per burst), every `restore_interval` (each save
  starts the period again), prefix `ctrl+s` (`layout saved` / `layout unchanged` / the error;
  a `ctrl+s` prefix sends itself as for every key), and synchronously in `tui.Run` after the
  program stopped, before the sessions are closed (quit, SIGHUP, SIGTERM, SIGINT: `tui.Run`
  handles them alone with `tea.WithoutSignalHandler`, Bubble Tea's handler could block the
  shutdown; ctrl+c in raw mode stays a key). A background error is
  shown once until it changes. A pane is saved as `Retry()` (no groups) plus `HasCommand`,
  `NamedHost`, focus, sync, passthrough; exited and restored panes too; `Active` is the shown
  tab's number.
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

One sx process holds many ssh sessions, like tmux windows. The first tab is always the host
list (a short `sx` label on its own copper background); Enter there opens a new tab. Bar
blocks are bold `#111111` text, as in a tmux status line, on `#b07040` for the host list (named after the tenant), `#888888` for
the current tab and the prefix; each with an explicit 256-/16-colour fallback (copper is 173, the nearest match would
be a dull red). The
top line is the tab bar (`global │ 1 web1 │
2 db1 Z •`, no pane count, `Z` = zoomed, `•` = new output, `✓`/`✗` = every session of the
tab exited, success/failure, a timed-out error on the right); it is shown only while tabs exist,
so the host list looks as before. Every tab keeps the number it was given (lowest free ≥ 1)
until it closes, so `prefix N` always means the same tab even after others close; the bar and
the tab menu are ordered by that number.

Status messages (status line of the list): an informational one is cleared 3.5 s after it was
set unless a newer one replaced it (a generation counter; the pane-pick hint stays while
picking); an error stays until the next message, except a slip of a prefix key (unknown
command, no such tab, nothing to split or rename, multi-input without panes: `setSlip`), which
goes like an informational one. While tabs exist a message takes the right end of the tab
bar for those 3.5 s in place of the load: plain text on the bar, 187 for a message, 174 for an error, up to all but
12 columns; nothing covers the terminal or changes its size. A session tab's lasting error
then stays there before the load; in the host list errors and the pick hint stay in its
status line. The prefix key shows the load at once. Messages are short: `X closed`,
`X: exit N`, `no key ^B q · ^B ? help`.

- Every tab owns a virtual terminal (`charmbracelet/x/vt`) of the window size minus the tab
  bar. ssh writes into it and the TUI draws its cells. One emulator parses at a time, as
  tmux's single thread does: a flood of output (`cat /dev/urandom`) in many panes takes one
  core and the full pty makes the programs wait. Every output notification redraws the whole
  window, so a shown pane's are taken every 10 ms, a hidden tab's (its activity mark, clipboard
  requests) every 200 ms or as soon as the tab is shown.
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
  login, 4 s timeout). CPU use is the difference of two samples (a second one follows the
  first after 1 s). Text only: `cpu N% mem N% disk N% ↑ U`; the tab bar
  shows a grey `⌨`, lit while the prefix is armed.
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
- Prefix (`prefix:` in config.yaml: `ctrl+`/`C-`/`^` with a letter except h i m, or `\ ] ^ _ @`
  space; default `ctrl+b` as in tmux; inside a tmux with the same
  `prefix`/`prefix2` sx asks tmux in the background and passes it as tmux-prefix `b`, binding a
  free `b` to `send-prefix` [`-2`], else as the prefix twice if that is bound; hints say so), then: `m`/`0` the `sx` list tab, `1`..`9` tab by its stable number (`no tab N` if none
  has it; `renumber_tabs: true` numbers the tabs 1..n again after a close and a restore), `n`/`p` next/previous, `;` or Tab last (also of another tenant), `,` rename (empty = host name), `x` close the
  pane, `&` the tab (with a confirmation), `w` tab menu (a tree of all tenants' tabs), `g` guest panes (see below), `t` the tenant menu (a choice shows that tenant's list tab), `F12` enables passthrough, `ctrl+s` saves the layout (see Restore), `?` help, the prefix again or `b` sends its byte (to a tmux in the session, as tmux's `send-prefix`).
- Tabs per tenant: `tab.tenant` is the tenant of the session that opened the tab (a pane split
  in later from another tenant does not move it). `m.tabs` keeps all tabs; the tab bar, mouse
  clicks on it, `1`..`9`, `n`/`p`/arrows and `renumber_tabs` use the tabs of
  `m.tenant` only (`tenantTabs`), numbers are unique per tenant. The tab menu (`tabMenu`) is a
  tree of all tenants' tabs: every tenant in alphabetical order, as in the tenant menu, the
  current one marked `●` (`menuTenants`); a tenant line shows its host list (`showTenant`), a tab
  line shows the tab via `switchTab`, entering its tenant; `✓`/`✗`/`•` as in the tab bar. `enterTenant` drops a shown or
  last tab of another tenant to the host list; `switchTab` to a tab of another tenant (a new
  pane, a reconnect) enters its tenant and keeps the tab it left as `m.last`, so `;` goes back
  across tenants. The tab bar is shown while the current tenant has tabs.
  A session ending in a tab of another tenant reports in the status line but does not change the
  tenant (only a login that never got a pane enters its tenant, as before). The tenant menu
  shows the tab count per tenant; deleting a tenant with tabs, or with a pane in a tab of
  another tenant, is refused. A closed tab that `;` would go back to resets `m.last` to the
  host list (the tab before it may be another tenant's). `m.seen` keeps the session tabs in the
  order they were last shown; closing the shown tab (`dropTab`) shows its neighbour of the
  current tenant in the bar, the right one first (`afterClose`), with `close_to_last: true`
  (`m.toLast`) the latest seen tab of the current tenant, else the neighbour; the host list only
  when the tenant has no tabs left, and `m.last` becomes the seen tab before the new one.
- Guest panes (`internal/tui/guests.go`): a pane may be a leaf of the trees of other tabs too;
  `p.t` stays its home tab, `t.isGuest(p)` tells the others. Prefix `g` (`guestMenu`): the
  panes of the other tabs of all tenants as a tree (headings are menu items without `run`,
  the cursor skips them), the cursor at the focused guest, else `m.guest`; a `✓` item
  hides the guest, the last item opens a local shell in a new tab (`batch.guestOf`) and shows
  it as a guest. Prefix `G` opens the same list in pin mode: choosing a pane pins it in every
  session tab (`m.pinned`, `pinGuest`, also in new tabs via `addPinnedGuests`), or unpins it
  (`unpinGuest`); a pinned guest is marked `⚑`, is not hidden by `x`, and shows its own
  section in the `g` list of its home tab. `addGuest`:
  the first guest is a wide split of the root with 40 % on the right,
  the next ones split the last guest below; `tile` lays out the own panes and keeps that
  column. One pty, one size: `relayout` of a tab leaves a pane
  shown in the active tab alone; `switchTab` and the tab shown after a close relayout a tab
  with a pane that has been a guest (`p.roams`). A guest is on screen (`onScreen`) only when
  the active tab's areas hold it, not behind a zoom; its share's red border shows in every tab.
  A failed reconnect (`batch.redo`) does not enter the pane's tenant.
  `t.own()` is what multi-input (`targets`, `syncCount`, `s`/`a`, two own panes needed), `&`, `done`/`ok`,
  `allPanes`, tab shares and the snapshot (`ownTree`) see. `closePane` drops the pane from its
  guest tabs first, a tab without own panes goes; `replacePane` puts the new session in the
  guest leaves too and stays in a guest tab that showed it; `x` on a guest only hides it
  (`hideGuest`); its output on screen marks no tab. `⧉` in the tab label (not for a pinned
  pane) and `guestMark` at the right of the bar.
- Hold (`internal/tui/hold.go`): a program redraws after SIGWINCH, usually clearing first, so
  the frames in between blink. `relayout` of the active tab that resizes live panes keeps the
  last frame (`m.frame`, `m.hold`) until each of them has written since the resize and been
  quiet 15 ms, or wrote nothing for 50 ms (a shell), at most 200 ms; `holdTickMsg` checks every
  5 ms; repeated resizes keep the deadline of the first. Border drags, resize keys and window
  resizes use `resizePanes` without a hold and end an existing hold, so they do not lag behind a
  frame with the old geometry. Switching to a tab or list that needs no pane resized ends a hold.
- After ssh exits: an interactive session that logged in closes its tab and the status says
  `back from X`; a remote command or a failure keeps the tab with `X: exit N · r reconnect ·
  enter close`. A session that logged in and then exits with 255 (ssh's own error: dropped
  connection, server timeout, closed by the remote host) keeps its pane and screen too, with
  `X: connection lost (<reason>) · r reconnect · enter close`; the reason is a short form
  (`closed by remote host`, `reset by peer`, `timeout`, `broken pipe`, `disconnected`) of
  ssh's last closing message found in the last lines of the session output (the pty and the
  `-E` log both end up there); a bare `Connection to … closed.` gives no reason.
- `r` on an exited pane connects again with the same request (target, ssh options, command;
  not the +groups); after the login the new session takes the pane's place (its focus and
  sync and passthrough stay) and the status says `X reconnected`. A failed login leaves the old pane as it was.
- ssh prompts in a running session (e.g. a second password through ProxyJump) still open TUI
  windows.
- Keys typed while a login completes go to the new session (not the prefix and its command).
- Quit (ctrl+q/ctrl+c on the list) with live sessions asks `N ssh sessions are open. Close and
  quit? [y/N]`; the sessions are closed and still recorded in history.
- Closing a session (pane/tab `x`/`&`, quit) sends SIGHUP to ssh's process group so it shuts
  down the connection on its own; only if it is still around after ~500ms does sx SIGKILL the
  group. Before each signal sx checks whether the session has finished, because a later
  process may reuse the group ID. The kill runs in the background and callers only wait
  on the normal exit.

Panes, like tmux: a tab is a binary tree; a split node holds two subtrees side by side or one
above the other with a share (`ratio`) for the first. Panes are parted by tmux-like
borders: a column between side-by-side panes, a row between
stacked ones, joined with `┼ ├ ┤ ┬ ┴` from a cell grid; border cells next to the focused pane
(diagonals included) are green (114). Exit marks stay in the tab bar and the pane's last line. Every pane's virtual terminal and pty get the size of its area.

- Space in the list marks hosts (in the search line it is typed). Enter opens the marked hosts in one new
  tab as an even grid (`ceil(sqrt(n))` columns). Esc clears the filter, then the marks, then
  returns to the most recently viewed tab still open in this tenant, if any.
- Prefix `%` / `"` shows the list in pick mode (`new pane in TAB`); Enter splits the focused
  pane right / below with the chosen host, several marked hosts are tiled into the tab.
  Esc returns to the tab.
- Logins of a batch run one after another through the usual connecting window
  (`connecting to web2 (2/5)`), so ssh questions never overlap; a failure is reported and the
  next host goes on, Esc cancels the rest.
- Prefix arrows or vim `h` `j` `k` `l` move the focus to the neighbouring pane (with one pane
  ← → / `h` `l` switch tabs), `o` the
  next pane, `z` zoom, `x` closes the pane, `&` the tab with all panes.
- Resizing as tmux's `resize-pane`: prefix `ctrl`+arrow moves the border of the nearest
  ancestor split of the focused pane that parts panes across that direction by a cell,
  `alt`+arrow and `H` `J` `K` `L` by 5; it changes that split's `ratio` and leaves the zoom.
  Like tmux's `bind -r` every resize key in a tab with panes (even with no split that way)
  allows more within 500 ms without the prefix; any other key or a mouse press ends that.
  Letters typed quickly arrive as one key: `HHx` resizes twice and passes `x` on. A left press
  on a border cell (each belongs to exactly one split) drags that border; motion moves it,
  the release ends it, a key or wheel ends a drag whose release was lost, and a closed pane
  that replaced the split's children stops it. Layout keeps every side at least `least` cells
  (a cell per pane and border that way) when the area has them.
- When a pane's ssh exits the same rules as for tabs apply; the last pane closes the tab.
- Multi-input: prefix `s` toggles the focused pane's sync flag, `a` all panes of the tab
  (all on, or off when all are on). A key typed in a sync pane is sent to every live sync pane
  of the same tab, each encoding it for its own terminal mode; a key in a pane without the flag
  goes only there. Only within one tab. The tab shows `≡` in the bar, and the bar's right end while the
  focused pane is a sync pane.
- Passthrough: prefix F12 enables a per-pane flag and leaves scroll mode. While its live pane
  is focused, keys including the prefix use the normal ssh and multi-input path; plain F12
  disables it. Mouse focus and scrolling stay unchanged, including scroll mode entered by the
  mouse, where keys still go to ssh. An exited pane ignores the flag. The tab label shows `⇣`
  for its focused live pane and the bar shows `keys → web1 · F12 back` when active.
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
  A wheel notch scrolls 3 lines of the pane under the pointer (entering scroll mode, leaving it
  at the bottom); on a remote alternate screen it sends 3 arrow keys to that pane only. The host
  list moves its cursor, text windows scroll. Text selection in panes is sx's own: tmux's copy
  mode only knows sx's alternate screen and the tmux history from before sx started, not a
  pane's history. The selection lives in the pane's screen as anchor and head (line number,
  column) in the same numbering as the scrollback (history line i < added, screen row y is
  added+y), so it stays on its text when output arrives or the view scrolls; selected cells are
  drawn on the grey background of the list selection (256-colour 238), keeping their text
  colour. A left press on a pane focuses it and anchors a selection at the cell (other
  selections of the tab are dropped); motion with the button held moves the head, the column
  clamped into the pane. Above the pane each motion scrolls one line into the history (entering
  scroll mode; not on a remote alternate screen) with the head on the top row, below it scrolls
  down (leaving scroll mode at the bottom) with the head on the last row; while the pointer stays
  outside a 50 ms tick keeps scrolling (terminals send no motion while the mouse stands still), a
  generation counter stops stale ticks. A pane that ends at the bottom of the terminal scrolls
  down already on its last row (terminals clamp the pointer there, tmux reports nothing over its
  status line). A release tmux never reported (over its status line) is made up for by the next
  press, wheel notch or key, which copies the selection first. `copied N characters` takes
  the tab bar like any status. The scroll position and key hints then return. A release copies
  cell contents, skipping the right half of wide characters. The emulator exposes no wrap flag,
  so sx records the wrap column by absolute line number when printable text advances to another
  row. Control sequences and line breaks are handled separately. Copy joins wrapped rows,
  restoring spaces trimmed by scrollback, and trims trailing spaces at hard line breaks and
  the end of the selection. A click without a drag selects nothing. Two
  and three presses on the same cell within 400 ms select and copy a word (run of non-space
  cells) and the line. The release of the button drops the highlight once the text is copied;
  before that the selection is dropped by the next press, a key sent to that pane's
  ssh (scroll-mode keys keep it), a switch between main and alternate screen, a resize, or the
  pane closing. Clipboard: inside tmux `tmux load-buffer -w -` (tmux 3.2+ also sets the outer
  terminal's clipboard), falling back to `tmux load-buffer -`; outside tmux OSC 52 in one write;
  in addition `pbcopy` on macOS, `wl-copy` (Wayland) or `xclip` / `xsel` (X11) on Linux, each
  with a 2 s timeout. Remote OSC 52 writes use the same clipboard path: the pane emulator
  validates the selection and base64, ignores queries and clears, and caps decoded data at 1 MiB.
  The latest copy waits with the screen's output notification, never blocking its writer; the
  status names the source pane. Copies and remote writes are numbered when made and an older one
  never replaces a newer one (copies run as concurrent commands, a hidden tab's are taken late). `osc52: false` in config.yaml disables these writes (default on).
  Elsewhere a press on a host row moves the cursor. A release without a drag
  (motion of at most one cell along the row) switches the tab of a tab bar label (leaving a pane
  pick), runs a shown menu item, or connects on a second click on the same host within 400 ms;
  other overlays ignore clicks, and a drag that starts outside a pane does nothing.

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
