# Files and configuration

```
~/.config/sx/config.yaml             last tenant, prefix, detach, stats, osc52, renumber_tabs, close_to_last, restore, share_listen
~/.config/sx/ssh_config              generated; `Include` it to use `ssh lab.web1`
~/.config/sx/vault.age               passwords of all tenants (age, scrypt)
~/.config/sx/session.key             key of the saved tabs and panes
~/.config/sx/tenants/<t>/hosts.yaml  hosts, no secrets
~/.local/state/sx/<t>/history.jsonl  connection history
~/.local/state/sx/resurrect/         saved tabs and panes (encrypted)
```

`config.yaml` takes `detach: false` (see [Detach](tui.md#closing-reconnecting-and-detach)), `stats: false` (see
[Load](tui.md#load)), `osc52: false` (disable remote clipboard writes, on by default), `renumber_tabs: true`
(closing tab 4 of 1-5 makes tab 5 the tab 4; off by default, so that a number always reaches
the same session), `close_to_last: true` (closing the shown tab shows the tab shown before it,
not its neighbour), `restore: false`,
`restore_text`, `restore_lines`, `restore_interval`, `restore_days` and `restore_max_mb`
(see [Restoring tabs](restore.md)) and
`prefix: ctrl+a` (also `C-a` or `^a`): any control key with a letter
except h, i and m, or with `\` `]` `^` `_` `@` or space. `share_listen: 127.0.0.1:0` sets
the address the agent's read-only link listens on (see [Unison](tui.md#unison-you-type-the-agent-watches)).

A `config.yaml` that does not parse is reported on stderr in the TUI and console modes and never written over: sx runs
with the defaults (and does not remember the last tenant) until it is fixed.

Commented examples: [config.example.yaml](config.example.yaml) (every key with
its default) and [hosts.example.yaml](hosts.example.yaml).

hosts.yaml can be edited by hand: sx rewrites ssh_config from it at start and before every
connection. A tenant whose hosts.yaml does not parse is omitted until fixed; other tenants
remain available with their current configuration.
Adding the `Include` (ctrl+x) backs up `~/.ssh/config` first; when it is a symlink (e.g.
into a dotfiles repository) the file it points to is changed and the link stays.

The vault has one master password for all tenants (at least 12 characters). It is asked once
and kept in memory until sx exits; ctrl+t → "lock vault" forgets it and the decrypted
passwords with it. Without a terminal (`sx run`, `sx cp`, `-- command`) the master password
comes from `SX_MASTER`, which sx removes from its environment at start. Secrets never go to
argv, plain files or the environment of ssh: ssh gets the stored password through askpass.
Askpass uses a private runtime directory, falling back to the system temporary directory
when the socket path is too long.
