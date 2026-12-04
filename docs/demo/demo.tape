# Records docs/demo.gif: run docs/demo/record.sh from the repo root after `make`.
Output docs/demo.gif
Set Shell bash
Set FontSize 15
Set Width 1280
Set Height 720
Set Padding 14
Set Framerate 24
Set TypingSpeed 55ms
Set Theme "Builtin Dark"
Hide
Type "export HOME=$(mktemp -d) && sh docs/demo/setup.sh && clear && bin/sx" Enter
Sleep 2s
Show
Sleep 1.5s

# mark six hosts, open them as panes of one tab
Space@250ms 6
Sleep 600ms
Enter
Sleep 2.5s

# multi-input on all panes
Ctrl+B
Type "a"
Sleep 1s
Type "hostname -f; uptime -p"
Sleep 400ms
Enter
Sleep 3s
Ctrl+B
Type "a"
Sleep 800ms

# a new address from the host list: connect and save it
Ctrl+B
Type "m"
Sleep 800ms
Type "/"
Type "deploy@"
Type "cache1.sx.internal -n cache1"
Sleep 500ms
Enter
Sleep 3s

# split right with a saved host
Ctrl+B
Type "%"
Sleep 1s
Type "/db1"
Sleep 400ms
Enter
Sleep 300ms
Enter
Sleep 2s
Type "uptime -p"
Enter
Sleep 3s
