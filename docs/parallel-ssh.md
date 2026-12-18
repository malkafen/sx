# Run a command on multiple servers with parallel SSH

Use `sx run -g web -- uname -r` to check the kernel version on every server
in the `web` group. Each line starts with the saved host name. Use `--diff`
to spot a server that returned a different version.

## Preview the target list

[Save the hosts](index.md#save-your-first-host) in the same tenant and group.
Log in to each one interactively first to verify its host key. Group runs
cannot answer SSH prompts.

```sh
sx run --dry-run -g web -- uname -r
sx run --dry-run --hosts web1,web2 -- uname -r
sx run --dry-run --regex 'web[0-9]+' -- uname -r
```

The first command selects a group, the second requires two exact names and
the third matches whole names such as `web12`. A preview reads local sx
settings. It opens no connections and does not unlock the vault. Check the
jump hosts too. OpenSSH can apply additional settings when you connect.

## Find which servers differ

```sh
sx run -g web --diff -- uname -r
sx run -g web --diff --json -- uname -r
```

If nine machines agree and one differs, you get two sets of names, largest
first. Compare the `hosts`, `stdout`, `stderr` and `exit` fields to see why.
Two different versions can both return exit code zero. To fail a CI check
on different results, also test the number of sets.

```sh
results=$(sx run -g web --diff --json -- uname -r) || exit $?
printf '%s\n' "$results" | jq -e 'length == 1'
```

## Stream results as hosts finish

```sh
sx run -g web -P 4 -T 30s -M 64k --ndjson -- df -h /
```

This checks up to four hosts at once and emits a JSON object per completed
host. The timeout applies to each SSH process. The output limit applies
separately to stdout and stderr on each host. Use `--json` instead for a
single array sorted by name. See [timeouts and failed hosts in CI](ssh-scripts.md)
and [all selection options](cli.md#running-a-command).
