# Records the Unison part of docs/demo.gif: a pane shared with codex, which reads
# it through the link; see docs/demo/record.sh.
Output docs/demo-unison.mp4
Set Shell bash
Set FontSize 15
Set Width 1280
Set Height 720
Set Padding 14
Set Framerate 15
Set TypingSpeed 40ms
Set Theme "Builtin Dark"
# set up off screen: web1 with top above, codex ready below; the console tape
# attaches to this session, so HOME is fixed
Hide
Type "export HOME=/root/demo && mkdir -p $HOME && sh docs/demo/setup.sh && printf 'PS1=\047\044\040\047\nPROMPT_COMMAND=\047[ ${p:-0} = 1 ] \046\046 echo; p=1\047\n' > $HOME/.bashrc && mkdir -p $HOME/.codex && { echo 'check_for_update_on_startup = false'; cat /codex/config.toml; } > $HOME/.codex/config.toml && printf '\n[projects.\042/vhs\042]\ntrust_level = \042trusted\042\n' >> $HOME/.codex/config.toml && install -m 755 /vhs/bin/sx /usr/local/bin/sx && export DISPLAY=:0 NO_PROXY=127.0.0.1,localhost no_proxy=127.0.0.1,localhost SHELL=/bin/bash PATH=$DEMO_NODE:$PATH && clear && sx" Enter
Sleep 1.5s
Type "/web1"
Enter
Sleep 300ms
Enter
Sleep 1.5s
Type "top -d 1"
Enter
Sleep 800ms
Ctrl+B
Type '"'
Sleep 400ms
Type "!"
Sleep 900ms
Type "codex -m rmr/gpt-6.1-terra"
Enter
Sleep 7s
Ctrl+B
Type "o"
Sleep 500ms
Show
Sleep 1.5s

Ctrl+B
Type "A"
Sleep 1.5s
Enter
Sleep 4.5s
Enter
Sleep 1s

Ctrl+B
Type "o"
Sleep 800ms
# the link sx copied, read back through the xclip stub of record.sh
Paste
Sleep 600ms
Type " How loaded is this server?"
Enter
# the wait for the model; record.sh speeds it up
Sleep 75s
