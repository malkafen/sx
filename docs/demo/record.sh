#!/bin/sh
# Records docs/demo.gif from docs/demo/demo.tape against throwaway sshd containers
# (*.sx.internal) on a private Docker network. Run from the repo root after `make`.
set -eu
here=docs/demo
hosts="web1 web2 web3 api1 api2 db1 cache1"
net=sx-demo
keys=

cleanup() {
  for h in $hosts; do docker rm -f "sx-demo-$h" >/dev/null 2>&1 || true; done
  docker network rm "$net" >/dev/null 2>&1 || true
  [ -z "$keys" ] || rm -rf "$keys"
}
trap cleanup EXIT
cleanup

DOCKER_BUILDKIT=0 docker build -q -t sx-demo-server -f "$here/Dockerfile.server" "$here" >/dev/null
DOCKER_BUILDKIT=0 docker build -q -t sx-demo-vhs -f "$here/Dockerfile.vhs" "$here" >/dev/null
keys=$(mktemp -d)
ssh-keygen -q -t ed25519 -N '' -C demo -f "$keys/id_ed25519"

docker network create --internal "$net" >/dev/null
for h in $hosts; do
  docker run -d --name "sx-demo-$h" --hostname "$h.sx.internal" \
    --network "$net" --network-alias "$h.sx.internal" sx-demo-server >/dev/null
  docker exec -i "sx-demo-$h" sh -c \
    'f=/home/deploy/.ssh/authorized_keys; cat > $f; chown deploy $f; chmod 600 $f' < "$keys/id_ed25519.pub"
done

docker run --rm --network "$net" \
  -v "$PWD:/vhs" -v "$keys:/keys:ro" sx-demo-vhs "$here/demo.tape"
docker run --rm -v "$PWD/docs:/docs" --entrypoint chown sx-demo-vhs "$(id -u):$(id -g)" /docs/demo.gif
