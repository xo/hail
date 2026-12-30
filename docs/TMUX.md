# tmux

`guests/tmux` is a port of tmux, the terminal multiplexer, to pure Go (D96, D97).
This document holds its design, and what ran on each system.
[TMUX-UPSTREAM.md](TMUX-UPSTREAM.md) says how to follow a change of tmux, and
[BACKLOG.md](BACKLOG.md) holds the open work (W266 to W285).

A path such as `internal/server` is in the folder `guests/tmux`.

## Packages

| Path | What it holds |
| --- | --- |
| `.` | the guest, its command line, and the start of the server |
| `internal/cerr` | gives the numbers and the texts of errors as C has them, because tmux prints them and sends the numbers between its processes |
| `internal/char` | holds the characters of tmux: what one cell shows, how many columns it takes and which characters share a cell |
| `internal/client` | is the client of tmux: the process that the user starts |
| `internal/cmd/cmap` | lists the parts of the C code that changed, with the Go files to look at (D100) |
| `internal/cmd/ledger` | adds the new commits of C tmux to the ledger in guests/tmux/docs/upstream/tmux.tsv (D101) |
| `internal/cmd/manual` | makes the manual that hail shows ("The manual" below) |
| `internal/cmd/regress` | runs the regression scripts of C tmux against a tmux (D104) |
| `internal/cmdlang` | is the command language of tmux: its words and its grammar, the table of the commands, and their arguments |
| `internal/colour` | holds the colours and the attributes of a cell, and their names in the options of tmux |
| `internal/environ` | has the environments of tmux: sets of variables that a server keeps for itself, for a session and for a client |
| `internal/feature` | holds the features of a terminal that no database of terminals names well |
| `internal/flags` | holds the flags of a client that the client and the server exchange (D103) |
| `internal/fnmatch` | matches a text with a pattern of the shell, as fnmatch(3) of glibc does in a locale of UTF-8 (D108) |
| `internal/format` | expands the formats of tmux, such as #{?window_active,*,}#{=5:window_name} |
| `internal/formatdraw` | draws a text with styles, which a format gives, on a screen |
| `internal/fuzzy` | matches a pattern with a text as tmux does in its lists, which is close to fzf |
| `internal/grid` | holds what a pane shows and its history |
| `internal/image` | holds the images that programs put in a pane, and draws them on the terminal of a client: as Kitty graphics, as SIXEL, or as text |
| `internal/imsg` | reads and writes the frames of imsg, which a client and a server of tmux exchange over a Unix socket (D103) |
| `internal/input` | reads the output of the programs in the panes |
| `internal/json` | reads and writes the part of JSON that tmux uses |
| `internal/key` | has the keys of tmux: their codes, their names, and the bytes that a program in a pane gets for each of them |
| `internal/layout` | holds the tree of the panes of one window: how a pane is split, resized, closed, floated and tiled, the preset layouts, and the text that keeps a layout |
| `internal/logfile` | writes the log that the flag -v of tmux asks for |
| `internal/options` | holds the options of tmux: the table that describes them, and the sets of values of a server, a session, a window and a pane |
| `internal/oracletest` | gives a test the answers of C tmux and of the C libraries that it uses (D108) |
| `internal/proto` | holds the messages that a client and a server of tmux exchange (D103) |
| `internal/pty` | runs a program in a pseudo-terminal, on Unix and on Windows |
| `internal/screen` | holds the screens of tmux and writes to them |
| `internal/server` | is the server of tmux |
| `internal/strftime` | writes a time as strftime(3) of glibc does in the locale C (D108) |
| `internal/style` | holds the styles of tmux: the colours and attributes of a text, and where a status line puts it |
| `internal/systemd` | gives a server the socket that systemd opened, and gives each pane a scope of its own (D112) |
| `internal/term` | reads and sets the modes of the terminal that the user looks at |
| `internal/termcap` | reads from the database of terminals what a client of tmux tells its server (D103, D109) |
| `internal/tty` | drives the terminal of a client: it knows what the terminal can do, reads its keys and draws on it |
| `internal/utempter` | puts a pane in the list of the users who are logged in (D112) |
| `internal/width` | gives the number of columns that a character takes, as C tmux built with utf8proc does (D108) |
| `manual` | holds the manual that `hail --manual=tmux` shows |

The port has a structure of its own (D100). A part that does not need the state
of the server is a package of its own.

`xo/terminfo` reads the database of terminals (D109). A test compares it with
ncurses for the capabilities that `tty-term.c` names. The package
`internal/terminals` of hail holds the entries of common terminals, from ncurses,
and `internal/termcap` gives tmux 32 names of them. The applets use the same
list (W325). The client takes an entry of the list only when no database has the
terminal, as on Windows. FreeBSD and NetBSD have a database that is one text
file, which the client also reads (W279). A test compares it with what `tput` of
the system prints.
A change that `xo/terminfo` needs goes to that repository.

`internal/pty` calls nothing of tmux, so another part of hail can use it.

## The guest and hail

The guest takes its arguments, environment, directory and standard streams from
`applet.Invocation`, as Python and Perl do. The streams must be files, because
the client passes them to the server. The list of users, with the home folder and
the shell of the user, comes from the invocation too. `guests/internal/host` holds
the code that more than one guest needs.

On Windows the invocation holds the paths of the shell, such as `/c/x`. tmux opens
files without hail, so the guest turns the directory and the variables back into
paths of Windows. The variable `Path` is `PATH` in tmux there.

The port uses `regex` of hail, `xo/terminfo` and `xo/ox`, as other parts of hail
do. For the rest it keeps code of its own, because hail follows GNU and bash, and
tmux must follow C tmux (D108). These comparisons ran on 2026-12-26:

| In the port | In hail | Compared | Different answers |
| --- | --- | ---: | ---: |
| `internal/width` | `applets/internal/width` | 1,114,112 code points | 806,409, most of them with no character |
| `internal/strftime` | `applets/internal/date` | 160,000 random formats and times | 36,690 |
| `internal/fnmatch` | the module `pattern` | 200,000 random patterns and texts | 77 |
| `internal/json` | `encoding/json` of Go | 100,000 random texts | 8,023 that only Go takes, and 6,005 that it writes in another way |
| `internal/colour`, the nearest of 256 colors | the applet `btop` | 16,777,216 colors | 724,683 |
| `internal/cerr` | `internal/errtext` | the errors of Linux | 0 on Linux |

`internal/errtext` gives the texts of Linux on every system. C tmux gives those of
its own system, and so does the port. Between 18 and 25 texts differ on macOS and
the BSDs, and Windows has texts of its own.

Go does not let the port import a package from `applets/internal`. A package that
both need must first move, for example to `internal`.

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
garbage collector does not walk the history. "Memory" below has
the measurement.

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

The throwaway programs of 2026-12-26 showed these facts ("What was proved first").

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
| Windows | The system does not give the directory of another process | `pane_current_path` is empty |
| Windows | A process has no session and no process group of Unix | Closing a pane ends the processes in it in another way |
| Windows | No `/bin/sh`, and `SHELL` is often not set | hail or the first `sh` on `PATH` runs a command, and a pane opens PowerShell (D110) |
| Windows | File modes do not protect the socket | The server sets the access list of the folder. The default lets other users write |
| OpenBSD | A program cannot ask the system for its own path, and `/usr/bin/tmux` is the tmux of the system | The client finds its program by the name that started it. A name that leads to another tmux starts the server of that one. hail and the client start tmux by its full path |
| macOS, BSDs | Each system opens a pseudo-terminal in its own way, and ends its output with another error | `internal/pty` hides it |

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
- The option `utmp` is on every system (D112). C tmux has it only when it was
  built with utempter.
- On Linux and on every other system, `pane_dead_signal` is the name that glibc
  gives. C prints the name of its own system.
- C keeps a stale pointer when another mode covers the one that waits for an
  editor. The port clears it.
- C can draw a list of customize-mode that is higher than its screen. The port
  limits the height.
- C can crash when it splits a floating pane that is larger than its window. The
  port says that there is no space for a new pane.
- C does not end a hyperlink at the border of a pane, and the border is then a
  part of the link. The port ends it.
- C can show a place outside of the window when the cursor of a floating pane is
  above the window and the terminal is higher than the window. The port shows the
  top of the window.

## The manual

`hail --manual=tmux` shows the manual of tmux on every system (D130). On a
terminal, it opens in the applet `less`. Otherwise hail writes plain text, so
`hail --manual=tmux | grep prefix` works. On 2026-12-27 both ways ran on Linux and
on Windows 11, where `less` scrolled, searched and ended in a pane of tmux.

`tmux.1` is a file in the language mdoc, which hail does not read.
`guests/tmux/internal/cmd/manual` makes the text ahead of time with groff, and
the package `guests/tmux/manual` holds it. The text is ASCII with lines of 78
columns, and does not follow the width of the terminal. The words of tmux stay
as they are. The command fills in only `/etc`, the folder of `tmux.conf`, and the
name of the system in the last line. `intro.mdoc` and `differences.mdoc` hold the
two sections of hail, which name the differences for a user. After a change of
the two sections above this one, change `differences.mdoc` too.

`tmux.1` has a notice of its own under the ISC license, with another holder than
`COPYING`. The manual ends with this notice, and the file `LICENSE` beside it
brings the notice into a release.

On 2026-12-27 the text had 5,353 lines and 300,855 bytes, and 71,573 bytes with
gzip. hail for Linux on amd64 grew by 77,824 bytes. xz saves about 12 kB more.
hail uses gzip, as for the lists of D125. A build without the guest does not hold
the manual, and neither does the standalone binary `cmd/tmux`, which reads no
option of hail.

## Security

The output of a pane, an image, a paste and a peer on the socket are input
that the port does not trust. Each parser has a limit of memory, and a fuzz
test. C tmux has 11 targets of a fuzzer in `fuzz/`, and the port fuzzes the
same parts.

## The state of the reference

On 2026-12-26, all 416 scripts passed with C tmux at the base, in one run of
`internal/cmd/regress` with 8 scripts at once, on Arch Linux on amd64. No
other system was tested.

## The state of the port

These runs were on 2026-12-26. "All" means the 416 scripts. The runs on the
BSDs and on macOS found faults, and the scripts that failed for them ran again
with the corrected build.

| System | Result |
| --- | --- |
| Arch Linux, amd64 | All pass in one run with the race detector. All Go tests pass |
| macOS 15, amd64 | 414 pass. The Go tests of `pty`, `client`, `server`, `term` and `imsg` pass |
| FreeBSD 14.5, amd64 | 404 pass |
| OpenBSD 8.0, amd64 | 406 pass |
| NetBSD 11.1, amd64 | 412 pass |
| Windows 11, amd64 | The scripts cannot run. The Go tests of the parts pass, and one of them attaches a client, types, resizes, detaches and attaches again |

C tmux of the base commit ran on each of these systems too, with the scripts
that failed. They fail with it in the same way, but for `client-sigint-epipe`,
which the paragraphs below explain. These are the reasons:

- macOS: `image-kitty-dimensions` and `image-resize-width-recovery` stop
  waiting before the terminal took the whole image.
- FreeBSD: `printf` of the shell has no `\e`, the shell does not export a
  variable that stands before a function, `timeout` waits for the server, and
  `tic` cannot read its input from `-`. `input-malformed` runs out of time.
- OpenBSD: a script that opens 120 windows needs more than the 62
  pseudo-terminals. The shell does not read two scripts, `base64` is missing,
  and `head` and `printf` differ. `image-kitty-dimensions` passes when it gets
  260 seconds. `image-movepane-drag-noflash` fails under load, in 2 of 36 runs
  with each program.
- NetBSD: `printf` and `tic` differ, and `input-malformed` runs out of time.

`client-sigint-epipe` failed under load on two systems. On NetBSD the cause is
the system: a program that opens a named pipe to write can wait for ever when
the reader closes at once. A shell without tmux shows it. On OpenBSD the cause
was a fault of the port. The server held the input of a control client for up
to 200 ms after its end, so the next client of the same pipe lost its input.
After the correction, 42 of 42 runs under load passed there. The scripts of
control mode and of clients ran again on macOS and on the three BSDs with the
corrected build.

The scripts need Python and Perl, which the virtual machines do not have. For
these runs, both came from a folder of their own, without a change to the
machine.

## What was proved first

Throwaway programs answered these questions on 2026-12-26, before any code of
the port. They are not in this repository.

| Question | Where it ran | Answer |
| --- | --- | --- |
| Does a session in ConPTY survive its clients, in Go alone? | Windows 11, build 26300, over SSH | Yes. 15 of 15 checks passed |
| Does a child get a pseudo-terminal in pure Go, and do its end and the end of its output arrive? | Linux, macOS 15.7, FreeBSD 14.5, NetBSD 11.1, OpenBSD 8.0, all amd64 | Yes, on each one |
| Can a Go server serve a client of C tmux? | Linux | Yes. It drew, took keys and a new size, and detached |
| Is the package `regexp` of Go enough? | Linux, against glibc | No (D113) |
| Does the history cost more memory than in C? | Linux | No, with cells that hold no pointer |

The session on Windows kept its child and its state after a detach, a killed
client, a closed terminal, and the end of the SSH login that started it. Two
sizes, UTF-8, Ctrl-C, the exit status and the last output of the child all
arrived. Nobody tested whether another user can connect. A folder that Windows
made with its default access let every user who is logged in write to the
socket, so the server must set the access itself.

### Regular expressions

100,000 random extended expressions and 35 chosen ones ran against glibc. In
some groups of 500, the C program passed its limit of time or memory, so 80,500
of the random ones count.

| | `regexp.CompilePOSIX` of Go | `regex` of hail |
| --- | ---: | ---: |
| Random, another whole match | 2,057 | 279 |
| Random, only a group inside differs | 854 | 856 |
| Chosen, another answer | 24 of 35 | 0 of 35 |

Go refuses `\w`, `\s`, `\b` and backward references, and reads `\<` and `\>` as
ordinary characters. People use these in a search of copy mode.

### Memory

50,000 lines of 80 cells took 30 MB in Go with cells of 5 bytes, and one full
collection took 3 ms. The same cells with a string in each took 180 MB. C tmux
used 28 MB for 45,077 lines.

### The C library

On 2026-12-26, tests on Linux compared the port with the libraries that C tmux
uses. The tests stay in the repository.

| Part | Reference | Compared | Differences |
| --- | --- | ---: | ---: |
| `internal/fnmatch` | glibc 2.44 | 200,030 pairs of a pattern and a text, most of them random | 0 |
| `internal/strftime` | glibc 2.44 | 160,000 random formats and times, in 4 time zones | 0 |
| `internal/width` | utf8proc 2.12.0 | every character | 0 |
| `internal/termcap` | ncurses 6.6 | the capabilities of 2,899 terminals | 0 |
| `Printf` of `xo/terminfo` v1.4.0 | ncurses 6.6 | 15,768 strings with two numbers | 0 |
