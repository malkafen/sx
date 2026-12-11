# Records the TUI part of docs/demo.gif: the search line and multi-input; see
# docs/demo/record.sh.
Output docs/demo-tui.mp4
Set Shell bash
Set FontSize 15
Set Width 1280
Set Height 720
Set Padding 14
Set Framerate 15
Set TypingSpeed 40ms
Set Theme "Builtin Dark"
Hide
Type "export HOME=$(mktemp -d) && sh docs/demo/setup.sh && export PATH=/vhs/bin:$PATH && clear && sx" Enter
Sleep 1.5s
Show
Sleep 600ms

# the search line keeps the prod hosts only
Type "/"
Type "prod"
Sleep 1.2s
Enter
Sleep 700ms

# mark them and open them as panes of one tab
Space@200ms 3
Sleep 300ms
Enter
Sleep 1.4s

# one command runs in all the panes
Ctrl+B
Type "a"
Sleep 600ms
Type "hostname ; uptime -p"
Enter
Sleep 2s
Ctrl+B
Type "a"
Sleep 400ms
