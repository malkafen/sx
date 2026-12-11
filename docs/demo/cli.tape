# Records the console part of docs/demo.gif: a group command as JSON through
# jq; see docs/demo/record.sh.
Output docs/demo-cli.mp4
Set Shell bash
Set FontSize 15
Set Width 1280
Set Height 720
Set Padding 14
Set Framerate 15
Set TypingSpeed 40ms
Set Theme "Builtin Dark"
Hide
Type "export HOME=$(mktemp -d) && sh docs/demo/setup.sh && export PATH=/vhs/bin:$PATH && clear" Enter
Sleep 1.5s
Show
Sleep 1s

# the same hosts from the command line, streamed as each one is done
Type "sx run -g prod --ndjson -- uptime -p | jq -r '[.host,.exit,.duration_ms]|@tsv'"
Enter
Sleep 1.8s
