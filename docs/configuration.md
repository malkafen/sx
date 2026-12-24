# SSH host configuration and password vault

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

Under a host's `options`, set `LocalForward: "8080 127.0.0.1:80"` to forward local
port 8080 to port 80 on the remote loopback interface. sx passes the listener and
destination to OpenSSH as separate arguments.
Use `RemoteForward: "8080 127.0.0.1:80"` to forward remote port 8080 to port 80
on the local loopback interface. With only a listener, `RemoteForward: "8080"`
opens a SOCKS proxy on the remote host.

Separate arguments with spaces in `IPQoS`, `AddKeysToAgent`, `SendEnv` and `SetEnv`.
For example, `IPQoS: "af21 cs1"` sets the interactive and bulk traffic classes.
In `SetEnv: "LABEL=one #two"`, the label includes ` #two`. Use single quotes
to group words when setting several variables, as in `SetEnv: "LABEL='web server' MODE=test"`.

`UserKnownHostsFile: "/tmp/my hosts"` names one file. An unquoted list names
multiple files when every path starts with `/` or `~/`. For a list with relative
paths or spaces in a name, quote each path inside the YAML string, as in
`UserKnownHostsFile: "'my hosts' 'other'"`.

After you edit `hosts.yaml`, sx refreshes `ssh_config` when the TUI starts, before each
connection and when you list hosts with `sx -l` or `sx -l --json`. Even a filtered list
refreshes all aliases. If sx cannot update the file, listing exits 2 before printing any
hosts. A tenant with an invalid `hosts.yaml` is omitted until fixed. Other tenants
remain available. `sx run --dry-run` leaves the generated file untouched.
The generated alias `lab.web` always refers to `web` in tenant `lab` when that host
exists. A short alias is available only if it is unique across tenants, does
not match a qualified alias and is not an IP address. For a host named `lab.web` in
tenant `ops`, use `ssh ops.lab.web`. For a host named `192.0.2.10` in `lab`, use
`ssh lab.192.0.2.10`.
An address given to sx, such as `user@db.example`, or an address after `-J` never
matches a short alias. If one has the same name, sx runs ssh with a private copy of
your configuration without that alias and removes the copy when ssh exits. This works
when `~/.ssh/config` itself includes `~/.config/sx/ssh_config` by its path. An include
through a glob or another file is not covered.
In a list such as `-J gate,user@gw.example`, `gate` is the saved host of the current tenant.
When importing `~/.ssh/config` with ctrl+x, sx ignores trailing comments such as
`# custom` in `Port 2222 # custom`. A `#` inside a word or quoted path stays part of the value.
Adding the `Include` (ctrl+x) backs up `~/.ssh/config` first; when it is a symlink (e.g.
into a dotfiles repository) the file it points to is changed and the link stays.

The vault has one master password for all tenants (at least 12 characters). It is asked once
and kept in memory until sx exits; ctrl+t → "lock vault" forgets it and the decrypted
passwords with it. Without a terminal (`sx run`, `sx cp`, `-- command`) the master password
comes from `SX_MASTER`, which sx removes from its environment at start. Secrets never go to
argv, plain files or the environment of ssh: ssh gets the stored password through askpass.
Opening or saving the vault needs about 256 MiB for scrypt. Processes sharing
the same runtime directory take turns deriving keys. Each waits up to 2 minutes
for the lock, independently of `sx run -T`. A single `sx run --hosts web1,web2`
unlocks the vault once for both hosts.

Askpass uses a private runtime directory, falling back to the system temporary directory
when the socket path is too long.

## Tenant and host names

A tenant name has 1 to 32 characters. Start with a lowercase ASCII letter or a digit.
The remaining characters can also include hyphens.

A saved host name has 1 to 63 characters. Use ASCII letters, digits, underscores,
hyphens and dots. A dot cannot be the first character. Names are case-sensitive.

When sx saves a new address after login, it starts with the requested name (`-n`)
or the host address. For an address with an explicit port other than 22, it appends
the port to the address, as in `web.example.com-2222`. It replaces each run of
unsupported characters with a hyphen, trims leading and trailing dots and hyphens,
and falls back to `host` if nothing remains. It keeps the first 56 characters of
this base. If the name is taken in the tenant, sx adds `-2`, `-3` and so on until it finds a free name.

## Importing jump hosts

When importing `~/.ssh/config` with ctrl+x, a `ProxyJump` can name a host already
in the tenant or a `Host` block anywhere in the file. sx keeps existing hosts
and skips routes that contain a loop or a missing gateway.

## Connection defaults and presets

In **ctrl+t → connection defaults & presets → connection defaults**, enter the SSH user
for this tenant and press ctrl+s. Switch tenants with Tab to set a different login there.
Existing hosts with an empty user pick up the new default on their next connection.
Users already saved on individual hosts stay in place. Clear one with ctrl+e to inherit.

For several routes in one tenant, save each gateway as a host, then choose **+ new preset**.
Enter its name without `@`, fill in just the fields that differ and press ctrl+s.
A preset name takes 1-32 letters (ASCII), digits, dots, underscores or hyphens.
Open a preset to edit it or press ctrl+d there to delete it once no host uses it.

For example, in `tenants/lab/hosts.yaml`:

```yaml
version: 1
defaults:
  user: user
presets:
  vpn: {jump: vpn-vm}
  farm: {user: deploy, jump: terminal}
  local: {direct: true}
hosts:
  - {name: vpn-vm, host: 192.0.2.1, direct: true}
  - {name: terminal, host: 10.0.0.1, preset: vpn}
  - {name: web1, host: 10.0.1.15, preset: farm}
```

Here `sx -t lab web1` goes through `vpn-vm` and `terminal` as `user`, then logs in to
`web1` as `deploy`. Each jump is a saved host of this tenant with its own settings.
For a tenant that always uses a VPN VM, set `defaults.jump` to `vpn-vm`. The gateway
itself skips its own default jump. To bypass an inherited jump on another host, enter
`!` in the jump field (`direct: true`). Leave the field empty to inherit. A new gateway first connected as a raw
`-J [user@]host[:port]` is saved with `no_defaults: true` so it keeps its original
connection settings. Remove that field to apply tenant defaults to it.

Settings apply independently to `user`, `port`, `identity` and the route (`jump` or
`direct`). Highest priority first:

1. Explicit login, port, key or jump supplied with the target.
2. A preset selected with `@name` or `--preset name` for this connection.
3. Fields on the saved host.
4. The host's assigned `preset`.
5. Tenant `defaults`.

OpenSSH supplies remaining settings and can try additional configured identity files.
The host list and generated SSH aliases reflect inherited values. Unknown presets,
missing gateways and jump loops stop the connection. A stored password belongs to
its login address. After changing the inherited login or port, use ctrl+p to set a
password for the new address if needed.
