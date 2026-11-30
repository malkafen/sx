#!/bin/sh
# Demo data for docs/screenshot.tape: placeholder hosts only (RFC 5737 / example.com).
set -eu
c=$HOME/.config/sx; s=$HOME/.local/state/sx/lab
mkdir -p "$c/tenants/lab" "$c/tenants/global" "$s"
printf 'current: lab\n' > "$c/config.yaml"
printf 'version: 1\nhosts: []\n' > "$c/tenants/global/hosts.yaml"
cat > "$c/tenants/lab/hosts.yaml" <<'Y'
version: 1
hosts:
  - name: bastion
    host: 203.0.113.10
    user: ops
    groups: [jump]
  - name: web1
    host: 10.0.1.15
    user: deploy
    jump: bastion
    groups: [prod, web]
    note: nginx front
  - name: web2
    host: 10.0.1.16
    user: deploy
    jump: bastion
    groups: [prod, web]
  - name: db1
    host: 10.0.2.10
    user: postgres
    jump: bastion
    auth: password
    groups: [prod, db]
    note: primary
  - name: staging
    host: staging.example.com
    user: app
    groups: [staging]
Y
now=$(date +%s)
for h in web1:120 bastion:600 db1:7200 web2:90000 staging:400000; do
  t=$(date -u -d "@$((now - ${h#*:}))" +%Y-%m-%dT%H:%M:%SZ)
  printf '{"time":"%s","host":"%s","op":"ssh","duration_ms":1000,"exit":0}\n' "$t" "${h%%:*}"
done > "$s/history.jsonl"
chmod -R go-rwx "$HOME/.config" "$HOME/.local"
