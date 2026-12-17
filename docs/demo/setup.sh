#!/bin/sh
set -eu
# OpenSSH reads the home directory from passwd.
d=$(getent passwd "$(id -u)" | cut -d: -f6)/.ssh
mkdir -p "$d"
cp /keys/id_ed25519 "$d/id_ed25519"
ssh-keyscan -q -t ed25519 web1.sx.internal web2.sx.internal web3.sx.internal > "$d/known_hosts"
[ "$(wc -l < "$d/known_hosts")" -eq 3 ]
chmod -R go-rwx "$d"

c=$HOME/.config/sx
mkdir -p "$c/tenants/lab"
printf 'current: lab\nstats: false\ndetach: false\nrestore: false\n' > "$c/config.yaml"
{
  printf 'version: 1\ndefaults: {user: deploy}\nhosts:\n'
  for h in db1 web1 web2 web3; do
    printf '  - {name: %s, host: %s.sx.internal, groups: [%s]}\n' "$h" "$h" "${h%?}"
  done
} > "$c/tenants/lab/hosts.yaml"
printf 'PS1="\\$ "\n' > "$HOME/.bashrc"
