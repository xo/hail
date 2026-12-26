# The design

This document describes the design of the port.

## Packages

| Path | What it holds |
| --- | --- |
| `.` | the entry point for hail and for `cmd/tmux` (D106) |
| `cmd/tmux` | the program |
| `guests/tmux/internal/cerr` | gives the numbers and the texts of errors as C has them, because tmux prints them and sends the numbers between its processes |
| `guests/tmux/internal/char` | holds the characters of tmux: what one cell shows, how many columns it takes and which characters share a cell |
| `guests/tmux/internal/char/tmuxtest` | builds a test program that calls functions of C tmux, for the packages that port them (D108) |
| `guests/tmux/internal/client` | is the client of tmux: the process that the user starts |
| `guests/tmux/internal/cmd/cmap` | lists the parts of the C code that changed, with the Go files to look at (D100) |
| `guests/tmux/internal/cmd/ledger` | adds the new commits of C tmux to the ledger in guests/tmux/docs/upstream/tmux.tsv (D101) |
| `guests/tmux/internal/cmd/regress` | runs the regression scripts of C tmux against a tmux (D104) |
| `guests/tmux/internal/cmdlang` | is the command language of tmux: its words and its grammar, the table of the commands, and their arguments |
| `guests/tmux/internal/colour` | holds the colours and the attributes of a cell, and their names in the options of tmux |
| `guests/tmux/internal/environ` | has the environments of tmux: sets of variables that a server keeps for itself, for a session and for a client |
| `guests/tmux/internal/feature` | holds the features of a terminal that no database of terminals names well |
| `guests/tmux/internal/flags` | holds the flags of a client that the client and the server exchange (D103) |
| `guests/tmux/internal/fnmatch` | matches a text with a pattern of the shell, as fnmatch(3) of glibc does in a locale of UTF-8 (D108) |
| `guests/tmux/internal/format` | expands the formats of tmux, such as #{?window_active,*,}#{=5:window_name} |
| `guests/tmux/internal/formatdraw` | draws a text with styles, which a format gives, on a screen |
| `guests/tmux/internal/fuzzy` | matches a pattern with a text as tmux does in its lists, which is close to fzf |
| `guests/tmux/internal/grid` | holds what a pane shows and its history |
| `guests/tmux/internal/image` | holds the images that programs put in a pane, and draws them on the terminal of a client: as Kitty graphics, as SIXEL, or as text |
| `guests/tmux/internal/imsg` | reads and writes the frames of imsg, which a client and a server of tmux exchange over a Unix socket (D103) |
| `guests/tmux/internal/input` | reads the output of the programs in the panes |
| `guests/tmux/internal/json` | reads and writes the part of JSON that tmux uses |
| `guests/tmux/internal/key` | has the keys of tmux: their codes, their names, and the bytes that a program in a pane gets for each of them |
| `guests/tmux/internal/key/reftest` | compiles a C program with the code of C tmux, so that a test can ask one function of the reference (D108) |
| `guests/tmux/internal/layout` | holds the tree of the panes of one window: how a pane is split, resized, closed, floated and tiled, the preset layouts, and the text that keeps a layout |
| `guests/tmux/internal/logfile` | writes the log that the flag -v of tmux asks for |
| `guests/tmux/internal/options` | holds the options of tmux: the table that describes them, and the sets of values of a server, a session, a window and a pane |
| `guests/tmux/internal/oracletest` | gives a test the answers of the C libraries that C tmux uses (D108) |
| `guests/tmux/internal/proto` | holds the messages that a client and a server of tmux exchange (D103) |
| `guests/tmux/internal/pty` | runs a program in a pseudo-terminal, on Unix and on Windows |
| `guests/tmux/internal/screen` | holds the screens of tmux and writes to them |
| `guests/tmux/internal/server` | is the server of tmux |
| `guests/tmux/internal/strftime` | writes a time as strftime(3) of glibc does in the locale C (D108) |
| `guests/tmux/internal/style` | holds the styles of tmux: the colours and attributes of a text, and where a status line puts it |
| `guests/tmux/internal/systemd` | gives a server the socket that systemd opened, and gives each pane a scope of its own (D112) |
| `guests/tmux/internal/term` | reads and sets the modes of the terminal that the user looks at |
| `guests/tmux/internal/termcap` | reads from the database of terminals what a client of tmux tells its server (D103, D109) |
| `guests/tmux/internal/tty` | drives the terminal of a client: it knows what the terminal can do, reads its keys and draws on it |
| `guests/tmux/internal/utempter` | puts a pane in the list of the users who are logged in (D112) |
| `guests/tmux/internal/width` | gives the number of columns that a character takes, as C tmux built with utf8proc does (D108) |

The port has a structure of its own (D100). A part that does not need the state
of the server is a package of its own.

`xo/terminfo` reads the database of terminals (D109). A test compares it with
ncurses for the capabilities that `tty-term.c` names. `guests/tmux/internal/termcap` also
holds the capabilities of about 30 terminals, from ncurses. The client takes
them only when no database has the terminal, as on Windows, FreeBSD and NetBSD.
A change that `xo/terminfo` needs goes to that repository.

`guests/tmux/internal/pty` calls nothing of tmux. The hail session said on 2026-12-26 that
hail has no such package, so it can later serve hail too.

## The event loop

One goroutine owns the state (D102). It takes events from a queue: bytes from a
pane, a message from a client, a timer, the end of a child. After each event
it runs the queue of commands and then the work of `server_client_loop`, as
`server_loop` in `server.c` does.

The order that a user can see must stay the order of C tmux:

- The output of a pane is read to its end before the pane counts as dead.
- The end of a child and the end of its output are two events, and either can
  come first.
- A pane that prints without end does not stop the keys of a client.

An event names its pane or client by its ID and not by a pointer, because the
object can be gone when the event arrives.

Go changes the order of a map at each run. The port never walks a map where
the order can reach a user. It keeps the order of the lists and trees of C.

## Memory

A cell of the screen is a value with no pointer, as in `grid.c`, so that the
garbage collector does not walk the history. [TMUX-PLAN.md](TMUX-PLAN.md) has the
measurement.

## Processes

Go has no `fork`, and it runs no code between the start of a child and its
program. `spawn.c` changes the terminal of the child at that point. The port
makes that change on the pseudo-terminal before it starts the child.

One goroutine waits for each child. No code waits for any child, because that
takes the children of other code.

`spawn.c` also changes the directory of the server for a moment. The port
gives the directory to the child and never changes its own.

## The terminal of a client

On Unix, the server reads and writes the terminal that the client passed. It
makes the terminal nonblocking and sets it back at the end, as `tty.c` does.
The client shares this mode, so a server that dies must not leave it set. A
test covers that.

## What a pseudo-terminal does on each system

The throwaway programs of 2026-12-26 showed these facts ([TMUX-PLAN.md](TMUX-PLAN.md)).

On Unix:

- On macOS and the BSDs, a child does not end until somebody reads its output.
  On Linux it ends at once. So the server always reads while it waits.
- When a pane leaves a process behind, Linux keeps the terminal open until that
  process ends. macOS and the BSDs close it with the first child.
- The end of the output is the error EIO on Linux and an end of file elsewhere.
- Linux can give EIO while the last output is still on its way. Another read then
  returns that output.
- OpenBSD allows a system call only through its C library, and `x/sys` gives no
  general `ioctl` there. The request PTMGET needs a way round.

On Windows:

- The console inside a pane asks its terminal for modes of its own, such as
  `ESC[?9001h`, and for a size with `ESC[8;h;wt`. The server is that terminal
  and answers. When `ESC[?9001h` reached the terminal of a client, each key
  arrived in another form, and the prefix key was not found.
- A server that `sshd` starts inherits the state "ignore Ctrl-C", and so does
  each child. `SetConsoleCtrlHandler(NULL, FALSE)` in the server clears it.
- The server starts with `CREATE_BREAKAWAY_FROM_JOB` and `DETACHED_PROCESS`. It
  then lives on when the login ends.
- The output of a dead child ends only after `ClosePseudoConsole`.

## Differences between systems

Some behavior cannot be the same everywhere (D97).

| System | What differs | What the port does |
| --- | --- | --- |
| Windows | ConPTY reads the output of a program and writes its own. An escape sequence can arrive changed or not at all | `capture-pane -e` and passthrough can differ from Unix |
| Windows | A client cannot pass its terminal to the server | The client sends bytes and sizes in messages from number 900 on (D103) |
| Windows | `TERM` is not set | A client is an `xterm-256color` (D115) |
| Windows | No signal tells of a new size | The client reads it from the console |
| Windows | A job cannot stop, so `suspend-client` has no meaning | An error that says so |
| Windows | A process has no session and no process group of Unix | Closing a pane ends the processes in it in another way |
| Windows | No `/bin/sh`, and `SHELL` is often not set | hail or the first `sh` on `PATH` runs a command, and a pane opens PowerShell (D110) |
| Windows | File modes do not protect the socket | The server sets the access list of the folder. The default lets other users write |
| macOS, BSDs | Each system opens a pseudo-terminal in its own way, and ends its output with another error | `guests/tmux/internal/pty` hides it |

A client in control mode can have a named pipe as its input. On macOS, neither
kqueue nor `poll` tells that the last writer closed it. On OpenBSD, kqueue
refuses the end that reads. So on every system but Linux the server waits with
`poll` for a short time and then tries to read. The end of the client ends the wait
at once, because the next client can open the same pipe.

## Differences from C tmux

The port gives another result than C tmux in these cases:

- `window-unlinked` and `window-closed` come in the order of the windows when a
  session ends. C takes the order from the shape of its tree.
- The names of a user come from Go without cgo, which reads `/etc/passwd` and
  no NSS or LDAP.
- The bytes of compressed Kitty images differ, because Go compresses in
  another way. The image is the same.
- `show-messages -J` prints `fd=-1` for a job.
- On Linux and on every other system, `pane_dead_signal` is the name that glibc
  gives. C prints the name of its own system.
- C keeps a stale pointer when another mode covers the one that waits for an
  editor. The port clears it.
- C can draw a list of customize-mode that is higher than its screen. The port
  limits the height.

## Security

The output of a pane, an image, a paste and a peer on the socket are input
that the port does not trust. Each parser has a limit of memory, and a fuzz
test. C tmux has 11 targets of a fuzzer in `fuzz/`, and the port fuzzes the
same parts.
