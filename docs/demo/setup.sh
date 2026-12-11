#!/bin/sh
# Demo data for the VHS tapes in this directory: the key from record.sh, known
# hosts of the demo servers and one tenant of six hosts in three groups.
set -eu
# ssh reads ~/.ssh of the passwd entry, not of $HOME
d=$(getent passwd "$(id -u)" | cut -d: -f6)/.ssh
mkdir -p "$d"
cp /keys/id_ed25519 "$d/id_ed25519"
printf 'Host *.sx.internal\n  User deploy\n' > "$d/config"
ssh-keyscan -q -t ed25519 web1.sx.internal web2.sx.internal web3.sx.internal \
  api1.sx.internal api2.sx.internal db1.sx.internal > "$d/known_hosts"
[ -s "$d/known_hosts" ]
chmod -R go-rwx "$d"

c=$HOME/.config/sx; s=$HOME/.local/state/sx/lab
mkdir -p "$c/tenants/lab" "$c/tenants/global" "$s"
printf 'current: lab\n' > "$c/config.yaml"
printf 'version: 1\nhosts: []\n' > "$c/tenants/global/hosts.yaml"
{
  printf 'version: 1\nhosts:\n'
  for h in web1:deploy:prod:web:nginx web2:deploy:prod:web:nginx web3:deploy:prod:web:nginx \
           api1:dev:dev:api: api2:dev:dev:api: db1:test:test:db:primary; do
    n=${h%%:*}; r=${h#*:}; u=${r%%:*}; r=${r#*:}; grp=${r%%:*}; r=${r#*:}
    role=${r%%:*}; note=${r#*:}
    printf '  - name: %s.sx.internal\n    host: %s.sx.internal\n    user: %s\n    groups: [%s, %s]\n' \
      "$n" "$n" "$u" "$grp" "$role"
    [ -z "$note" ] || printf '    note: %s\n' "$note"
  done
} > "$c/tenants/lab/hosts.yaml"
now=$(date +%s)
for h in web1:120 web2:600 web3:900 api1:7200 api2:9000 db1:90000; do
  t=$(date -u -d "@$((now - ${h#*:}))" +%Y-%m-%dT%H:%M:%SZ)
  printf '{"time":"%s","host":"%s.sx.internal","op":"ssh","duration_ms":1000,"exit":0}\n' "$t" "${h%%:*}"
done > "$s/history.jsonl"
chmod -R go-rwx "$HOME/.config" "$HOME/.local"
