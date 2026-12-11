# Records docs/demo.gif: run docs/demo/record.sh from the repo root after `make`.
Output docs/demo.gif
Set Shell bash
Set FontSize 15
Set Width 1280
Set Height 720
Set Padding 14
Set Framerate 15
Set TypingSpeed 40ms
Set Theme "Builtin Dark"
Hide
Type "export HOME=$(mktemp -d) && sh docs/demo/setup.sh && printf 'PS1=\047\044\040\047' > $HOME/.bashrc && export PATH=/vhs/bin:$PATH SHELL=/bin/bash && clear && sx" Enter
Sleep 1.5s
Show
Sleep 1s

# six hosts as panes of one tab; one command runs in all of them
Space@200ms 6
Sleep 400ms
Enter
Sleep 2s
Ctrl+B
Type "a"
Sleep 600ms
Type "hostname -f"
Enter
Sleep 1.8s
Ctrl+B
Type "a"
Sleep 400ms

# search: the list filters while you type
Ctrl+B
Type "m"
Sleep 500ms
Type "/"
Type "web"
Sleep 1s
Enter
Sleep 800ms

# agent access: share the tab, copy the curl command
Ctrl+B
Type "1"
Sleep 600ms
Ctrl+B
Type "A"
Sleep 700ms
Down
Sleep 200ms
Enter
Sleep 1.8s
Enter
Sleep 1.2s

# a command on a group, as JSON, through jq
Ctrl+B
Type "c"
Sleep 1.2s
Type "sx run -g web --json -- hostname | jq -c '.[]|{host,exit}'"
Enter
Sleep 2s

# an interactive program in a pane of the shared tab
Ctrl+B
Type "1"
Sleep 700ms
Ctrl+B
Type "o"
Sleep 400ms
Type "top -d 1"
Enter
Sleep 2.2s
Type "q"
Sleep 800ms
