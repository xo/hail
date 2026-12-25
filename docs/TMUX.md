# The design

This document describes the design of the port. `guests/tmux/internal/imsg`,
`guests/tmux/internal/proto`, `guests/tmux/internal/pty`, `guests/tmux/internal/termcap`, `guests/tmux/internal/fnmatch`,
`guests/tmux/internal/strftime`, `guests/tmux/internal/width` and the tools exist. The rest is not
built yet.

## Packages

| Path | What it holds |
| --- | --- |
| `.` | the entry point for hail and for `cmd/tmux` (D106) |
| `cmd/tmux` | the program |
| `guests/tmux/internal/server` | the state of a server and what changes it (D102) |
| `guests/tmux/internal/client` | the client, and the terminal that it owns |
| `guests/tmux/internal/imsg` | the frames of the protocol, and the open file that a frame carries (D103) |
| `guests/tmux/internal/proto` | the messages of tmux, and the check of the version (D103) |
| `guests/tmux/internal/pty` | a pseudo-terminal and the child in it, with one implementation for each kind of system |
| `guests/tmux/internal/fnmatch`, `guests/tmux/internal/strftime` | what C tmux takes from the C library (D108). Regular expressions come from hail (D113) |
| `guests/tmux/internal/width` | the width of a character, from a table of one version of utf8proc |
| `guests/tmux/internal/termcap` | what the client reads from the database of terminals and sends to the server (D103, D109) |
| `guests/tmux/internal/oracletest` | the answers of the C libraries, for a test (D108) |
| `guests/tmux/internal/cmd/regress`, `guests/tmux/internal/cmd/ledger` | the tools of this repository. They exist |

The port has a structure of its own (D100), so this table is a first proposal.
Each phase designs its parts when it starts, and corrects the table. A part
that does not need the state of the server is a package of its own.

`xo/terminfo` reads the database of terminals (D109). A test compares it with
ncurses for the capabilities that `tty-term.c` names. A few terminals will be
in the program, for a system with no database, such as Windows. A change that
`xo/terminfo` needs goes to that repository.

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
garbage collector does not walk the history. Phase 1 measures this.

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

Some behavior cannot be the same everywhere (D97). This list starts from the
reviews. Phase 1 tests each line and corrects it.

| System | What differs | What the port does |
| --- | --- | --- |
| Windows | ConPTY reads the output of a program and writes its own. An escape sequence can arrive changed or not at all | `capture-pane -e` and passthrough can differ from Unix |
| Windows | A client cannot pass its terminal to the server | The client sends bytes and sizes (D103) |
| Windows | No signal tells of a new size | The client reads it from the console |
| Windows | A job cannot stop, so `suspend-client` has no meaning | An error that says so |
| Windows | A process has no session and no process group of Unix | Closing a pane ends the processes in it in another way |
| Windows | No `/bin/sh`, and `SHELL` is often not set | hail or the first `sh` on `PATH` runs a command, and a pane opens PowerShell (D110) |
| Windows | File modes do not protect the socket | The server sets the access list of the folder. The default lets other users write |
| macOS, BSDs | Each system opens a pseudo-terminal in its own way, and ends its output with another error | `guests/tmux/internal/pty` hides it |

## Security

The output of a pane, an image, a paste and a peer on the socket are input
that the port does not trust. Each parser has a limit of memory, and a fuzz
test. C tmux has 11 targets of a fuzzer in `fuzz/`, and the port fuzzes the
same parts.
