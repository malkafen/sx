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

Concurrent sx processes serialize history updates so a host rename or deletion keeps other connections recorded at the same time.
A host rename holds the configuration lock through the history update, even without a vault.
If sx cannot read the entire history, renaming or deleting a host leaves the history file intact and reports a warning.
Deleting a tenant removes its history. Saved tabs and panes are shared across
tenants and survive deletion of a tenant named `resurrect`.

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

When you create a tenant named `default` or remove `global` alongside it, sx records
`.keep-default` next to `config.yaml` so that `default` keeps its name on restart.
A shared `vault.age` also prevents the rename, even while the vault is locked.

When sx renames the legacy `default` tenant to `global`, `current` follows the new name
before sx moves the history. If the history cannot move, it remains in the old state
directory. If saving `current` fails, sx tries to undo the rename so the next start can retry.

sx remembers the last tenant in `current`. If `config.yaml` or `current` is absent, sx uses
`global`, even on first start. If the file is unreadable or malformed, the name is invalid
or the tenant is missing, [commands, copies and listings](cli.md) require `-t` and otherwise
exit 2. A type error in another setting can produce a warning without changing the tenant.

The TUI falls back to `global` when the last tenant is missing or its name is invalid.
If a tenant disappears while the tenant or tab menu is open, selecting its
host list keeps the current tenant and leaves the saved default unchanged.
An invalid explicit `-t` remains an error. Both the TUI and
commands with `-t` warn on stderr if `config.yaml` cannot be parsed. sx leaves the broken
file untouched and cannot save a new last tenant until you fix it.
If the TUI says `not saved as current`, the switch applies only to this session.
Use `-t` in other commands or select the tenant again after repair. A tenant
creation or deletion can still succeed when saving the selection fails.
An inventory load error appears first if both operations fail. Restoring a
layout keeps the warning. An explicit connection takes priority over it.
Use one YAML document per file. A second document in `config.yaml` or
`hosts.yaml` is an error, even if it is empty.

You can link `config.yaml` and `hosts.yaml` to existing regular files with relative or
absolute symlinks. On save, sx atomically replaces the target with a file of mode
0600. The target directory must allow file creation and renaming. Its permissions
stay unchanged outside the sx profile, including when the tenant directory itself
is a symlink. A broken or circular file link causes a read or save error.
Only share files in trusted directories. Separate profiles do not share sx's lock,
so avoid simultaneous edits from different profiles.

Selecting the recorded tenant again leaves the settings file untouched.
When saving the current tenant, sx may expand YAML aliases in restore settings.

Commented examples: [config.example.yaml](config.example.yaml) (every key with
its default) and [hosts.example.yaml](hosts.example.yaml).

In `hosts.yaml`, use integers for `version` and for `port` in hosts, defaults and presets.
For single-argument options such as `CertificateFile: "#key"` and
`ControlPath: "/tmp/O'Brien"`, sx quotes a leading `#` or an unmatched apostrophe.
In a word without spaces, balanced single quotes keep their OpenSSH meaning,
as in `CertificateFile: "~/.ssh/'#key'"`. The SSH importer escapes literal
apostrophes and backslashes in single arguments. List and forwarding options
have separate rules below.

Under a host's `options`, set `LocalForward: "8080 127.0.0.1:80"` to forward local
port 8080 to port 80 on the remote loopback interface. sx passes the listener and
destination to OpenSSH as separate arguments. For socket paths with spaces, quote
both arguments inside the YAML string, as in `LocalForward: "'/tmp/my socket' '127.0.0.1:80'"`.
The SSH importer preserves these argument boundaries.
Use `RemoteForward: "8080 127.0.0.1:80"` to forward remote port 8080 to port 80
on the local loopback interface. With only a listener, `RemoteForward: "8080"`
opens a SOCKS proxy on the remote host. In `LocalForward` and `RemoteForward`,
a single quote at the start of a path or path component can group words,
as in `RemoteForward: "'/tmp/my dir'/fwd.sock"`. Apostrophes in the middle
of the two names in `"/tmp/O'Brien.in /tmp/O'Brien.out"` stay literal.
An unquoted destination may include spaces.

Separate arguments with spaces in `IPQoS`, `AddKeysToAgent`, `SendEnv` and `SetEnv`.
For example, `IPQoS: "af21 cs1"` sets the interactive and bulk traffic classes.
In `SetEnv: "LABEL=one #two"`, the label includes ` #two`. Use single quotes
to group words when setting several variables, as in `SetEnv: "LABEL='web server' MODE=test"`.

`UserKnownHostsFile: "/tmp/my hosts"` names one file. An unquoted list names
multiple files when every path starts with `/` or `~/`. For a list with relative
paths or spaces in a name, quote each path inside the YAML string, as in
`UserKnownHostsFile: "'my hosts' 'other'"`. A quoted word in a path such as
`UserKnownHostsFile: "/tmp/Rock 'n' Roll hosts"` still names one file.
An apostrophe in a word is literal in `UserKnownHostsFile: "/tmp/O'Brien hosts"`
and `SetEnv: "LABEL=O'Brien"`. In `SetEnv`, quotes can group an entire assignment
or its value just after the first `=`. Later apostrophes in a word are literal,
as in `SetEnv: "OPTS=--name='bob'"`. An unmatched apostrophe is literal even
at the start of a word, as in `SetEnv: "LABEL='tis"`. In these lists a single
quote closes a group only before a space, a tab or the end of the value,
so `UserKnownHostsFile: "'/tmp/O'Brien' '/tmp/other'"` names two files.

After you edit `hosts.yaml`, sx refreshes `ssh_config` when the TUI starts, before each
connection and when you list hosts with `sx -l` or `sx -l --json`. Even a filtered list
refreshes all aliases, including those in symlinked tenant directories. Several processes can check an up-to-date file at once.
Before writing, sx locks the directory exclusively and reads the inventories again.
Within this refresh only, sx reuses parsed inventories whose bytes are identical on both reads.
Each lock wait is limited to five seconds.
A tenant with an invalid or unreadable `hosts.yaml` is omitted
until fixed. If the requested tenant is missing or broken, `sx -l`, `sx cp` and `sx run` still
refresh the other tenants' aliases before exiting 2. Switching to a broken tenant in
the TUI also drops its aliases.
If sx cannot update `ssh_config`, listing exits 2 without printing hosts. If the tenant
also failed to load, sx reports the tenant error. `sx run --dry-run` leaves the generated
file untouched.

The SSH alias is normally `tenant.name`. If that would contain only digits and dots
or spell an IPv4 address with hexadecimal parts, sx adds a leading `_`. For example,
use `ssh _10.0.2.11` for host `0.2.11` in tenant `10`. This leaves `ssh 10.0.2.11`
free to reach the address. The same rule covers forms such as `10.523` and
`0xa.0.2.11`. Use the saved name as usual in sx, for example `sx -t 10 0.2.11`.
You can find the SSH alias in [`sx -l --json`](cli.md#listing-hosts).

A short alias is available only if it is unique across tenants, does
not match a qualified alias and is not numeric by the same rule. For a host named `lab.web` in
tenant `ops`, use `ssh ops.lab.web`. For a host named `192.0.2.10` in `lab`, use
`ssh lab.192.0.2.10`.
An address given to sx, such as `user@db.example`, or an address after `-J` never
matches a short alias. A literal destination also bypasses qualified aliases, even
with a saved jump. If the route needs the same name as both an address and an alias,
sx rejects the conflict. With a saved jump, sx keeps the route it checked
when preparing the connection, including jumps from other tenants. Later edits
apply to new connections. For literal addresses used with generated aliases, sx takes a
private snapshot even when no alias matches yet. It omits matching aliases and removes
the snapshot when ssh exits. This works
when `~/.ssh/config` itself includes `~/.config/sx/ssh_config` by its path. An include
through a glob or another file is not covered.

sx also takes a private snapshot for connections through saved jumps and
for saved aliases opened from the TUI host list. This keeps the checked
route stable through login, even for a single host with a direct Include.
The snapshot needs a writable runtime directory. If the directory name is
unsafe for ProxyJump, sx uses a private directory in `/tmp`.

For these snapshots, if a direct Include covers the route, sx passes a
private copy of the user configuration to `ssh -F`. sx checks the Include
and builds the copy from the same read of `~/.ssh/config`, so removing the
Include concurrently cannot drop the selected aliases. The copy includes
`/etc/ssh/ssh_config` as the system file, even when your OpenSSH build
normally reads a different path.
OpenSSH resolves relative system includes under `~/.ssh` in this case.
Use absolute paths for system includes. Without a covering Include, sx
passes just the generated aliases to `ssh -F`.

In a list such as `-J gate,user@gw.example`, `gate` is the saved host of the current tenant.
When importing `~/.ssh/config` with ctrl+x, sx ignores trailing comments such as
`# custom` in `Port 2222 # custom`. A `#` inside a word or quoted path stays part of the value.
Adding the `Include` (ctrl+x) backs up `~/.ssh/config` first; when it is a symlink (e.g.
into a dotfiles repository) the file it points to is changed and the link stays.
If the link points to a missing file, sx reports an error and leaves the link intact.

The vault has one master password for all tenants (at least 12 characters).
After a successful operation, sx keeps it in memory until exit. If the first
operation fails without saving a password, sx may ask again.
Ctrl+t → "lock vault" forgets it and the decrypted passwords.
Without a terminal (`sx run`, `sx cp`, `-- command`) the master password
comes from `SX_MASTER`, which sx removes from its environment at start. Secrets never go to
argv, plain files or the environment of ssh: ssh gets the stored password through askpass.
Opening or saving the vault needs about 256 MiB for scrypt. Processes sharing
the same runtime directory take turns deriving keys. Each waits up to 2 minutes
for the lock, independently of `sx run -T`. A single `sx run --hosts web1,web2`
unlocks the vault once for both hosts.

When saving the vault, sx removes passwords for deleted tenants and hosts.
It keeps passwords if it cannot list the tenants, reach a linked directory
or read and validate that tenant's inventory.

With a shared vault, unlock it when prompted before renaming a host. Even a host
using a key can have a saved password. A rename preserves its authentication mode.
Cancelling leaves the host and password under the original name. If sx stops during
the rename, the encrypted vault can contain both names. The next password update
removes the one missing from the inventory. If a legacy password has no usable
address, set or delete it before renaming.

When saving a password from a host form or with ctrl+p, sx checks that the host,
login and port still match the form or list entry, including inherited settings.
If they change, sx leaves the vault untouched. After a conflict, sx clears
the filter if it hides the updated host. Check the selected host and address
before pressing ctrl+p to enter the password again.

If sx has already saved an addition or edit, it keeps the host changes even
when the password is rejected. A conflict before saving the host leaves the
form open. This includes renames with an existing vault, where an address
conflict cancels the rename. Reopen the form, check the address and repeat the edit.

Without a vault, sx saves the host, including a new name, before asking you to
create the vault. Cancelling that prompt keeps the saved host without storing
the password. If another sx creates the vault first, your master password must
unlock it.

Saving a password with ctrl+p writes the vault before switching a key host to password
authentication in `hosts.yaml`. If the inventory write fails, the password
is already in the vault. Fix the write error and use ctrl+p to set it again
or delete the saved password.

Askpass creates a private directory (mode `0700`) for its socket under the
runtime directory. If the socket path is too long, sx tries the system
temporary directory (`TMPDIR` when set), then `/tmp`.

## Tenant and host names

Creating a tenant never replaces an inventory saved by a concurrent sx.
The filesystem must support exclusive rename or hard links.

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

sx validates presets, SSH options and named policy rules in name order within each
mapping, so repeated checks report the same first error.

## Importing jump hosts

When importing `~/.ssh/config` with ctrl+x, a `ProxyJump` can name a host already
in the tenant or a `Host` block anywhere in the file. sx keeps existing hosts
and skips routes that contain a loop or a missing gateway.

## Command policy

An optional `policy` in `tenants/<t>/hosts.yaml` limits `sx run`, `sx cp` and
`sx target -- command`. Without rules nothing changes, and a host that no rule covers
stays unrestricted. The TUI and interactive sessions are never restricted.

**The policy helps prevent mistakes.** An agent running as your OS user can edit
`hosts.yaml` or call `ssh` directly. Enforce limits on the server with `command=` in
`authorized_keys`, `ForceCommand` in `sshd_config`, sudoers or a separate account.

```yaml
policy:
  tenant: {max_hosts: 20}
  groups:
    prod:
      mode: readonly
      allow: [uptime, df *, systemctl status *]
      cp: download
      cp_paths: [/var/log]
      max_hosts: 5
    web: {deny: [reboot, rm *]}
  hosts:
    db1: {mode: deny}
```

| Key | Meaning |
|---|---|
| `mode` | `deny`: no commands or copies, goes without other keys. `readonly`: only commands matching `allow`. `allow` (default): everything except commands matching `deny` |
| `allow`, `deny` | command patterns for `readonly` and `allow` mode |
| `cp` | `none`, `download`, `upload` or `both`. Default: `both` in `allow` mode, else `none` |
| `cp_paths` | copies must stay at or below one of these absolute remote paths |
| `max_hosts` | maximum total destinations for an `sx run` or `sx cp` selection that includes this host |

The rules of the tenant, of every group of the host and of the host itself all apply. Each
must permit the action, so the strictest wins and a host rule cannot relax a group rule.
`sx -l --json` lists the rules of each host under `policy`.

- If present, `allow`, `deny` and `cp_paths` must be non-empty lists of non-blank strings.
  Quote patterns such as `"true"` or `"null"` that YAML would read as other types.
  In `readonly` mode, omitting `allow` blocks all commands. To block all copies, use `cp: none`.
- Each entry in `groups` and `hosts` needs a rule. YAML aliases can supply values.
  Merge keys (`<<`) are not supported in `policy`.
- Patterns compare whole words, as the remote shell splits them. `*` stands for one word, or
  at the end for any number of words, including none. It cannot be part of a word.
- With `readonly` or `deny` patterns, commands with quotes, wildcards, variables, `;`, `|`,
  redirections and other shell syntax are refused, as is `sx run --script -`.
- `readonly` depends on the patterns you choose. For example, `journalctl *` also permits
  `journalctl --vacuum-size=1M`. An allowed shell such as `sh *` permits anything.
- `deny` patterns catch only the spelling given. For example, `rm *` stops neither `/bin/rm` nor `sudo rm`.
  Prefer `readonly`.
- Where commands or copies are limited, remote paths in `sx cp` cannot contain spaces,
  wildcards or other shell syntax. `cp_paths` also refuses relative paths and `..`. It does
  not resolve symlinks on the server.
- For a target given by address, even if a saved host has that address as its name, the rules
  of all saved hosts with the same address and port apply, whatever the login. Addresses are
  compared case-insensitively, without DNS. `sx -l --json` does not list rules added this way.
- `user@db1` and `user@lab.db1` connect to literal addresses and get the rules of the saved
  host `db1` on any port. With both `Node` and `node` at different addresses, `user@lab.node` gets only the
  rules of `node`. Without an exact spelling, all case variants apply. Even with an exact
  match, sx keeps the rules of variants at the same address and of the lowercase spelling,
  since ssh can match again in lowercase with `CanonicalizeHostname` or `Match final`.
- Atomic uploads and `--verify` in either direction require permission to
  run scripts as well as permission to copy. This also applies when another
  option implies an atomic upload.
- Jump hosts are not checked. `max_hosts` applies separately to each invocation.
  Lowering `-P` changes concurrency only. The limit still covers the full selection.

All hosts are checked before the vault is opened or anything starts. One denied host stops
the entire operation. Both `sx run --dry-run` and `sx cp --dry-run` check policy.
A denial exits 3. Text mode prints a message
such as `sx: web1: denied by policy: prod readonly`.

An unknown key, an invalid value or a rule for a missing host makes `hosts.yaml` invalid, so
commands exit 2. Until it is fixed, the TUI cannot use the tenant either and its ssh aliases
are omitted. A rule for a group without hosts is accepted. Check the spelling with
`sx -l --json`. Renaming a host in sx moves its rule and deleting the host drops it. sx
versions without policy support ignore the rules and remove them when they save `hosts.yaml`.

[Issue 81](https://github.com/malkafen/sx/issues/81) tracks plans for a separate agent
key for the vault, signed policies, confirmation in the TUI and an audit log.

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
