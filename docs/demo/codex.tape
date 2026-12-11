# Records the agent part of docs/demo.gif: codex in a pane below reads a pane
# shared through sx. Needs codex and its config on this machine; see
# docs/demo/record.sh.
Output docs/demo-codex.mp4
Set Shell bash
Set FontSize 15
Set Width 1280
Set Height 720
Set Padding 14
Set Framerate 15
Set TypingSpeed 40ms
Set Theme "Builtin Dark"
Hide
Type "export HOME=$(mktemp -d) && sh docs/demo/setup.sh && printf 'PS1=\047\044\040\047' > $HOME/.bashrc && mkdir -p $HOME/.codex && cp /codex/config.toml $HOME/.codex/ && printf '\n[projects.\042/vhs\042]\ntrust_level = \042trusted\042\n' >> $HOME/.codex/config.toml && install -m 755 /vhs/bin/sx /usr/local/bin/sx && { echo '#!/bin/sh'; echo 'cat > /tmp/share-link'; } > /usr/local/bin/xclip && chmod 755 /usr/local/bin/xclip && export DISPLAY=:0 NO_PROXY=127.0.0.1,localhost no_proxy=127.0.0.1,localhost SHELL=/bin/bash PATH=$DEMO_NODE:$PATH && clear && sx" Enter
Sleep 1.2s
Show
Sleep 600ms

# the server: web1 runs as deploy, the user the demo key belongs to
Type "/web1"
Enter
Sleep 300ms
Enter
Sleep 1s

# the load of the server
Type "top -d 1"
Enter
Sleep 900ms

# a local shell below it for the agent
Ctrl+B
Type '"'
Sleep 400ms
Type "!"
Sleep 900ms

# start the agent; it loads while the screen above is set up
Type "codex -m rmr/gpt-6.1-terra"
Enter
Sleep 1.8s

# share the pane with htop: the link is shown, Enter copies it
Ctrl+B
Type "o"
Sleep 400ms
Ctrl+B
Type "A"
Sleep 400ms
Enter
Sleep 500ms
Sleep 3.2s
Enter
Sleep 2s

# the agent reads the shared screen and answers
Ctrl+B
Type "o"
Sleep 400ms
Type "Fetch /tmp/share-link and tell me the free memory."
Enter
Sleep 34s
