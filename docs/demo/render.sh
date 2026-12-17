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
    echo "<rect x='$((868 + n*44))' y='51' width='36' height='6' rx='3' fill='$color'/>"
  done
  if [ "$step" = 4 ]; then
    cat <<SVG
<g font-size="20" font-weight="700" fill="#cde4e6">
  <rect x="594" y="35" width="85" height="36" rx="8" fill="#324857"/>
  <text x="636" y="60" text-anchor="middle">Ctrl+B</text>
  <text x="692" y="60">then</text>
  <rect x="745" y="35" width="40" height="36" rx="8" fill="#324857"/>
  <text x="765" y="60" text-anchor="middle">A</text>
</g>
SVG
  fi
  case $pointer in
    web)     note 740 316 '3 matching hosts' 'M720 307 Q660 307 605 279 m3 13 l-3 -13 13 -3' ;;
    version) note 475 321 'web3 is one release behind' 'M454 312 Q360 314 264 279 m6 14 l-6 -14 14 -5' ;;
    log)     note 555 289 'web3 rolled back to 1.8.3' 'M533 280 Q456 280 388 225 m3 14 l-3 -14 15 -2' ;;
    agent)   note 574 297 'Read-only access' 'M793 289 Q937 282 937 175 m-10 12 l10 -12 10 12' ;;
    -) ;;
    *) exit 1 ;;
  esac
  echo '</svg>'
}

note() {
  echo "<path d='$4' stroke='#99dfcd' stroke-width='3' stroke-linejoin='round' stroke-linecap='round' fill='none'/>"
  echo "<text x='$1' y='$2' font-size='26' font-weight='700' fill='#99dfcd'>$3</text>"
}

set -- -i console.mp4 -i unison.mp4
graph='[0:v][1:v]concat=n=2:v=1:a=0,fps=12,pad=1120:544:40:106,format=rgb24[v1];'
i=1
while read -r start end step pointer title; do
  case $start in '#'*|'') continue ;; esac
  frame > "$tmp/$i.svg"
  set -- "$@" -i "$tmp/$i.svg"
  j=$((i+1))
  graph="$graph[v$i][$j:v]overlay=format=rgb:enable='gte(t,$start)*lt(t,$end)'[v$j];"
  i=$j
done < /demo/captions
ffmpeg -v error -y "$@" -filter_complex "${graph}[v$i]split[x][y];[x]palettegen[p];[y][p]paletteuse=dither=none" demo.gif
