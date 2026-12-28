# Run a command on multiple servers with parallel SSH

The command `uname -r` succeeds on all four servers in the `web` group.
Which server is running an older kernel? The `--diff` flag groups matching
results and shows the largest group first.

```console
$ sx run -g web --diff -- uname -r
3 hosts [web1, web2, web4] exit=0
  stdout: 6.8.0-52-generic
1 host [web3] exit=0
  stdout: 6.8.0-48-generic
```

[Try it in your browser](https://try-sx-ssh.merechinchilla17.chatgpt.site/).
Deselect `web3` to see a single group of matching versions.
The demo uses simulated hosts and opens no SSH connections.

If this helps you check your servers, [star sx on GitHub](https://github.com/malkafen/sx).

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

Without `--diff`, sx prefixes each line with the saved host name. With
`--diff --json`, each group has its own `hosts`, `stdout`, `stderr` and
`exit` fields. Both versions above returned exit code zero. To catch the
difference in CI, also check that the array contains exactly one group.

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
