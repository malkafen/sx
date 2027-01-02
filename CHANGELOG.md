# Changelog

User-visible changes of sx. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
versions follow [Semantic Versioning](https://semver.org/). Changes up to 0.45.2 are in the git
history.

## [Unreleased]

### Added

- Limit parallel uploads with `sx cp -P` or `--parallel`.
- Select `sx cp` destinations with `-g`, `--regex` and the group filters from `sx run`.
- Upload one file to selected saved hosts with `sx cp --hosts`.
- Show byte counts on stderr with `sx cp --progress`, including with `--json`.
- Save the previous file with `sx cp --backup` before replacement.
- Prevent overwrites even with concurrent writers using `sx cp --no-clobber`.
- Verify SHA-256 before replacing the destination with `sx cp --verify`.
- Upload a regular file atomically with `sx cp --atomic`.
- Download one file atomically with `sx cp --atomic`.
- Report copy and preview results on stdout with `sx cp --json`.
- Preview uploads and downloads offline with `sx cp --dry-run`.

### Changed

- Building sx from source now requires Go 1.26 or newer.
- Use Charm v2 for the terminal interface and its input handling.
- Recognize xterm Shift+Delete separately from Alt+Insert and forward keypad divide as `/`.
- Keep split paste markers together. On terminals that send a single byte for Escape,
  the key can take up to 250 ms to respond. With detach enabled the paste limit is 16 MiB.

### Fixed

- Refresh SSH aliases before group uploads with `sx cp`.
- Clarify group copy policy, timeout and reporting rules in the CLI guide.
- Report `interrupted` when a single-host `sx cp` is cancelled during vault unlock.
- Exit 2 when a group copy is interrupted during vault unlock.
- Resolve local directory symlinks before `..` in `sx cp` download paths.
- Report an occupied local backup name during `sx cp --dry-run --backup`.
- Bound blocked `sx cp` summary, preview and JSON output when a timeout is set.
- Cap large Unison wait durations before conversion and reject infinite values.
- Report a blocked progress write after a completed `sx cp` transfer as a timeout.
- Report `progress_failed` when `sx cp` replaces the file but cannot write progress.
- Require the source to end at the reported size before committing atomic uploads.
- Preserve the access time on downloads with `sx cp --verify -p`.
- Reject misplaced `--json` and option-like group paths before starting `sx cp`.
- Check complete pane and layout messages across partial redraws in `make it`.
- Cancel tenant deletion if the tenant directory changed during confirmation.
- Keep the inventory error visible when a long path fills the host list status line.
- Keep host additions, copies and pastes from recreating a missing inventory or tenant.
- Stop Ctrl+X SSH imports from recreating a removed inventory or tenant.
- Select the host pasted with `p` even when the current filter hides it.
- Keep late terminal replies out of the shell after an early detach or server disconnect.
- Keep the attached client's filter when several terminals start sx at once.
- Keep the current tenant when a host list selected from a menu no longer exists.
- Preserve long runs of text after Alt+] before an eight-bit paste.
- Offer Ctrl+D only for saved presets so cancelling a new preset leaves the inventory untouched.
- Keep connection defaults and presets from recreating a removed inventory.
- Preserve text typed after Alt+] when an eight-bit paste arrives in the same read.
- Keep text past 512 characters when adding or editing hosts, including pasted group lists and notes.
- Preserve leading and trailing spaces in unchanged host notes when saving the form.
- Keep both the Alt key and the pasted text when an eight-bit paste immediately follows Alt+].
- Keep the focused pane’s multi-input mark visible even when a status fills a narrow tab bar.
- Use the first listed pane in Unison help examples even after the original pane closes.
- Forward Alt+[ from an attached client even when the next paste marker arrives in parts.
- Close a local shell that exits with code 255 and report its exit status without a reconnect prompt.
- Release pane screens and stop their output watchers when sx quits.
- Keep Alt keys, typed text and the following paste when the decoder times out.
- Distinguish SSH-only confirmations from those that include local shells when closing or quitting.
- Keep OSC 52 clipboard replies out of panes when the terminal pauses between Base64 lines.
- Accept Russian-layout shortcuts for choosing key or password authentication in the host form.
- Recognize Russian-layout Ctrl keys when the terminal omits the physical key in a CSI-u report.
- Keep combining marks on their base character at the right edge of a pane.
- Preserve accents and joined emoji in pane output and copied text across separate reads.
- Preserve wide characters at pane edges and omit padding when copying wrapped text.
- Keep wrapped text joined when copying after a program edits the start of a row.
- Cancel a pending mouse click when a menu scrolls so the release cannot select a different item.
- Cancel a pending mouse click when a dialog opens or closes so the release cannot select another tenant.
- Keep Enter in the same input burst as a login cancellation from reconnecting.
- Skip the master password prompt if the login was cancelled while checking a remembered password.
- Keep the full command typed or pasted after two prefix keys during login.
- Keep long lines typed during login. Skip incomplete batches and pastes with a warning
  when the pane input queue fills up.
- Reject duplicate SSH options in the host form instead of silently keeping the last value.
- Avoid duplicate SSH Include lines and extra backups when two sessions confirm the same addition.
- Preserve the next shell command when quitting sx right after startup or detaching.
- Show and select a newly added or copied host when a list filter hides it.
- Preserve the full name of a pasted host when it is available in the target tenant.
- Restore the attached terminal when the client receives SIGHUP, SIGTERM or SIGINT.
- Skip pending CPU samples while sx is detached.
- Cancel a pending dd or yy when selecting a host with the mouse.
- Require two fresh clicks to connect after the host list changes while the mouse button is held.
- Warn and pause input if a pane cannot accept a key or paste. Ctrl+C resumes input.
- Keep the cursor aligned after terminal hyperlinks containing UTF-8 text.
- Skip pending OSC 52 clipboard writes after another job takes over the terminal.
- Keep a delayed Unison copy result from replacing the status of a newer copy.
- Keep incomplete bracketed pastes from absorbing input from a new client.
- Let sx exit or detach after a foreground handoff without changing the new job’s terminal settings.
- Skip the final redraw after the shell reclaims both output streams so a rendering panic
  cannot stop sx during exit.
- Allow startup and reattachment when the runtime path is too long for the server socket.
- Start askpass even when both the runtime directory and `TMPDIR` make the socket path too long.

## [0.50.2] - 2026-12-29

### Changed

- Give the reconnect row a consistent dark red background and show common SSH errors in plain language.

## [0.50.1] - 2026-12-29

### Fixed

- Show disconnect and retry errors only in the affected pane. After 3.5 seconds the red row keeps the host name and the reconnect and close keys.

## [0.50.0] - 2026-12-29

### Added

- Add the optional `ssh-with-sx` agent skill for Unison, offline previews and authorized SSH commands and file transfers.
- Limit `sx run`, `sx cp` and `sx target -- command` per tenant, group or host with an optional `policy` in `hosts.yaml`. A denial exits 3.
- Detect lost connections with SSH keepalives in `sx run`, `sx target -- command` and `sx cp`. Limit a whole copy with `sx cp -T` or `--timeout` (exit 124).

### Changed

- Shorten TUI hints, the text and help for agents in Unison and the missing master password error, so hints fit 80 columns.

### Documentation

- Show how to compare kernel versions on four simulated servers in a browser.
- Explain how private SSH configurations affect TUI list logins and system includes.
- Show how to use sx with or without an AI agent in the README and on the documentation home page.
- Show keystrokes in the terminal demo, including how to stop sharing a pane.
- Document tenant and host name limits and how sx names new connections.

### Fixed

- Preserve links to shared `config.yaml` and `hosts.yaml` files when saving settings or hosts.
- Bound cancellation and timeout waits when several processes write to the same full output pipe.
- Check the login route before saving a new address or offering to store a manually typed password.
- Keep the selected SSH aliases if another process removes the Include while sx prepares a connection.
- Keep the host list, filter and marks if a loaded `hosts.yaml` disappears before login.
- Finish moving host history before another process can reuse the name or remove the tenant.
- Refuse to save a password from a host form or ctrl+p if the host address, login or port changed.
- Keep checked SSH jump hosts on the prepared route across concurrent edits in any tenant.
- Ignore clicks on preset and group suggestions so they cannot open a hidden host.
- Report the module version for installations built with `go install`.
- Avoid parsing unchanged inventories twice when updating SSH aliases.
- Keep the bottom-right corner of the host list and dialogs when shrinking the terminal.
- Show `p resume` while the Unison share is paused.
- Keep the focused multi-input mark visible in narrow panes while a Unison reader is active.
- Report the current pane size, visible rows and cursor in Unison after an idle resize.
- Hide host list shortcuts taken by the configured prefix and explain the conflict in F1 help.
- Show that Esc clears an active host filter before clearing marks or leaving the pane picker.
- Accept a saved host named `--exclude` as a separate value of `--hosts`.
- Report a saved password when the following update to `hosts.yaml` fails.
- Warn when a tenant switch cannot be saved for future commands.
- Preserve tabs in unchanged notes and SSH options and flag ambiguous edits to tabbed values.
- Reject stale changes to connection defaults and presets, including preset deletions.
- Cancel a pending ctrl+d or `dd` deletion if the host or its inherited settings changed.
- Keep the saved password when another sx writes to the vault during a host rename.
- Keep a tenant named `default` and its passwords together when you remove `global`.
- Keep passwords when another tenant's directory or inventory is temporarily unavailable.
- Check selected hosts and jumps before opening any connection from a stale host list.
- Discard stale marks when refreshing the host list so that a replacement host cannot inherit them.
- Stop the Homebrew tap update if a release archive has no checksum. Thanks to @Pybsama.
- Reject a missing selector value before `--` in `sx run` before starting SSH.
- Keep explicit DNS destinations independent of generated tenant aliases with a saved jump or a direct SSH Include.
- Open only the double-clicked host even when a filter hides marked hosts.
- Show the load error of a tenant's `hosts.yaml` when switching to it with Tab, Ctrl+T or the tab menu, instead of an empty host list. Thanks to @jay23606.
- Keep saved tabs when deleting a tenant named `resurrect`.
- Preserve hosts saved by another sx during the first start.
- Reject extra YAML documents in `config.yaml` and `hosts.yaml` so a save cannot discard them.
- Keep `config.yaml` readable when restore settings refer to YAML anchors in other settings.
- Update `current` after renaming the legacy `default` tenant to `global` even if moving its history fails.
- Reject fractional `version` and `port` values in `hosts.yaml` instead of truncating them.
- Fall back to `global` in the TUI for an invalid `current` even when the directory exists.
- Report validation errors in SSH options, presets and policy rules in a stable order.
- Reject stale host edits when another sx has changed the same host.
- Preserve semicolons in SSH option values when saving a host in the TUI.
- Keep clicks on different hosts from connecting after a filter or tenant change.
- Cancel a pending `dd` or `yy` in the host list when the prefix is pressed.
- Leave a dangling `~/.ssh/config` symlink intact when adding the Include.
- Keep unrelated `# Added by sx:` comments when removing the SSH Include.
- Escape double quotes in other paths when rewriting an SSH Include.
- Preserve each SSH config backup when adding the Include several times in one second.
- Quote the Include path when the sx configuration directory contains spaces.
- Check whether SSH config includes apply to saved hosts and jumps before relying on their aliases.
- Recognise relative paths to the generated SSH config when checking or removing an Include.
- Keep aliases from symlinked tenant directories when refreshing another tenant.
- Preserve apostrophes inside file names and variable values in SSH option lists.
- Quote a leading `#` or unmatched apostrophe in single-argument SSH options and preserve literal apostrophes on import.
- Keep quoted socket paths intact when importing `LocalForward` and `RemoteForward`.
- Warn when importing a host skips extra SSH forwards, environment settings or certificates.
- Bound waits for paused terminal output after a signal or host timeout without changing SSH terminal detection.
- Leave echo and line editing intact when interrupted at startup, even on a terminal that ignores color queries.
- Stop local `Match exec` children when a signal or timeout cancels an SSH configuration probe.
- Keep remote stderr in compact text and diff output when writing to stdout fails.
- Pass `--exclude --` through in remote commands and SSH arguments.
- Avoid a prefix-only line before the group output limit notice.
- Avoid an extra blank line before the `--only-failed -M` truncation notice.
- Answer the ANSI operating status query in a pane with the standard `CSI 0 n` response.
- Count double and triple clicks only within the same tab and pane.
- Keep wrapped text together when copying after full-screen scrolling, inserting or deleting lines.
- Keep concurrent history entries during host renames and deletions.
- Leave incomplete history intact when renaming or deleting a host.
- Protect recovered layouts from future-dated damaged snapshots during cleanup.
- Restore the last saved layout even after the clock moves backwards.
- Save an unchanged layout again if its snapshot or key disappears.
- Serialize SSH alias refreshes so an older inventory cannot overwrite a newer one.
- Keep explicit target and jump addresses and their passwords together when saved hosts change during login.
- Skip group changes if a saved name was reassigned during login.
- Avoid recording a finished session against a reassigned host name.
- Allow key authentication when overriding a password jump host login.
- Stop reporting a new address as saved when another sx saved it during the login, and a jump host as saved when the save failed.
- Keep the first `HostName`, `User` and `Port` in each imported SSH host block, as OpenSSH does.
- Reject empty policy lists and invalid entries such as `cp_paths: [null]` that could lift a restriction.
- Keep explicit addresses from taking settings of a saved host with the same name. Names that are IP addresses no longer get a short SSH alias.
- Prefix numeric SSH aliases with `_` and omit numeric short aliases so saved hosts cannot redirect IP addresses.
- Resolve saved host names in `-J` lists such as `gate,inner` in the current tenant, also in `--dry-run`.
- Use stored passwords throughout `-J` lists and show the full route and vault use for lists and qualified aliases in `--dry-run`.
- Reject port 0 in explicit addresses before connecting or showing a preview.
- Accept `-i` paths with spaces or quotes for explicit addresses and report when the TUI cannot save them.
- Write multi-argument SSH options such as `IPQoS: "af21 cs1"` as separate arguments, so one host cannot break all connections.
- Drop stale SSH aliases when `sx -l`, `sx cp`, `sx run` or a tenant switch in the TUI fails to load a tenant.
- Preserve literal `#` in `SetEnv` values and single paths with spaces in `UserKnownHostsFile`.
- Stop commands, copies and listings from switching to `global` when the last tenant cannot be determined. Use `-t` to choose one.
- Limit peak memory when several sx processes open or save the vault at once.
- Let `sx cp` download several files from the same host with stored passwords, including through a jump host.
- Run hosts in preview order with `sx run -P 1`.
- Handle signals while reading a script or unlocking the vault in commands and copies, and report unstarted hosts as `not_run` in `sx run` JSON.
- Report a failing `ssh -V` in the diagnostics as an error of ssh instead of a missing ssh.
- Correct the keyboard guide for Ctrl+Y, help during search and the tenant tab.
- Distinguish exact saved aliases such as `node` and `Node` in command policy while keeping address checks case-insensitive.
- Cancel the split picker when its destination tab closes.
- Recognize remote paths containing newlines in `sx cp` and apply the copy policy to them.
- Select the first match when reattaching with `sx -f` even if another row was selected.
- Keep carriage returns outside CRLF in group output, including at the `sx run -M` limit.
- Keep Enter from submitting a filter as an address when reattaching with `-f` or an unknown host name.
- Check the tenant before reading `sx run --script -` and leave `global` uncreated if the script is invalid.
- Generate a valid `LocalForward` so OpenSSH can read all aliases in the example configuration.
- Accept `--` before a single saved host name starting with a hyphen in `sx run --script -`.
- Keep a leading `--` in the remote command for `sx run` selections and policy checks.
- Match OpenSSH login, port and jump selection for combined or repeated options in previews and connections.
- Reject misplaced `sx run` options such as `-T5`, `-M=64k` and `--json` after a target before starting ssh.
- Keep all bytes that fit `sx run -M` when malformed UTF-8 follows the limit.
- Keep draining ssh and scp output after a failed write in `sx run`, `sx target -- command` and `sx cp`, report the error once and exit 1.
- Preserve the destination of `RemoteForward` in the generated SSH configuration.
- Keep the full bad flag value in usage errors when the value contains ` for `. Thanks to @Anshieee.
- Apply the per-host `sx run -T` deadline to the SSH configuration probe and command startup.
- Stop local ProxyJump processes on timeouts and signals in noninteractive `sx run`, `sx target -- command` and `sx cp`.
- Report failed writes of `sx run -g` and `sx -l` text output and exit 1.
- Keep draining `sx run -T` output for slow readers after ssh exits and report a timeout if output is still pending at the deadline.
- Stop queued hosts when `sx run` gets SIGINT, SIGTERM or SIGHUP and report them as not run.
- Report `interrupted` in `sx run` JSON and NDJSON when a signal stops the local ssh process.
- Stop ssh, start no further hosts and remove the askpass socket when the output pipe of `sx run` closes.
- Let deadlines and signals stop `sx run` even when a reader keeps stdout or stderr open without reading.
- Keep the hosts of a group run on the addresses and jump hosts they had at its start when the configuration changes.
- Keep the same destination and jump hosts for every file in one `sx cp` when the inventory changes.
- Clear `connection lost` from the tab bar and the host list after 3.5 seconds. The pane keeps it until closed or reconnected.
- Abort the remaining batch when Esc or no closes a connecting `PromptConfirm`, as for other SSH prompt kinds.
- Separate truncation diagnostics from stderr payload in `sx run -M`, including `--script` and compact modes.
- Keep passthrough, scroll and status hints visible when a long guest mark is shown in the tab bar.
- Let the Unison agent-access dialog scroll in short windows, so the full share command remains reachable.
- Keep copied selection text stable after pane shrink and line clear operations.
- Queue open requests from another terminal while a modal window or login is active, instead of dropping them.
- Return exit 1 for closed output pipes in `sx -l` and `sx -l --json` instead of terminating with SIGPIPE.
- Reject `--exclude --` as an accidental command separator; use `--exclude=--` for a literal group name.
- Clear stale search state after saving via `Ctrl+A` and `Ctrl+Y`, so Enter cannot reconnect with the old typed target/options.
- Keep Enter in multi-word host search from starting a connection with trailing words as a remote command.
- Allow Esc to close overlays and Ctrl+Q to quit even while the host list asks to enlarge a tiny window.

## [0.49.0] - 2026-12-20

### Added

- Identify `sx run` failures with `error_kind` and `stage` in JSON and NDJSON.
- Limit `sx run` output with `--only-failed`, `--summary` and `--tail N`.
- Run the same shell script on one or more hosts with `sx run --script -`.
- SSH guides for split panes, parallel commands, jump hosts, read-only agent access and CI.

### Changed

- Reject blank remote commands and trailing `--` with exit 64.
- Clarify how to quote remote command arguments containing spaces or empty strings.
- With `sx run --json` or `--ndjson`, a run-wide preparation failure ends stderr with a JSON object.
- Group runs stop before remote execution if any host fails local preparation.
- Report SSH diagnostics for exit 255 as optional `ssh_hint` values in JSON and NDJSON.
- Run `sx run --script -` without a pseudo-terminal even with `RequestTTY force`.
- Esc on the host list returns to the last viewed tab in the current tenant. Press ctrl+q to quit.

### Fixed

- Keep the focused multi-input indicator visible when a guest tab has a long name.
- Allow saved host names starting with a hyphen in commands, previews and copies.
- Reject explicit empty or blank tenant names in all modes.
- Empty group lists in `sx run` exit 64 before host resolution.
- Repeated `-g` or `--groups` in `sx run` exit 64 instead of keeping only the last list.
- Clarify how `sx -l` matches literal substrings and how to filter by exact group membership.
- Stop `sx run` before connecting if another option takes `--dry-run` as its value or preview flags conflict.
- Preserve redirected stdin for a single target with JSON, NDJSON and compact output.
- Dismiss the Unison scope menu when its panes change so it cannot offer a dead link.
- Reject unknown groups in `sx run -g` and `--and` before connecting.
- Close the Unison link window and restore mouse control when the shared pane or tab closes.
- Unison shows fresh output after resume, keeps paused text hidden and closes pending waits on revocation.
- Refresh generated SSH aliases when listing hosts after manual edits to `hosts.yaml`.

## [0.48.0] - 2026-12-17

### Added

- Compare group results in text or JSON with `sx run --diff`.
- Run on exact host lists with `--hosts` and filter selections with `--and` and `--exclude`.
- Select saved hosts by full name with `sx run --regex 'web[0-9]+' -- uptime`.
- Preview targets, jump chains, presets and vault use with `sx run --dry-run`.
- Type `+` after a target in the search line to see the current tenant's groups.
  Tab completes the first match.
- Per-tenant SSH defaults and named presets for user, port, key and jump hosts.
  Configure them with ctrl+t and select one with `@name` or `--preset name`.

### Changed

- Moving through large host lists is faster, and filtering uses less memory.
- CLI targets and copies require exact saved names. Use an IP, `user@host` or
  `host:port` for a new address. Partial names no longer connect automatically.
- Scrolling a long input at its end keeps flag emoji intact and the cursor visible.
- Host forms scroll with the focus and keep validation errors visible. On narrow
  terminals, titles fit the frame and search, fields and prompts keep the cursor in view.
- Host key fingerprints wrap to fit the window. PgUp and PgDn page through long
  SSH questions without moving the input.

### Fixed

- Avoid a race between resizing the terminal and closing it when the TUI exits.
- Exit status no longer covers the final line of command output.
- Shrinking and expanding an idle pane keeps its output and cursor position.
- Copying text from a pane keeps line breaks and spaces at the right edge,
  including in scrollback.
- Pasting with ctrl+v refreshes the host list and selects the best match.
- A delayed ctrl+v stays in its original field and blocks submission until it finishes.
- Host search ranks an exact name first. Enter and double-click connect to the
  selected row even when another host matches the filter exactly.
- Ignore inline comments when importing `~/.ssh/config` so they cannot add
  spurious hosts or change connection settings.
- Keep the selected host when a background session ends.
- Marks follow renamed hosts and clear on deletion. A missing marked host can no
  longer be dialed as a new address.
- Quitting sx now skips process groups of completed commands. Their group IDs
  may already belong to another session.
- Reconnecting a pane never treats a deleted saved host name as a new address.
- Password save prompts wait for open forms and ssh questions, even when several
  sessions end together.
- Import `ProxyJump` routes in one pass even when gateways appear later in `~/.ssh/config`.
- Scroll mode handles fast key sequences in order and passes text after `q` to the live session.
- A queued switch to the host list now schedules a layout save as soon as it runs.
  Pane output alone no longer makes sx check every tab for layout changes.
- The search hint now shows whether Enter connects or returns to the host list.
- If the newest snapshot is damaged, sx saves the recovered layout again before
  cleanup can discard the only readable copy.
- Keep all groups when reopening and saving a long host form.
- Ctrl+a keeps the SSH user, port, key and jump options from the search line.
- Show `not this one` when multi-input excludes a focused guest marked in its own tab.
- Keep the focused pane's multi-input indicator visible while zoomed.
- Keep the lower-right corner of the host list and dialogs visible after a resize
  or a switch from a session.
- Keep the search line, form cursor and mouse targets aligned in short windows.
- Esc at a host key prompt stops the remaining restore attempts.
- A short SSH alias such as `lab.web` can no longer redirect a connection to
  another tenant's host when `web` exists in `lab`.
- Switching tabs by keyboard cancels a pending split just like clicking a tab.
- An empty target in a command can no longer select the only saved host of a tenant.
- Keep the active tab visible when the tab bar overflows.
- Keep host filters separate from SSH commands when opening selected or marked
  rows. Restore the full search line after a failed login to a saved host.

## [0.47.0] - 2026-12-16

### Added

- Guest panes can be pinned: prefix `G` opens the guest list to pin the chosen pane in every
  session tab, also in tabs opened later, until it is chosen again in the `G` list.

### Fixed

- The `⧉` guest mark in a tab label no longer touches the first letter of the tab name; a
  pane pinned in every tab no longer marks every tab with `⧉`.

## [0.46.0] - 2026-12-16

### Added

- Exact words in the search line and in `sx -l`: `'prod` matches only hosts that contain
  "prod" as is; `'prod web` also matches `web` fuzzily.
- Guest panes: prefix `g` shows a pane of another tab, also of another tenant, on the right of
  the current tab, e.g. an AI agent next to the servers it gives instructions for. The pane
  keeps working in its own tab and can be a guest of several tabs (`⧉`); `x` hides it again.

### Changed

- The first label of the tab bar, the host list, shows the current tenant instead of `sx`.
- Showing a tab, splitting, zooming or closing a pane no longer blinks: when that resizes
  running programs, sx keeps the last picture until they have redrawn (at most 0.2 s).
- The status `restored N tabs · C of Q panes connected` goes away after a few seconds also when
  some panes did not connect, instead of staying until the next status.
- Prefix `;` goes back to the last tab also when it is in another tenant: after prefix `w` to
  a tab of `app1`, `;` returns to the tab of `global` and `;` again to `app1`.

### Fixed

- `sx` command lines given while panes are restored wait for a question of an earlier one
  (such as creating a tenant) instead of opening over it.
- An ssh question of a session that ended closes with it instead of staying open and holding
  back the questions of other sessions.
- An ssh question that comes while a form or the master password window is open waits until
  it closes instead of replacing it and losing what was typed.
- Keys typed right after a key that opens a window (prefix `,` and the new name, `?` and `q`)
  go to that window instead of the session or the host list.
- `sx run -g web -- grep -- -x` is no longer a usage error: after `-g`, a `--` inside the
  command is not taken for a target separator.
- `-J` naming a host of the tenant works also when the target is a saved host: sx passes
  the tenant's alias, so the jump resolves even when another tenant has a host of the same
  name (its short name is then not in ssh_config).
- A read of a shared pane that overlaps a pause gets 423 instead of text written during the
  pause.

## [0.45.3] - 2026-12-13

### Fixed

- A pane whose host dropped off the network no longer stays frozen: sx adds
  `ServerAliveInterval=10` unless one is set, so after about 30s the pane shows
  "connection lost (timeout)" with reconnect and close.
- A host reached over a live ControlMaster connection that went dead no longer opens a black
  pane that ignores keys: the session waits for the first output and after 15s of silence
  reports "no answer over the ControlMaster connection".
- Opening several marked hosts reports every host that did not connect, not only the last one:
  more than one failure shows in a `not connected` window.

[Unreleased]: https://github.com/malkafen/sx/compare/v0.50.2...HEAD
[0.50.2]: https://github.com/malkafen/sx/compare/v0.50.1...v0.50.2
[0.50.1]: https://github.com/malkafen/sx/compare/v0.50.0...v0.50.1
[0.50.0]: https://github.com/malkafen/sx/compare/v0.49.0...v0.50.0
[0.49.0]: https://github.com/malkafen/sx/compare/v0.48.0...v0.49.0
[0.48.0]: https://github.com/malkafen/sx/compare/v0.47.0...v0.48.0
[0.47.0]: https://github.com/malkafen/sx/compare/v0.46.0...v0.47.0
[0.46.0]: https://github.com/malkafen/sx/compare/v0.45.3...v0.46.0
[0.45.3]: https://github.com/malkafen/sx/compare/v0.45.2...v0.45.3
