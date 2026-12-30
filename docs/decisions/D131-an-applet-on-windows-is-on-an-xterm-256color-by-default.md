# D131. An applet on Windows is on an xterm-256color by default

Status: Decided.

Windows does not set `TERM`, and its console reads the sequences of xterm. D115 gives the client of tmux
the name `xterm-256color` there when `TERM` is not set or is empty. `less` already took such a terminal as an
xterm. `clear`, `more` and `nano` did not have one rule.

Every applet that reads terminfo takes the same default: `tput`, `tset`, `reset`, `tabs`, `infocmp`,
`clear`, `less`, `more` and `nano`. `Term` in `applets/internal/tinfo` holds the rule. A value of `TERM`
always wins. On every other system, an applet without `TERM` does what its reference does.

The other choice is an error, as ncurses gives on Unix. `tput cols` in a script then fails in each
console of Windows, although hail knows the answer.
