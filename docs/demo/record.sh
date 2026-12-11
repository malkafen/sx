#!/bin/sh
# Records docs/demo.gif from the VHS tapes in docs/demo against throwaway sshd
# containers (*.sx.internal) on a private Docker network. Run from the repo root
# after `make`. The agent tape needs codex and its config on this machine; it is
# skipped without them.
set -eu
here=docs/demo
hosts="web1 web2 web3 api1 api2 db1"
net=sx-demo
keys=
tapes="demo cli codex"

cleanup() {
  for h in $hosts; do docker rm -f "sx-demo-$h" >/dev/null 2>&1 || true; done
  docker network rm "$net" >/dev/null 2>&1 || true
  rm -f docs/demo-tui.mp4 docs/demo-cli.mp4 docs/demo-codex.mp4
  [ -z "$keys" ] || rm -rf "$keys"
}
trap cleanup EXIT
cleanup

DOCKER_BUILDKIT=0 docker build -q -t sx-demo-server -f "$here/Dockerfile.server" "$here" >/dev/null
DOCKER_BUILDKIT=0 docker build -q -t sx-demo-vhs -f "$here/Dockerfile.vhs" "$here" >/dev/null
keys=$(mktemp -d)
ssh-keygen -q -t ed25519 -N '' -C demo -f "$keys/id_ed25519"

docker network create "$net" >/dev/null
for h in $hosts; do
  docker run -d --name "sx-demo-$h" --hostname "$h.sx.internal" \
    --network "$net" --network-alias "$h.sx.internal" sx-demo-server >/dev/null
  docker exec -i "sx-demo-$h" sh -c \
    'f=/home/deploy/.ssh/authorized_keys; cat > $f; chown deploy $f; chmod 600 $f' < "$keys/id_ed25519.pub"
done

# codex runs in the recording container; its node and config come from this
# machine, read-only
opts=
if command -v codex >/dev/null 2>&1 && [ -f "${CODEX_HOME:-$HOME/.codex}/config.toml" ]; then
  node=$(command -v node)
  prefix=$(cd "$(dirname "$(dirname "$node")")" && pwd)
  opts="-e DEMO_NODE=$prefix/bin -v $prefix:$prefix:ro"
  opts="$opts -v ${CODEX_HOME:-$HOME/.codex}/config.toml:/codex/config.toml:ro"
fi

runs= n=0 labels= pre=
for t in $tapes; do
  if [ "$t" = codex ] && [ -z "$opts" ]; then continue; fi
  # shellcheck disable=SC2086
  docker run --rm --network "$net" -e HTTP_PROXY -e HTTPS_PROXY \
    -v "$PWD:/vhs" -v "$keys:/keys:ro" $opts \
    -w /vhs sx-demo-vhs "$here/$t.tape"
  name=$t
  [ "$t" = demo ] && name=tui
  runs="$runs -i docs/demo-$name.mp4"
  # the last sleep of the agent tape is the wait for the model: from there on
  # it plays faster, the rest at a slight speed-up that reads as normal typing
  if [ "$t" = codex ]; then
    d=$(docker run --rm -v "$PWD:/vhs" -w /vhs --entrypoint ffprobe sx-demo-vhs \
      -v error -show_entries format=duration -of csv=p=0 "docs/demo-$name.mp4")
    t1=$(awk -v d="$d" 'BEGIN { printf "%.3f", d - 34 }')
    pre="$pre[$n:v]fps=25,setpts='if(lt(PTS*TB,$t1),PTS/1.5,($t1/TB)/1.5+(PTS-$t1/TB)/3.2)'[v$n];"
  else
    pre="$pre[$n:v]fps=25,setpts=PTS/1.5[v$n];"
  fi
  labels="$labels[v$n]"
  n=$((n + 1))
done

# shellcheck disable=SC2086
docker run --rm -v "$PWD:/vhs" -w /vhs --entrypoint ffmpeg sx-demo-vhs -y $runs \
  -filter_complex "${pre}${labels}concat=n=$n:v=1:a=0,fps=12,split[a][b];[a]palettegen[p];[b][p]paletteuse" \
  docs/demo.gif
docker run --rm -v "$PWD/docs:/docs" --entrypoint chown sx-demo-vhs "$(id -u):$(id -g)" /docs/demo.gif
