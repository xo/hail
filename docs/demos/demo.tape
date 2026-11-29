# demo.tape shows the line in the colors of onedark, a pipeline, command
# substitution and Tab completion. It also takes the screenshot colors.png.
#
# Record it with docs/demos/record.sh, which runs vhs
# (https://github.com/charmbracelet/vhs) in a new home directory.

Output demo.gif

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

Type `# hail colors the line as you type it`
Enter
Sleep 400ms
Type `for f in *.txt; do echo "$f: $(wc -l < "$f") lines"; done | sort`
Sleep 1s
Screenshot colors.png
Enter
Sleep 1.2s
Type `printf '%s\n' pear apple fig | sort | tr a-z A-Z`
Sleep 600ms
Enter
Sleep 1.2s
Type `# Tab completes commands, files and variables`
Enter
Sleep 300ms
Type "greeting=hello"
Enter
Type "ech"
Sleep 300ms
Tab
Sleep 500ms
Type "$gre"
Sleep 300ms
Tab
Sleep 600ms
Enter
Sleep 800ms
Type "cat no"
Sleep 300ms
Tab
Sleep 600ms
Enter
Sleep 1.5s
