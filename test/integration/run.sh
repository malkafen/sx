#!/bin/sh
# Integration test: bastion (key) -> target (password, internal network only),
# client container drives bin/sx (build it first: make) through a pty.
# Then tmux.py runs a remote tmux in an sx pane on one host per TMUX_VERSIONS
# entry ("apt" is Debian's package, others are tmux releases built from source).
# restore.py restarts sx and checks that its tabs and panes come back.
# IT_SCRIPTS="tmux" runs only that part.
set -eu
versions=${TMUX_VERSIONS:-apt 3.7c 3.8}
tmuxhosts=""
for v in $versions; do tmuxhosts="$tmuxhosts tmux-$(echo "$v" | tr -cd 'a-z0-9')"; done
here=$(cd "$(dirname "$0")" && pwd)
bin=$(cd "$here/../../bin" && pwd)
(cd "$here/../.." && ${GO:-go} build -trimpath -o bin/it-screen ./test/integration/screen)
work=$(mktemp -d /tmp/sx-it.XXXXXX)
cleanup() {
  docker rm -f sx-it-client sx-it-bastion sx-it-target >/dev/null 2>&1 || true
  for h in $tmuxhosts; do docker rm -f "sx-it-$h" >/dev/null 2>&1 || true; done
  docker network rm sx-it-front sx-it-back >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT

DOCKER_BUILDKIT=0 docker build -q -t sx-it-sshd -f "$here/Dockerfile.sshd" "$here" >/dev/null
for v in $versions; do
  DOCKER_BUILDKIT=0 docker build -q --build-arg TMUX="$v" -t "sx-it-tmux:$v" -f "$here/Dockerfile.tmux" "$here" >/dev/null
done
DOCKER_BUILDKIT=0 docker build -q -t sx-it-client -f "$here/Dockerfile.client" "$here" >/dev/null
ssh-keygen -q -t ed25519 -N '' -f "$work/k"
docker network create sx-it-front >/dev/null
docker network create --internal sx-it-back >/dev/null
docker run -d --name sx-it-bastion --hostname bastion --network sx-it-front sx-it-sshd >/dev/null
docker network connect sx-it-back sx-it-bastion
docker run -d --name sx-it-target --hostname target --network sx-it-back sx-it-sshd >/dev/null
set -- $versions
for h in $tmuxhosts; do
  docker run -d --name "sx-it-$h" --hostname "$h" --network sx-it-front "sx-it-tmux:$1" >/dev/null
  shift
done
for c in sx-it-bastion sx-it-target $(for h in $tmuxhosts; do echo "sx-it-$h"; done); do
  docker exec -i "$c" sh -c 'f=/home/keyuser/.ssh/authorized_keys; cat > $f; chown keyuser $f; chmod 600 $f' < "$work/k.pub"
done
sleep 1
docker run --rm --name sx-it-client --network sx-it-front \
  -v "$bin:/sx:ro" -v "$work:/keys:ro" -v "$here/it.py:/it.py:ro" -v "$here/tmux.py:/tmux.py:ro" \
  -v "$here/restore.py:/restore.py:ro" -v "$here/status.py:/status.py:ro" \
  -e TMUX_HOSTS="$tmuxhosts" -e IT_SCRIPTS="${IT_SCRIPTS:-it tmux restore}" \
  sx-it-client sh -c 'mkdir -m700 -p ~/.ssh && cp /keys/k ~/.ssh/k && chmod 600 ~/.ssh/k &&
    touch ~/.ssh/config && ssh-keyscan -q bastion $TMUX_HOSTS > ~/.ssh/known_hosts 2>/dev/null &&
    for s in $IT_SCRIPTS; do python3 -u /$s.py || exit 1; done'
