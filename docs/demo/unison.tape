Output unison.mp4
Require python3
Set Shell bash
Set FontFamily "JetBrains Mono"
Set FontSize 20
Set Width 1040
Set Height 400
Set Padding 16
Set Framerate 15
Set TypingSpeed 55ms
Set Theme { "background": "#101925", "foreground": "#dfebf2", "cursor": "#99d9ce", "black": "#101925", "brightBlack": "#8497aa", "green": "#93d9c6", "brightGreen": "#93d9c6", "blue": "#94bce2", "brightBlue": "#94bce2" }
Hide
Type@5ms "clear && python3 /demo/screen.py" Enter
Sleep 2s
Type@10ms "cat VERSION" Enter
Sleep 450ms
Ctrl+B
Type '"'
Sleep 400ms
Type "!"
Sleep 800ms
Type@1ms "exec python3 -u /demo/agent.py"
Enter
Sleep 700ms
Ctrl+B
Type "o"
Sleep 400ms
Show
Sleep 500ms
Ctrl+B
Type "A"
Sleep 1.5s
Enter
Sleep 2.55s
Enter
Sleep 350ms
Ctrl+B
Type "o"
Sleep 1.95s
Enter
Sleep 650ms
Ctrl+B
Type "o"
Sleep 1.45s
Type@65ms "cat deploy.log"
Enter
Sleep 2.55s

Hide
Ctrl+B
Type "A"
Sleep 450ms
Type "p"
Sleep 200ms
Escape
Sleep 350ms
Show
Sleep 400ms
Type@55ms "echo 'private note'"
Enter
Sleep 1.35s

Hide
Ctrl+B
Type "A"
Sleep 450ms
Type "p"
Sleep 200ms
Escape
Sleep 400ms
Show
Sleep 800ms
Type@55ms "echo 'public note'"
Enter
Sleep 1.85s

Hide
Ctrl+B
Type "A"
Sleep 450ms
Type "s"
Sleep 400ms
Show
Sleep 1.15s
Ctrl+B
Type "o"
Sleep 350ms
Ctrl+B
Type "z"
Sleep 650ms
Type "y"
Sleep 650ms
Enter
Sleep 7.65s
