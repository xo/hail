# history.tape shows the history: Up, the search of Ctrl-R, and the
# builtin history.
#
# Record it with docs/demos/record.sh, which runs vhs
# (https://github.com/charmbracelet/vhs) in a new home directory.

Output history.gif

Set Theme { "name": "onedark", "black": "#3f4451", "red": "#e06c75", "green": "#98c379", "yellow": "#e5c07b", "blue": "#61afef", "magenta": "#c678dd", "cyan": "#56b6c2", "white": "#abb2bf", "brightBlack": "#5c6370", "brightRed": "#e06c75", "brightGreen": "#98c379", "brightYellow": "#e5c07b", "brightBlue": "#61afef", "brightMagenta": "#c678dd", "brightCyan": "#56b6c2", "brightWhite": "#ffffff", "background": "#282c34", "foreground": "#abb2bf", "cursor": "#abb2bf", "selection": "#3e4451" }
Set FontFamily "JetBrains Mono"
Set FontSize 18
Set Width 1100
Set Height 460
Set Padding 20
Set TypingSpeed 45ms
Set CursorBlink false

# Start hail out of sight, in place of the bash of vhs.
Hide
Type "cd && exec hail"
Enter
Sleep 1s
Ctrl+L
Sleep 300ms
Show

Type `echo "one fish"`
Enter
Sleep 300ms
Type `printf '%s\n' "two fish"`
Enter
Sleep 300ms
Type `echo "red fish" | tr a-z A-Z`
Enter
Sleep 600ms
Up
Sleep 500ms
Up
Sleep 800ms
Ctrl+U
Sleep 300ms
Ctrl+R
Sleep 400ms
Type "one"
Sleep 1s
Enter
Sleep 800ms
Type "history"
Sleep 300ms
Enter
Sleep 2.5s
