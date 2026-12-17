#!/bin/sh
# Run after make from the repository root on a Linux Docker host.
set -eu
here=docs/demo
work=$(mktemp -d /tmp/sx-demo.XXXXXXXX)
net=${work##*/}
servers=
cleanup() {
  for id in $servers; do docker rm -f "$id" >/dev/null || true; done
  if [ -n "${network:-}" ]; then docker network rm "$network" >/dev/null || true; fi
  rm -f "$work"/id_ed25519* "$work"/*.mp4 "$work"/demo.gif
  rmdir "$work"
}
trap cleanup EXIT
trap "exit 1" HUP INT TERM

for image in server vhs; do
  DOCKER_BUILDKIT=0 docker build -q -t "sx-demo-$image" -f "$here/Dockerfile.$image" "$here" >/dev/null
done
ssh-keygen -q -t ed25519 -N '' -C demo -f "$work/id_ed25519"
network=$(docker network create --internal "$net")
for h in web1 web2 web3; do
  id=$(docker run -d --hostname "$h.sx.internal" --network "$net" \
    --network-alias "$h.sx.internal" sx-demo-server)
  servers="$servers $id"
  version=1.8.4
  [ "$h" != web3 ] || version=1.8.3
  docker exec -i "$id" sh -ec '
    cd /home/deploy
    cat > .ssh/authorized_keys
    chown deploy .ssh/authorized_keys
    chmod 600 .ssh/authorized_keys
    echo "$1" > VERSION
    printf "1.8.4   Health check failed\\n1.8.3   Rollback complete\\n" > deploy.log
  ' sh "$version" < "$work/id_ed25519.pub"
done

docker run --rm --network "$net" -v "$PWD/bin/sx:/usr/local/bin/sx:ro" \
  -v "$PWD/$here:/demo:ro" -v "$work/id_ed25519:/keys/id_ed25519:ro" -v "$work:/out" \
  -w /out -e DISPLAY=:0 -e SHELL=/bin/bash --entrypoint sh sx-demo-vhs -ec '
    sh /demo/setup.sh
    mkfifo /tmp/clipboard
    printf "#!/bin/sh\ncat > /tmp/clipboard\n" > /usr/local/bin/xclip
    chmod +x /usr/local/bin/xclip
    sh /demo/reader.sh < /tmp/clipboard &
    vhs /demo/console.tape
    vhs /demo/unison.tape
    test -f /tmp/read-ok
  '
docker run --rm --network none -u "$(id -u):$(id -g)" -v "$work:/out" \
  -v "$PWD/$here:/demo:ro" -w /out --entrypoint sh sx-demo-vhs /demo/render.sh
cp "$work/demo.gif" docs/demo.gif
