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
Type "clear && sx web3" Enter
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
Sleep 900ms
Ctrl+B
Type "A"
Sleep 1.9s

# The share window contains the private URL, including when paused.
Hide
Enter
Sleep 650ms
Enter
Sleep 400ms
Show
Sleep 2.7s
Type@75ms "cat deploy.log"
Enter
Sleep 3.2s

Hide
Ctrl+B
Type "A"
Sleep 450ms
Type "p"
Sleep 200ms
Escape
Sleep 350ms
Show
Sleep 600ms
Type@65ms "echo 'private note'"
Enter
Sleep 1.6s

Hide
Ctrl+B
Type "A"
Sleep 450ms
Type "p"
Sleep 200ms
Escape
Sleep 400ms
Show
Sleep 1.1s
Type@55ms "echo 'public note'"
Enter
Sleep 2.2s

Hide
Ctrl+B
Type "A"
Sleep 450ms
Type "s"
Sleep 400ms
Show
Sleep 1.3s
Ctrl+B
Type "o"
Sleep 350ms
Ctrl+B
Type "z"
Sleep 800ms
Type "y"
Sleep 650ms
Enter
Sleep 7.9s
