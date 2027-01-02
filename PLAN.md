# sx - design

One Go binary for Linux and macOS, built on system OpenSSH. See the
[README](README.md) and [guides](docs/index.md) for installation and usage.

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

See [Unison](docs/tui.md#unison-you-type-the-agent-watches) for sharing controls,
the link and the read API. Access is read-only and requires explicit consent
per pane or tab. A tab share follows its owned panes, including later splits.
Detach, loss of the terminal and elapsed time leave shares unchanged. Restore must
never recreate a share.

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

See the [CLI reference](docs/cli.md) for invocation and flags,
[listing hosts](docs/cli.md#listing-hosts) for inventory output,
[running a command](docs/cli.md#running-a-command) for selection and exit codes,
and [copying files](docs/cli.md#copying-files) for SCP operands.

- The TUI requires a terminal. Keep noninteractive dispatch ahead of that check.
  Reject an empty remote command before ssh can start a login shell and read stdin.
- Preserve the order of validation. The flag parser can swallow a preview flag as
  another option's value or consume the separator. Inspect only the parsed prefix
  for swallowed flags. Both single-target forms check for misplaced run flags
  before preview or execution. Skip SSH option values, including a literal `--`,
  and keep remote arguments separate.
- Preview and execution share sorted, deduplicated selection. Preview resolves
  routes without generating ssh_config, invoking ssh, reading a script or opening
  the vault. Serialize only explicit route fields.
- Never connect automatically to a missing name. Validate every requested group,
  including required and excluded groups, before any host can run.
- Reuse tenant settings and SSH base arguments within a group invocation. ssh and its
  jump hosts read a private snapshot of the configuration in the runtime directory
  (0600), removed when the run ends, so a regenerated ssh_config cannot redirect queued hosts.
  Prepare every selected host, including askpass, before starting any command.
  Keep the failing host in preparation diagnostics. After launch report failures
  per host. A single captured target inherits redirected input only. Group jobs
  share one master prompt, refuse SSH questions and get no stdin except scripts.
- [Script mode](docs/cli.md#running-a-script-from-stdin) reads once. Give each
  host an independent reader over the bytes and force ssh -T to override RequestTTY.
- Retain output in fixed-size blocks and encode incrementally. Release each
  NDJSON result after writing it. Start one deadline per host after acquiring a
  worker slot. Share it between the SSH settings probe, the command and
  draining its output. Exec owns the output pipes so a normal exit starts
  no grace period. Keep watching for cancellation until EOF. On timeout or
  interruption, signal ssh, then kill it and stop reading after the grace
  period. Preserve output already captured.
- Handle signals once per command or copy before tenant selection. Share the
  context with script input, vault access, probes and every host. Stop waiting
  for a blocked stdin read on cancellation. Read the master on a nonblocking
  terminal and restore echo before returning. Resolve targets even after an
  interrupted script read so unstarted hosts take the normal result path.
  Use the local wait status to tell whether a signal killed ssh. After login
  ssh can catch a signal and exit 255, so Exec tracks whether it sent a
  signal. Cancellation while draining output after ssh exits leaves its status intact.
- Pass uncapped terminals directly to ssh or scp. Copy redirected output through sx.
  Keep the first write error separate from the command status and drain the
  failed stream to EOF so the child can finish. EPIPE cancels the run.
  Serialize pipe writes per descriptor and poll
  for space in bounded intervals. Keep pipe writes within PIPE_BUF and use
  MSG_DONTWAIT for sockets. Never change the caller's shared descriptor flags.
  On Linux, reopen output pipes via `/proc/self/fd` with O_NONBLOCK so a competing
  writer cannot turn a ready poll into a blocking write. When reopening is
  unavailable, guard the inherited pipe like a terminal, without the extra
  terminal drain time. Keep the gate until the in-flight write returns.
  Bound waits for streaming text by the host's cancellation plus the grace period.
  Buffered results share only the run's cancellation and grace period.
  Route sx diagnostics through the bounded writer even when ssh inherits
  the terminal directly. Serialize both terminal streams through one gate
  since /dev/tty can alias a different device path. A blocked terminal write
  keeps its own buffer and holds the gate in a goroutine until the kernel
  returns, so cancellation can end the command without interleaving writes.
  Killing ssh can consume the entire grace period. Allow buffered terminal
  results up to 500 ms more across both streams, reserving the last 50 ms
  for final diagnostics. Poll for at most 150 ms between chunks. A host timeout
  has a separate 50 ms limit for its last writes. Each limit includes time
  spent waiting for the terminal gate.
- For comparison, hash both complete streams before truncation or
  [output filtering](docs/cli.md#compact-output).
  [Comparison](docs/cli.md#comparing-results) also needs exit, timeout, truncation
  and local error. Keep retained data until grouping finishes.
- Exit 255 cannot distinguish transport failure from a remote exit. Derive only
  an untrusted hint from the first 4 KiB of unfiltered stderr. Keep run-wide
  errors off stdout for [machine readers](docs/cli.md#machine-readable-failures).
- For copies, bind all routes, policies and vault entries to one inventory.
  Share a private SSH snapshot and give each host its own deadline. Pass scp
  operands after `--`. Stage atomic files beside their destination. Upload
  through SSH with an exact byte count, a separate commit line and explicit
  confirmation. Never retry an unconfirmed replacement automatically.
- Cancel `ssh -G` probes with the same process-group and terminal rules as commands.
  The TUI cancels outstanding probes on shutdown and waits for active password
  probes to release their children before exiting.
- Give each command or copy a private process group unless stdin is a
  terminal. Forward cancellation to the group. Observe leader exit
  without reaping (Linux waitid, macOS NOTE_EXIT) to reserve the group ID
  through output drain. On cancellation kill survivors as soon as the leader
  exits. A normal exit alone must leave jump hosts time to finish.
  With a terminal on stdin, keep sx and its child in the same shell job so
  SIGTTIN and Ctrl+Z stop both and `fg` resumes both. Never signal the
  shell job. On Linux pin visible descendants with pidfds before
  signaling the leader and skip processes that moved to another group.
  On macOS a saved PID cannot safely identify an orphan after PID reuse.

## TUI

### Input and rendering

See [Host list](docs/tui.md#host-list) for the keys, search syntax, forms and menus.

- Bubble Tea v2 and Bubbles share typed events, commands and a native cursor.
  Keep keyboard releases separate from key presses. Ultraviolet interprets escape
  sequences inside bracketed pastes, so encode the body as hex at the terminal
  reader and decode it in the input filter. Keep the opening and closing events
  in order to detect a change of focus during a paste. Disable framework input
  tracing because it sees unmasked password keystrokes.
  Hold ambiguous Escape or Alt+[ for up to 250 ms to recognize a split paste
  marker. Distinguish Alt combinations from subsequent typing at 20 ms. Bound
  the whole prefix to one second and clear it on client takeover.
- Route input to the overlay before interpreting commands. A command may arrive
  in the same key event as the following text. Translate Russian layout only for
  the command, then dispatch the remaining runes as typed. The prefix arrives as
  a control byte. Keep the form, prompt, session and search text unchanged.
- Only active search can submit a typed address. With marked hosts, Enter first
  leaves search and the next Enter opens the marked hosts. The list and double-click use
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
socket 0600). If the path exceeds the local Unix socket limit, both client and server
use `/tmp/sx-server-<uid>/<sha256>.sock` with the hash of the full original socket path.
They require a real directory owned by the effective user with mode 0700.

Serialize the socket check and server startup with an exclusive directory lock.
The first client keeps the lock until the first server reply or disconnect
so its initial command line takes effect before another client sends an open
request. Clients waiting for the lock time out after five seconds.

Without a server, sx starts `sx <args>` again with `SX_ROLE=server` in its own session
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
- Control lines: TUI -> server `detach <id>` (prefix `d`), server -> TUI `open <json>` (tui.Options),
  shown like the start options unless a window is open; an attach whose `open` line exceeds
  `CtlLineMax` (1 MiB, what the TUI reads) is refused before it replaces the client.
  Resize the PTY before `attached <id>`. Recheck its size and replay mouse and
  cursor modes on every attachment. Order `input <hex>` with these notifications
  so a new client cannot finish an old gesture. Honor detach only for the active
  attachment ID. Client frames on the socket stay unchanged.
  On `away` the TUI reuses the last frame and suspends load sampling. The
  Bubble Tea v2 renderer parks its ticker when idle and keeps the pty in raw mode.
- Client switches and input writes share a lock separate from output. Relay the opening
  paste delimiter immediately to record the focused target. Keep the body until its
  closing delimiter. Use `paste-canceled` for an interrupted paste so an empty
  paste remains distinct. Drop queued login input on the first
  attach or disconnect event for a client switch. An earlier authentication
  event may already have submitted input to the running pane.
  Report an oversized paste as `paste-overflow` in the same stream. Discard
  incomplete login batches before replay so Enter cannot submit a partial line.
- The client is detached by prefix `d`, another client, or its terminal closing (it just
  exits); it resets the modes and says why. The TUI exiting ends the server.
- The server writes to the client under its lock, each write with a 10 s deadline: a client
  whose terminal hangs is dropped instead of stopping the TUI's output and every attach.

### Restore

See [Restoring tabs and panes](docs/restore.md) for settings, reconnect order and
saved text. Keep the following constraints in `internal/resurrect` and the TUI.

- Storage: `~/.local/state/sx/resurrect/snap-<UTC 20060102T150405.000000000Z>.age` (0600, dir
  0700, atomic writes; sorting by name = save order). If the clock moves backwards,
  advance the filename past the latest timestamp and keep the actual time in the layout.
  Age uses the earlier of the filename timestamp and mtime. JSON, `version: 1`, encrypted with age to an
  X25519 identity in `~/.config/sx/session.key` (0600, created on the first save, never
  overwritten by a concurrent sx), kept apart so a copy of the state directory alone cannot be
  read. A key with group/other access is refused; without a key nothing is restored.
- A save skips the write when the newest snapshot has the same content (ignoring the time).
  Restore takes the newest snapshot that decrypts and is valid. If it skips a broken file,
  the next save writes a fresh snapshot even when the layout is unchanged. After every save,
  including one that wrote nothing, sx deletes snapshots older than `restore_days` and then
  the oldest beyond `restore_max_mb` in total. It keeps the last saved or recovered layout,
  or the newest file before the first save or restore.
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
  tenant. Allocate the lowest free positive number. Close gaps on tab closure
  only with `renumber_tabs: true`. The menu spans all tenants.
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
- The focused input or pane marks a cursor cell with a zero-width APC before clipping.
  `View` removes the mark and sets the real cursor position, shape and blink in `tea.View`.
  Bubble Tea v2 owns the alternate screen, focus tracking, mouse mode and synchronized
  updates on supporting terminals. The output adapter leaves keyboard and width modes
  untouched across client changes. Exit and detach restore autowrap and cursor style.
- Local shell (`!` in the list or the split pick, prefix `c`): `$SHELL` (else `/bin/sh`) on its
  own pty as a session like ssh's (`Request.Local`): logged in at once, no askpass in its
  environment (ssh started in it asks on its own terminal), nothing saved, no history; label
  `local`. It ends like an interactive ssh session: exit closes the pane.
- ssh runs with `TERM=xterm-256color` (what the emulator understands), not the outer TERM.
- Robustness: cell content with non-graphic runes (C1 controls glued to a grapheme) becomes
  `\ufffd` before rendering, links with control characters are dropped; the emulator's query
  answers go to the pty through a bounded queue and are dropped when it is full, so a flood
  never blocks Write and the redraw. Reserve space for the previous pipe write
  when queuing keys and pastes. After a rejected write or lost paste, refuse
  further keys and pastes for each affected live pane until it can accept Ctrl+C.
  Enable DECAWM on entry and reattach.
  The renderer temporarily disables wrapping around ordinary corner cells and
  rows with ambiguous widths. At the margin a combining mark needs autowrap
  enabled to attach to the final cell.
- Extend the last printed cell across adjacent reads when a grapheme keeps its
  width. Preserve the cursor, pending wrap and share masking. A control
  sequence or grid resize ends the run.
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
  at hard breaks and the selection end. For a wide glyph that fills the row,
  arm the emulator's pending wrap. If it needs to wrap one column early,
  record the shorter row so copying skips the unused cell.
  Retain a wrap across prefix edits until the write or erase reaches its
  boundary. Either half of a wide cell counts as touching that boundary.
  Move wrap marks with full-width row shifts, including alternate-screen scrolling.
  Discard affected marks when only part of each row moves.
- Clear selection on input to the pane, screen changes, resize or close. Scrolling
  alone preserves it. For clicks outside panes use release coordinates and reject
  drags, allowing one cell of horizontal movement.
- Inside tmux use `load-buffer -w -` with a fallback to `load-buffer -`.
  Outside tmux send OSC 52 in one write. Bound external clipboard commands to 2 s.
  Validate remote OSC 52 selection and base64, ignore queries and clears, and cap
  the decoded data at 1 MiB. Queue only the latest copy with the output notification
  so the writer never blocks. Number local and remote copies at creation. Commands
  run concurrently and hidden panes deliver late, so stale copies must never win.
  Apply a Unison copy result only if it still matches the most recent completed
  copy attempt. A queued OSC 52 request can still be waiting in a hidden pane.

## Auto-save

See [Connecting](docs/tui.md#connecting) for outcomes and [jump hosts](docs/ssh-config.md)
for saved routes. The TUI saves new addresses on login. Non-TUI commands never add them.

- "Logged in" = ssh reported `Authenticated to ...` (sx adds `-E <log> -o LogLevel=VERBOSE`; the
  log is 0600 in the runtime directory). Lines that only appear because of LogLevel=VERBOSE are
  hidden; everything else (host-key warnings, errors, banners) reaches the terminal unchanged.
  So a host is saved even if the session drops after login (`reboot`, exit 255), but not on
  access denied or an unreachable host. If the user set `-v/-q/-E/-y/LogLevel`, the criterion
  is an ssh exit code other than 255.
- Keep the naming and collision rules in [HostsFile.FreeName](internal/config/hostsfile.go).
  Derive the name from the requested name or host and nonstandard port.
  Persist the login, port, identity and supported jump settings.
- Pass each `-i` argument unchanged to ssh. Apply stored key path restrictions
  in the host form and before auto-save, so a failed save leaves both the
  destination and any new jump host out of the inventory.
- If the address (user, host, port) is already saved and `-i`/`-J` do not contradict it, the
  saved host is used and no duplicate is created.
- Default `ConnectTimeout`: sx runs `ssh -G` once per connection (also used to detect a live
  ControlMaster) and adds `-o ConnectTimeout=15` only if that shows none is in effect, so a
  host's own option, the user's `-o`/`~/.ssh/config` always win; a failing `ssh -G` (old ssh)
  adds nothing. Not applied to a ProxyJump's own hop (its sub-ssh doesn't inherit `-o`).
- The TUI, `sx run`, `sx target -- command` and `sx cp` share the same `ssh -G`
  check for `ServerAliveInterval`. Add `-o ServerAliveInterval=10` only when the
  probe succeeds and reports no positive interval. An explicit zero is
  indistinguishable from the default. With `ServerAliveCountMax` 3, ssh detects
  a dead connection in about 30 seconds even when the command produces no output.
- A reused ControlMaster produces no authentication log entry. With auth watching
  enabled, wait for the first output of an interactive session. Stop a silent
  session after `muxWait` (15 s) and report a failed login because ssh can wait
  indefinitely on a dead master.
  Remote commands over a master still attach immediately.
- Collect batch failures until the last attempt. Restore owns its own summary.
- Offer to store a manually entered password only after ssh exits.
- `-J` with a tenant host name is replaced with its alias; a foreign single address is saved
  as its own host (reusing a compatible one) and linked as `jump`; a multi-hop list (`a,b`) is
  passed through but not saved, with a warning in the status line. Check the saved
  gateway chain under the configuration lock before saving a new host. Do not
  persist a single qualified jump alias as a literal gateway address. An ad-hoc address without
  a tenant jump runs without `-F` (the user's `~/.ssh/config` applies).
- Resolve `-J` lists and qualified aliases during session preparation. Keep the
  effective hops in the session chain for preview and password lookup. Only
  the first hop inherits its own gateways. Recheck a typed list route before starting
  the session. Keep the inventories used for jumps across tenants in the private
  snapshot, even if a concurrent edit changes the shared aliases.
  Pass the explicit list to OpenSSH
  with saved names replaced by aliases. Only the selected tenant supplies passwords.
- Check direct includes against the qualified aliases used by each route or
  shared snapshot. Evaluate `Host` patterns locally and only accept `Match all`
  among match blocks. Use the generated config if coverage is incomplete.
- When generated aliases are in use, take a private snapshot for literal destinations
  and literal `-J` addresses before probing SSH. Exclude matching short and qualified
  aliases, even if the shared file changes later. Reject any name needed both as
  a literal and as a route alias. The files are private to the session and removed when ssh exits. Includes of
  the generated file through a glob or another file are not covered.
- A changed login or port on a password jump also uses a private configuration.
  A Match block enables public keys for that alias and login before the generated
  password default. A port-only override applies to the alias throughout the route.

## Principles

1. **No SSH implementation.** `ssh` runs as a child process with an argv array.
2. **`~/.ssh/config` is not broken.** One `Include` line (with a backup and a TUI confirmation).
3. **No plaintext secrets on disk**, nor in argv, logs or the environment of ssh and its
   children (`SX_MASTER` is read and removed at start).
4. **No network** except the ssh that sx starts and the share server, which listens
   (on loopback by default) only while a share exists.
5. Never interpolate SSH arguments into a local shell command. Launch ssh
   directly, keeping explicit local shell sessions separate.
6. Atomic writes (temp + fsync + rename), files 0600, directories 0700.
   For linked settings and inventories, stage the file beside the resolved target,
   keep the external directory mode and recheck the target before renaming.
   Publish a new tenant's initial inventory by exclusive rename (or a hard link on
   older systems) so it cannot replace a concurrent save. Every
   read-modify-write of a hosts.yaml or the vault holds an exclusive `flock` on
   `~/.config/sx/.lock`, so several sx processes (a TUI, `sx run`, `sx cp`) never lose
   each other's changes. History writers hold an exclusive `flock` on the tenant state
   directory across appends and rewrites because the history file can be replaced.
   Deletion holds the configuration lock through history cleanup so another edit
   cannot reuse the name while its old records are being removed.
   Alias refreshes share a lock on the configuration directory.
   When a write is needed, reload under an exclusive lock and hold it through
   publication of `ssh_config`.
   Check host list selections against a fresh inventory before starting the batch.
   Pin the selected routes to this inventory for queued logins, SSH aliases and vault bindings.
   If a target or jump address matches a saved host, use one
   inventory for private SSH aliases and vault bindings. Under the lock, recheck the
   matched jump route before saving a new host and the target address before
   storing a password typed during login.
   To replace an inventory, `writeInventory` then locks the
   tenant directory exclusively. History recording takes only a nonblocking shared
   tenant lock to check the original login and jump chain and append the record.
   It skips the entry if an inventory write is in progress.
7. The master password is typed in the TUI or, for `run`, `cp` and `-- command`, on the
   terminal; without one only `SX_MASTER`, removed from sx's environment at start. Never
   from arguments or stdin.

## Tenants

See [Configuration](docs/configuration.md) for paths, tenant settings and alias
resolution. Keep hosts and history separate per tenant. The vault and master
password span all tenants. Runtime sockets and logs need a private directory.
Use [ValidateTenant](internal/config/tenants.go) and [Host.Validate](internal/config/host.go) for
tenant and host names.

- `-t` overrides `current` in `config.yaml`. An absent file or key selects `global`.
  Only the TUI falls back to `global` if the saved tenant cannot be resolved.
  Commands, previews, copies and listings share one check before using the tenant.
- Migrate only if an old tenant `default` exists and both `global` and the shared
  vault are absent. Creating a named `default` or removing `global` alongside it
  sets a permanent `.keep-default` marker in the configuration directory to skip
  migration. Recheck under the configuration lock before moving anything.
  During migration, `tenants/default` and
  `~/.local/state/sx/default` are renamed to `global` and `current` is updated. After that
  `default` is an ordinary name. Defer the rename if an invalid setting prevents saving
  a change from `current: default`.
- Prefix numeric `tenant.name` aliases with `_`, which cannot start a tenant name.
  Reserve all qualified aliases before offering unique short names. Exclude
  numeric short names too. OpenSSH can read abbreviated and hexadecimal IPv4
  addresses as well as dotted decimal.

## Connection presets

See [Connection defaults and presets](docs/configuration.md#connection-defaults-and-presets).
Tenant defaults and named presets in hosts.yaml let people and scripts use the same
login and jump chain for a new address or a saved host. `HostsFile.ResolveHost` merges
defaults, assigned preset and explicit host fields. Editing and auto-save keep the source
fields separate. Listing, alias generation and jump validation use resolved hosts.
A request can overlay one named preset, then explicit SSH arguments win. The name follows
the request through detach, retry and restore. A tenant's default jump exempts itself.
Password entries can include a binding to the login address in the encrypted vault.
A one-off login change disables password reuse and storage for that destination.

## Host model

See the [host example](docs/hosts.example.yaml) and [configuration example](docs/config.example.yaml).
`options` must not contain `ProxyCommand`, `LocalCommand`, `PermitLocalCommand`,
`KnownHostsCommand`, `Match`, `Include`.

The config tests decode both examples with known fields only, validate the hosts
and check the documented defaults. Update them whenever a key changes.

## Command policy

See [Configuration](docs/configuration.md#command-policy) for the rules. `internal/config`
validates and evaluates them, `prepare` attaches the rules of the destination to the session,
and `run`, `cp`, `-- command` and `--dry-run` check them for all hosts before the vault or
ssh is used. The TUI does not check them. A new way to run a command without the TUI must
call `app.CheckRun` or `Session.CheckCopy`. Issue 81 also covers future work on agent keys,
signed policies, TUI confirmation and an audit log.

## Passwords (vault + askpass)

See [Configuration](docs/configuration.md) for vault use. Keep the shared age
file encrypted with scrypt. `vault.Data` holds per-tenant passwords and optional
login bindings. The first password can create the vault. Enforce the 12-character
minimum and three prompt attempts. Keep the master in memory until exit or lock.

- Keep decrypted data cached only while the master and file identity match.
  Compare inode, mtime and size because atomic replacement can preserve both
  mtime and size. Cache hits save roughly 0.5 s CPU and 256 MiB
  per subsequent connection. Give callers a copy and replace the cache on save.
  Every path that forgets the master must call `vault.Forget`. A generation
  change prevents in-flight decrypts or saves from repopulating the cache.
  Serialize scrypt for opens and saves with a separate runtime file lock.
  Wait up to 2 minutes and release the workspace to the OS before unlocking,
  including on a wrong password. Commands and copies acquire the lock in the
  caller and run the derivation in a goroutine. On cancellation, release the
  lock and exit without waiting for scrypt or caching its result. Keep
  `PR_SET_DUMPABLE=0`. Purge deleted hosts and tenants on the next vault write.
  Verify a tenant deletion against a complete directory listing. Verify a host
  deletion against a readable inventory, including for linked tenants.
- Bind a password entered in the TUI to the login address resolved from the
  form or displayed host. Recheck that address under the configuration lock
  before updating the vault, including after the first master password prompt.
- Unlock an existing vault before renaming any host. Under the configuration lock,
  recheck the original host and any replacement password's address. Drop orphaned
  entries against the old inventory. Bind both names before publishing the new one.
  Remove the unused entry last, so either inventory has its password after interruption.
  Serialize tenant deletion with the whole rename, including the history update.
- askpass: `ssh` runs with `SSH_ASKPASS=<sx>`, `SSH_ASKPASS_REQUIRE=force`, `SX_ASKPASS_SOCK`,
  `SX_ASKPASS_TOKEN`. The `sx` binary started by ssh with these variables acts as the askpass
  client. It sends its parent PID with the token and prompt. OpenSSH forks the client
  directly, so sx answers each exact `user@hostname` password prompt once per ssh
  process. For identical prompts, choose the least-used matching credential.
  Break ties in login order, from the first jump to the target.
  Retries and other questions go to the TUI or to `/dev/tty` for `run`, `cp` and
  `-- command`. Without a terminal sx refuses them.

## Code layout

```
cmd/sx              main.go for start flags, askpass mode by env and TUI start
                    run.go, command.go, cp.go, list.go and preview.go for commands without the TUI
                    run_flags.go, run_validate.go and run_prepare.go for sx run before ssh starts
                    run_exec.go, run_writers.go and run_report.go for its hosts, output and exit code
                    run_pipe.go and run_tty.go for bounded writes to pipes, sockets and terminals
                    compact.go, diff.go and json_output.go for formatting results
                    serve.go for the detached server and attaching to it
internal/app        request.go and address.go for parsing a target and its ssh options
                    prepare.go, session.go, start.go, prompt.go and output.go for a session in the TUI
                    result.go, save.go and record.go for its end, auto-save and history
                    exec.go and copy.go for ssh and scp without the TUI, sample.go for load
                    selection.go, preview.go and policy.go for choosing hosts and command policy
                    hosts.go, tenants.go, presets.go, vault.go, lock.go and admin.go for stored data
internal/tui        tui.go for the model, run.go for the start, update.go for the message loop
                    listkeys.go and listactions.go for list keys, openreq.go for open requests
                    search.go, menus.go, passwords.go, help.go and view.go for the host list
                    tabs.go and taborder.go for tabs, tabbar.go and tabmenu.go for showing them
                    open.go and sessions.go for the life of a pane, prefix.go for prefix commands
                    panes.go, panetree.go and paneresize.go for pane layout, panerender.go for drawing
                    mouse.go and selection.go for the mouse
                    term.go, termcontrol.go, termgrid.go and hist.go for terminal emulation and scrollback
                    terminput.go, termsel.go and termview.go for its input, selection and drawing
                    conn.go for login, guests.go for guest panes, form.go and overlay.go for windows
                    share.go, share_screen.go, restore.go and stats.go for session services
internal/server     detach: the background server and the attaching client
internal/share      read-only HTTP access of an agent to shared panes
internal/resurrect  resurrect.go for saving and loading encrypted snapshots of tabs and panes
                    snapshot.go for their content, key.go for the key file, prune.go for limits
internal/config     host.go, hostsfile.go and presets.go for the host model and its validation
                    policy.go for command policy, tenants.go for tenants
                    settings.go and prefix.go for config.yaml
internal/sshconfig  sshconfig.go for keeping the generated ssh_config in sync, generate.go for its text
                    private.go for private configs, include.go for ~/.ssh/config
                    import.go for importing hosts, args.go for quoting
internal/vault      age storage
internal/askpass    askpass server and client
internal/runner     ssh on a pty, ssh option parsing, log watch (Authenticated to)
internal/sysstat    load of the local machine and of a host through the ControlMaster
internal/history    connection log
internal/termstartup keep the tmux server out of package initialization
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
make metrics         # AGENTS.md limits (override the test baseline with METRICS_BASE=<ref>)
make test vet cross  # unit tests, vet, linux/darwin amd64/arm64 (CI also: -race)
make it              # Docker integration: bastion (key) -> target (password), pty, TUI;
                     # tmux.py: a remote tmux (TMUX_VERSIONS, default "apt 3.7c 3.8":
                     # Debian's package and releases built from source) with prefix
                     # passthrough, mouse, OSC 52 and focus events;
                     # restore.py: tabs and panes back after a restart, restore: false
                     # it-screen renders PTY frames for pane and layout status checks
```

For `make metrics`, fetch the latest `origin/main` first. CI uses the first parent of the
checked-out commit (the target branch for a PR merge commit).

Without a local Go: `make GO="docker run --rm -i -u $(id -u) -v $PWD:/src -w /src
-e GOCACHE=/tmp/c -e GOMODCACHE=/tmp/m -e GOFLAGS=-buildvcs=false golang:1.26-alpine go"`.

## Risks

| Risk | Mitigation |
|---|---|
| Auto-save clutters the list | saved only after login; no duplicates by address; ctrl+d |
| An agent reaches too much | `SX_MASTER` gives every stored password and tenants do not restrict; keep production out of the agent's sx and share sessions read-only |
| An agent runs a wrong command | optional `policy` in `hosts.yaml` for `run`, `cp` and `-- command`. The same OS user can edit it or call ssh |
| sx binary replaced | root-owned install, checked by diagnostics |
| Master password brute force on vault.age | scrypt, at least 12 characters |
| OpenSSH < 8.4 | diagnostics; password hosts are not supported |
| askpass answers the wrong prompt | exact `user@hostname` match, once per ssh process |
