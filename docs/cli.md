# sx CLI reference for SSH and SCP

```
sx [-t tenant] [--preset name] [-f filter] [-n name] [-g groups] [target [ssh options]]
sx [-t tenant] [--preset name] target [ssh options] -- command
sx -l [--json] [-t tenant] [filter]
sx run [--dry-run|--diff] [-t tenant] [--preset name] [--json|--ndjson] [-T time] [-M size] [-P n] (target [ssh options] | -g groups | --regex pattern | --hosts names) [--and groups] [--exclude groups] -- command
sx cp [--dry-run] [--json] [--atomic] [--verify] [--no-clobber|--backup] [--progress] [-t tenant] [--preset name] [-T time] [-r] [-p] source... target
sx cp [-P n] (-g groups | --regex pattern | --hosts names) [--and groups] [--exclude groups] [options] file remote-path
```

`sx -h`, `sx run -h` and `sx cp -h` give a short help with examples. A usage error
exits 64 and prints a message, sometimes followed by the `usage:` lines.
Startup leaves the terminal in its original mode until sx needs interactive input.

```
sx                                   open the TUI (last tenant, first start: global)
sx -t lab                            open tenant lab (created after a confirmation)
sx deploy@10.0.1.15 -p 2222          connect at once; saved after a successful login
sx -t lab -n web1 deploy@10.0.1.15   save under the name web1
sx -g prod,web deploy@10.0.1.16      save in the groups prod and web
sx -t lab db1 -J bastion             through the saved jump host bastion
sx -t lab web1 -- uptime             run a command once, no TUI, exit with its code
sx run --regex 'web[0-9]+' -- uptime  all saved names matching the full pattern
sx -l -t lab prod                    list the hosts of lab matching "prod"
sx -l --json                         the same as JSON, for scripts and AI agents
```

Saved names must match exactly, including case. If only `web10` exists, `sx web1` opens
the filtered list with an error. Commands and copies fail before connecting.
For a new address, use an IP literal, `user@host`, `host:port` or (in the TUI) `-n name host`.
This applies to DNS names too. Search with `sx -l web` to find a saved name.

For a saved name starting with a hyphen, end the options before the name, e.g.
`sx run -- -edge -- uptime` or `sx cp -- -edge:/tmp/log .`. To select it in a host
list, use `sx run --hosts=-edge,web1 -- uptime`.

A new address is `[user@]host[:port]`, IPv6 as `[addr]:port`. Ports must be in the range 1-65535.
sx passes the port to ssh as
`-p`, and an explicit `-p` wins over the port in the address.
If `@` is present, the user must be nonempty and cannot contain another `@`.
The `-l`, `-p`, `-i`, and `-J` SSH options each require a value. You can combine
short options, for example `-vp 2222` or `-vJgate`. As in OpenSSH, the first
`-l` and the first `-p` win if repeated. Use `-J` only once.
SSH options go after the target; sx options such as `-n` go before it.
An SSH option that needs a value takes the next word even if it looks like
an option or separator. For example, in `-l --` the login is `--`.

For a saved name or an address, sx passes each `-i` value unchanged to ssh.
Quote paths with spaces in your shell, for example
`sx run user@192.0.2.11 -i "/tmp/key dir/id" -- hostname`.
Only ssh checks the file. The [TUI](tui.md#connecting) can connect with a path
that sx cannot save.

In `-J gate,inner`, the first hop keeps its own jump chain. Each later hop
uses the preceding hops in place of its configured jump. Use a saved name,
a generated SSH alias such as `lab.gate`, or an address. sx checks the vault
for password hosts in the selected tenant throughout the route. Changing
the user or port skips that host's stored password and allows public keys on
the hop unless you set `PreferredAuthentications` explicitly.
For a port-only change or a login outside `[A-Za-z0-9_.-]`, the setting applies to
every use of that alias on this route. Aliases of other tenants
use their own routes without loading passwords from those tenants.
Preview the route with `sx run --dry-run db1 -J gate,inner -- uptime`.

When an explicit target or jump address matches a saved host, sx uses the same
inventory for the connection and its vault password checks. Later edits cannot
redirect the login, even when the host name is the address. The TUI skips storing
a typed password if the host has moved. It does not save a new host if the
matched jump route changed during login.

Without `-t`, sx uses the last tenant saved in `config.yaml`. If the file or its `current`
key is absent, sx uses `global`. If sx cannot read the file, parse it or find a valid
tenant named by `current`, `sx run` (including `--dry-run`), `sx cp`, `sx -l` and
`sx target -- command` exit 2. Use `-t lab` to choose a tenant explicitly.
The TUI still falls back to `global`.

An empty or blank tenant, such as
`-t ''` or `--tenant=`, is a usage error in every mode, including `sx -l`, `sx run` and `sx cp`.
A `-t` after the target is the ssh option.

Groups are set when the host is saved: `-g prod,web` on the command line, or `+prod +web`
(also `+prod,web`) after the address in the search line, e.g.
`deploy@10.0.1.16 -p 2222 +prod +web`; the `+` words are not passed to ssh. They apply only
after a successful login. If the target is a saved host (by name, or the same address) the
missing groups are added to it. sx skips the update and warns if the
matched name now points to another login, address or jump route. `-g` cannot be used with a command (`--`).

Select a [connection preset](configuration.md#connection-defaults-and-presets) before
the target or group. For a saved host the choice applies to this invocation only.
A newly saved address keeps the preset name and any explicit overrides.

```sh
sx -t lab --preset vpn 10.0.1.15
sx run -t lab --preset farm -g web -- uptime
sx cp -t lab --preset vpn file.txt web1:/tmp/
```

## Connection keepalives

Like the TUI, `sx run`, `sx target -- command` and `sx cp` add
`-o ServerAliveInterval=10` when `ssh -G` reports no positive interval.
With the default `ServerAliveCountMax` of 3, ssh detects a lost connection
in about 30 seconds. A quiet command can run indefinitely while the server
answers. Use `-T` with `sx run` or `sx cp` to limit elapsed time.

A positive interval in the effective host options, `~/.ssh/config` or an SSH
`-o` option wins. An explicit zero looks the same as the default in `ssh -G`,
so sx also sets it to 10. If the probe fails, sx adds no interval. A reused
ControlMaster keeps its own connection settings.

## Stopping local SSH processes

The rules below also apply to `ssh -G` probes and their `Match exec` children.
A canceled probe receives SIGKILL immediately.

When stdin is not a terminal, `sx run`, `sx target -- command` and `sx cp` stop the
local SSH jump chain on a timeout, SIGINT, SIGTERM, SIGHUP or a broken output
pipe. sx gives ssh or scp up to 2 seconds to exit, then sends SIGKILL.
Once ssh or scp exits, sx kills any remaining processes in its private group
immediately if the run was interrupted. On a normal exit, jump processes can
finish on their own. A detached ControlPersist master keeps its own session.

With a terminal on stdin, ssh and scp stay in the same shell job as sx.
Ctrl+Z suspends the job. If a background job tries to read the terminal,
SIGTTIN stops the job and `fg` resumes it in the foreground. sx never signals
the whole job, which may include other pipeline commands. On Linux with pidfds and
`/proc`, sx also stops jump children it can identify before signaling ssh or
scp. A child that has already lost its parent can escape cleanup. On macOS
and systems without these facilities, sx can only signal ssh or scp directly.
For unattended jobs, redirect stdin from `/dev/null` if no input is needed.

## Running a command

`sx [-t tenant] [--preset name] target [ssh options] -- command` runs the command once
without the TUI. sx passes stdin through and sends ssh's output to stdout and stderr.
It returns the remote command's exit code (255 for an ssh error) unless writing output
fails. Scripts and agents can run commands without a terminal.

```sh
sx -t lab web1 -- df -h /
sx web1 -- systemctl is-active nginx || echo down
sx web1 -- 'cat > /tmp/motd' < motd.txt
```

For both `sx` and `sx run`, OpenSSH joins the arguments after `--` with spaces.
The remote shell parses the resulting command string. Your local shell removes
its own quotes, so a local argument like `'a b'` can become two words and `''`
can disappear. To preserve both arguments, pass one command string with quotes
for the remote shell.

```sh
sx run -t lab web1 -- "printf '[%s]\n' 'a b' ''"
```

With a POSIX shell, this prints `[a b]` and `[]` on separate lines. For multiline
commands or complex quoting, use [`sx run --script -`](#running-a-script-from-stdin)
with a quoted here-document delimiter.

- The target resolves as above. An empty target (such as an empty `"$HOST"` argument)
  or a missing name stops the command with exit code 2.
- Both `sx` and `sx run` reject a blank command or a trailing `--` with exit 64.
  In a selection, a second `--` needs a nonblank command after it and is passed
  along as its first word. This also applies to policy checks and previews.
  An empty command could let a remote
  login shell execute stdin. sx accepts empty arguments locally in a nonempty command.
  Use `sx web1` without `--` for an interactive session.
- With a terminal ssh questions (host key, password) and the master password are asked in
  it; without one they are refused at once, so an unknown host key fails instead of waiting.
  Hosts with keys and known host keys work.
- A host with a password from the vault needs the master password: on a terminal it is asked,
  without one (cron, CI, an AI agent) it is taken from `SX_MASTER`, else the command fails with
  exit 2. sx removes `SX_MASTER` from its environment at once, so ssh, the remote side and
  local shells never see it, and the passwords reach ssh only through askpass. Keep it out of
  shell history and logs, e.g. `SX_MASTER=$(secret-tool lookup sx master) sx web1 -- uptime`.
- A new address is not saved; `-n`, `-f`, and `-g` are rejected. The tenant must exist.
- Exit code 2 (with a message on stderr): sx could not run the command, for example because
  of those flags, a missing name, an unknown tenant, or a master password needed without a
  terminal. Other command-line usage errors exit 64.
- Exit code 3: the [command policy](configuration.md#command-policy) of the tenant forbids the
  command. It also covers `sx run`, `sx cp` and `--dry-run`; nothing starts on any host.
- Use `-t` for a full-screen program: `sx web1 -t -- htop`. The outer TERM is passed on.

`sx run` is the same for one host (`sx run web1 -- uptime`) and adds a group and JSON:

```sh
sx run -g prod -- systemctl is-active nginx    # every host in prod, 10 at a time (-P n)
sx run -g web,db --json -- df -h /             # [{host, exit, stdout, stderr, duration_ms, timed_out, truncated, error, error_kind, stage, ssh_hint}]
sx run --json web1 -- cat /etc/os-release      # one host as JSON, exit code of the command
sx run -T 30s -g web -- journalctl -fu nginx   # close ssh after 30 seconds on each host
sx run -M 64k --json -g web -- cat /var/log/syslog   # the first 64 KiB of each output
sx run --ndjson -g prod -- apt-get -s upgrade  # a JSON line per host as it is done
```

Preview the destination list before a run with `sx run --dry-run -g web --json -- uptime`.
Text shows the tenant, target count, routes from the first gateway to each target
and whether sx would ask to unlock an existing vault. JSON gives
`{tenant, count, hosts}`; each route contains the destination, its assigned `preset`,
any `--preset` override, `jumps` in connection order and `needs_vault`.
`--ndjson` prints one route per line. The preview uses sx settings only. An empty
user means OpenSSH chooses it, and the default port is shown as 22. External SSH
configuration can change the result. No SSH process starts, no command runs and
the vault stays closed. A subsequent run reads the configuration again.

If another `sx run` option consumes a separate `--dry-run` argument as its value,
sx exits 64 before connecting. This check excludes SSH option values after the
target, so `-i --dry-run` names a key file and does not request a preview.
For a group literally named `--dry-run`, use
`--groups=--dry-run`. Repeated preview flags must agree. For example,
`--dry-run --dry-run=false` exits 64.

- Select a list of exact saved names with `--hosts web1,web3,web7`. A missing name
  stops the entire run before any connection. Repeated names run once.
- Choose one of `--hosts`, `-g` or `--regex`. Add `--and web,linux` to require both
  groups and `--exclude maintenance,offline` to skip hosts in either group.
  Both `--hosts --exclude` and `--hosts=--exclude` select a host named `--exclude`.
  Pass a literal `--` with an equals sign, as in `--hosts=-- -- uptime` or
  `--exclude=--`. A selector value cannot double as the command separator. In the remote command, `--exclude --`
  is passed through to ssh.
  An unknown group in `-g`, `--and` or `--exclude` stops the run before any
  connection; a group is known when a saved host of the tenant is in it.
  These filters also apply to `--dry-run`. Use `--` before the command. For example,
  `sx run -g prod --and web --exclude maintenance --dry-run -- uptime`.
- `--regex 'web[0-9]+'` matches entire saved names using Go regular expressions.
  Use `.*web.*` for a substring. The pattern is case-sensitive by default. Use
  `--` before the command. This runs in group mode even with one match.
  No matches exit 2. An empty or invalid pattern exits 64.
- An empty group list (`-g ''`, `--groups=` or `-g ,`) exits 64 before host resolution.
- Give the groups as one comma-separated list (`-g blue,red`). Repeating `-g` or
  `--groups`, in any mix of the two, exits 64 before host resolution.
- `-g` takes the saved hosts in any of the groups, by name; each line of their output comes
  with the host name in front (`web1 | active`), stderr to stderr. stdin is not passed on and
  ssh questions are refused. With `-P 1`, hosts run one at a time in the same name order
  shown by `--dry-run`. The master password, if a host needs the vault, is asked once
  on a terminal or taken from `SX_MASTER`. All selected hosts are prepared before any command
  starts, and they keep the addresses, jump hosts and options they had then, even if
  `hosts.yaml` or `~/.ssh/config` changes during the run. Other files that `~/.ssh/config`
  includes are read when each host starts. With a direct sx Include, the snapshot
  includes `/etc/ssh/ssh_config` as a user include. Custom system config locations
  and relative system includes can behave differently. A separate ssh launched by
  a custom `ProxyCommand` can still read live files.
  A policy denial exits 3. Other local preparation failures exit 2. Neither runs a remote
  command. SSH and command
  failures after launch still produce per-host results. Lines longer than 64 KiB are split.
  Prefixed text converts CRLF to LF and keeps other carriage returns, including
  one at the end of an unfinished line or at the `-M` limit.
- Exit code: the command's for one host; for a group 0 when every host exited 0, else 1 with
  `sx: 2 of 5 hosts failed: web2 (exit 3), db1 (exit 255)` on stderr.
  A policy denial exits 3. Other failures before launch exit 2.
- If `sx run` or `sx target -- command` cannot write output, for example on a full disk,
  sx keeps draining ssh output so the commands can finish. This includes the last
  bytes buffered by `-M`. If writing stdout fails, compact text output still
  forwards remote stderr, and a text `--diff` reports each group’s stderr on stderr.
  sx reports the write error once on stderr if possible and
  exits 1 even if a command failed or timed out. Host results keep their own status.
- When the reader of a pipe goes away, as in `sx run … | head -1`, the next write to it stops the
  run: ssh gets SIGTERM, then SIGKILL 2 seconds later, no further hosts start, and sx prints
  the error and exits 1. A remote command may go on running on the host.
- After SIGINT (Ctrl+C), SIGTERM or SIGHUP `sx run` starts no further hosts. Running ssh processes
  get the same signal, then SIGKILL 2 seconds later. A group exits 1 and lists the hosts that
  never started as `web2 (not run)`; in JSON they have `"exit": 2` and `"error_kind": "not_run"`.
  One host exits with the status of ssh, or 2 if ssh did not start.
  This includes signals while reading `--script -`, waiting for the master
  password or unlocking the vault. sx stops waiting, restores terminal echo
  and reports every selected host as not run. JSON and NDJSON results go to
  stdout even for one host. If target resolution fails, sx reports the usual
  preparation error instead. The same signals stop `sx target -- command`
  and `sx cp` with exit 2 before launch. sx ignores further signals while
  finishing the run.
  If a signal kills ssh, even from outside sx, the result is `interrupted` with
  exit 128 plus the signal number (143 for SIGTERM). After login, ssh can catch
  the signal and exit 255. sx reports `interrupted` for that exit when it sent
  the signal. In either case the remote command may never have started or may
  still be running. Other exit statuses stand, including success. If ssh succeeded
  but the signal cut off its output, sx exits 1 and reports `output_interrupted`.
- If a pipe or socket on stdout or stderr stays full, or terminal output is paused
  with Ctrl+S, sx waits for output to resume.
  A host timeout or signal gives blocked writes up to 2 more seconds.
  This limit also applies when several processes write to the same pipe.
  sx leaves the caller's blocking mode unchanged. A timeout affects
  only that host. Printing buffered results (JSON, NDJSON, diff and compact output)
  has no host deadline. After the 2 seconds, sx allows up to 500 ms more to
  finish printing buffered results on a terminal that is still accepting data.
  A signal can interrupt that step too, even after all hosts finish. In that
  case sx exits 1 and the results may be incomplete or invalid JSON.
- `--json` prints the results after all hosts are done, in the order of the names.
  `--ndjson` prints each result on one line as soon as its host is done, in the order they
  finish, so a slow host does not hold back the others; the exit code is the same. stdout and
  stderr are JSON strings: bytes that are not UTF-8 become `�`, so binary output needs the
  text form (or `base64` on the host).
- `-T` / `--timeout` (`30` seconds, `90s`, `5m`) sets a deadline for each host after preparation,
  when its worker starts. The `ssh -G` check for connection settings, the command and draining
  ssh output share that deadline. If the check times out, sx skips the command.
  After ssh exits, sx keeps copying output for slow readers. Output still pending at
  the deadline counts as a timeout. An idle jump host holding an empty pipe open
  preserves the exit status of ssh. If the command is running, sx sends ssh SIGTERM,
  then SIGKILL 2 seconds later. A timeout gives host status 124, `sx: web1: timed out after 30s` on stderr,
  `"timed_out": true` in JSON, with the output it gave so far. ssh closes the connection, but
  a remote command that neither reads nor writes may go on running on the host; to be sure,
  also limit it there: `sx run -T 70 web1 -- timeout 60 ./job`.
- `-M` / `--max-output` (`65536`, `64k`, `1m`) limits stdout and stderr separately per host.
  sx keeps the first bytes up to the limit and backs up only if the cut would split a valid
  UTF-8 character. The command runs to completion. A cut is reported as
  `sx: web1: stdout cut at 64 KiB` on stderr (`web1 | sx: …` for a
  group) and as `"truncated": true` in JSON.
  In streaming group output the notice adds no empty prefixed line.
- Options of `sx run` go before the target or `--`. A `--json`, `--ndjson` or `--dry-run` after `--`
  (`sx run -g prod -- cat /etc/passwd --json`) is a usage error instead of text output; to pass
  it to the remote command, quote the command: `sx run -g prod -- 'lsblk --json'`.
- Both `sx target` and `sx run target` reject long options and values for `-T` or
  `-M` among the SSH options. For example, `-T 5`, `-T5`, `-T=5` and `-M64k` there
  exit 64 before ssh starts. Use `sx run -T 5 -M 64k web1 -- uptime`.
  SSH flags such as `-T`, `-M`, `-Tv` and `-Tp 22` still work. A digit immediately
  after an initial `-T` or `-M` counts as a value, so write `-T -4` or `-M -6`
  to select an address family.
- A saved host named `run` is reached as `sx -t tenant run`.

### Machine-readable failures

With `--json` or `--ndjson`, failed host results include `error_kind` and
`stage`. Successful results omit both. The fields also apply to JSON diff
groups. Summaries only report counts and names.

| Stage | Error kinds | Meaning |
|---|---|---|
| `prepare` | `host_not_found`, `tenant_not_found`, `tenant_error`, `script_error`, `vault_locked`, `vault_error`, `policy_denied`, `prepare_failed` | sx could not prepare the run |
| `run` | `local_error`, `timeout`, `not_run`, `remote_exit` | local execution error, sx deadline, sx interrupted before the host started, or other nonzero command status except 255 |
| `run` | `interrupted` | a signal killed ssh or ssh exited 255 after sx sent a signal (host deadlines still give `timeout`) |
| `run` | `output_interrupted` | ssh succeeded but a signal cut off its output (exit 1) |
| `ssh` | `ssh_or_remote_exit` | ssh exited 255 without a signal from sx (SSH failure or remote exit 255) |

A run-wide preparation failure still exits 2 (3 for `policy_denied`) with empty stdout. The last
stderr line is a JSON object containing `exit`, `error`, `error_kind` and
`stage`. Warnings may precede it. Usage errors (64) stay in plain text.
Invalid option values are quoted in full, including spaces and punctuation.
Tenant selection failures use `tenant_error` or `tenant_not_found`, including with `sx -l --json`.
A command that itself exits 2, 124 or 143 has `remote_exit` in its result.

OpenSSH and remote commands share stderr and can both exit 255. For
`ssh_or_remote_exit` only, when the first 4 KiB of stderr, before
`--tail` or `-M`, contain a common English OpenSSH diagnostic, the result adds
`ssh_hint`: `auth_failed`, `host_key_verification_failed`, `dns_failed`,
`connection_timeout` or `connection_refused`. A remote command can print the
same line, so treat `ssh_hint` as untrusted text, not as proof that the command
did not run. sx does not retry. Do not retry based on `ssh_hint` alone. A
timeout or disconnect may leave work running.

### Compact output

```sh
sx run -g web --only-failed --json -- systemctl is-active nginx
sx run -g web --summary --json -- uptime
sx run --tail 50 web1 -- journalctl -u nginx
```

- `--only-failed` keeps results with nonzero exit status. A successful run
  prints an empty JSON array or no text or NDJSON records. Output is
  buffered until each host finishes. Use `-M` or `--tail` for large logs.
  With `-M`, the truncation notice starts on its own line in stderr without an extra blank line.
- `--summary` discards both streams and reports totals and failed names.
  With `--json` the result is one object, for example
  `{"total":3,"success":2,"failed":1,"failed_hosts":["web2"]}`.
  This counts timeouts and interruptions as failures but omits per-host diagnostics.
  `not_run_hosts` lists only hosts that never started and is omitted when empty.
  Use it alone or with `--json`, without other filters on output.
- `--tail N` keeps the last N lines of stdout and stderr separately per host.
  An unfinished last line counts. JSON marks omitted lines with `truncated`.
  Plain text shows the tail without a separate notice.
  Long lines can still use a lot of memory. Choose either `-M` or `--tail`.
  With `--diff`, comparison still uses all bytes.

Put these flags before the target. They preserve exit codes and require a real
run. Like JSON, compact text output waits for each host to finish. They do not
reduce SSH traffic.

With one target, `--json`, `--ndjson` and compact output pass redirected stdin
to ssh. For example, `sx run --json web1 -- sh -s < checks.sh`. A terminal
on stdin is never read there, and `-g`, `--hosts` and `--regex` never pass
stdin on (except for `--script -`).

### Running a script from stdin

Use `--script -` instead of `-- command` to send the same shell script to each
host, including with JSON output. Quote the delimiter to keep variables and
command substitutions for the remote shell.

```sh
sx run -g web --json --script - <<'EOF'
hostname
df -h /
EOF
sx run --script - web1 < checks.sh
```

Choose one target without extra SSH options or a group, regex or host list.
For a saved name starting with a hyphen, end the options before the target,
for example `sx run --script - -- -edge < checks.sh`.

sx checks the tenant before reading stdin. It reads the entire script once
(1 byte to 8 MiB) before creating a missing `global` tenant or launching commands.
Each host runs `sh -s` with its own copy on stdin. The shell's exit status is
the result. ssh runs with `-T`, so no pseudo-terminal is allocated even with
`RequestTTY force`. This prevents script echo and CRLF conversion.
Commands after `--` keep the host's `RequestTTY`.
Redirect commands that read stdin (for example, `ssh`) from
`/dev/null` so they cannot consume the script. Redirected stdin is required,
so vault passwords need `SX_MASTER`. A dry run skips stdin.

### Comparing results

```sh
sx run -g web --diff -- nginx -v
sx run --hosts web1,web2,web3 --diff --json -- uname -r
```

`--diff` waits for the selection to finish and prints matching results once,
largest group first. Ties follow the first host name. It compares stdout and
stderr separately, including whitespace and bytes beyond the `-M` limit. Exit
codes, timeouts, truncation and sx errors also distinguish results. A difference
alone does not change the exit status. A failed host still makes sx exit 1.

Text shows the host count, names, exit code and any output on stdout, with the
two streams labeled. JSON gives an array of objects with `count`, `hosts`,
`exit`, `stdout`, `stderr` and the usual optional error and timeout fields.
Use `-M` to bound retained output per stream per host. Use a group, regex or
host list. `--diff` cannot be combined with `--ndjson` or `--dry-run`.

## Copying files

For one saved host, use `host:path` with the exact saved name. To upload
one file to a selection, give the remote path without a host prefix.
Both forms use the saved jump hosts, users, ports, keys and vault passwords.
Without a terminal the master password comes from `SX_MASTER`.

```sh
sx cp -T 5m ./app.tar.gz web1:/tmp/    # upload within five minutes
sx cp -r db1:/var/log/nginx ./logs     # download a directory
sx cp -t lab a.conf b.conf web1:/etc/  # several sources
sx cp web1:a.conf web1:b.conf ./       # download both files
```

`-T` / `--timeout` accepts the same values as `sx run` (for example `30` for
30 seconds, `90s` or `5m`). Each host gets its own deadline for `ssh -G`,
file transfers and progress output after preparation and any vault prompt.
On timeout sx [stops the local processes](#stopping-local-ssh-processes).
A single-host command exits 124. A selection exits 1 and reports 124 for
the timed-out host, even for a selection of one. Writes to full pipes,
sockets or paused terminals get up to two more seconds. With plain scp
a partially copied file can remain at the destination.

### Preview and JSON

Use `sx cp --dry-run ./app.tar.gz web1:/tmp/` to preview an upload or download.
It checks the saved route, policy and local file types, then prints the host,
direction and paths. It never connects, refreshes SSH aliases or unlocks the
vault. Remote existence, permissions and space remain unchecked. Use one
direction per preview and put flags before paths. Use `--` before literal paths
named like flags.

Put `--json` first for one JSON object on stdout, including argument errors
after that flag. The report omits paths, raw diagnostics and file contents.
The top-level `exit` matches the command exit code unless writing the report
fails (exit 1). `status` is `ok`, `planned` or `failed`. The `hosts` array
is empty before host resolution. A failing result includes `error_kind`
such as `usage`, `prepare_failed`, `policy_denied`, `transfer_failed`,
`progress_failed`, `timeout` or `interrupted`. Check `stage` before
interpreting a transfer exit code.

```json
{"status":"planned","exit":0,"dry_run":true,"hosts":[{"status":"planned","exit":0,"host":"web1","direction":"upload","stage":"prepare","timed_out":false}]}
```

### Atomic file transfers

`sx cp --atomic web1:/tmp/app ./app` stages a single download inside a
private directory beside the destination. Both preview and download follow
local directory symlinks before resolving `..`. After scp succeeds, sx syncs
the file and renames it into place. An existing directory receives the
source basename. Use a literal source without glob syntax. The destination
file must be regular or absent. Use `-p` for source times and permissions,
otherwise the new file is private (0600). Replacement creates a new inode.
A cleanup error can be reported after the new file is already in place.

For uploads, `sx cp --atomic ./app web1:/tmp/app` streams the file through
OpenSSH without a PTY. A remote POSIX shell needs GNU coreutils including
`mv --no-copy -T`. The copy and script policies must both permit this.
Use a relative or absolute path. An existing directory receives the local
basename. Files default to 0600. Use `-p` to keep permissions and mtime
to the second. A private temporary directory beside the destination holds
the upload until the expected byte count and a separate completion line
arrive. The source must end at its reported size. An early end, a read
error or extra data (including nonempty files reporting zero bytes under
`/proc`) prevents replacement. A failed rename never falls back to copying over the destination.

If SSH loses the confirmation, `commit_unknown` means the file may
already have been replaced. Inspect the destination before retrying.
A server crash or forced termination can leave a temporary directory.

`--verify` implies `--atomic`. It compares the source and staged file
with SHA-256 before replacement. The remote host needs `sha256sum` and
permission for scripts. Downloads use a second SSH login with the same
configuration to hash the remote source. With `-p`, sx restores the access
and modification times from scp after verification, before replacing the
destination. Use relative or absolute paths.
A missing checksum or mismatch fails with `verification_failed` and
leaves the destination intact. Keep the source unchanged while copying.

`--no-clobber` implies `--atomic` and fails if a destination file already
exists. A single hard link publishes the staged file only if the name is
still free at the end of the transfer. The destination
filesystem must support hard links. Uploads need GNU `ln -T`. If exclusive
creation fails, sx reports `no_clobber` without replacing the existing file.

Use `sx cp --atomic --verify --backup config.yaml web1:/opt/app/config.yaml`
to save the previous contents in `/opt/app/config.yaml.bak` after verification
and before replacement. In either direction `--backup` implies `--atomic`.
The backup is a separate copy with mode 0600, published using a hard link.
An existing backup or a backup failure stops replacement (`backup_failed`).
For downloads, `--dry-run` checks the backup name when the destination
exists, including inside a target directory. Remote backup names are
checked only during upload. A completed backup can remain if replacement
fails. A missing destination is
created exclusively without a backup. Coordinate other writers to existing
files. Choose either `--backup` or `--no-clobber`.

`--progress` implies `--atomic` and prints the host and byte count to stderr,
even without a terminal. It measures bytes read from the upload source or
written to the staged download. Check the exit code or JSON report for the
final outcome. A dry run prints no progress. If the copy succeeds but
writing progress fails, the host reports `stage: "progress"` with
`error_kind: "progress_failed"` and exit 1. A timeout at this stage reports
`error_kind: "timeout"`, `timed_out: true` and exit 124. In both cases the
file is already in place. A group reports `progress_failed` at the top
level only when all its failures have that kind. Check individual hosts
before retrying.

### Group uploads

Use `sx cp --hosts web1,web2 ./app /tmp/app` to upload one regular file to
each selected host. Omit the host prefix on both paths. Put all options
before the paths. For literal names starting with a dash, put `--` before
both paths, as in `sx cp -g web -- ./app --json`. Repeat `--hosts` or
separate names with commas. sx sorts and deduplicates names, checks all
routes, copy policies and `max_hosts` before transferring, and unlocks the
vault once. Each host has its own timeout and destination. Use `--atomic`
for safe replacement on each host. There is no cross-host rollback.

A group upload refreshes the generated SSH aliases and uses a private snapshot
of the same inventory for all selected hosts. `--dry-run` previews the selection
offline without refreshing aliases. A transfer failure on one host
does not stop the others. Results are in host name order. JSON includes
`not_run` for resolved hosts skipped after cancellation or a preparation
error. Group transfers exit 0 on success or 1 if any failed or did not run.
Preparation, policy and usage errors retain exits 2, 3 and 64. Interrupting
a group copy during vault unlock exits 2 with `interrupted` and marks every
selected host `not_run`.

`sx cp -g web --and linux --exclude maintenance --dry-run ./app /tmp/app`
selects hosts just like `sx run`. Choose one of `--hosts`, `-g` / `--groups`
(any listed group) or `--regex` (match a whole saved name). Add `--and` to
require every listed group and `--exclude` to skip hosts in any listed
group. Unknown groups and empty selections fail before connecting.

Group uploads run up to ten transfers at once. Set `-P 1` for sequential
copies or use `--parallel N` with a positive limit. For example,
`sx cp -g web -P 2 --verify --json ./app /tmp/app` starts at most two
uploads at a time. Cancellation stops active transfers and skips queued
hosts. Progress can arrive in any order. Results stay in host name order.

With `-T`, writing the final group summary, preview or JSON report to
stdout gets a separate deadline of the same length for the entire report,
plus the usual output grace period. A failed report write exits 1. The
transfers have already finished when the group summary is written.

### Connections and scp

scp can start a separate login for each remote source. sx tries each stored
password once per login, including on jump hosts. If the password is rejected,
sx can prompt on the terminal for a single host. Group transfers and
non-interactive copies refuse the retry. Interrupting a single-host copy
during vault unlock exits 2 and reports `interrupted` at the `prepare` stage.

Each host keeps its saved address and jump hosts throughout the copy, even
if another sx process refreshes the aliases between files. As with group runs, sx takes a
private snapshot of the aliases and, if it includes them directly, `~/.ssh/config`.
Other included files and a custom `ProxyCommand` can still use live settings.

With scp in SFTP mode (the default since OpenSSH 9.0), a remote file name
can include a newline. Pass the entire `host:path` as one argument. Policies
that restrict commands or copies, including `cp_paths`, reject such paths.

Write a local path with a colon as `./a:b`. For plain scp, `-r` copies
directories and `-p` keeps times and modes. Without a selection, plain
copies return scp's exit code, 124 on timeout, 2 if sx could not start
scp or 3 on a [policy denial](configuration.md#command-policy).
If sx cannot write scp's messages, it reports the error once if possible and exits 1
even if scp failed or timed out. A closed pipe stops the copy. Other write failures
let scp finish, so the file may already have been copied.
A host named `cp` is reached as `sx -t tenant cp`.

## Listing hosts

`sx -l [--json] [-t tenant] [filter]` prints the hosts of a tenant and exits, no terminal
needed. The filter works like the search line and checks the name, address, groups and note.
Matching is fuzzy by default. Prefix a word with an apostrophe to match it as a
case-insensitive literal substring. For example, `sx -l "'prod"` matches `prod`,
`production` and `Prod` in any of those fields. If any word starts with an apostrophe,
every word must match. Words without an apostrophe still match fuzzily.

Hosts are sorted by name, with the best matches first when filtering.
The table has `NAME ADDRESS JUMP GROUPS NOTE`. `--json` gives an array
of objects with `tenant`, `alias` (the `ssh_config` alias, so `ssh lab.web1` works too),
`address`, `name`, `host`, `port`, `user`, `identity`, `jump`, `auth`, `groups`, `note`,
`options` and `last_used`. When a session ends, sx skips its history entry if the
saved name, login, address or jump chain changed, or if sx is writing that inventory.
When [rules](configuration.md#command-policy) apply by host name,
group or tenant, `policy` lists them. Passwords are never printed. A failed write exits 1.

To list only hosts in the group named exactly `prod`, check the `groups` array with `jq`.

```sh
sx -l --json -t lab | jq -r '.[] | select((.groups // []) | index("prod")) | .name'
```
