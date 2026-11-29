# vi.tape shows the editing mode of vi, after set -o vi.
#
# Record it with docs/demos/record.sh, which runs vhs
# (https://github.com/charmbracelet/vhs) in a new home directory.

Output vi.gif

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

Type "set -o vi"
Enter
Sleep 500ms
Type `echo "hello, wrold"`
Sleep 600ms
Escape
Sleep 300ms
Type "b"
Sleep 500ms
Type "cw"
Sleep 300ms
Type "world"
Sleep 500ms
Escape
Sleep 300ms
Type "0"
Sleep 400ms
Type "cw"
Sleep 300ms
Type "printf '%s\n'"
Sleep 600ms
Enter
Sleep 800ms
Escape
Sleep 300ms
Type "k"
Sleep 800ms
Type "A"
Sleep 300ms
Type " | rev"
Sleep 600ms
Enter
Sleep 2s
