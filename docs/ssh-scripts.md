# Handle SSH failures in shell scripts and CI

Use `sx run` to run a remote command without a terminal. For one host the
process returns the remote command's exit code. For a group, use JSON to
find the individual failures and preserve the overall status for CI.

## Prepare a non-interactive login

Run these checks as the account that will run the job. This example assumes
a tenant named `lab` with a saved group called `web`.

```sh
sx -l -t lab web
sx run -t lab -g web --dry-run -- uptime
```

Verify host keys through a trusted channel and provision the runner's
known hosts and credentials before starting the job. Without a terminal,
unanswered SSH questions fail immediately. Prefer a dedicated key with
access only to the required hosts. The [password vault](configuration.md)
has one master password across tenants.

## Print failed hosts and preserve the exit code

This shell fragment uses `jq`. It saves the status before parsing output,
so a successful JSON filter cannot hide a failed SSH command.

```sh
status=0
results=$(sx run -t lab -g web --json -T 30s -- uptime) || status=$?
if [ -n "$results" ]; then
  printf '%s\n' "$results" | jq -r '
    .[] | select(.exit != 0 or .timed_out or .error)
    | [.host, .exit, .timed_out] | @tsv
  ' || exit 1
fi
exit "$status"
```

For group runs, 0 means every command succeeded, 1 indicates a failed host,
an interruption or an output error, and 2 means preparation failed. Check stderr for the reason when
there is no JSON. Invalid command syntax exits 64.

## Bound the job

`-T 30s` stops the local SSH process per host. A remote program may continue.
If the host has the `timeout` utility, give the remote command a shorter
deadline so it has time to report its result.

```sh
sx run -t lab -T 35s -M 64k web1 -- timeout 30 df -h /
```

Check `truncated` in [JSON results](cli.md#running-a-command) before relying
on complete output. For a live stream from several hosts, use
[parallel SSH with NDJSON](parallel-ssh.md#stream-results-as-hosts-finish).
