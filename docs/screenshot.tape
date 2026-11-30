# Regenerate docs/screenshot.png from the repo root (after `make`):
#   docker run --rm -v $PWD:/vhs ghcr.io/charmbracelet/vhs docs/screenshot.tape
#   docker run --rm -v $PWD:/vhs --entrypoint ffmpeg ghcr.io/charmbracelet/vhs \
#     -sseof -0.2 -i docs/screenshot.gif -frames:v 1 -update 1 -y docs/screenshot.png
#   rm docs/screenshot.gif
Output docs/screenshot.gif
Set Shell bash
Set FontSize 16
Set Width 1000
Set Height 420
Set Padding 16
Set Theme "Builtin Dark"
Hide
Type "export HOME=$(mktemp -d) && sh docs/demo.sh && clear && bin/sx" Enter
Sleep 1.5s
Show
Down
Sleep 800ms
Hide
Escape
Sleep 300ms
Escape
