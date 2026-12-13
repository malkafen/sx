# Records the rest of docs/demo.gif in the sx session the Unison tape left
# running: the hosts and a group command from the console, the search line and
# multi-input; see docs/demo/record.sh.
Output docs/demo-console.mp4
Set Shell bash
Set FontSize 15
Set Width 1280
Set Height 720
Set Padding 14
Set Framerate 15
Set TypingSpeed 40ms
Set Theme "Builtin Dark"
# the HOME of the Unison tape: sx attaches to the session it left running
Hide
Type "export HOME=/root/demo DISPLAY=:0 SHELL=/bin/bash PATH=$DEMO_NODE:$PATH && clear && sx" Enter
Sleep 1.5s
Show
Sleep 600ms

Ctrl+B
Type "c"
Sleep 900ms
Type "sx -l prod"
Enter
Sleep 1.2s
Type `sx run -g prod --ndjson -- uptime -p | jq -r '[.host,.exit,(.stdout|rtrimstr("\n"))]|@tsv'`
Enter
Sleep 2.2s

Ctrl+B
Type "m"
Sleep 600ms
Type "/"
Type "prod"
Sleep 1s
Enter
Sleep 500ms
Space@250ms 3
Sleep 300ms
Enter
Sleep 1.6s

Ctrl+B
Type "a"
Sleep 500ms
Type "hostname ; uptime -p"
Enter
Sleep 1.6s
Ctrl+B
Type "a"
Sleep 400ms
Ctrl+B
Type "1"
Sleep 1.8s
