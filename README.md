# sx: SSH manager for humans and AI agents

**sx** is an SSH connection manager and terminal UI for Linux and macOS that works the same
for a person at the keyboard and for an AI coding agent (GitHub Copilot CLI, Claude Code,
Codex, Cursor, Aider, or any script). One static Go binary on top of the system OpenSSH.

- **For humans:** type an address, log in, and the host is saved. Hosts are grouped into
  tenants (projects, clients), passwords live in an encrypted vault, and sessions open in
  tabs and panes with a prefix key, as in tmux, but without tmux; sx keeps running in the
  background when its terminal closes (`sx` attaches again), with host load and uptime in
  the tab bar.
- **For AI agents and automation:** the same saved hosts from the command line with plain
  or JSON output, no terminal needed: list hosts (`sx -l --json`), run a command on a host or
  in parallel on a group (`sx run -g prod --json -- df -h`), copy files (`sx cp`). Jump hosts
  (bastions), keys and vault passwords are applied by sx; the agent never sees a password.

![sx: six hosts in panes with multi-input, a search, agent access, a group command through jq, top](docs/demo.gif)

## Why

Agents and scripts struggle with SSH: interactive password prompts, unknown host keys,
ProxyJump chains, a TTY that is not there. sx keeps the hosts, the way to reach each of them
and the secrets in one place, and gives both a person and an agent the same short names:
`sx web1` opens a session in the TUI, `sx run web1 -- uptime` runs a command and returns its
exit code. A failed login never waits for input, so an agent does not hang.

## Install

With [Homebrew](https://brew.sh) (macOS and Linux):

```sh
brew install malkafen/tap/sx
```

Or download a binary from the [latest release](https://github.com/malkafen/sx/releases/latest)
(linux and darwin, amd64 and arm64):

```sh
os=$(uname -s | tr A-Z a-z); arch=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
curl -fsSL "https://github.com/malkafen/sx/releases/latest/download/sx_${os}_${arch}.tar.gz" | tar xz sx
sudo install -m 755 sx /usr/local/bin/sx
```

Checksums are in `checksums.txt` of each release. With Go 1.25+:
`go install github.com/malkafen/sx/cmd/sx@latest`.

Requirements: OpenSSH 8.4 or newer (`SSH_ASKPASS_REQUIRE`), a terminal.

## For AI agents

Tell the agent (in `AGENTS.md`, `.github/copilot-instructions.md`, `CLAUDE.md` or a prompt):

```md
Servers are reached with `sx` (never plain ssh/scp):
- `sx -l --json [-t tenant] [filter]` lists the hosts: name, address, groups, note, jump.
- `sx run [-t tenant] HOST -- CMD` runs a command; the exit code is the command's.
- `sx run [-t tenant] -g GROUP --json -- CMD` runs it on every host of a group in parallel:
  [{host, exit, stdout, stderr, duration_ms, timed_out, truncated, error}]; `--ndjson` gives one
  such object per line as soon as each host is done.
- `sx run -T 60 ...` stops the command after 60 seconds (exit 124); use it for anything that
  may not end by itself (`tail -f`, a stuck package manager); `-M 64k` keeps the first
  64 KiB of stdout and of stderr of each host, so a large log does not flood the context.
- `sx cp [-t tenant] [-r] SRC HOST:PATH` / `sx cp HOST:PATH DST` copies files.
- Exit 2 means sx could not run the command (unknown host, master password needed); 255 is ssh.
```

For a server where a person types every command and the agent only watches, the person
shares the session with prefix `A` and hands the agent a read-only link (see Agent access
below).

- Nothing waits for an answer without a terminal: an unknown host key or a password that
  is not stored fails at once with a message on stderr.
- Hosts with a stored password need the vault's master password: set `SX_MASTER` in the
  agent's environment (sx removes it from its own environment at start and passes passwords
  to ssh only through askpass), or keep such hosts out of the agent's reach.
- The agent and the person share the same hosts and history; `sx -l` shows what the agent
  may reach, `-t` keeps clients or environments apart.

## Usage

```
sx [-t tenant] [-f filter] [-n name] [-g groups] [target [ssh options]]
sx [-t tenant] target [ssh options] -- command
sx -l [--json] [-t tenant] [filter]
sx run [-t tenant] [--json|--ndjson] [-T time] [-M size] [-P n] (target [ssh options] | -g groups) -- command
sx cp [-t tenant] [-r] [-p] source... target
```

`sx -h`, `sx run -h` and `sx cp -h` give a short help with examples. A usage error prints one
line and the `usage:` lines, e.g. `sx run: unknown option -x`; exit 64.

```
sx                                   open the TUI (last tenant, first start: global)
sx -t lab                            open tenant lab (created after a confirmation)
sx deploy@10.0.1.15 -p 2222          connect at once; saved after a successful login
sx -t lab -n web1 deploy@10.0.1.15   save under the name web1
sx -g prod,web deploy@10.0.1.16      save in the groups prod and web
sx -t lab db1 -J bastion             through the saved jump host bastion
sx -t lab web1 -- uptime             run a command once, no TUI, exit with its code
sx web                               a saved host whose name contains "web", if it is the only one
sx -l -t lab prod                    list the hosts of lab matching "prod"
sx -l --json                         the same as JSON, for scripts and AI agents
```

A target that is not a saved host name connects to that saved host only if exactly one name
contains it (case-insensitive). With several matches sx opens the list filtered by it and
connects to none; use `user@web` for a new address.

A new address is `[user@]host[:port]`, IPv6 as `[addr]:port`; sx passes the port to ssh as
`-p`, and an explicit `-p` wins over the port in the address.
If `@` is present, the user must be nonempty and cannot contain another `@`.
The `-l`, `-p`, `-i`, and `-J` SSH options each require a value.
SSH options go after the target; sx options such as `-n` go before it.

Groups are set when the host is saved: `-g prod,web` on the command line, or `+prod +web`
(also `+prod,web`) after the address in the search line, e.g.
`deploy@10.0.1.16 -p 2222 +prod +web`; the `+` words are not passed to ssh. They apply only
after a successful login. If the target is a saved host (by name, or the same address) the
missing groups are added to it. `-g` cannot be used with a command (`--`).

### Running a command

`sx [-t tenant] target [ssh options] -- command` runs the command once and exits: no TUI,
ssh's output goes straight to stdout and stderr, stdin is passed on, and the exit code is
the remote command's (255 for an ssh error). It works without a terminal, so scripts and
agents can use it:

```sh
sx -t lab web1 -- df -h /
sx web -- systemctl is-active nginx || echo down
sx web1 -- 'cat > /tmp/motd' < motd.txt
```

- The target resolves as above; several matches fail instead of opening the list.
- With a terminal ssh questions (host key, password) and the master password are asked in
  it; without one they are refused at once, so an unknown host key fails instead of waiting.
  Hosts with keys and known host keys work.
- A host with a password from the vault needs the master password: on a terminal it is asked,
  without one (cron, CI, an AI agent) it is taken from `SX_MASTER`, else the command fails with
  exit 2. sx removes `SX_MASTER` from its environment at once, so ssh, the remote side and
  local shells never see it, and the passwords reach ssh only through askpass. Keep it out of
  shell history and logs, e.g. `SX_MASTER=$(secret-tool lookup sx master) sx web1 -- uptime`.
- A new address is not saved; `-n`, `-f`, and `-g` are rejected. The tenant must exist.
- Exit code 2 (with a message on stderr): sx could not run the command, for example because
  of those flags, several matches, an unknown tenant, or a master password needed without a
  terminal. Other command-line usage errors exit 64.
- Use `-t` for a full-screen program: `sx web1 -t -- htop`. The outer TERM is passed on.

`sx run` is the same for one host (`sx run web1 -- uptime`) and adds a group and JSON:

```sh
sx run -g prod -- systemctl is-active nginx    # every host in prod, 10 at a time (-P n)
sx run -g web,db --json -- df -h /             # [{host, exit, stdout, stderr, duration_ms, timed_out, truncated, error}]
sx run --json web1 -- cat /etc/os-release      # one host as JSON, exit code of the command
sx run -T 30s -g web -- journalctl -fu nginx   # stop it after 30 seconds on each host
sx run -M 64k --json -g web -- cat /var/log/syslog   # the first 64 KiB of each output
sx run --ndjson -g prod -- apt-get -s upgrade  # a JSON line per host as it is done
```

- `-g` takes the saved hosts in any of the groups, by name; each line of their output comes
  with the host name in front (`web1 | active`), stderr to stderr. stdin is not passed on and
  ssh questions are refused; the master password, if a host needs the vault, is asked once
  on a terminal or taken from `SX_MASTER`.
- Exit code: the command's for one host; for a group 0 when every host exited 0, else 1 with
  `sx: 2 of 5 hosts failed: web2 (exit 3), db1 (exit 255)` on stderr; 2 when nothing ran.
- `--json` prints the results after all hosts are done, in the order of the names.
  `--ndjson` prints each result on one line as soon as its host is done, in the order they
  finish, so a slow host does not hold back the others; the exit code is the same. stdout and
  stderr are JSON strings: bytes that are not UTF-8 become `�`, so binary output needs the
  text form (or `base64` on the host).
- `-T` / `--timeout` (`30` seconds, `90s`, `5m`) stops ssh on a host that is not done in time:
  SIGTERM, SIGKILL 2 seconds later. Its exit is 124, `sx: web1: timed out after 30s` on stderr,
  `"timed_out": true` in JSON, with the output it gave so far. ssh closes the connection, but
  a remote command that neither reads nor writes may go on running on the host; to be sure,
  also limit it there: `sx run -T 70 web1 -- timeout 60 ./job`.
- `-M` / `--max-output` (`65536`, `64k`, `1m`) keeps the first bytes of stdout and of stderr
  of each host (cut at a whole UTF-8 character) and drops the rest; the command runs to its
  end. The cut is reported as `sx: web1: stdout cut at 64 KiB` on stderr (`web1 | sx: …` for a
  group) and as `"truncated": true` in JSON.
- Options of `sx run` go before the target or `--`. A `--json` (or `--ndjson`) after `--`
  (`sx run -g prod -- cat /etc/passwd --json`) is a usage error instead of text output; to pass
  it to the remote command, quote the command: `sx run -g prod -- 'lsblk --json'`.
  `--tenant`, `--groups`, `--parallel`, `--timeout`, `--max-output`, `--json` or `--ndjson`
  among the ssh options after a target are an error too, and so are `-T 30` and `-M 64k`
  there (ssh's `-T` would run `30` on the host).
- A saved host named `run` is reached as `sx -t tenant run`.

### Copying files

`sx cp` is scp with the saved hosts: a remote path is `host:path`, where host is a saved host
or the only one whose name contains it. Jump hosts, users, ports, keys and vault passwords
work as for ssh; without a terminal the master password comes from `SX_MASTER`.

```sh
sx cp ./app.tar.gz web1:/tmp/          # upload
sx cp -r db1:/var/log/nginx ./logs     # download a directory
sx cp -t lab a.conf b.conf web:/etc/   # several sources, a unique part of the name
```

One remote host per copy; a local path with a colon is written `./a:b`. `-r` copies
directories, `-p` keeps times and modes. The exit code is scp's, 2 when sx could not run it.
A host named `cp` is reached as `sx -t tenant cp`.

### Listing hosts

`sx -l [--json] [-t tenant] [filter]` prints the hosts of a tenant and exits, no terminal
needed. The filter is the same fuzzy match as the search line (name, address, groups, note);
hosts are sorted by name, the best match first with a filter. The table has `NAME ADDRESS JUMP GROUPS NOTE`; `--json` gives an array
of objects with `tenant`, `alias` (the `ssh_config` alias, so `ssh lab.web1` works too),
`address`, `name`, `host`, `port`, `user`, `identity`, `jump`, `auth`, `groups`, `note`,
`options` and `last_used`. Passwords are never printed.

```sh
sx -l --json -t lab | jq -r '.[] | select(.groups | index("prod")) | .name'
```

In the TUI:

| Key | Action |
|---|---|
| ↑ ↓ / `j` `k` | move in the list |
| ← → / `h` `l`, PgUp PgDn | a page up / down |
| `g` / `G`, Home / End | first / last host |
| `/` | search: filter by name, address, groups, note while you type, the best match first and selected; Enter goes back to the list with the filter, Esc clears it. A typed `[user@]host[:port] [-p ..] [-i ..] [-J ..] [-n name] [+group ..]` (or a line with no match) connects on Enter, `-n` saving a new address under that name; the search line is cleared when the connection starts and comes back if the login fails |
| Enter | connect to the selected host |
| `!` | a local shell (`$SHELL`, else `/bin/sh`) in a new tab; while choosing the host of a split, in the new pane |
| Space | mark hosts; Enter then opens all marked hosts as panes of one tab |
| ctrl+a / ctrl+e / ctrl+d | add (without connecting) / edit / delete a host |
| `yy` / `dd` / `p` | vim-style: yank the host / delete it (confirm with `y`) and yank it / paste a copy of the yanked host into the current tenant |
| ctrl+p | set or delete the host password |
| Tab, shift+Tab | next / previous tenant |
| ctrl+t | tenants and vault: switch, create, delete, change or lock the master password |
| ctrl+x | import `~/.ssh/config`, add the Include to `~/.ssh/config`, diagnostics |
| F1, `?` | all keys |
| Esc | clear the filter, unmark, close a window, quit |

The list has the focus: letters do not filter, they are commands; press `/` first to type or
paste into the search line.

Command keys also work in the Russian layout: a Russian letter gives the command of the QWERTY
key it is on (`о` is `j`, prefix `т` is `n`, `ж` is `;`, `н` answers yes); keys that type an
ASCII character in both layouts keep it (`/` is shift+`\` in the PC ЙЦУКЕН layout). This covers the host
list, the keys after the prefix, menus, confirmations, help, scroll mode and an exited pane;
text (the search line, forms, sessions) is kept as typed.

`p` saves the yanked host at once, under its name or, if that is taken, a free one (`web1-2`);
switch the tenant with Tab first to copy a host into another tenant. The stored password is not
copied, and a jump host must exist in the target tenant. `dd` then `p` puts a deleted host back
(without its history). The register lives until sx exits.

Menus (ctrl+t tenants and vault, ctrl+x tools, the tab menu, the password menu) move with
↑ ↓ / `j` `k`, `g` / `G` jump to the first / last item, Enter chooses, Esc or `q` closes;
a menu longer than the window scrolls with the chosen item.
Text windows (help, import, doctor) scroll with `j` `k`, PgUp PgDn (`b` `f`), ctrl+u ctrl+d
and `g` `G`.

The USED column shows "open" for a host with a live session in any tab, otherwise how long
ago its last session ended.

In the add/edit form, auth is a key/password choice (space, ←/→, k or p select
it, no free text); Esc asks to discard changes if the form was touched.

How connecting works:

- A "connecting to …" screen is shown while ssh logs in; Esc cancels. Unreachable hosts fail
  after 15s by default; a `ConnectTimeout` in the host's options, in `~/.ssh/config` or
  `-o ConnectTimeout=…` wins.
- ssh questions (unknown host key `yes / no / fingerprint`, password, one-time codes) appear
  as TUI windows, one at a time: a question of another session waits until the shown one
  is answered, and one hidden by another window comes back. After a successful login the session opens in a new tab, and a new address
  is saved right away, together with a `-J` foreign jump address (a single `[user@]host[:port]`,
  not a multi-hop list) as its own host. When ssh asks the same question again (a wrong
  password or code), the window says `the previous answer was refused, try again`.
- A failed login keeps you in the TUI with the error in the status line, and nothing is saved.
  Errors stay in the status line until the next message; other messages (such as `saved …`)
  and slips of the prefix keys (`no key ^B q`, `no tab 3`) disappear after 3.5 seconds.
  While tabs are open a message shows for 3.5 seconds at the right end of the tab bar in place
  of the load, in plain muted text; a lasting error then stays there before the load (in the
  host list errors stay in its status line).
- A password typed by hand can be stored in the vault after the session with one key (`y`).

Load: the right end of the tab bar shows the uptime (`↑ 42m`, `↑ 5h`, from a day on `↑ 3d`) and
the CPU, memory and disk (`/`) use of the focused pane's host, read every 5 s, only for that
pane; the host list shows the uptime of this machine. A local shell reads `/proc` (on macOS the
system's own counters); an ssh session runs one
short command (`/proc/uptime`, `/proc/stat`, `/proc/meminfo`, `df -Pk /`) over its own connection: sx makes
every ssh session a ControlMaster on a socket in its runtime directory (or uses the
`ControlPath` of your ssh configuration), so there is no second login. Remote hosts
without `/proc` (macOS, BSD) show the disk only. Values from 70 % are yellow, from 90 % red. Prefix `i` hides
and shows the load; `stats: false` in `config.yaml` turns it off (and the ControlMaster with
it). Without the load the uptime stays: the focused pane is read once, then every 5 minutes. It reads `⌨ cpu 12% mem 43% disk 71% ↑ 3d`; on a narrow terminal the load gives way. The
`⌨` is the prefix: grey, lit while the prefix is armed (the next key is a command).

Binary output (`cat /dev/urandom`, a wrong file in `less`) cannot break the screen: control
characters in cells are shown as `�` and never reach your terminal, and sx turns the terminal's
autowrap off while it runs, so a character your terminal draws wider than sx expects cuts the
line at the edge instead of scrolling the tab bar away.

Tabs: one sx runs many ssh sessions. The host list is the first tab, a small `sx` tab with its
own colour; Enter on it opens every new session in its own tab. A tab bar appears at the top
while sessions are open, in calm tmux-like colours: dark text on copper for `sx`, on grey for
the current tab and the focused pane, on green for a message, on red for an error. Each session
tab shows `Z` while zoomed and `✓` / `✗`
once every session of the tab has exited (success / failure). Tabs belong to the tenant they
were opened in: switching to another tenant (Tab in the host list, `ctrl+t`, prefix `t`) shows
only that tenant's tabs and numbers them on their own (`1`..`n` per tenant), while the tabs of
the other tenants keep running unseen; the tenant menu shows how many tabs each tenant has
(`lab (2 tabs)`), prefix `w` shows the tabs of all tenants as a tree to switch to any of them (both list the
tenants in alphabetical order, the current one marked `●`),
and a tenant with open tabs or panes cannot be deleted. In a session all keys go to ssh
except the prefix (`ctrl+b` as in tmux; `prefix:` in `config.yaml` changes it; inside tmux
`ctrl+b b`, see below) followed by:

| Key | Action |
|---|---|
| `m` / `0` | the `sx` tab: host list (sessions stay open) |
| `1`..`9` | tab N of the current tenant; numbers stay when other tabs close (`renumber_tabs: true` closes the gaps) |
| `c` | a new tab with a local shell |
| `d` | detach: sx and its sessions keep running; `sx` attaches again |
| `n` / `p` (→ / ←) | next / previous tab |
| `;` / Tab | last used tab (again: back) |
| `,` | rename the tab |
| `%` / `"` | split: a new pane to the right / below; the host is chosen in the list (Space marks several) |
| ← ↓ ↑ → / `h` `j` `k` `l` | focus the pane in that direction, as in vim (with one pane ← → / `h` `l` switch tabs) |
| `ctrl` + ← ↓ ↑ → | resize the pane: move its border a cell that way, as in tmux |
| `alt` + ← ↓ ↑ → / `H` `J` `K` `L` | resize the pane by 5 cells |
| `o` | the next pane |
| `z` | zoom the pane to the whole tab and back |
| `x` | close the pane and its ssh session (confirm with `y`) |
| `&` | close the tab with all its panes |
| `s` / `a` | multi-input: mark the pane / all panes of the tab (again: unmark) |
| `A` | agent access: share the pane or tab read-only with an AI agent, link, pause, stop (see Agent access) |
| F12 | passthrough for the focused pane; plain F12 turns it off |
| `[` / PgUp | scroll mode: the history of the pane (PgUp also goes a page up) |
| `w` | tabs of all tenants as a tree: choosing a tab of another tenant switches to it, a tenant line shows its host list |
| `i` | the load of the focused pane's host in the tab bar: on / off |
| `t` | tenants (as `ctrl+t` in the list): choosing or creating one shows its host list |
| `ctrl+s` | save the tabs and panes now (see [Restoring tabs after a restart](#restoring-tabs-after-a-restart)) |
| the prefix again, `b` | send the prefix key itself to ssh, e.g. to a tmux with the same prefix run there (as tmux's `send-prefix`) |
| `?` | all keys |

Panes are parted by thin borders as in tmux; the border around the focused pane is green. Marked
hosts log in one after another, so ssh questions never overlap.

Resizing works as tmux's `resize-pane`: a resize key moves the nearest border of the focused
pane that lies that way, and more resize keys within 0.5 s need no prefix (`ctrl+b`, then
`ctrl+→` three times moves it three cells). A resize leaves the zoom. Or drag a border with the
left mouse button. Every pane keeps at least one cell; the sizes are saved with the layout. On
macOS `ctrl` + arrows switch Spaces by default: use `alt` + arrows or `H` `J` `K` `L` there.
Focus changes reach remote programs that request them, such as tmux with `set -g focus-events on`.
When sx runs inside tmux, enable `focus-events` in that tmux too.

Multi-input: keys typed in a marked (`≡`) pane go to every marked pane of the tab, e.g. the same
command on several servers. An unmarked pane still gets only its own input; the tab shows `≡`
while it has marked panes, and the right end of the tab bar while the focused pane is marked.

Passthrough: prefix F12 sends all keys, including the prefix, to the focused pane, useful for
tmux on the remote host. Plain F12 returns to sx keys. The setting follows the pane when you
focus another pane with the mouse; multi-input still applies. The tab shows `⇣` when its focused
pane has passthrough, and the bar shows `keys → web1 · F12 back`. It is ignored while a pane has
exited, and resumes if that pane reconnects. Enabling it leaves scroll mode; the mouse still
scrolls and selects as usual, but keys go to ssh even if the mouse enters scroll mode again.

Scrollback: every pane keeps the last 1000 lines that scrolled off its screen (not those of
full-screen programs such as vim or less). In scroll mode, unless passthrough is on, no key goes to ssh: ↑ ↓ / `k` `j` move
a line, PgUp PgDn / `b` `f` / Space a page, `ctrl+u` `ctrl+d` half a page, `g` / Home the top,
`G` / End the bottom; `q`, Esc, Enter or `ctrl+c` return to the live screen. New output does not
move the view. The position (`scroll 120/843`) of the focused pane is shown in the tab bar. Prefix commands still work; the mode stays with its pane.

sx takes the mouse in every terminal, inside tmux or not. A click on a tab in the tab bar shows it, a click on a pane
focuses it, a drag on a border between panes resizes them, a click on a host selects it and a double click connects (or opens it in the new
pane), and a click on a menu item (tenants, tools, tabs) chooses it. When the remote program
requests mouse reporting (for example tmux with `mouse on`, vim or htop), sx forwards mouse
events to it. Hold Alt while dragging or using the wheel to select text or scroll in sx instead;
sx's scroll mode also keeps the mouse for sx. Otherwise the wheel scrolls: the pane
under the pointer enters scroll mode and leaves it at the bottom, a full-screen program (vim,
less) gets ↑ ↓ instead, and the host list and help windows scroll. sx selects text in a pane
itself: drag with the left button; dragging past the top or bottom edge of the pane scrolls its
history, so lines that scrolled off can be selected too. A long line the pane wrapped is copied
as one line. The release copies the selection to the
clipboard (through tmux's buffer, which tmux 3.2+ passes on to the terminal, or OSC 52 outside
tmux, and `pbcopy` / `wl-copy` / `xclip` / `xsel` when present) and drops the highlight. A
double click selects and copies a word, a triple click
a line. The terminal's own selection is still there with its modifier: Shift-drag in tmux, xterm,
GNOME Terminal, Konsole and most Linux terminals, Option-drag in iTerm2, Fn-drag in Terminal.app
(or turn View › Allow Mouse Reporting off and on with Cmd-R).

Remote programs can also copy to the local clipboard with OSC 52, including vim/neovim yanks.
For remote tmux, set `set -g set-clipboard on`. sx ignores clipboard read requests and copies
larger than 1 MiB; set `osc52: false` in `config.yaml` to disable remote clipboard writes.

When the remote shell exits its pane closes, and the last pane closes the tab. When the shown
tab closes, its neighbour is shown, the tab on its right (the last tab: the one on its left);
with `close_to_last: true` the tab of the tenant shown last before it (if none was shown yet, e.g. after a restore,
its neighbour). The host
list comes only when the tenant has no tabs left. A remote command (`-- cmd`) or a failure keeps
the pane with its output until Enter. So does a dropped connection (ssh exits with 255 after
the login: the host went down, the network broke, sshd closed it): the screen stays as it was
and the pane says `web1: connection lost (timeout) · r reconnect · enter close` with ssh's
reason in short (`closed by remote host`, `timeout`, `broken pipe`, …). `r` connects to the
same host again, with the same options, in the same pane. Esc on the host list asks before closing open sessions.

Detach, as in tmux or dtach: sx runs in the background (a server on
`$XDG_RUNTIME_DIR/sx/server.sock`, the user's alone), the terminal only shows it. Prefix `d`
detaches, and so does closing the terminal: sessions, tabs and the unlocked vault stay. `sx`
attaches again from any terminal (another attached terminal is detached then). A terminal
that takes no output for 10 seconds (its connection hung) is detached too, so the sessions go
on and another terminal can attach. `sx web1`,
`sx -t lab` or `sx -f prod` with sx already running opens that in the running sx. Quitting sx
(Esc on the host list) ends the server and every session. sx started inside a local shell of
sx runs on its own, without the server. `detach: false` in `config.yaml` turns this off: then
closing the terminal (SIGHUP) closes the sessions without asking and restores the terminal; a
login still in progress is cancelled too, so its ssh does not outlive sx.

Sessions get `TERM=xterm-256color` whatever the outer terminal is (sx draws them itself), so
remote hosts without terminfo for e.g. `xterm-ghostty` still get colours and a terminal that `tput`, `less` and `vim` know.
The cursor in a session and in the search line is the terminal's own, as in tmux: it keeps
the shape and blinking set in the terminal (e.g. a blinking bar), and a program in the session
may change its shape (`vim` in insert mode); the shape is reset when sx exits or detaches.

### Agent access: an agent watches a session

On an important server you may want to type every command yourself and still let an AI agent
read what the screen shows. Prefix `A` opens the agent access menu:

- **share pane web1 with an agent** or **share tab 2 … with an agent, all its panes** (a pane
  split into that tab later joins). A window shows the command to give the agent; Enter copies
  it:

  ```
  Read-only access to my terminal in sx (lab: pane web1 in tab 2 web1): I run the
  commands, you see the screen. Start with:
  curl -s http://127.0.0.1:41523/<token>/
  ```

- While anything is shared the tab bar shows a red `◉ AI` block on every tab and on the host
  list (`◉ AI reading` for 2 s after each request of the agent, `◉ AI paused`), the shared
  tab's label is red with `◉`, the borders of shared panes are red, and the tab menu marks it.
- For every share: the link again, **pause** / **resume** and **stop**. Paused, the agent gets
  423; the lines written during the pause, and the screen lines it changed or added, read
  `[hidden: sharing was paused]` until they scroll away or the screen is cleared—what was
  already on the screen before the pause stays. Stop, closing the pane or tab,
  or quitting sx ends the share and its link (404); a reconnected pane stays shared. Shares do
  not come back after a restart. Detaching does not pause or stop them.

The access is read-only: there is no request that types into a pane. The agent reads with
plain GET requests; the address of a share answers with this help:

| Path | Answer |
|---|---|
| `…/<token>/` | help for the agent, the shared panes, the pause and the status codes |
| `panes` | `{shared, panes: [{pane, host, tab, state, cols, rows, seq}]}` |
| `screen?pane=N` | the screen as shown: `lines`, `cursor`, `alt` (a full-screen program), `seq` |
| `lines?pane=N&n=200` | the last n lines of history (1000 kept per pane) and screen |
| `lines?pane=N&from=L` | lines from number L; `next` for the next call (lines before it are final, the rest is the live screen), `skipped` (left the history unread), `reset` (the pane started again) |
| `wait?pane=N&seq=S` | waits until the screen changes from `seq` S and stays quiet for 0.5 s (`quiet=`), 30 s at most (`timeout=`, up to 120): `{seq, changed, state}` |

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

### Restoring tabs after a restart

sx saves its tabs and panes, like tmux-resurrect with tmux-continuum, and brings them back
the next time it starts, also after a reboot. What is saved: every tab with its tenant, number,
name and zoom, the splits of its panes with their sizes, the focused pane and the shown tab,
and for each pane how to connect again: tenant, host or address, ssh options, a local shell,
the multi-input and passthrough marks. Passwords are never saved, screen contents only
with `restore_text: true` (below).

- When: 2 seconds after the tabs or panes change, every 30 minutes, on prefix `ctrl+s`
  (`layout saved`, or `layout unchanged`), and when sx stops (quit, the terminal closing with
  `detach: false`, SIGHUP, SIGTERM, SIGINT). Closing every tab and then quitting saves an empty layout.
- Where: `~/.local/state/sx/resurrect/`, encrypted to the key `~/.config/sx/session.key`
  (created on the first save, 0600; without it nothing is restored). Old snapshots are
  deleted after 30 days or beyond 10 MB in all, the newest is always kept.
- At start sx opens the saved tabs (`restored 2 tabs`) with every pane as
  `web1: not connected · r reconnect · enter close`, then logs into them one after another
  through the usual connecting window (`connecting to web2 (2/5)`; host key questions and
  the master password as usual): the panes of the shown tab first, then the other tabs of
  the current tenant by number, then those of the other tenants, each tab's panes left to
  right, top to bottom. The shown tab is shown again if sx starts in its tenant. Tabs of a
  tenant deleted since join the current tenant (its saved hosts there say `host not found`).
  A failed login leaves its pane that way and goes on with the next; Esc, also at the master password, stops the rest.
  Local shells start again. At the end the status line says how it went:
  `restored 2 tabs · 3 of 3 panes connected`.
- A saved host deleted or renamed since is not tried as an address: its pane says
  `web1: host not found · r reconnect · enter close`.
- A pane that ran a remote command (`sx web1 -- reboot`) is never run again by itself: `r`
  runs it on purpose.
- A target on the command line that starts sx (`sx web1`), and `sx` command lines given
  while the panes log in, open after the restored panes, one after another.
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

### tmux on the remote host

A tmux started on the remote host in a pane works as in a plain terminal:

- **Prefix.** sx and tmux both use `ctrl+b` by default. Prefix F12 turns on passthrough for the
  pane: every key, the prefix too, goes to the remote tmux; plain F12 gives the keys back to sx.
  Or give one of them another prefix.
- **Mouse.** With `set -g mouse on` a click picks a remote tmux pane, a drag moves its borders
  and the wheel enters its copy mode; Alt+drag still selects text in sx.
- **Clipboard.** With `set -g set-clipboard on` a copy in the remote tmux (and an OSC 52 yank in
  vim or neovim) reaches the local clipboard (`osc52: false` in `config.yaml` turns it off).
- **Focus.** With `set -g focus-events on` programs in the remote tmux see the focus change
  when another pane or tab of sx, or another window, takes it.

```
# ~/.tmux.conf on the remote host
set -g mouse on
set -g set-clipboard on
set -g focus-events on
```

`make it` checks this against tmux 3.5a, 3.7c and 3.8.

## Files

```
~/.config/sx/config.yaml             last tenant, prefix, detach, stats, osc52, renumber_tabs, close_to_last, restore, share_listen
~/.config/sx/ssh_config              generated; `Include` it to use `ssh lab.web1`
~/.config/sx/vault.age               passwords of all tenants (age, scrypt)
~/.config/sx/session.key             key of the saved tabs and panes
~/.config/sx/tenants/<t>/hosts.yaml  hosts, no secrets
~/.local/state/sx/<t>/history.jsonl  connection history
~/.local/state/sx/resurrect/         saved tabs and panes (encrypted)
```

`config.yaml` takes `detach: false` (see Detach above), `stats: false` (see Load
above), `osc52: false` (disable remote clipboard writes, on by default), `renumber_tabs: true`
(closing tab 4 of 1-5 makes tab 5 the tab 4; off by default, so that a number always reaches
the same session), `close_to_last: true` (closing the shown tab shows the tab shown before it,
not its neighbour), `share_listen` (see Agent access above), `restore: false`,
`restore_text`, `restore_lines`, `restore_interval`, `restore_days` and `restore_max_mb`
(see Restoring tabs above) and
`prefix: ctrl+a` (also `C-a` or `^a`): any control key with a letter
except h, i and m, or with `\` `]` `^` `_` `@` or space.

A `config.yaml` that does not parse is reported at start and never written over: sx runs
with the defaults (and does not remember the last tenant) until it is fixed.

Commented examples: [docs/config.example.yaml](docs/config.example.yaml) (every key with
its default) and [docs/hosts.example.yaml](docs/hosts.example.yaml).

Inside tmux with the same prefix (tmux's `prefix` or `prefix2`) tmux takes the key first, so sx
is reached with tmux's prefix and `b`: `ctrl+b b` then the command, e.g. `ctrl+b b %`. sx sees
it runs in tmux and binds `b` to `send-prefix` in tmux's prefix table when `b` is free there;
when `b` is taken it falls back to the prefix twice (tmux's default `ctrl+b ctrl+b`). The help
(prefix `?`) and the messages show the right keys (`^B b`). Or give sx another prefix.

hosts.yaml can be edited by hand: sx rewrites ssh_config from it at start and before every
connection. While a hosts.yaml does not parse, the previous ssh_config is kept.
Adding the `Include` (ctrl+x) backs up `~/.ssh/config` first; when it is a symlink (e.g.
into a dotfiles repository) the file it points to is changed and the link stays.

The vault has one master password for all tenants (at least 12 characters). It is asked once
and kept in memory until sx exits; ctrl+t → "lock vault" forgets it. Secrets never go to
argv, environment or plain files: ssh gets the stored password through askpass.
Askpass uses a private runtime directory, falling back to the system temporary directory
when the socket path is too long.

## Build

```sh
make            # bin/sx
make test vet   # unit and TUI tests
make it         # Docker integration test (bastion with a key -> target with a password,
                #   a remote tmux, restored tabs; TMUX_VERSIONS="apt 3.7c 3.8",
                #   IT_SCRIPTS="it tmux restore")
```

Design notes and plans: [PLAN.md](PLAN.md). Contributor rules: [AGENTS.md](AGENTS.md).

License: [Apache-2.0](LICENSE).
