#!/bin/sh
set -eu
export XDG_CACHE_HOME=/tmp
tmp=$(mktemp -d)
trap 'rm -f "$tmp"/*.svg; rmdir "$tmp"' EXIT

frame() {
  cat <<SVG
<svg xmlns="http://www.w3.org/2000/svg" width="1120" height="544" font-family="Lato">
  <defs>
    <linearGradient id="wash" x2="1" y2="1">
      <stop stop-color="#223745"/><stop offset="1" stop-color="#172333"/>
    </linearGradient>
  </defs>
  <path fill="url(#wash)" fill-rule="evenodd"
    d="M0 0h1120v544H0Z M56 106h1008q16 0 16 16v368q0 16 -16 16H56q-16 0 -16 -16V122q0 -16 16 -16Z"/>
  <rect x="40" y="106" width="1040" height="400" rx="16" fill="none" stroke="#425866" stroke-width="2"/>
  <rect x="40" y="26" width="60" height="54" rx="14" fill="#99dfcd"/>
  <text x="70" y="64" text-anchor="middle" font-size="36" font-weight="900" fill="#102636">sx</text>
  <text x="126" y="65" font-size="35" font-weight="700" fill="#f3f8fc">$title</text>
SVG
  for n in 1 2 3 4; do
    color='#486071'
    [ "$n" -ne "$step" ] || color='#99dfcd'
    echo "<rect x='$((432 + n*44))' y='522' width='36' height='6' rx='3' fill='$color'/>"
  done
  case $pointer in
    marked)  note 565 195 '3 selected' 'M700 187 Q757 183 804 158 m-5 14 l5 -14 -14 -3' ;;
    version) note 400 393 'web3 is one release behind' 'M380 385 Q268 370 137 386 m12 9 l-12 -9 10 -11' ;;
    link)    note 811 229 'Enter to copy' 'M793 221 Q723 212 652 259 m15 3 l-15 -3 3 -15' ;;
    send)    note 817 306 'Read-only link' 'M791 297 Q778 360 718 386 m14 5 l-14 -5 5 -14' ;;
    read)    note 561 253 'The agent sees this pane' 'M880 244 Q952 229 939 172 m-8 13 l8 -13 11 11' ;;
    group)   note 539 349 'One result per version' 'M514 340 Q438 340 330 306 m7 14 l-7 -14 14 -5' ;;
    -) ;;
    *) exit 1 ;;
  esac
  echo '</svg>'
}

keys() {
  right=380
  bg='#99dfcd'
  fg='#102636'
  echo '<svg xmlns="http://www.w3.org/2000/svg" width="380" height="58" font-family="JetBrains Mono" font-size="26" font-weight="700" text-anchor="middle">'
  while [ -n "$sequence" ]; do
    key=${sequence##*|}
    width=$((${#key} * 16 + 32))
    left=$((right - width))
    [ "$left" -ge 0 ] || exit 1
    cat <<SVG
  <rect x="$left" y="5" width="$width" height="50" rx="10" fill="#0b1621"/>
  <rect x="$left" y="2" width="$width" height="48" rx="10" fill="$bg"/>
  <text x="$((left + width / 2))" y="35" fill="$fg">$key</text>
SVG
    [ "$sequence" != "$key" ] || break
    sequence=${sequence%|*}
    right=$((left - 10))
    bg='#394f60'
    fg='#e2edf4'
  done
  echo '</svg>'
}

note() {
  echo "<path d='$4' stroke='#99dfcd' stroke-width='3' stroke-linejoin='round' stroke-linecap='round' fill='none'/>"
  echo "<text x='$1' y='$2' font-size='26' font-weight='700' fill='#99dfcd'>$3</text>"
}

overlay() {
  j=$((i+1))
  graph="$graph[v$i][$j:v]overlay=$1:format=rgb:enable='gte(t,$start)*lt(t,$end)'[v$j];"
  i=$j
}

set -- -i console.mp4 -i unison.mp4
graph='[0:v][1:v]concat=n=2:v=1:a=0,fps=12,pad=1120:544:40:106,format=rgb24[v1];'
i=1
while read -r start end step pointer title; do
  case $start in '#'*|'') continue ;; esac
  frame > "$tmp/$i.svg"
  set -- "$@" -i "$tmp/$i.svg"
  overlay 'x=0:y=0'
done < /demo/captions
while read -r start end sequence; do
  case $start in '#'*|'') continue ;; esac
  keys > "$tmp/$i.svg"
  set -- "$@" -i "$tmp/$i.svg"
  overlay 'x=700:y=24'
done < /demo/keys
ffmpeg -v error -y "$@" -filter_complex "${graph}[v$i]split[x][y];[x]palettegen[p];[y][p]paletteuse=dither=none" demo.gif
