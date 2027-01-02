# Import SSH config and use a ProxyJump bastion

Use Ctrl+X in the sx host list to import hosts from `~/.ssh/config`.
If a block repeats `HostName`, `User` or `Port`, the first value of each directive wins.
sx stores one line per option and warns when it skips additional `LocalForward`,
`RemoteForward`, `DynamicForward`, `SendEnv`, `SetEnv` or `CertificateFile` lines.
A target can refer to a jump host defined later in the file. For example,
these two OpenSSH entries describe one route through a bastion.

```sshconfig
Host web1
    HostName 10.0.1.15
    User deploy
    ProxyJump bastion

Host bastion
    HostName 192.0.2.10
    User user
```

## Check the route before logging in

Open `sx` and select the intended tenant with Tab before importing. The
import keeps existing hosts. If a target is missing, check for a jump loop
or an undefined gateway.

If the tenant directory or a previously loaded `hosts.yaml` disappears, sx stops
the import. Restore the missing directory or file and retry. A first import can
create `hosts.yaml` in a tenant that started without one.

Inspect the saved name and preview the route.

```sh
sx -l web1
sx run --dry-run web1 -- uptime
```

For this example the route should list `bastion` before `web1`. The preview
shows sx settings. Verify the host keys of both machines when you first
connect. To try a different saved gateway once, use `sx web1 -J other-gateway`.

## Copy a file through the same jump host

After connecting successfully with `sx web1`, use the saved name in the CLI.
The second command downloads a file to the current directory using SCP.

```sh
sx run web1 -- uname -s
sx cp web1:/etc/os-release ./web1-os-release
```

For several machines behind the same gateway, define a
[connection preset](configuration.md#connection-defaults-and-presets).
A preset named `vpn` can be used with both `sx --preset vpn web1` and
`sx cp --preset vpn web1:/etc/os-release ./web1-vpn-release`.

## Use a saved host with plain OpenSSH

sx resolves relative `Include` paths in `~/.ssh/config` from `~/.ssh`,
so it also recognises `Include ../.config/sx/ssh_config`.

Put the include above any `Host` or `Match` blocks so it works for all aliases.
For saved hosts, sx also checks `Host` patterns and exclusions against the target
and jump aliases. For example, `Host lab.*` covers both `lab.web` and `lab.gate`.
Only `Match all` counts as unconditional. If an alias is missing, sx uses
`ssh -F` with the generated file, skipping other user and system settings.
A group shares one configuration, so the check covers every selected route.
Removing a global include leaves conditional includes in place.

The Ctrl+X tools menu has a separate action to include the generated
`~/.config/sx/ssh_config` in your OpenSSH config. If `XDG_CONFIG_HOME` contains
spaces, sx quotes the path. It backs up the existing config before editing it.
If another sx session has already added the unconditional include, confirming
the same action leaves the file unchanged and creates no additional backup.
If the timestamped backup already exists, sx adds a numeric suffix to the new backup.
Removing the include keeps unrelated comment lines, including notes beginning
with `# Added by sx:`. For a host saved in the `lab` tenant, use
`ssh lab.web1` after adding the include. Make changes in
[sx host settings](configuration.md) because sx regenerates the aliases.
When you remove the include, sx preserves other paths on the same line,
including escaped double quotes.
