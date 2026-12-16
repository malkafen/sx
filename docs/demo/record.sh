#!/bin/sh
# Records docs/demo.gif from the VHS tapes in docs/demo against throwaway sshd
# containers (*.sx.internal) on a private Docker network. Run from the repo root
# after `make`. Needs codex and its config on this machine.
set -eu
here=docs/demo
hosts="web1 web2 web3 api1 api2 db1"
net=sx-demo
keys= cap=

# Cuts of the Unison recording in seconds; they depend on the model, so check
# them in docs/demo-unison.mp4 after each recording: the question is sent, the
# tab bar starts to show "AI reading", the answer appears. The wait for the
# model is sped up to last d_open and d_read seconds in the GIF whatever it
# took, so the times in docs/demo/captions only depend on ask.
ask=11.5 read=25 answer=39.5
d_open=2.95 d_read=5.25

cleanup() {
  for h in $hosts; do docker rm -f "sx-demo-$h" >/dev/null 2>&1 || true; done
  docker network rm "$net" >/dev/null 2>&1 || true
  rm -f docs/demo-unison.mp4 docs/demo-console.mp4
  [ -z "$keys" ] || rm -rf "$keys"
  [ -z "$cap" ] || rm -rf "$cap"
}
trap cleanup EXIT
cleanup

if ! command -v codex >/dev/null 2>&1 || [ ! -f "${CODEX_HOME:-$HOME/.codex}/config.toml" ]; then
  echo "record.sh: needs codex and ${CODEX_HOME:-$HOME/.codex}/config.toml" >&2
  exit 1
fi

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
node=$(command -v node)
prefix=$(cd "$(dirname "$(dirname "$node")")" && pwd)

# Both tapes run in one container so that the second attaches to the sx the
# first left running. The xclip stub keeps what sx copies and gives it back to
# VHS's Paste on one line, so the agent gets the link without a newline that
# would send the prompt early; VHS looks for xclip when it starts.
docker run --rm --network "$net" -e HTTP_PROXY -e HTTPS_PROXY \
  -e DEMO_NODE="$prefix/bin" -v "$prefix:$prefix:ro" \
  -v "${CODEX_HOME:-$HOME/.codex}/config.toml:/codex/config.toml:ro" \
  -v "$PWD:/vhs" -v "$keys:/keys:ro" -w /vhs --entrypoint sh sx-demo-vhs -c '
    cat > /usr/local/bin/xclip <<"EOF"
#!/bin/sh
case " $* " in
*" -out "*) tr "\n" " " < /tmp/share-link | sed "s/ *$//" ;;
*) cat > /tmp/share-link ;;
esac
EOF
    chmod 755 /usr/local/bin/xclip
    vhs docs/demo/unison.tape && vhs docs/demo/console.tape
    chown '"$(id -u):$(id -g)"' docs/demo-unison.mp4 docs/demo-console.mp4'

# the GIF: the Unison part as recorded up to the question, the wait for the model
# fast until it reads the pane, slower while it reads, then its answer and the
# console part
end=$(awk -v a="$answer" 'BEGIN { print a + 7 }')
t_read=$(awk -v s="$ask" -v d="$d_open" 'BEGIN { print s + d }')
t_answer=$(awk -v t="$t_read" -v d="$d_read" 'BEGIN { print t + d }')
k_open=$(awk -v s="$ask" -v r="$read" -v d="$d_open" 'BEGIN { print (r - s) / d }')
k_read=$(awk -v r="$read" -v a="$answer" -v d="$d_read" 'BEGIN { print (a - r) / d }')
t_console=$(awk -v t="$t_answer" 'BEGIN { print t + 7 }')

cap=$(mktemp -d)
draw= n=0
while read -r start stop kind text; do
  case $start in '#'*|'') continue ;; esac
  printf '%s' "$text" > "$cap/$n.txt"
  color=white
  [ "$kind" = note ] && color=0x8fb3d9
  draw="$draw,drawtext=fontfile=/usr/share/fonts/truetype/lato/Lato-Semibold.ttf:textfile=/cap/$n.txt"
  draw="$draw:fontsize=17:fontcolor=$color:box=1:boxcolor=0x1e2a38@0.85:boxborderw=9"
  draw="$draw:x=w-tw-28:y=h-th-26:enable='between(t,$start,$stop)'"
  n=$((n + 1))
done < "$here/captions"

docker run --rm -v "$PWD:/vhs" -v "$cap:/cap:ro" -w /vhs --entrypoint ffmpeg sx-demo-vhs -v error -y \
  -i docs/demo-unison.mp4 -i docs/demo-console.mp4 \
  -loop 1 -i "$here/overlay/link.png" -loop 1 -i "$here/overlay/wait.png" -loop 1 -i "$here/overlay/answer.png" \
  -filter_complex "[0:v]fps=25,split=4[a0][a1][a2][a3];\
[a0]trim=0:$ask,setpts=PTS-STARTPTS[s0];\
[a1]trim=$ask:$read,setpts=(PTS-STARTPTS)/$k_open[s1];\
[a2]trim=$read:$answer,setpts=(PTS-STARTPTS)/$k_read[s2];\
[a3]trim=$answer:$end,setpts=PTS-STARTPTS[s3];\
[1:v]fps=25,setpts=PTS-STARTPTS[s4];\
[s0][s1][s2][s3][s4]concat=n=5:v=1:a=0,scale=1024:-1:flags=lanczos[v];\
[v][2:v]overlay=enable='between(t,3.2,7.45)':shortest=1[v1];\
[v1][3:v]overlay=enable='between(t,$(awk -v s="$ask" 'BEGIN { print s + 0.5 }'),$t_answer)':shortest=1[v2];\
[v2][4:v]overlay=enable='between(t,$t_answer,$t_console)':shortest=1$draw,\
fps=12,split[x][y];[x]palettegen=stats_mode=diff[p];[y][p]paletteuse=dither=bayer:bayer_scale=5" \
  docs/demo.gif
docker run --rm -v "$PWD/docs:/docs" --entrypoint chown sx-demo-vhs "$(id -u):$(id -g)" /docs/demo.gif
