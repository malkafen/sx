#!/bin/sh
# Integration test: bastion (key) -> target (password, internal network only),
# client container drives bin/sx (build it first: make) through a pty.
set -eu
here=$(cd "$(dirname "$0")" && pwd)
bin=$(cd "$here/../../bin" && pwd)
work=$(mktemp -d /tmp/sx-it.XXXXXX)
cleanup() {
  docker rm -f sx-it-client sx-it-bastion sx-it-target >/dev/null 2>&1 || true
  docker network rm sx-it-front sx-it-back >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

DOCKER_BUILDKIT=0 docker build -q -t sx-it-sshd -f "$here/Dockerfile.sshd" "$here" >/dev/null
DOCKER_BUILDKIT=0 docker build -q -t sx-it-client -f "$here/Dockerfile.client" "$here" >/dev/null
ssh-keygen -q -t ed25519 -N '' -f "$work/k"
docker network create sx-it-front >/dev/null
docker network create --internal sx-it-back >/dev/null
docker run -d --name sx-it-bastion --hostname bastion --network sx-it-front sx-it-sshd >/dev/null
docker network connect sx-it-back sx-it-bastion
docker run -d --name sx-it-target --hostname target --network sx-it-back sx-it-sshd >/dev/null
for c in sx-it-bastion sx-it-target; do
  docker exec -i "$c" sh -c 'f=/home/keyuser/.ssh/authorized_keys; cat > $f; chown keyuser $f; chmod 600 $f' < "$work/k.pub"
done
sleep 1
docker run --rm --name sx-it-client --network sx-it-front \
  -v "$bin:/sx:ro" -v "$work:/keys:ro" -v "$here/it.py:/it.py:ro" \
  sx-it-client sh -c 'mkdir -m700 -p ~/.ssh && cp /keys/k ~/.ssh/k && chmod 600 ~/.ssh/k &&
    touch ~/.ssh/config && ssh-keyscan -q bastion > ~/.ssh/known_hosts 2>/dev/null && python3 -u /it.py'
