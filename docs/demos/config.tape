# config.tape shows config.yaml: a hail started with --norc reads none, and
# a hail started in it reads the prompt, an alias and the style dracula,
# with an override for comments. It also lists the styles and previews one.
#
# Record it with docs/demos/record.sh, which runs vhs
# (https://github.com/charmbracelet/vhs) in a new home directory, and puts
# config.yaml of this folder in its configuration directory.

Output config.gif

Set Theme { "name": "dracula", "black": "#21222c", "red": "#ff5555", "green": "#50fa7b", "yellow": "#f1fa8c", "blue": "#bd93f9", "magenta": "#ff79c6", "cyan": "#8be9fd", "white": "#f8f8f2", "brightBlack": "#6272a4", "brightRed": "#ff6e6e", "brightGreen": "#69ff94", "brightYellow": "#ffffa5", "brightBlue": "#d6acff", "brightMagenta": "#ff92df", "brightCyan": "#a4ffff", "brightWhite": "#ffffff", "background": "#282a36", "foreground": "#f8f8f2", "cursor": "#f8f8f2", "selection": "#44475a" }
Set FontFamily "JetBrains Mono"
Set FontSize 18
Set Width 1100
Set Height 560
Set Padding 20
Set TypingSpeed 45ms
Set CursorBlink false

# Start hail out of sight, with no config.yaml, in place of the bash of vhs.
Hide
Type "cd && exec hail --norc"
Enter
Sleep 1s
Ctrl+L
Sleep 300ms
Show

Type "cat ~/.config/hail/config.yaml"
Enter
Sleep 2s
Type "hail"
Enter
Sleep 800ms
Type `hi; for s in 1 2; do echo "$s"; done  # a comment`
Sleep 1s
Enter
Sleep 1.5s
Ctrl+L
Sleep 300ms
Type "hail --list-styles | column -c 100 | head -3"
Enter
Sleep 1.5s
Type "hail --preview-style dracula"
Enter
Sleep 3s
