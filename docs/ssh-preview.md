# Preview an SSH command without a server

Three web servers are due for a disk check. One is under maintenance.
Another is behind a bastion. Which machines would receive `df -h /`,
and which route would each connection take?

## Try it offline

[Install sx](index.md#install) 0.49.0 or newer on Linux or macOS. Paste
the whole block into a POSIX shell. It creates a temporary inventory and
removes it when the subshell exits. You need no SSH keys or servers.

```sh
(
  set -eu
  demo=$(mktemp -d /tmp/sx-preview.XXXXXXXX)
  trap 'rm -r "$demo"' EXIT
  export XDG_CONFIG_HOME="$demo"
  mkdir -p "$demo/sx/tenants/lab"
  cat > "$demo/sx/tenants/lab/hosts.yaml" <<'YAML'
version: 1
defaults: {user: deploy}
hosts:
  - {name: gate, host: 192.0.2.1}
  - {name: web1, host: 192.0.2.11, groups: [web]}
  - {name: web2, host: 192.0.2.12, groups: [web], jump: gate}
  - {name: web3, host: 192.0.2.13, groups: [web, maintenance]}
YAML
  sx run --dry-run -t lab -g web --exclude maintenance -- df -h /
)
```

Expect two targets.

```text
lab: 2 host(s)
web1 deploy@192.0.2.11:22  vault=false
gate deploy@192.0.2.1:22 -> web2 deploy@192.0.2.12:22  vault=false
```

- `web1` has a direct route in sx.
- `web2` uses `gate` as a jump host. Only `web2` would run the command on that route.
- `web3` belongs to both groups. The maintenance exclusion wins.

Run the block again without `--exclude maintenance` to see the third
target. Keep `--dry-run` in place. The preview reads local settings,
opens no SSH connection and cannot tell you how much disk space is free.

## Try it with an agent

Give the block above to a coding agent with sx installed and ask it:

> Run this offline preview with `--json` immediately after `--dry-run`.
> Report the target count, each target's jump hosts and the excluded
> server. Use only the temporary inventory. Do not connect to anything.

Check `count` and each entry in `hosts`. The `jumps` array is empty for
`web1` and contains `gate` for `web2`. The agent can identify the excluded
server by comparing the result with the sample inventory.

For a live session, [share a read-only pane](ssh-agents.md) or
[compare command output across authorized hosts](parallel-ssh.md).
