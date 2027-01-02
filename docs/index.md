# One SSH workspace for humans, scripts and AI agents.

**Let AI see your terminal. Keep control of your servers.**

Use sx on your own, let an AI agent run commands, or work side by side.

![sx — AI watches. You type. Or work side by side. SSH TUI for you. Native CLI for AI agents.](sx-wide.png)

**sx** is an open-source SSH connection manager for Linux and macOS. Search saved
hosts, open SSH sessions in tabs or split panes, and reuse the same host names
in scripts. sx uses your system OpenSSH client.

With [Unison](ssh-agents.md), you can share a read-only view of one SSH pane
with an AI agent. Ask it to explain an error or suggest the next command.
You choose what to run and when to stop sharing.

[Try sx in your browser](https://try-sx-ssh.merechinchilla17.chatgpt.site/).
Find which of four simulated servers runs an older kernel. You don't need
to install sx or connect to a server.

[Install sx](#install) · [Guides](#guides) · [Command reference](cli.md)

## Install

With Homebrew on macOS or Linux, run

```sh
brew install malkafen/tap/sx
sx -v
```

You can also [download a release and checksums](https://github.com/malkafen/sx/releases/latest)
for amd64 or arm64, or use `go install github.com/malkafen/sx/cmd/sx@latest`.
Use OpenSSH 8.4 or newer. These docs follow the main branch.
Check `sx run -h` for the options in your installed version.

## Save your first host

Replace the example address with a server you can access. Check the host key
fingerprint against a trusted source before accepting it.

```sh
sx -n web1 -g web deploy@192.0.2.10
```

After a successful login, sx saves the name `web1` in the group `web`.
In another terminal, list matching hosts and preview the route without connecting.

```sh
sx -l web
sx run --dry-run web1 -- uptime
```

## Guides

- [Open multiple SSH sessions in tabs and split panes](ssh-tabs.md)
- [Run a command on multiple servers and compare the results](parallel-ssh.md)
- [Import SSH config and copy files through a bastion](ssh-config.md)
- [Share a read-only terminal with an AI coding agent](ssh-agents.md)
- [Handle SSH failures in shell scripts and CI](ssh-scripts.md)

![Demo with keystrokes showing how to select three hosts, open split panes and share one SSH session read-only with an agent](demo.gif?v=keys)

## Reference

- [CLI flags, output formats and exit codes](cli.md)
- [Terminal UI keyboard shortcuts and Unison API](tui.md)
- [Configuration files, connection presets and password vault](configuration.md)
- [Restoring SSH tabs and panes after a restart](restore.md)
- [Running tmux over SSH and sx inside tmux](tmux.md)

sx is free software under the [Apache 2.0 license](https://github.com/malkafen/sx/blob/main/LICENSE).
