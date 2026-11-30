# sx

A terminal UI for SSH hosts on Linux and macOS. One static binary, no subcommands:
type an address, log in, and the host is saved. Hosts are grouped into tenants,
passwords live in an encrypted vault, and the connection itself is made by the
system OpenSSH.

```
┌ sx · tenant: lab ───────────────────────────── 3 hosts ┐
│ search: web█                                            │
│ ─────────────────────────────────────────────────────── │
│   NAME        ADDRESS               GROUPS        USED  │
│ ▸ web1        deploy@10.0.1.15      prod,web   2m ago   │
│   web2        deploy@10.0.1.16      prod,web   1d ago   │
│ ─────────────────────────────────────────────────────── │
│ web1 · deploy@10.0.1.15:22 · via bastion · auth key     │
└ enter connect · ^a add · ^e edit · ^t tenants · ? help ┘
```

## Install

Download a binary from the [latest release](https://github.com/malkafen/sx/releases/latest)
(linux and darwin, amd64 and arm64):

```sh
os=$(uname -s | tr A-Z a-z); arch=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
curl -fsSL "https://github.com/malkafen/sx/releases/latest/download/sx_${os}_${arch}.tar.gz" | tar xz sx
sudo install -m 755 sx /usr/local/bin/sx
```

Checksums are in `checksums.txt` of each release. With Go 1.25+:
`go install github.com/malkafen/sx/cmd/sx@latest`.

Requirements: OpenSSH 8.4 or newer (`SSH_ASKPASS_REQUIRE`), a terminal.

## Usage

```
sx [-t tenant] [-f filter] [-n name] [target [ssh options] [-- command]]
```

```
sx                                   open the TUI (last tenant, first start: global)
sx -t lab                            open tenant lab (created after a confirmation)
sx deploy@10.0.1.15 -p 2222          connect at once; saved after a successful login
sx -t lab -n web1 deploy@10.0.1.15   save under the name web1
sx -t lab db1 -J bastion             through the saved jump host bastion
sx -t lab web1 -- uptime             run a command, then back to the TUI
```

In the TUI:

| Key | Action |
|---|---|
| typing | filter by name, address, groups, note |
| Enter | connect to the selected host, or to the typed `[user@]host[:port] [-p ..] [-i ..] [-J ..]` |
| ctrl+a / ctrl+e / ctrl+d | add (without connecting) / edit / delete a host |
| ctrl+p | set or delete the host password |
| Tab, shift+Tab | next / previous tenant |
| ctrl+t | tenants and vault: switch, create, delete, change or lock the master password |
| ctrl+x | import `~/.ssh/config`, add the Include to `~/.ssh/config`, diagnostics |
| ? | all keys |
| Esc | clear the filter, close a window, quit |

How connecting works:

- A "connecting to …" screen is shown while ssh logs in; Esc cancels.
- ssh questions (unknown host key `yes / no / fingerprint`, password, one-time codes) appear
  as TUI windows. The terminal is handed to ssh only after a successful login.
- A failed login keeps you in the TUI with the error in the status line, and nothing is saved.
- A password typed by hand can be stored in the vault after the session with one key (`y`).

## Files

```
~/.config/sx/config.yaml             last tenant
~/.config/sx/ssh_config              generated; `Include` it to use `ssh lab.web1`
~/.config/sx/vault.age               passwords of all tenants (age, scrypt)
~/.config/sx/tenants/<t>/hosts.yaml  hosts, no secrets
~/.local/state/sx/<t>/history.jsonl  connection history
```

The vault has one master password for all tenants (at least 12 characters). It is asked once
and kept in memory until sx exits; ctrl+t → "lock vault" forgets it. Secrets never go to
argv, environment or plain files: ssh gets the stored password through askpass.

## Build

```sh
make            # bin/sx
make test vet   # unit and TUI tests
make it         # Docker integration test (bastion with a key -> target with a password)
```

Design notes and plans: [PLAN.md](PLAN.md). Contributor rules: [AGENTS.md](AGENTS.md).
