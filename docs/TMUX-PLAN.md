# The plan

This document holds the plan of the port and the open questions. The design is
in [TMUX.md](TMUX.md), and the rules for following tmux are in
[TMUX-UPSTREAM.md](TMUX-UPSTREAM.md).

## Where the port is

On 2026-12-26, all 416 regression scripts passed with the port on Arch Linux on
amd64, in one run of a build with the race detector. No command is missing.
"The state of the port" says what ran on each other system, and
[BACKLOG.md](BACKLOG.md) holds what is left.

Phases 1 to 6 have their code. Phase 7 has its tools. On 2026-12-26 upstream had
no commit after the base, so there is nothing to port yet.

## What there is to port

These numbers are from the base commit (D99):

| Part | Count |
| --- | ---: |
| Lines of C, headers and grammar, without `compat/` | 122,329 |
| Functions, counted with a search | about 3,244 |
| Commands | 92 |
| Options | 201 |
| Hooks in the table of options | 58 |
| Variables of formats, counted with a search | about 228 |
| Default key bindings | 326 |
| Regression scripts | 416 |

The largest files are `window-copy.c` with 8,004 lines, `format.c` with 7,412,
`input.c` with 4,245 and `server-client.c` with 3,826.

## The state of the reference

On 2026-12-26, all 416 scripts passed with C tmux at the base, in one run of
`guests/tmux/internal/cmd/regress` with 8 scripts at once, on Arch Linux on amd64. No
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

## The phases

Each phase ends when its scripts are `pass` in `guests/tmux/test/regress/expected.tsv` on
Linux, and its tests pass on Windows and macOS. The scripts of a phase are
chosen when the phase starts, by reading them and not by their names.

| Phase | What works at its end |
| --- | --- |
| 1. Foundations | The questions under "What was proved first" have answers, which they have since 2026-12-26. The parts that call nothing of tmux exist: the protocol, the pseudo-terminal, terminfo, patterns, dates and widths. |
| 2. A server with no terminal | `new-session -d` runs a command in a pane. `capture-pane`, `list-panes`, `send-keys` and `kill-server` work from separate clients. The parser of terminal output handles text and simple cursor moves. systemd and utempter work where a system has them (D112). |
| 3. A client with a terminal | A person can attach, type, resize and detach. The terminal is as before after each way to end. Each half works with the other half of C tmux. |
| 4. Commands | The grammar, the queue, targets, options, formats, key bindings, layouts, splits and sessions. A configuration file loads. |
| 5. The terminal in full | The rest of the parser, history, reflow, styles, the mouse, copy mode, prompts, menus, trees and popups. |
| 6. The rest | Hooks, jobs, control mode, monitors, access lists, images, the side status lines and JSON. All 416 scripts are `pass` or `never`. |
| 7. Following tmux | The commits after the base, from the ledger, in small groups (D101). |

The base moves to 3.9 when that release exists, in whatever phase the port is
then (D99).

hail gets its entry point at the end of phase 3, because a guest that attaches
is the first useful one.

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

[TMUX.md](TMUX.md) lists what these programs taught, under "What a
pseudo-terminal does on each system".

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
| `guests/tmux/internal/fnmatch` | glibc 2.44 | 200,030 pairs of a pattern and a text, most of them random | 0 |
| `guests/tmux/internal/strftime` | glibc 2.44 | 160,000 random formats and times, in 4 time zones | 0 |
| `guests/tmux/internal/width` | utf8proc 2.12.0 | every character | 0 |
| `guests/tmux/internal/termcap` | ncurses 6.6 | the capabilities of 2,899 terminals | 0 |
| `Printf` of `xo/terminfo` v1.3.2 | ncurses 6.6 | 15,768 strings with two numbers | 0 |

## The reviews

GPT-6 Astra and Gemini 3.1 Pro reviewed the plan on 2026-12-26, in two rounds.
The second round gave them measurements for each point that they disputed.

Both agreed on one package with the names of tmux, on one goroutine that owns
the state, on a struct for the state, on a server that starts as a copy of the
program, on the scripts of tmux as the gate, and on a pinned commit of
`master`. Both asked for a check that finds a C function that changed when its
Go function did not (W271).

- Gemini said that the protocol depends on the compiler, and that Go makes a
  terminal that it receives nonblocking. Tests on Linux showed neither, and
  Gemini withdrew both. The program must set that mode itself, and the client
  then sees it too, as with C tmux.
- Astra said that "the same on every system" is not possible in full on
  Windows, and asked for a list of the differences. `docs/TMUX.md` starts
  that list.
- Astra asked that an error in one script counts even when more scripts pass.
  D104 holds that.
- Astra warned that 200 to 300 commits a month can be more than people can
  review. Nobody measured that yet.

The maintainer chose between the two on 2026-12-26: the base moves to 3.9 (D99),
and later commits come in small groups (D101). The maintainer also chose a
structure of our own over the names of tmux (D100), against the advice of both.

## Open questions

An agent does not answer these. Ask a maintainer. The numbers do not repeat.
The maintainer answered questions 1 to 11 on 2026-12-26. The answers are in D99,
D101, D105, D109, D110, D111, D113 and D115.

The answer to question 10 is that an agent corrects `xo/terminfo` in its own
repository (W278).

The next question is number 12. No question is open.
