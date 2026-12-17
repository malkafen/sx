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
- **Together, in Unison:** share a session with an agent read-only; you type, it reads the
  screen, explains and suggests, and every command stays in plain sight.

![Select three hosts, type in all panes, send a read-only Unison link to an agent, pause and resume sharing, then approve a scripted agent running sx run and sx cp locally](docs/demo.gif)

## Why

Agents and scripts struggle with SSH: interactive password prompts, unknown host keys,
ProxyJump chains, a TTY that is not there. sx keeps the hosts, the way to reach each of them
and the secrets in one place, and gives both a person and an agent the same short names:
`sx web1` opens a session in the TUI, `sx run web1 -- uptime` runs a command and returns its
exit code. A failed login never waits for input, so an agent does not hang.

sx is one self-contained tool for both: the host list with ready connection settings, the
sessions, and a way to let an agent watch a session. Tabs and panes are there for working
with hosts; sx is not meant to replace tmux.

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
- Use exact saved names. For a new address use an IP, `user@host` or `host:port`.
- `sx run --regex 'web[0-9]+' -- uptime` selects full saved names in group mode.
- `sx run --hosts web1,web3 -- uptime` targets a list of exact saved names.
- `sx run -g prod --and web --exclude maintenance -- uptime` narrows a group by membership.
- `sx run --diff --json -g web -- nginx -v` groups hosts with matching output and status.
- `sx run --dry-run --json -g web -- uptime` previews targets, jumps and vault use offline.
- `sx run [-t tenant] HOST -- CMD` runs a command; the exit code is the command's.
- `sx run [-t tenant] -g GROUP --json -- CMD` runs it on every host of a group in parallel:
  [{host, exit, stdout, stderr, duration_ms, timed_out, truncated, error}]; `--ndjson` gives one
  such object per line as soon as each host is done.
- `sx run -T 60 ...` stops ssh after 60 seconds (exit 124 for one host, 1 for a group); the
  remote command may keep running, so also limit it on the host when needed, e.g.
  `sx run -T 70 web1 -- timeout 60 ./job`.
  `-M 64k` keeps the first
  64 KiB of stdout and of stderr of each host, so a large log does not flood the context.
- `sx cp [-t tenant] [-r] SRC HOST:PATH` / `sx cp HOST:PATH DST` copies files.
- Exit 2 means sx could not run the command (unknown host, master password needed); 255 is ssh.
```

- Nothing waits for an answer without a terminal: an unknown host key or a password that
  is not stored fails at once with a message on stderr.
- Hosts with a stored password need the vault's master password: set `SX_MASTER` in the
  agent's environment (sx removes it from its own environment at start and passes passwords
  to ssh only through askpass), or keep such hosts out of the agent's reach.
- The agent and the person share the same hosts and history; `sx -l` shows what the agent
  may reach, `-t` keeps clients or environments apart.

### Unison: you type, the agent watches

sx lets you and an agent work on the same session. Open it yourself and share the pane or
tab with prefix `A`: the agent gets a read-only link, reads the screen and the history,
explains the output and suggests commands, and you run them. Every command is in plain sight,
which suits servers where a mistake is costly. Nothing lets the agent type into a pane; the
tab bar shows `◉ AI` while a share is live, and you can pause it before a secret appears or
stop it at any time (see [Unison](docs/tui.md#unison-you-type-the-agent-watches)).

Choose per host what the agent may do: `sx run` reaches every saved host the agent's
environment can log in to. `SX_MASTER` gives it every host with a stored password, and
tenants (`-t`) keep hosts apart but do not restrict the agent. For hosts that should stay in
Unison only, keep them out of the agent's reach: no `SX_MASTER`, no keys it can use, or a
separate user.

## Usage

Run `sx` to open the TUI, or use a saved host from the command line:

```
sx                                   open the TUI (last tenant, first start: global)
sx -t lab                            open tenant lab (created after a confirmation)
sx deploy@10.0.1.15 -p 2222          connect at once; saved after a successful login
sx -t lab -n web1 deploy@10.0.1.15   save under the name web1
sx -g prod,web deploy@10.0.1.16      save in the groups prod and web
sx -t lab db1 -J bastion             through the saved jump host bastion
sx -t lab web1 -- uptime             run a command once, no TUI, exit with its code
sx run --regex 'web[0-9]+' -- uptime  all saved names matching the full pattern
sx -l -t lab prod                    list the hosts of lab matching "prod"
sx -l --json                         the same as JSON, for scripts and AI agents
```

`sx -h`, `sx run -h` and `sx cp -h` give a short help with examples.

Set a different SSH login per tenant with **ctrl+t → connection defaults & presets**.
Save routes such as `vpn` there and use `web1 @vpn` in the search line or
`sx --preset vpn web1` on the command line. See [connection presets](docs/configuration.md#connection-defaults-and-presets).

## Documentation

- [Command line](docs/cli.md): `sx`, `sx run`, `sx cp`, `sx -l`, targets, exit codes
- [Terminal UI](docs/tui.md): keys of the host list and of the sessions, tabs, panes, mouse, detach
- [Restoring tabs after a restart](docs/restore.md)
- [tmux](docs/tmux.md): tmux on the remote host, sx inside tmux
- [Files and configuration](docs/configuration.md): `config.yaml`, hosts, vault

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
