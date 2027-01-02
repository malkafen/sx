# sx — SSH for the AI era

**Let AI see your terminal. Keep control of your servers.**

Use sx on your own, let an AI agent run commands, or work side by side.

![sx — AI watches. You type. Or work side by side. SSH TUI for you. Native CLI for AI agents.](docs/sx-wide.png)

**sx** is an open-source SSH connection manager for Linux and macOS. Search saved
hosts, open SSH sessions in tabs or split panes, and reuse the same host names
in scripts. One Go binary uses your system OpenSSH client.

[Install](#install) · [SSH guides](docs/index.md#guides) · [CLI reference](docs/cli.md) · [Keyboard shortcuts](docs/tui.md)

- **Read-only sharing** — Share one pane through [Unison](docs/ssh-agents.md)
  so your AI agent can explain an error or suggest the next command. You decide
  what to run and can pause or stop sharing at any time.
- **SSH TUI** — Search hosts by name, group or note. Open several servers side by
  side, detach and reconnect. Keep projects in separate tenants.
- **Parallel SSH** — Run a command on a group, compare results or stream JSON
  as each host finishes. Copy files with `sx cp`. The CLI works without a TTY.

## One host list for people and agents

sx saves a new host after your first successful login. SSH keys, jump hosts and the encrypted
password vault work across the TUI and CLI. For example, after saving `web1` in
the `web` group, try these commands individually.

```sh
sx web1                         # open an interactive SSH session
sx -l --json                    # list saved hosts for a script or agent
sx run web1 -- uptime           # return the remote exit code
sx run -g web --ndjson -- df -h # stream one result per host
```

[Agent instructions](#for-ai-agents) · [Documentation index for agents](llms.txt)

![Demo with keystrokes showing how to select three hosts, type in all panes, share one pane read-only and approve local sx run and sx cp commands](docs/demo.gif?v=keys)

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

Checksums are in `checksums.txt` of each release. With Go 1.26+:
`go install github.com/malkafen/sx/cmd/sx@latest`.

Use OpenSSH 8.4 or newer. The interactive UI needs a terminal. Run `sx -v`
and `sx run -h` to check your installed version and flags. Go installations report
the module version when available. Builds without version information show `dev`. The demo and docs
follow `main`, which can include [unreleased features](CHANGELOG.md#unreleased).

## For AI agents

After [installing sx](#install), add the [SSH skill](skills/ssh-with-sx/SKILL.md)
to the project where you use Codex, Claude Code, Cursor or OpenCode. With Node.js and
the [skills CLI](https://skills.sh/docs/cli), run

```sh
npx skills add malkafen/sx --skill ssh-with-sx
```

Choose your agent, then try “Preview which hosts in the web group would run
`df -h /`. Do not connect.” Replace `web` with a saved group.
The skill grants no server access. See [setup and read-only sharing](docs/ssh-agents.md).

For agents without skill support, add the relevant lines below to your
project instructions or prompt.

```md
Use `sx` for SSH and SCP on authorized hosts. Check `sx run -h` and `sx cp -h` for supported flags.
- `sx -l --json [-t tenant] [filter]` lists the hosts: name, address, groups, note, jump.
- Use exact saved names. For a new address use an IP, `user@host` or `host:port`.
- `sx run --regex 'web[0-9]+' -- uptime` selects full saved names in group mode.
- `sx run --hosts web1,web3 -- uptime` targets a list of exact saved names.
- `sx run -g prod --and web --exclude maintenance -- uptime` narrows a group by membership.
- `sx run --diff --json -g web -- nginx -v` groups hosts with matching output and status.
- `sx run --dry-run --json -g web -- uptime` previews targets, jumps and vault use offline.
- `sx run [-t tenant] HOST -- CMD` returns the command's exit code. If the disk
  fills up, sx lets the command finish. A closed pipe stops the run. Both write
  failures give exit 1 even if the command failed or timed out.
- Put `sx run` options before the host and SSH options after it, e.g. `sx run -T 30 web1 -p 2222 -- uptime`.
- `sx run [-t tenant] -g GROUP --json -- CMD` runs it on every host of a group in parallel:
  [{host, exit, stdout, stderr, duration_ms, timed_out, truncated, error, error_kind, stage, ssh_hint}]; `--ndjson` gives one
  such object per line as soon as each host is done.
  If `error_kind` is `interrupted`, a signal stopped ssh. The remote command may
  have run. Only `not_run` confirms that sx skipped a host. This also covers
  signals while sx reads a script or unlocks the vault.
- `sx run -T 60 ...` gives each host 60 seconds, including time to drain ssh output
  (exit 124 for one host, 1 for a group on timeout). The remote command may keep
  running, so also limit it on the host when needed, e.g.
  `sx run -T 70 web1 -- timeout 60 ./job`.
  Printing buffered results such as JSON can take longer. A signal gives
  blocked output up to 2 more seconds. If output is cut after ssh succeeds,
  sx exits 1.
  `-M 64k` keeps the first
  64 KiB of stdout and of stderr of each host, so a large log does not flood the context.
- `sx cp [-t tenant] [-r] SRC... HOST:PATH` / `sx cp HOST:PATH... DST` copies files to or from one saved host.
  `sx cp -T 5m ...` limits the whole copy after vault unlock, including SSH checks.
  A timeout exits 124 and plain scp can leave a partial file.
- For one regular file, preview with `sx cp --dry-run --json config.yaml web1:/opt/app/config.yaml`.
  Use `sx cp --atomic --verify --backup --json config.yaml web1:/opt/app/config.yaml`
  to check SHA-256 before replacing the file and keep the old version. To refuse
  an overwrite use `--no-clobber` in place of `--backup`. Progress goes to stderr with `--progress`.
- `sx cp --dry-run --json -g web config.yaml /opt/app/config.yaml` previews a group upload.
  Use `--hosts web1,web2` for exact names. Inspect each host's exit status and backup path.
  A lost connection during the final rename can leave the result uncertain. Check before retrying.
- When stdin is not a terminal, timeouts and signals stop local SSH jump processes too.
  With a terminal on stdin, ssh and scp stay in the same job as sx so Ctrl+Z and `fg` work.
  See [terminal limitations](docs/cli.md#stopping-local-ssh-processes).
- `sx run`, `sx HOST -- CMD` and `sx cp` use SSH keepalives to detect a lost connection
  in about 30 seconds by default. Quiet commands can keep running. A positive
  `ServerAliveInterval` wins. Even an explicit zero looks unset to `ssh -G`, so sx uses 10 seconds.
- sx exits 2 on preparation errors and 64 on usage errors. A remote command
  can return the same codes. For JSON preparation failures, read the last stderr
  line when stdout is empty. SSH exit 255 hints cannot establish whether a command ran.
```

- Nothing waits for an answer without a terminal: an unknown host key or a password that
  is not stored fails at once with a message on stderr.
- Hosts with a stored password need the vault's master password: set `SX_MASTER` in the
  agent's environment (sx removes it from its own environment at start and passes passwords
  to ssh only through askpass), or keep such hosts out of the agent's reach.
- `sx -l` shows the saved hosts of one tenant. Access depends on the credentials
  available to the process. Use `-t` to specify the tenant explicitly.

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

An optional [command policy](docs/configuration.md#command-policy) in `hosts.yaml` limits
`sx run`, `sx cp` and `sx host -- command` per tenant, group or host, for example to a few
read-only commands on `prod`. It helps prevent mistakes. An agent running as your OS user can
edit the policy or call `ssh` directly. Enforce real limits on the server with `command=` in
`authorized_keys`, `ForceCommand` or sudoers.

## Usage

Run `sx` to open the TUI, or use a saved host from the command line:

```
sx                                   open the TUI (last tenant, first start: global)
sx -t lab                            open tenant lab (created after a confirmation)
sx deploy@10.0.1.15 -p 2222          connect at once; saved after a successful login
sx -t lab -n web1 deploy@10.0.1.15   save under the name web1
sx -g prod,web deploy@10.0.1.16      save in the groups prod and web
sx -t lab db1 -J bastion             through the saved jump host bastion
sx -t lab db1 -J bastion,inner       use stored passwords for both jumps
sx -t lab web1 -- uptime             run a command once, no TUI, exit with its code
sx run --regex 'web[0-9]+' -- uptime  all saved names matching the full pattern
sx -l -t lab prod                    list the hosts of lab matching "prod"
sx -l --json                         the same as JSON, for scripts and AI agents
```

`sx -h`, `sx run -h` and `sx cp -h` give a short help with examples.

Quote a key path with spaces in your shell, as in `sx user@192.0.2.11 -i "/tmp/key dir/id"`.
The TUI opens the session and [reports why it cannot save the new host](docs/tui.md#connecting).

Set a different SSH login per tenant with **ctrl+t → connection defaults & presets**.
Save routes such as `vpn` there and use `web1 @vpn` in the search line or
`sx --preset vpn web1` on the command line. See [connection presets](docs/configuration.md#connection-defaults-and-presets).

## SSH guides

- [Open multiple SSH sessions in tabs and split panes](docs/ssh-tabs.md)
- [Run commands on multiple servers and compare output](docs/parallel-ssh.md)
- [Import ~/.ssh/config and copy files through a ProxyJump bastion](docs/ssh-config.md)
- [Share a read-only SSH terminal with an AI coding agent](docs/ssh-agents.md)
- [Handle SSH errors and timeouts in scripts and CI](docs/ssh-scripts.md)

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
Thanks to all [contributors](CONTRIBUTORS.md).

License: [Apache-2.0](LICENSE).
