#!/bin/sh
# A local read-only client stands in for an agent when sx copies the link.
url=$(sed -n 's|^curl -s \(http://127\.0\.0\.1:[0-9]*/[a-zA-Z0-9_-]*/\)$|\1|p')
[ -n "$url" ] || exit 1
for i in 1 2 3 4 5 6 7 8; do
  printf 'url = "%sscreen"\n' "$url" | curl --noproxy '*' -fs --config - |
    grep -q "Rollback complete" && touch /tmp/read-ok
  sleep 1
done
