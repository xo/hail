# Design

This file holds the design of hail before any code exists. It records what
three AI models said about the design, where they agreed, where they did not,
and what this project takes from them. The decisions that come out of it are in
[decisions/](decisions/README.md). The questions that a maintainer must answer
are at the end of [PLAN.md](PLAN.md).

A decision holds over this file. If the two disagree, the decision is right,
and this file is wrong and must be fixed. A part of this file that no decision
names is a proposal.

## What hail is

hail is a bash compatible shell, written in pure Go, that replaces bash at
the terminal. Pure Go means that it uses no cgo and links no C library. It
ports much of [brush][brush], a bash written in Rust under the MIT license.

hail is also the full example of three `xo` packages:

- [ox][ox] parses the command line of hail, and loads its configuration file.
- [rline][rline] reads each line that the user types. It gives editing,
  history, completion and the keys of the user's inputrc file.
- [transit][transit] parses bash text in the editor, to color it and to find
  what to complete at the cursor.

hail must build with [TinyGo][tinygo] on Linux and on WebAssembly (D4,
D30). A build of Go runs on Linux, macOS, the BSDs and Windows. On Windows it runs natively, not through MSYS or Cygwin. It also
runs in a web browser, so that a person can try it without installing it
(D20).

An interactive hail reads `config.yaml` in its configuration directory, as
[usql][usql] does, and never `~/.bashrc` (D19).

### Goals

These goals were in the README until 2026-11-30:

- Run bash scripts, and give the output, the errors and the exit status that
  bash gives. The tests of brush and of GNU bash measure this. hail follows
  GNU bash where bash and brush differ (D34).
- Run natively on Linux, macOS, the BSDs and Windows, without MSYS or Cygwin.
- Build with Go and with TinyGo, including WebAssembly with WASI.
- Run in a web browser, so that a person can try hail from its documentation
  without installing it.
- Give an interactive shell with editing, history, completion and colors,
  that reads the user's inputrc file.
- Keep the binary small, start fast, and use little memory. hail measures
  these from the start, and works on them after the behavior is right.

## How the design was made

On 2026-11-28 the same questions went to three models: Gemini 3.1 Pro,
DeepSeek V4 Pro and GPT-6 Astra. The questions covered the parser, the model
of execution, file descriptors, job control, Windows, the expansion engines,
TinyGo, the tests, the license of the tests, the configuration file and the
risks. Each model answered on its own, without the answers of the others.

The sections below give the position of this project first. A table after
each one shows what each model said, where that changes the picture.

## The parser

All three models agreed. The parser that runs a script is a port of
brush-parser, written by hand as a recursive descent parser in Go. transit
does not run anything. It colors text and finds the context for completion
(D5).

A tree-sitter grammar cannot run bash, for these reasons:

- bash expands an alias while it reads, and the expansion can change how the
  rest of the line is read.
- A here-document is read after the line that names it, so reading and parsing
  take turns.
- `shopt -s extglob` changes how a pattern is read, and it can change between
  two commands of one script.
- tree-sitter is built to give a tree for any text, even a wrong one. A shell
  must stop, and give the error message that bash gives.

The parser keeps its state between calls. It returns one of three answers for
the text it has: complete, incomplete, or wrong. `syntax.CheckInput` gives
the answer, as `InputComplete`, `InputIncomplete` or `InputInvalid`. The
REPL shows the `PS2` prompt only when the answer is incomplete. REPL means
the loop that reads a line, runs it and prints the result. rline already asks
the caller for this through `WithContinue`.

The port takes the grammar, the abstract syntax tree (AST) and the tests of
brush-parser. It does not take the PEG machinery of the Rust crate. PEG is a
kind of grammar that the Rust crate generates a parser from.

### Reading one command at a time

bash reads one complete command, runs it, and then reads the next one.
brush-parser reads the whole program first. W28 made hail read as bash
does, through `syntax.Reader`:

- `ReadCommand` drives the tokenizer of the port, and at each new line asks
  the parser whether the tokens so far make a whole command. A command is
  the commands of one line, or of the lines that a compound command, a
  quote or a here-document joins. It returns the tree, the text as written,
  and the text with the aliases expanded, which the offsets of the tree
  count. The lines of the tree count from the start of the command, and
  the command knows its line in the input.
- So a syntax error stops a script where bash stops it, after the commands
  before it ran, and an `exit` before it means that the error is never
  seen. A here-document is read with its command.
- The reader reads its input one byte at a time, and never past the new
  line that ends a command. A command that reads standard input, such as
  `read`, finds the next line of a script that comes from standard input.
- Each command takes the options of the shell at the time that it is read,
  so `shopt -s extglob` and an alias take effect from the next command.
- While a construct such as `if` or `{` is open, a command cannot end. The
  reader then asks the parser only after 1, 2, 4, 8 and so on lines, so
  that a function of many lines does not take time that grows with the
  square of its lines.
- `interp` reads a script, `hail -c`, standard input, `.`, `eval`, the
  action of a trap, `PROMPT_COMMAND` and each command of the REPL through
  the reader. `Reader` parses the command of each command substitution as
  it reads the script, as bash does, and a syntax error in it ends the
  shell. In the POSIX mode, it expands the aliases of that command too.
  When the command substitution runs, its command is read again as a
  whole. Outside the POSIX mode, with aliases on, its lines are then read
  one at a time, with the aliases of that moment.

### Aliases

bash expands an alias while it reads a command, so an alias can hold the
start of a construct, such as `alias begin='if true; then'`. brush expands
one when it runs a simple command. W24 moved the expansion into the
tokenizer of `syntax`, as a departure from brush that
[PORT.md](PORT.md) names:

- The expander keeps the last tokens as the lexer of bash names them, and
  follows the rules of bash for where a word can be an alias: the name of a
  command, after an assignment or a redirection that comes first, and the
  word after an alias whose text ends with a blank. A quoted word, a
  pattern of `case`, the inside of `[[ ]]` and `(( ))`, and an argument are
  never an alias.
- The tokenizer drops the word and reads the text of the alias in its
  place, as bash pushes the text onto its input. So the text can hold
  operators, reserved words, a here-document or a new line. An alias does
  not expand inside its own text, so an alias that names itself, or two
  that name each other, stop.
- `shopt expand_aliases` turns it on. It is on in an interactive shell. A
  definition takes effect from the next command that the shell reads, and
  not in the line that defines it. `type` and `command -v` find an alias
  only with the option on.

### Words

A word in the AST holds its text and its span, as in brush-parser (D26).
When the interpreter expands the word, `syntax.ParseWord` reads its parts. A
part is a literal, a quoted section, a parameter expansion, a command
substitution or an arithmetic expansion. Each part keeps its offsets in the
word and its raw text. Expansion returns fields that remember which bytes
came from a quote, because field splitting, globbing, `"$@"` and the right
side of `=~` depend on that.

Astra and DeepSeek chose structured parts in the tree. Gemini chose them too,
and added that bash and brush both lex a word again when they expand it. The
maintainer first took structured parts in the tree (D5), and then took the
way of brush (D26). bash reports a fault in a word only when the command
runs, and parts read at expansion find it at the same time. The inside of an
arithmetic expansion is parsed when it runs too. An arithmetic expression can
be built from a variable at run time, so it cannot always be parsed in
advance.

### Words that bash reads and brush does not

W29 made `syntax` read five forms as bash does, as departures from brush
that [PORT.md](PORT.md) names. brush-parser reads `${!}` and `${x~}` as
text, and W7 had turned that text back into the results of bash in
`expand`. Now the parser reads `${!}` as `$!`, and `${x~}` and `${x~~}` as
forms of their own. A `${...}` that matches no form is a piece of its own,
and `expand` reports a bad substitution when it reaches it, so bash and
hail report the fault at the same time. `[k]+=v` in the value of an array
is an element that adds to `k`, and a here-document tag written as
`$'...'` or `$"..."` ends at the tag with its quotes removed.

### Nested parentheses

brush-parser takes time that doubles with each "(" that it cannot match,
because an arithmetic command and a subshell both start with "(", and it
tries each in turn. W25 gave the port a cache of the one rule of arithmetic
that both paths run, `arithmetic_expression_piece`. The cache keeps the
trees and the errors of brush-parser, and a run of 60 "(" now fails in less
than a millisecond, where brush-parser would take years.

### The parser and transit disagree

The parser and transit will not agree on every text. The models offered two
ways to hide that:

| Model | Answer |
| --- | --- |
| Gemini | Accept small differences. Coloring that is wrong in a rare case does no harm. |
| DeepSeek | Color from the spans of the parser when the text parses. Use transit only for text that is incomplete or wrong. |
| Astra | Lay the parser's own classes and errors over transit's colors, in the places where the two often disagree: here-documents, extglob, substitutions and `[[ ]]`. Share test cases between the two. |

The project starts with transit alone and keeps a shared set of test cases.
Each case that colors wrongly is a fault in the bash grammar of transit, and
goes to transit. A layer from the parser comes later, if the shared cases show
that it is needed.

## Running without fork

Go cannot fork a process that runs Go code. bash forks for a subshell, a
command substitution, each stage of a pipeline, a background job, a process
substitution and a coprocess. hail needs another way to run each one.

All three models chose the same model (D6):

- A subshell runs in the same process, in a goroutine, on a copy of the shell
  state. The copy holds the variables, the functions, the options, the traps,
  the positional parameters, the directory and the table of file descriptors.
- `exit` in a subshell ends that goroutine and gives its status to the parent.
  It never ends the process.
- An external command runs through `os/exec`, which starts a real process on
  every platform.
- hail starts a copy of itself only where a construct needs a real process.
  These are the cases: a process ID that another process sees, a signal sent
  to the subshell itself, a process group for job control, a resource limit
  from `ulimit`, a umask for an external command that differs from the umask
  of hail, and `exec`, which replaces the process.

Astra added a rule. hail decides before a subshell starts whether it runs in
the process or in a copy of hail. Moving a subshell that already runs is much
harder than starting a copy with the state that it needs.

`$BASHPID` in a subshell that runs in the process is a number that hail makes
up. The models agree that no design gives a real one without a real process.

### How W9 builds it

W9 built this model on 2026-11-28, in `interp` and `proc`:

- A command substitution runs in a subshell on the goroutine of its caller.
  A second goroutine reads its output from a pipe.
- A list that ends with `&`, a process substitution and a coprocess each run
  as a job: a subshell on a goroutine of its own. `wait` waits for the jobs.
- The variables of a coprocess that ended go at the points where bash
  unsets them, such as the start of a program or the read of a line. A
  coprocess counts as ended there only after it ran for 1 ms, because a
  goroutine can end before bash would have forked its process (D46).
- A shell that is not interactive and reaches its end closes its
  descriptors, and then waits up to 2 seconds until each job of `&` and
  each process substitution runs a program or ends. In bash each of these
  is a process of its own that outlives the shell. In hail it is a
  goroutine that ends with the process, so `cp <(echo hi) >(cat)` and
  `{ echo a; } &` at the end of a script lost their output. The wait does
  not cover shell code that runs after such a program, as in
  `(sleep 0.3; echo late) &`, which hail still loses. This came in on
  2026-11-30.
- A made-up process ID is above every process ID that a system gives: Linux
  stays below 2^22, and macOS and the BSDs below 100,000. So `kill` with a
  made-up ID never reaches a real process. `kill` sends a signal to a job
  itself. A job of one simple command passes it to its program, as the
  process of the job is that program in bash. Any other job ends at once.
- bash starts a process for each subshell, so a script that starts
  subshells without end stops when the system refuses a process. hail
  counts its subshells, and refuses one past a depth of 256 or past 4,096
  on goroutines at once, with the message of bash for a refused process.
- Under TinyGo, each goroutine is a thread with a stack of fixed size. Every
  build of TinyGo passes `-stack-size=8MB`, so that a goroutine reaches the
  same depths as the main thread: 1,024 levels of arithmetic, and 256 levels
  of command substitution and of subshells (D28).
- A child with a umask or limits of its own starts through a starter: a
  copy of hail that sets them and then runs the child with execve. A pipe
  brings back the error of execve, so the shell sees it as it does without
  a starter.

Three cases of D6 still needed a real process, and W11 decided them: a
process ID that another process sees or signals, a signal from another
process to a subshell, and a process group for job control. The next
section says how.

### State that belongs to the whole process

The directory, the environment, the umask and the resource limits belong to
the whole process in every operating system. A goroutine cannot have its own.
So hail never changes them after it starts (D7):

- The directory is a field of the shell state. hail resolves every relative
  path against it, and passes it to a child as `Cmd.Dir`.
- The environment is the shell's own variables, marked for export. hail
  builds `Cmd.Env` from them for each child, and never calls `os.Setenv`.
- The umask is a field of the shell state. hail applies it to every file that
  it creates itself. `SysProcAttr` has no field for a umask, so a child that
  needs a umask other than the umask of hail starts through a copy of hail,
  which sets it and then runs the child (D6).
- `ulimit` takes effect only in a copy of hail. A limit set in the process
  limits the shell itself. So a limit counts for the programs that the
  shell and its applets start, and not for an applet that runs in the shell
  ("How hail finds an applet" in APPLETS.md, W305). A block of `-c` and
  `-f` has 1024 bytes, and 512 bytes in the mode of POSIX, as in bash.

### File descriptors

Each shell state has a table of virtual file descriptors. A redirection such
as `3>file`, `{var}>file` or `exec 3<&0` changes the table and nothing else.
hail never calls `dup2` on its own descriptors. Two entries that a
duplication makes share one open file, so they share the offset, as they do
in bash.

hail makes real descriptors only when it starts a child. On Unix,
`Cmd.ExtraFiles` puts each one at its number. On Windows, `ExtraFiles` does
not work, and a handle has no number that a child can see. So hail passes
standard input, output and error, and a program of Windows does not get a
descriptor above 2. A builtin and a function still see it.

A redirection with `{var}`, as `exec {fd}>file`, gives the lowest free
entry from 10 up, and the entry stays after the command unless shopt
`varredir_close` is on. A here-document or a here-string is text in memory
until a child gets it. The text that is left then goes into a pipe, and the
shell and each child read that pipe. So a child that reads one line leaves
the rest for the next reader, as with the pipe of bash (W48).

`/dev/fd/N` is a name that hail resolves itself when a builtin opens it. An
external command that opens it needs a real descriptor and a system that has
`/dev/fd`. An applet in the process of the shell opens `/dev/fd/N`,
`/dev/stdin`, `/dev/stdout` and `/dev/stderr` as the descriptors of its
command. On Linux it opens the real descriptor again through
`/proc/self/fd`, as a child does. Elsewhere it shares the descriptor of the
shell (W124).

A process substitution, `<(...)`, uses a pipe and `/dev/fd/N` on Unix. On
Windows, the models did not agree:

| Model | Answer |
| --- | --- |
| Gemini | Use a named pipe, `\\.\pipe\hail-<id>`. |
| DeepSeek | Use a temporary file. |
| Astra | A named pipe works only for a program that can open one. A temporary file changes the behavior. Fail clearly, or offer a temporary file as a mode that the user turns on. |

The maintainer chose a temporary file (D12). No bash build on Windows gives a
native program a path that it can open, and D12 records what each build
does.

## Job control and signals

On Unix, each pipeline gets a process group, through `SysProcAttr.Setpgid`.
hail gives the terminal to the group that runs in the foreground with
`TIOCSPGRP`, and takes it back after the group ends or stops. The models
named these traps:

- Exactly one part of hail waits for the children. `Cmd.Wait` does not report
  a job that stopped, so job control needs its own wait loop on `wait4` with
  `WUNTRACED`. That loop and `Cmd.Wait` must never wait for the same child.
- `SIGCHLD` says only that something changed. Two children that end together
  can give one signal.
- hail ignores `SIGTTOU` and `SIGTTIN` while it moves the terminal, and a child
  must not inherit that.
- `fg` gives the terminal and sends `SIGCONT` to the group. `bg` sends
  `SIGCONT` only.
- `EXIT`, `ERR`, `DEBUG` and `RETURN` are not signals. The interpreter runs
  them at points that it chooses. A real signal arrives through `os/signal`,
  and the interpreter runs its trap at the next safe point, never in the
  goroutine that received it.

### How W11 builds it

W11 built job control on Unix on 2026-11-28, in `proc`, `interp`, `repl`
and `main`:

- Each process of the shell has a queue of signals: the shell at the top,
  and each subshell, with the process ID that hail makes up for it. `kill`
  puts a signal in the queue of its target. A shell takes the signals of
  its queue between two commands, and while it waits for a program, for
  `wait` or for input, and runs the trap, ignores the signal, or ends, as
  bash does. A subshell keeps the signals that its parent ignores, and
  takes the default action of the others.
- `Shell.HandleSignals` receives the signals of other processes through
  `os/signal`, and puts them in the queue of the shell at the top. It
  catches each signal that ends a process, so that the trap `EXIT` runs
  first, and gives the signal its default action again before hail sends
  it to itself. The runtime of Go ignores `SIGUSR1` when nothing catches
  it, and the runtime of TinyGo does not, which was the difference between
  the two builds in `kill.yaml`. An interactive shell ignores `SIGTERM` and
  `SIGQUIT`, catches `SIGTSTP`, and ignores `SIGTTIN` and `SIGTTOU`. A
  program starts with the default action of each of these. hail queues
  `SIGCHLD` itself, as each child ends, because most of its children are
  goroutines.
- The runtime of Go replaces the action of a signal that hail started with
  ignored, except for `SIGHUP` and `SIGINT`. So a build by Go does not know
  that hail started with `SIGUSR1` ignored, and a trap on it works. A copy
  of hail that hail itself starts gets the list in a variable (D128). A build
  by TinyGo reads the actions as hail starts, and keeps them.
- A program that must start with a signal ignored, or with the default
  action of a signal that hail ignores, starts through the starter under
  Go (`proc.Attr.Ignore` and `proc.Attr.Default`). These are the programs
  of a job of `&` without job control, which ignore `SIGINT` and `SIGQUIT`,
  the programs of a substitution with job control, which ignore the
  signals that stop a process, and each signal of `trap ''`. The spawner of
  TinyGo sets the actions itself.
- A job of `&` and a coprocess get a keeper: a copy of hail, started
  through the starter of `proc`, that stands for the job. Its process ID is
  the `$!` and the `$BASHPID` of the job, so that another program sees the
  job and can signal it. The keeper sends hail each signal that it gets,
  and hail gives it to the job. A job of one simple command gives the
  signal to its program, as the program is the process of the job in bash.
  A process substitution, a subshell and a stage of a pipeline keep a
  process ID that hail makes up, as they are many and short. A keeper costs
  one start of hail, about 1.5 ms. At most 64 run at once, and a job past
  that has a made-up process ID. A test of `interp` runs without keepers.
- With `set -m`, each program that the shell at the top runs in the
  foreground leads a process group of its own, and gets the terminal. A job
  of `&` runs in the process group of its keeper, which each of its
  programs joins. A pipeline or a subshell of the foreground runs on
  goroutines, and gets a keeper too, which leads its group and gets the
  terminal. A goroutine cannot join that group. A subshell of such a job
  that reads the terminal takes it back for the read.
- The group of hail cannot hold the programs of a job. A shell that a
  terminal starts leads its session, so its group is orphaned, and the
  kernel drops `SIGTSTP` for an orphaned group: Ctrl-Z would not stop them.
- Each program has a goroutine that waits for it with `wait4`, with
  `WUNTRACED` and `WCONTINUED` (`proc.Process.WaitChange`). Under Go, hail
  never calls `Wait` of `exec.Cmd`. A job stops when one of its programs or
  its keeper stops. Its subshells stop before their next command, and go
  on with it.
- `fg`, `bg` and `kill -s CONT` record that the job runs, and then send
  `SIGCONT`, because a program can stop again at once. The lock `changeMu` of
  the job covers both steps. A goroutine that waits for a process holds the same
  lock while it records a stop, and first asks for a later change with
  `proc.Process.PollChange`. So the shell loses no stop, and no old stop stops a
  job that runs (W249).
- Another process can also send `SIGCONT` (W307). The job then goes on when none
  of its programs is stopped and its keeper is not. In bash, a job of one command
  is one process. In hail, it has a program and a keeper, so the shell stops the
  keeper when the program stops, and makes it go on with the program. `ps` then
  shows the stop at `$!`, and `SIGCONT` to `$!` or to the group reaches the
  program. The group can hold both, so the shell first waits 10 ms for the
  program to go on by itself. A second `SIGCONT` could end its next stop.
- `SIGSTOP` from another process to the `$!` of a job of one command stops the
  keeper. The shell then sends `SIGSTOP` to the program too (W320), and the
  `SIGCONT` that ends the stop of the keeper also ends the one of the program.
  The shell does this for `SIGSTOP` only. A program can catch `SIGTSTP`, and
  Ctrl-Z already sends that signal to the program.
- `kill -STOP $BASHPID` in a subshell that is a job stops the keeper, and the
  subshell waits until the keeper goes on. When the shell ends, it ends each
  stopped keeper.
- On FreeBSD, `proc` never blocks in `wait4`. When two threads wait in `wait4`,
  the kernel can lose the wakeup of one of them, because one flag of the process
  tells all threads that a child changed. `proc` asks with `WNOHANG` after each
  `SIGCHLD` (W306).
- Ctrl-Z makes the command of the foreground a job of the table, and the
  shell goes on with the next command of the line, as bash does. A loop
  around the command ends, but only after `SIGTSTP`. `jobs`, `fg`, `bg`,
  `disown`, `suspend`, `wait -f`, the job specs and `compgen -j` follow bash.
  An interactive shell
  prints the jobs that ended or stopped before `PROMPT_COMMAND`, before the
  prompt and after a `;` in a list (W291), and with `set -b` at once, in the
  formats of bash. A shell that is not interactive
  prints that a signal ended a program of the foreground, as bash does.
- `wait -n` found the jobs in a random order, because the runtime of Go
  runs the newest goroutine first. The shell now yields after it starts a
  job, and `wait -n` lets a job that started first end before it returns a
  later one.
- While rline waits for a key, the shell acts on a signal as bash does
  while readline waits. bash acts at once only on the signals that
  readline catches: SIGINT, SIGTERM, SIGHUP, SIGQUIT, SIGALRM, SIGTSTP,
  SIGTTIN, SIGTTOU and SIGWINCH. So a trap of SIGWINCH runs at once, and a
  trap of SIGUSR1 or SIGCHLD runs after Enter, before the command. A
  signal without a trap that ends the shell ends it at once. With `set -b`,
  the notice of a job that ends prints at once. hail runs these through
  `Session.RunAtPrompt` (rline's D87): `interp.Shell.SetPromptWaker` tells
  `repl` that something waits, and rline runs `interp.Shell.AtPrompt` on
  the goroutine that reads the line. rline then draws the prompt and the
  line again below what the trap or the notice wrote. bash 5.3 writes the
  same text after the line and draws the line again only at the next key,
  so the screen differs there (rline's D93). When a trap that runs `exit`
  at the prompt ends the shell, the function returns an error. rline then
  gives up the line and returns the error from `ReadLine` (rline's D94),
  and the loop of `repl` ends the shell.

On Windows, there is no `SIGTSTP` and no group in the foreground. hail gives
background jobs, `wait`, and Ctrl-C to a group made with
`CREATE_NEW_PROCESS_GROUP`. A job object ends a whole tree of processes. `fg`
and `bg` cannot stop a job and start it again. The models agree on this.
W12 built it, as the section on Windows says.

### The terminal

rline must give the terminal back while a command runs, and take it again for
the next line. rline already has `Session.Release` for this, made for the
pager of usql. hail tests it with a full screen program, such as an editor,
and with a job that stops. A gap goes to rline.

`ReadLine` takes the prompt text for each line, so hail expands `PS1` before
each read. The `\[` and `\]` of bash mark bytes that take no width. rline must
measure the prompt without them. rline learns the marks, and hail gives it
the whole prompt with an empty marker (D15).

hail reads the inputrc file of the user as bash does, and applies the key
bindings of `config.yaml` over it (D14).

W26 found two gaps in rline v0.13.0, and rline v0.14.0 closed both:

- rline read the settings of the terminal once, when it started, and put
  them back after each line. So a change that a command made, such as
  `stty tostop`, lasted only until the next prompt. rline now reads the
  settings each time it takes the terminal, as readline does (rline's
  D88). A job of `&` that writes to the terminal stops with `tostop`.
- At the end of each line, rline drew the prompt and the line again, also
  when nothing changed. A program that waits for the prompt could see that
  copy before the command ran, and a Ctrl-D that it then sent came while
  the terminal was out of raw mode. Linux keeps an end of file in that mode
  as a zero byte, which the editor later read as Ctrl-@. rline now only
  moves to the end of the line, as readline does (rline's D89). bash loses
  a Ctrl-D typed while a command runs in the same way. hail loses no key
  that comes after the prompt, and `TestInteractiveTypeAhead` checks this.

One part of the second gap stays in rline v0.14.0. Each time rline draws
the line, it writes the prompt again in front of it. readline writes only
the text after the prompt. When the keys of a line come faster than rline
draws them, rline draws the line once, with the prompt, in the same write
as the end of the line. A harness that waits for the prompt sees that copy,
and sends its next key while the command runs. Under TinyGo this happens in
nearly every run of some YAML cases that set `pty`, such as "existing
history file" in `history.yaml`, and the key is lost. A build of hail on a
copy of rline that writes the prompt only when it is not on the screen
passed those cases in 10 runs of 10, with Go and with TinyGo.

hail draws a line that is wider than the terminal as bash draws it, with
rline v0.14.0 (rline's D86). The rows after the first have no mark at the
end of the row before them, and a line of a command after the first starts
with `PS2` at the left edge. Two gaps stay in rline. rline ends each row two
columns before the edge of the terminal, where readline fills the row. Item
87 of the backlog of rline holds this. rline also draws the continuation
prompt, `PS2`, in front of a row that only wraps, where bash starts that
row at the left edge.

### How W10 builds the REPL

W10 built the interactive shell on 2026-11-28, in `repl`, `interp`, `env`
and `main`:

- `repl` holds the loop. On a terminal, rline reads each command. Enter
  ends the command only when `syntax` says that it is complete, so a command
  of several lines comes back at once, with `PS2` at the start of each line
  after the first. Without a terminal, such as `hail -i` with a pipe, the
  shell reads one byte at a time from its descriptor 0, as for a script,
  and writes the prompts and the lines to standard error, as readline does.
- `interp` does the rest: it expands the prompts, runs `PROMPT_COMMAND`,
  keeps the history and expands `!!`, and gives the completions of
  `complete`. `repl` calls it in the order that `interp/interactive.go`
  names. The builtins `history`, `fc`, `bind`, `complete`, `compgen` and
  `compopt` live in `interp`, as the other builtins do.
- transit colors the line, and finds the word at the cursor and the simple
  command around it, from the tokens of the bash grammar. `interp` then
  splits the command into `COMP_WORDS` and runs the specification of
  `complete`, or completes a command, a variable or a file name (D5).
- The shell keeps the history, as bash keeps it and not readline:
  `HISTCONTROL`, `HISTIGNORE`, `history -s` and the history file. rline
  adds no line itself and keeps every copy of a line (rline's D72). The
  shell copies its history into rline before each read, so that Up walks
  each line that the shell keeps, a duplicate among them. rline has no
  history file of its own, so it writes no file.
- `read -e -i` starts the line in rline with the text of `-i` (rline's
  D73). With `complete -o nosort`, rline shows the completions in the order
  that the specification gave (rline's D75).
- At the end of the input, such as Ctrl-D on an empty line, the shell writes
  "exit" where rline leaves the cursor. With bracketed paste on, as it is by
  default, rline moves the cursor to the next line first, as readline does
  (rline's D78). With bracketed paste off, rline leaves the cursor after the
  prompt (rline's D74). `read -e` ends the same way.
- `bind` keeps a model of the key bindings of readline in `interp`. W15
  joined it to rline, as the next section says. The model reads key
  sequences and macros as bytes, as readline reads them, so that `"\377"`
  is one byte and `"\C-\\"` is the byte 0x1c.
- On a terminal, hail catches SIGINT, SIGQUIT and SIGTERM, as an
  interactive bash ignores them. Ctrl-C ends the program that runs, which
  gets the default action, and the shell then abandons the rest of the
  command line, with status 130. W11 added process groups, the terminal in
  the foreground and Ctrl-Z.
- `main` reads the command line of bash with ox. ox v0.5.0 takes a word
  that starts with "+" for an option that allows it (ox's D52). A hook of
  each option records it, so that hail applies the options of `set` and
  `shopt` in the order of the command line, and `-o errexit +o errexit`
  ends with errexit off, as in bash (W27).
- ox v0.6.0 reads the rest of the command line of bash 5.3, through three
  options of ox's D53. With `PlusWords`, each word that starts with "+"
  holds options, so `+z` fails with "+z: invalid option", and a lone `+`
  is skipped. With `LetterClusters`, a letter that takes a value takes the
  next word, so `-oe errexit` turns on e and gives errexit to o, and `-oO a
  b` gives a to o and b to O. An `=` is a letter of its own, so `-e=` fails
  with "-=: invalid option" after it turns on e. With `OptionalAtEnd`, a
  lone `-o`, `+o`, `-O` or `+O` at the end lists the options, in the form
  of `set -o`, `set +o`, `shopt` or `shopt -p`. bash lists them while it
  reads the command line, so the listing shows the options of `set` that
  came before it, with history off and emacs on unless `--noediting` came
  first. It shows the options of `shopt` as a shell starts, because bash
  applies `-O` and `+O` after the command line.
- ox v0.7.0 reads long options as bash does, with `BashLongFlags` (ox's
  D54). A long option comes only before the first short option or plus
  form, and takes its value only from the next word. After a short option,
  bash reads `--` as letters, so `-e --noediting` fails with "--: invalid
  option". A value after `=` fails with the whole word, as in "--norc=1:
  invalid option". Each error prints the usage and ends with status 2, or
  with status 1 and no usage while errexit is on.
- The usage and `--help` are the help that ox makes from the options. A
  build with the tag `gnubash`, run under the name `bash` or `sh`, gives
  the texts of bash in their place, and `help` gives the texts of bash too
  (D38). The texts are under the GPL, and git does not keep them.
- `main` reads the startup files by the name of hail and its mode (D19).
  `-r` and the name `rbash` start a restricted shell, and `main` turns the
  restrictions on after the startup files (D39).
  `env` reads `config.yaml` through ox, and `main` applies it: the
  variables, the options, the aliases and the history, and then the scripts
  that it names.

### The colors of the line

The maintainer asked on 2026-11-29 for the colors of a style of transit,
with `onedark` as the default. A style of the module
`github.com/xo/transit/styles` gives a color and a font to each capture name
of a highlight query, as a style string such as `bold #61afef`. usql takes
its colors from the same module.

- `repl/highlight.go` runs the highlight query of the bash grammar of
  transit on the line, and `repl/style.go` gives rline a style for each
  capture name of the query. The style of a capture is `Lookup` of the style
  of transit, which tries the whole name and then each shorter prefix by
  dots. An entry of `editor.styles` wins over it, by the same rule. The
  entry is a style string of transit or the spec of a style of rline.
- hail gives rline each RGB color as it is, as `color=#rrggbb`, and each
  ANSI color or color of 256 by its number, as `ansi-color=N`. rline finds
  the colors of the terminal from `COLORTERM` and `TERM`, or asks the
  terminal of a page, and draws the nearest color that the terminal has.
  rline draws no color with `NO_COLOR` or with `TERM=dumb`. So hail does
  not find the colors of the terminal itself.
- hail keeps the background of the terminal, and draws text that no
  capture names in the color of the terminal, as transit advises for a
  line editor.
- The module embeds 168 styles as 600 KB of JSON. Linked whole, it made the
  build of Go 650 KB larger and the build of TinyGo 770 KB larger. So hail
  does not call `styles.Get` or `styles.Names`, and the linker leaves the
  JSON out. `repl/bundled.go` holds, for each style, its name, its source,
  its default entry and the entry of each of the 9 capture names of the
  bash query, as text. `TestBundledStyles` makes the file from the module
  at the version of `go.mod`, and fails when the file differs. A style file
  of a user goes through `styles.Parse`.
- `hail --list-styles` lists the names, and `hail --preview-style` writes a
  sample of bash in a style, through rline, so that the sample has the
  colors of the line. Under the name `bash` or `sh`, hail does not take the
  two options, as bash does not have them (D19).
- The tool in `web/` writes `theme.json` from the style that `session.json`
  names, `onedark` by default. The page gives ghostty-web its background,
  its foreground and its cursor. A style has no colors for the 16 colors of
  the terminal, so the page keeps those of ghostty-web.

### How W15 joins bind to rline

bash has one set of keymaps, those of readline. hail has two: the model in
`interp`, which `bind` prints, and the keymaps of rline, which run the keys.
W15 keeps them in step on 2026-11-28:

- The model stays the source of what `bind -p`, `-P`, `-s`, `-S`, `-v`,
  `-V`, `-l`, `-q`, `-u` and `-X` print. A shell with no terminal, and a
  subshell, have only the model, as a bash with no terminal has only
  readline's tables. The YAML cases run that way.
- Each change to the model after it reads the defaults and the inputrc file
  is a change: a key sequence that is bound or unbound, or a variable that
  is set. `bind`, `bind -x`, `-r`, `-u` and `-f`, `set -o vi` and
  `set -o emacs`, and the key bindings of `config.yaml` make changes. On a
  terminal, `repl` gives the shell an `interp.KeyBinder`, and each change
  goes to rline at once, through `Session.Bind`, `Unbind`, `AddCommand` and
  `SetVariable` (rline's D76). Before the editor starts, the changes wait,
  so that `bind` in `~/.bashrc` and the key bindings of `config.yaml` reach
  rline after it reads the inputrc file (D14).
- hail does not use `ParseAndBind` and `ReadInputrc` of rline. They parse
  the line or the file again, and can disagree with the model. A line that
  binds a key to a function that readline does not have takes the old
  binding away in bash and in the model, and leaves it in rline. `bind -f`
  reads its file through the file interface of hail (D23), relative to the
  directory of the shell (D7), and rline reads it with `os.Open`.
- When the editor starts, the shell also binds the keys that bash binds and
  readline does not, such as `"\e/"` to complete-filename and
  `"\C-x\C-e"` to edit-and-execute-command, where the inputrc file did not
  change them. `repl` adds the functions of bash that readline does not
  have and that are cheap, as commands of rline. insert-last-argument goes
  to rline as yank-last-arg. A key that the user binds to another function
  that rline does not have, such as shell-expand-line, runs nothing, and the
  shell says why.
- rline v0.13.0 lets a command of hail run a command of rline after it,
  with a completer of its own (rline's D80). complete-filename,
  complete-command, complete-variable, complete-username and
  complete-hostname run `complete` with a completer that completes the word
  as a file, a command, a variable, a user or a host, whatever the word is,
  through `Shell.CompleteAs`. The five possible-*-completions run
  `possible-completions` with the same completers, and list the matches.
  glob-complete-word, glob-expand-word and glob-list-expansions read the
  word as a pattern, and run `complete`, `insert-completions` and
  `possible-completions`. dynamic-complete-history completes the word with
  the shell words of the history.
- shell-forward-word, shell-backward-word, shell-kill-word,
  shell-backward-kill-word and shell-transpose-words port the scans of
  bashline.c, where a quoted string is one word. The kills go to the kill
  ring through `Line.Kill` (rline's D83), so that yank brings them back.
- A command of `bind -x` runs in the shell with `READLINE_LINE`,
  `READLINE_POINT` and `READLINE_MARK`, and with `READLINE_ARGUMENT` when
  the user typed a numeric argument (rline's D82). Its changes to the line,
  the cursor and the mark go back to rline. It runs through `Line.Release`
  (rline's D81): rline takes the line off the screen and leaves raw mode,
  the command writes where the line was, and rline then draws the prompt
  and the line again below, as bash does. The command can read the
  terminal, which echoes what the user types. bash leaves the terminal in
  the mode of readline, without echo.
- Ctrl-X Ctrl-E, and v in vi command mode, run
  `fc -e "${VISUAL:-${EDITOR:-emacs}}"` on the line, or vi in place of
  emacs for v, through `Line.AcceptAndRelease` (rline's D85). rline leaves
  the line on the screen, moves below it and leaves raw mode, and the shell
  runs the editor and the command there. rline then hands the line back
  with nothing drawn after it, and the loop does not run the line again. bash
  accepts the line first in the same way, and the screen is the same.
- rline v0.14.0 gives the command that `Line.Complete` runs the command
  before the command of hail as the command that ran last, as bash's
  commands see `rl_last_func` (rline's D84). So the keys of bash that
  complete, such as `"\e/"`, list the matches on the next press after a
  press that completed nothing, as readline's complete does, without
  show-all-if-ambiguous. dabbrev-expand runs `menu-complete` with the words
  of the history, the newest line first and not sorted, and the next press
  puts in the next word. bash binds no key to it. One gap stays in rline:
  the command sees any completion before it as the same command, so Tab
  after an Esc / that completed nothing lists at once, and bash does not.
- rline v0.16.0 edits on a dumb terminal, such as `TERM=dumb`, in one row
  that scrolls sideways, as readline edits there (rline's D119). In
  v0.17.0, a line that goes on gets PS2 and a row of its own there, as in
  bash (rline's D139). It also
  marks a directory in completion itself (rline's D127). hail gives each
  completion of a file the mode of the file, with `fs.ModeSymlink` for a
  symbolic link, and puts no "/" after a directory. rline adds the "/" as
  mark-directories and mark-symlinked-directories say, in a list and in
  the line.
- rline v0.18.0 keeps a backslash at the end of the line in the text that
  it gives to the function of hail that says whether the line goes on
  (rline's D146). rline adds the newline only when hail says that the
  line goes on. So `echo a\`, Enter, `b` runs `echo ab`, and `x=a\\` runs
  at once, as in bash. On a dumb terminal, rline also echoes the keys that
  arrive with a later key before it runs that key, as readline does
  (rline's D147).
- After Ctrl-C gives up a line, rline writes `^C` and leaves the newline
  to hail (rline's D121). hail runs the trap of SIGINT and then writes the
  newline, so the output of the trap goes after `^C` or over the start of
  the line, as in bash. A trap that ends the shell gets no newline.
- display-shell-version, on Ctrl-X Ctrl-V, writes the line of bash, such as
  "GNU bash, version 5.3.20(1)-release (x86_64-pc-linux-gnu)", below the
  line through `Line.Print` (rline's D85). rline keeps the line above it
  and draws it again below, as bash does. hail gives the release of bash
  that it follows, `interp.BashVersion`.

## Windows

- hail looks up a command with `PATHEXT`, in the order that it gives.
- hail shows a path as Git Bash does, as in `/c/Users/me`, and reads
  `/c/path`, `C:/path` and `C:\path` (D36). Before D36, hail kept the form
  of Windows, and did not turn `/c/path` into `C:\path`.
- The names of environment variables do not depend on case. hail keeps the
  case that the user wrote, for display.
- hail reads a script that ends its lines with CRLF.
- A program gets its arguments as one string. `syscall.EscapeArg` quotes them
  as most programs read them. A `.bat` or `.cmd` file goes through `cmd.exe`,
  which reads the string by other rules. Quoting cannot make every argument
  safe there. This is the fault known as BatBadBut. hail runs a batch file
  only through a path that names that limit.
- Windows has no executable bit and no `#!` line. If a script starts with
  `#!`, hail reads the line and runs the interpreter that it names.
- A pipe that a child gets as its output takes overlapped output, as in Git
  Bash. `ssh.exe` of Windows never ends with another kind (W340).

### How W12 builds it

W12 built hail for Windows on 2026-11-29, in `interp`, `proc`, `vfs` and
`internal/compat`, and tested it in the VM of [VMS.md](VMS.md). The shell
follows the rules of Windows when `family.win` is set, which is on Windows.
`interp/windows.go` holds the rules without a build constraint, so that its
tests run on Linux too.

- PATH and CDPATH are lists split by ":", of paths in the form of Git Bash,
  as the section on D36 below says. The environment names PATH as `Path`,
  and hail imports it as PATH, as bash on Windows does. `CommonProgramFiles`, `ComSpec`,
  `ProgramFiles`, `SystemDrive`, `SystemRoot` and `windir` also become upper case. Any other
  name keeps its case. A variable whose name no shell variable can hold, such as
  `ProgramFiles(x86)`, still reaches each child.
  Without HOME, `~` is `USERPROFILE`.
- A name with "/", "\" or a drive is a path. Any other name is looked up in
  each directory of PATH as written, and then with each extension of
  PATHEXT, as Cygwin tries them. hail joins a directory and a name with
  "/".
- A file can run when its extension is in PATHEXT, or when it starts with
  "#!" or "MZ". Cygwin decides so on a file system without permissions,
  which Git for Windows and MSYS2 use. `test -x` and the lookup decide the
  same way, because `vfs.Access` reads only the mode bits there (W21).
- A file that is not `.exe`, `.com`, `.bat` or `.cmd` and does not start
  with "MZ" runs through its `#!` line, as Git for Windows does in
  `compat/mingw.c`. The interpreter of `#!/usr/bin/env name` is name. Any
  other interpreter is the last element of its path, such as sh for
  `/bin/sh`, unless the line names a file of Windows such as
  `C:/Python/python.exe`. hail finds it in PATH with PATHEXT. Where no sh or
  bash is in PATH, hail runs a script of sh or bash itself, under that name.
  The interpreter gets the argument of the line, the path of the script and
  the arguments, as on Linux. A file without a `#!` line runs in a new
  shell, as bash runs a file that the system cannot run.
- `proc` joins the arguments of a program by the rules of the C runtime of
  Microsoft, which CommandLineToArgvW follows. It runs a batch file through
  `cmd.exe /d /e:ON /v:OFF /c`, with the arguments quoted for `cmd.exe` as
  the standard library of Rust quotes them since BatBadBut. An argument with
  an operator of `cmd.exe` goes in quotes, a quote doubles, and "%" becomes
  `%%cd:~,%`, so that no variable expands. A line break cannot reach a batch
  file, and such an argument is an error.
- hail drops the CR of each CRLF in the text that it reads as commands: a
  script file, a file of `.`, standard input, `-c` and `eval`. A command
  substitution drops the CRs and the new lines at its end, so that
  `$(cmd /c echo hi)` is `hi`. `read` and `mapfile` keep a CR. This is what
  the bash of Git for Windows in the VM does, bash 5.3.15 of MSYS2, whose
  option igncr is off. hail follows it because most scripts that run on Windows were
  written for it, and a script that a Windows editor saved with CRLF then
  runs.
- A process substitution that is a word gives the path of a temporary file
  in TMPDIR, TEMP or TMP (D12), in the form of Git Bash (D36). `<(cmd)` runs `cmd` to its end first.
  `>(cmd)` runs `cmd` on the file after the command that names it, so its
  output comes after. hail removes the file when the command ends. The
  target of a redirection, as in `< <(cmd)`, keeps the pipe.
- `cd` turns a path of Windows into the form of Git Bash, and cleans it as
  text, as it cleans a path of Unix: it drops each "." and each ".." with
  the element before it, with "/" or "\" as the separator. `pwd -P` and
  `cd -P` follow each link of Windows. `\w`, `\W` and `PROMPT_DIRTRIM`
  read "\" as a separator too.
- A message gives an error of Windows in the words of Cygwin, which maps it
  to an error number of Unix, as bash on Windows prints it: "No such file
  or directory" where Windows says "The system cannot find the file
  specified."
- `/dev/tty` is the console of the process (W329, `vfs/tty.go`). A console has
  one handle for its keys, `CONIN$`, and one for its screen, `CONOUT$`. An open to
  read gives the keys, and an open to write gives the screen. An open for both, as in
  `exec 3<>/dev/tty`, gives a `vfs.TTY` with the two handles: a read takes the keys, and
  a write goes to the screen. A program gets the keys as its standard input, and
  the screen as its standard output and its standard error. A line ends with a
  newline, also when a builtin reads a standard input that is a console. The
  screen reads UTF-8 and escape sequences.
- `/dev/tty` fails with "No such device or address" when no user can reach the
  console: the process has no console, or the console has no window, as one that
  `CREATE_NO_WINDOW` made. The same holds in a window of mintty without a pseudo
  console, where hail runs in a hidden console and the terminal is a pipe. The name
  exists in each of these cases, as on Unix.
- `/dev/null` is the device NUL. `>>` opens a file to write and moves to
  its end, as `cmd.exe` does, because the programs of Git for Windows cannot
  write a file that only allows appends.
- Each child starts suspended, joins a job object of its own, and then
  runs, so that what it starts joins the job too. A program of a job of `&`
  ignores SIGINT in bash, and on Windows it leads a console process group
  of its own, which Ctrl-C at the console does not reach. A program of the
  foreground shares the group of hail, and gets Ctrl-C with it.
- `kill` maps each signal (`proc.Kill`). SIGINT and SIGQUIT send
  Ctrl-Break to a program that leads its group. Most other signals end the
  job object of the program, with what it started, and its status then
  reports the signal. Signal 0 checks that a process runs. SIGSTOP,
  SIGTSTP, SIGCONT, SIGTTIN and SIGTTOU fail.
- A program that Ctrl-C ended exits with `STATUS_CONTROL_C_EXIT`, which
  hail reads as SIGINT. A program of Cygwin, MSYS2 or Git for Windows that a
  signal ended exits with the signal times 256, which hail reads as that
  signal. hail itself exits with `STATUS_CONTROL_C_EXIT` when SIGINT ends
  it, and with 128 and the signal for another signal.
- hail catches Ctrl-C and the close of the console through `os/signal`.
  Windows ends a program of Go that does not catch Ctrl-C, so hail catches
  it always, and the traps and the mode of the shell decide what it does,
  as on Unix.
- The REPL runs on the console, through the support of rline for Windows.
  `IsTerminal` reads the console mode. rline reads keys in raw mode, so
  Ctrl-C at the prompt is a key. While a command runs, rline gives back the
  console, and Ctrl-C ends the program of the foreground, as on Unix.

### How D36 builds it

The maintainer decided on 2026-11-29 that hail on Windows shows a path as
Git Bash does (D36). The rules were measured against Git Bash 5.3.15 in
`hail-win11` on 2026-11-29. `vfs/msys.go` holds the forms of a path, and
`interp/msys.go` the conversion of the arguments and the environment.
Both are text, with no build constraint, so that their tests run on every
system.

- `$PWD`, `pwd`, `dirs`, `\w`, `\W`, `cd -`, OLDPWD, `type -P` and the
  file of a process substitution show `/c/Users/me`, or `/tmp/x` under the
  temporary folder of the user. `pwd -W` shows `C:/Users/me`. `cd` reads
  `/c/x`, `C:/x` and `C:\x`, and goes to `/c/x`.
- The os backend of `vfs` turns the form of the shell into the path of
  Windows (`vfs.MSYS.Native`): `/c/x` is `C:/x`, a first element of one
  letter is a drive, `//server/share` is UNC, `/tmp` is the temporary
  folder of the user, and any other path that starts with "/", such as
  `/x/y`, is under the install root. `/` is the root. `vfs.InstallRoot`
  gives it. It is `C:\hail`, as the maintainer decided on 2026-12-06. A path of Windows shows in the form of the shell with its
  drive, as in `/c/hail/x`, and never as a path under `/`, as the
  maintainer decided on 2026-11-29.
- `/tmp` is a mount, as in Git Bash. Its folder is the one that Windows
  gives from TMP, TEMP or USERPROFILE as hail starts, as GetTempPath
  finds it. A path under that folder shows under `/tmp`, with the names
  compared without case, so TMP and TEMP show as `/tmp`, and `pwd -W` in
  `/tmp` shows the folder. The mounts are in `vfs/msys.go`, one to a line. hail
  mounts nothing else, because it installs no programs under `/usr/bin`
  or `/bin`. The folder comes from the environment of the shell, so a
  program of MSYS2 that hail starts mounts `/tmp` on the same folder. When
  the environment of that program names another folder, as after
  `exec -c`, it gets each argument under `/tmp` as a path of Windows.
- `type -P`, `command -v`, `type` and `hash` show a program without the
  `.exe` that the lookup added, as in `/c/WINDOWS/system32/cmd`. A name
  typed with `.exe` keeps it. Git Bash finds no `.com`, `.bat` or `.cmd`
  by its name alone, and hail finds them through PATHEXT (W12) and shows
  them with their extension. A path without `.exe` that names no file
  names the program with `.exe`, so the shown path runs.
- As it starts, hail converts PATH, ORIGINAL_PATH, LD_LIBRARY_PATH, HOME,
  SHELL, TMPDIR, TMP and TEMP into the form of the shell, and the lists
  from ";" to ":". An empty element of a list is dropped, and a relative
  path is made absolute.
- Every child gets these eight variables back in the form of Windows, with
  "\" and ";". A program of Windows also gets each other variable and
  each argument converted by the rules of `msys2_path_conv.cc` of MSYS2:
  `/c/x` becomes `C:/x`, `x=/c/y` becomes `x=C:/y`, `-I/c/inc` becomes
  `-IC:/inc`, `/c/a:/c/b` becomes `C:\a;C:\b`, `//c` becomes `/c`, and
  `/dev/null` becomes `nul`. A word with a pattern character, a quote, a
  "~" or a blank before its first "/" stays. MSYS_NO_PATHCONV, with any
  value, turns the conversion off. MSYS2_ARG_CONV_EXCL and
  MSYS2_ENV_CONV_EXCL list prefixes, split by ";", of the arguments and
  the variables that stay, and "*" keeps every argument.
- A program of MSYS2 or Cygwin, which imports `msys-2.0.dll` or
  `cygwin1.dll`, reads the form of the shell itself. It gets its arguments
  and the other variables as they are, as in Git Bash. hail reads the
  imports of the program with `debug/pe`, on Windows only.
- So `cmd /c` gives cmd.exe `C:/`, as in Git Bash, and a script writes
  `cmd //c`. The file of a process substitution reaches a program of
  Windows as `C:/...`, which most programs open. The commands of cmd.exe,
  such as `type`, and `find`, `findstr` and `more` read the "/" in it as
  an option and fail, as they fail for the same path in Git Bash.

Where hail differs from Git Bash:

- Git Bash mounts `/usr/bin` and `/bin` on a folder of its install, and
  shows a path under its install as a path under `/`. hail does neither.
- Git Bash finds a program without `.exe` in any command, as in
  `test -x /c/WINDOWS/system32/cmd`. hail adds `.exe` only to run a
  program and in `type` and `hash`.

What cannot work on Windows:

- Job control. Windows cannot stop a process and start it again, and has
  no process group that holds the console in the foreground. Ctrl-Z, `fg`,
  `bg` and `suspend` need a stop, so an interactive hail on Windows has no
  job control, and says nothing about it. `jobs`, `wait`, `disown` and
  `kill` work.
- Keepers (D29). A keeper gives a job a process ID that another process can
  signal, and a process group. On Windows no process can send another a
  signal, only Ctrl-Break to a group or the end of the process. So a job of
  `&` keeps a process ID that hail makes (W9), which no other process can
  signal, and `kill` from hail reaches its programs through their job
  objects.
- Signals other than SIGINT and SIGTERM do not reach hail, and hail cannot
  die of a signal: it exits with a status instead.
- A program of Windows gets no descriptor above 2, and a closed descriptor
  is the null device for it.
- Process substitution does not stream, and a command that never ends never
  gives its file (D12). A named pipe of MSYS2, from `mkfifo`, is a file that
  only programs of MSYS2 open.
- A program of Git for Windows sees its own process IDs, which are not those
  of Windows, so `kill $$` in `sh -c` does not reach hail.

## FreeBSD and NetBSD

A build of Go runs on FreeBSD and NetBSD, and the VMs of
[VMS.md](VMS.md) test it there. A build of TinyGo needs to work on Linux
and WebAssembly only (D30). The code of Unix serves both systems, with
these differences, found on 2026-11-29 on FreeBSD 14.5 and NetBSD 11.1:

- `proc` reads the status of wait4 itself. The methods of
  `syscall.WaitStatus` on macOS and the BSDs read a stop by SIGSTOP as a
  child that went on, and miss the status of a child that went on, which
  is 0x13 on FreeBSD, 0x137f on macOS and 0xffff on Linux and NetBSD.
  Without this, a job that stopped hung the shell.
- On FreeBSD, the package syscall gives a child its path as argv[0] when
  argv[0] is longer than the path. So such a child, as from `exec -a`,
  starts through the starter (D6), which calls execve itself.
- FreeBSD names in `/dev/fd` only descriptors 0, 1 and 2, unless fdescfs
  is mounted there. bash then gives a process substitution a named pipe in
  TMPDIR, such as `/tmp/sh-np.123`, and hail does the same when `/dev/fd`
  is not fdescfs. The job of the substitution opens the pipe, and waits
  there until the command opens the other end. When the command ends,
  hail opens the other end without waiting, so that a job that still
  waits goes on, and removes the pipe. The pipe is made through `vfs`
  (`vfs.Mkfifo`, D23). NetBSD names each descriptor up to 63, as Linux
  does.
- Go keeps a handler that ignores SIGUSR1 when nothing catches it. To end
  by a signal, and for the starter to give a signal its default action,
  hail calls sigaction itself, as on Linux. On macOS the call goes
  through syscall(2) of the C library, with the struct of the kernel.
- `ulimit` lists the resources that bash lists on each system, gives no
  limit as `unlimited`, where both systems give the largest signed number,
  and gives a pipe size of 1, as PIPE_BUF is 512 bytes. `kill -l` lists
  SIGPWR and the real-time signals 33 to 63 of NetBSD. macOS has its own
  list, as bash lists it there, and OpenBSD has no limit of the address
  space, so no `-v`.
- `.` reads a directory as a file on NetBSD, so it checks for a directory
  first, as bash does.
- hail names a signal that ends or stops a job in the words of glibc on
  every system, such as "Stopped (signal)", and gives the texts of glibc
  for error numbers, because bash on Linux is the reference (D43). bash on
  FreeBSD says "Suspended (signal)", and bash 3.2 on macOS adds the number
  of the signal, and hail copies neither.
- `\l` in a prompt reads the name of the terminal from `/proc` on Linux.
  Elsewhere it looks in `/dev/pts` and `/dev` for the device whose number
  is that of descriptor 0, as ttyname(3) does.

The runtimes of Go and of TinyGo raise the soft limit of open files as hail
starts, and Go gives each child the old limit. So `ulimit -n` shows the
raised limit, where bash shows the limit that it got (D35).

The harness of the YAML cases opens a pseudo-terminal on FreeBSD and
NetBSD too, so the cases that need one run there (W35).

## Expansion

The models agreed on which parts need an engine of their own:

| Part | Engine |
| --- | --- |
| Globbing and extglob | Hand written. hail reads directories with `os.ReadDir`. A pattern does not become a regular expression for `regexp`. |
| `[[ =~ ]]` | Go's `regexp` has no back references. bash uses the ERE of the C library. Astra and DeepSeek said that a small engine with back references is needed. Gemini said to start with `regexp`. The package `regex` of W93 is that engine, and `=~` uses it. |
| Arithmetic | Hand written, with bash's order of operators and 64-bit integers that wrap. |
| `printf` | Hand written. `fmt` does not give `%b`, `%q`, `-v` or the reuse of the format for more arguments. `%f`, `%e`, `%g` and `%a` compute as the `long double` of x86 does, on every system, and as a `double` in POSIX mode (W241). |
| Locale | The C locale, UTF-8, Big5 (D41), and the signs in a number of every locale (D132). TinyGo has no `strcoll`. |

The project starts `=~` on `regexp`, with a test that fails on a back
reference, and decides on an engine when the tests of bash show the need.

## TinyGo and WebAssembly

TinyGo builds the examples of rline today. On 2026-11-28, TinyGo 0.44.0 built
`rline/_examples/bash`, which is 7.1 MB, and `rline/_examples/transit`, which
links the bash grammar and is 15.6 MB. Both ran with input from a pipe. No
test ran them on a terminal.

"It compiles" is not "it works". Astra ranked TinyGo first among the risks.
So the first work proves a process, a pipe, a signal and the terminal under
TinyGo before the interpreter grows (W2).

W2 found that risk on 2026-11-28. Under TinyGo 0.44.0, `os/exec` cannot start
a child for a shell. `os.StartProcess` works on Linux only, and there it
refuses a directory, any `SysProcAttr` and any file. Everything else that W2
tested works under TinyGo on Linux: signals, rline on a terminal, the colors
of transit, ox with a YAML file, and a child started with raw system calls,
with a pipe, a directory, a process group and the terminal in the foreground.
W2 in [BACKLOG.md](BACKLOG.md) holds the table.

So a build of TinyGo starts a child with a spawner of its own, in `proc`, and
a build of Go uses `os/exec` (D24). The spawner gives the promise of
`exec.Cmd.Start`: it returns after the child calls `execve`, or with the
error of `execve`. Linux uses raw system calls, as the probe does. A build
of TinyGo needs to work only on Linux and on WebAssembly (D30), so Linux is
the only system with a spawner. The WebAssembly builds start no process.
D127 proposes the same code for one kind of child in a build of Go: a child of
`nsenter`, which enters the namespaces of another process. The starter makes it,
and not the shell.

The spawner blocks every signal across the fork, and it allocates nothing
while they are blocked. The collector of TinyGo stops each thread with a
signal before it marks, and waits for every thread. A thread that blocks the
signal and then waits for the lock of the collector never stops, and the
whole process hangs. A variable whose address goes to a system call escapes
to the heap, so the spawner keeps such values in its `child` struct, which
it makes before the fork. On 2026-11-29 this hang was the cause of the
prompt that did not come back after `{ sleep 0.3 & }` under TinyGo.

The runtime of Go opens `/dev/null` on each of the descriptors 0, 1 and 2
that is closed when the process starts. The runtime of TinyGo does not, so
an init function of `proc` does it in a build of TinyGo on Linux. Without
it, the error pipe of the spawner took the numbers 0 and 2, and a child got
the two ends of its own error pipe as its standard input and its standard
error. bash leaves such a descriptor closed for its children, and both
builds of hail give them `/dev/null`.

W12 found on 2026-11-29 that TinyGo 0.44.0 builds hail for Windows, and that
the build cannot run there. The build of TinyGo for Windows panics with
"todo: syscall.loadlibrary" at the first call into a DLL, so
`golang.org/x/sys/windows`, the console of rline and `CreateProcess` do not
work. It also has no `os/signal` and no `os.Executable`. Its scheduler runs
every goroutine on one thread, so a goroutine that waits on a pipe stops the
others, and a pipeline of hail stops at its first stage. So no spawner for
Windows is written, and a build of TinyGo for Windows stays a build that
compiles. The maintainer decided on 2026-11-29 that TinyGo on macOS,
Windows, FreeBSD and NetBSD is not supported (D30).

CI pins TinyGo 0.45.0, and the go line of `go.mod` stays at a release of Go
that it builds (D45). CI tests hail with Go on Linux and Windows, and runs
`tinygo test` on Linux (D17). A maintainer starts the tests on macOS by hand
(D75). Every build and test of Go in CI
sets `CGO_ENABLED=0`. ox, inputrc and rline import `os/user`, which links
the C library when cgo is on, and a step of CI fails when a build links
`runtime/cgo`.

Under TinyGo 0.44.0 on Linux, each goroutine is a thread of the system, with
a stack of fixed size, 64 KB by default. A deep recursion in a pipeline stage
crashed there. So every build and test of hail by TinyGo passes
`-stack-size=8MB`, the size of the stack of the main thread (D28). TinyGo
takes the size only from a flag, so each command names it.

hail has two WebAssembly builds. CI builds both with each compiler, and
runs their tests: `TestWASI` under wazero and wasmtime, `TestBrowser`
under node, and the test in `test/` that drives the page in Chrome.
CONTRIBUTING.md says how to run them by hand:

- The WASI build, for `wasip1` and `wasip2`, runs in a runtime such as
  wasmtime or wazero. Standard input and output are real there, and a
  terminal can be.
- The browser build, for `GOOS=js`, runs in a web page. The next section
  holds its design.

Neither build has a process to start. hail runs builtins and functions there.
An external command fails with a clear message. Each backend is behind a
build constraint:

| Constraint | Holds |
| --- | --- |
| `unix` | Processes, process groups, `wait4`, the terminal |
| `windows` | Processes, process groups for Ctrl-C, job objects |
| `wasip1 \|\| wasip2` | No processes. Standard input and output from the runtime |
| `js` | No processes. The terminal, the files and the interrupt come from the host page |
| `tinygo` | Only where TinyGo lacks a function that Go has, as ox does |

### How W13 builds it

W13 built the WASI build on 2026-11-29. Go 1.27.4 builds `wasip1` and has
no port for `wasip2`. TinyGo 0.44.0 builds `wasip1`, and builds `wasip2`
as Linux on 32-bit ARM with the tag `wasip2`. So under TinyGo's `wasip2`,
every file for `linux` or `unix` builds, and rline imports
`golang.org/x/sys/unix`, which does not compile there. A file that ends in
`_wasm.go` does not build there either, because the architecture is ARM.
W31 made hail build there, as "How W31 builds wasip2" says.

WASI gives hail these, as found with wazero 1.12.0:

- Files: the directories that the runtime mounts. hail reaches them through
  `vfs.OS`, and resolves a relative path against its own directory, as on
  every system (D7).
- The working directory: Go takes it from `$PWD`, and TinyGo starts in
  "/". hail takes `$PWD` when it names a directory (`pwd_wasi.go`).
- The environment: what the runtime passes.
- Signals: none. `HandleSignals` does nothing there.
- The terminal: no terminal modes. hail reads plain lines, with no line
  editor, and `-i` gives an interactive shell that reads them.
- Processes: none. `proc.CanStart` is false, and the shell says "cannot
  execute: this build of hail cannot start a process" with status 126
  before it makes a pipe for the child. A command that is not found gives
  127, as everywhere.

Go gives some error numbers of `wasip1` and `js` a text that differs from
glibc, such as "Try again" for EAGAIN, and TinyGo gives only "errno" and
the number. So the shell keeps the text of glibc for those builds
(`interp/errno_table.go`).

Under TinyGo, both WebAssembly builds use the scheduler `asyncify`. It
takes the whole stack of each goroutine from the heap when the goroutine
starts, and the heap of `wasm32` holds at most 4 GB. W13 ran the deep
recursions of `TestGoroutineStack` in the WASI build of TinyGo at each size,
with a function in place of `cat`:

| Size | What passed |
| --- | --- |
| 1 MB, 2 MB | Not every case of arithmetic |
| 4 MB, 6 MB | All but a function 1,000 levels deep |
| 8 MB | Arithmetic, subshells and FUNCNEST. Not a function 1,000 levels deep, and not 256 command substitutions |
| 12 MB, 16 MB, 32 MB | A function 1,000 levels deep. Not 256 command substitutions |

A function that recurses past the stack ends hail with "out of bounds
memory access", and a smaller stack can corrupt the heap first, which
showed as a wrong syntax error at 2 MB. Each command substitution starts a
goroutine that reads its output, so 256 of them take 256 stacks. At 8 MB,
that is 2 GB of the heap, and the heap ran out. No size passes every case,
so the builds keep the 8 MB of D28. The build of Go passes every case.

### How W31 builds wasip2

W31 built hail for `wasip2` on 2026-11-29, with TinyGo 0.44.0, and ran it
under wasmtime 51.0.0. rline v0.15.1 leaves `wasip2` out of its files that
import `golang.org/x/sys/unix` (rline's D95). TinyGo links the build with
`wasm-tools`, so `wasm-tools` must be on the path. wazero 1.12.0 runs only
`wasip1`, so the build for `wasip2` runs under wasmtime.

hail reads `wasip2` as a WASI system on `wasm`, as `wasip1` is, and not as
Unix, Linux or ARM. The tool `internal/cmd/wasip2tags` keeps the build
lines in step with that. For each file of hail that is not a test, it
finds whether TinyGo builds the file for `wasip2` and whether hail wants
it there. When the two differ, it adds the tag `wasip2` to the build line.
So `unix` becomes `unix && !wasip2`, `!unix` becomes `!unix || wasip2`,
and `wasip1` becomes `wasip1 || wasip2`. A file named for `linux` with no
build line gains `//go:build !wasip2`. Only the target `wasip2` sets the
tag `wasip2`, so every other build gets the same files as before. A file
named for `wasip1` or `wasm` cannot build for `wasip2` under any build
line, so W31 renamed `pwd_wasip1.go` to `pwd_wasi.go` and
`interp/pipe_wasm.go` to `interp/pipe_memory.go`. The test of the tool
fails when a file needs a new line, and CONTRIBUTING.md says how to run
the tool.

The build for `wasip2` runs the cases of `TestWASI` as the build for
`wasip1` does. It differs in these ways:

- WASI 0.2.0 gives a program an exit that says only whether it failed. So
  wasmtime exits with 0 or 1, and `exit 3` gives 1. Inside the shell, `$?`
  holds the real status, such as 126 for a command that cannot start.
  wasmtime refuses a status of 126 or more from a build for `wasip1`, and
  exits with 1 there too. wazero gives the build for `wasip1` its status.
- TinyGo gives a working directory under `wasip2` only when the runtime
  mounts the directory that `$PWD` names. Otherwise hail starts in "/", as
  TinyGo does under `wasip1` (`pwd_wasi.go`).
- `$OSTYPE` is `wasip2`, and `$MACHTYPE` is `wasm-unknown-wasip2`.
- A function 1,000 levels deep fails in both builds at a stack of 8 MB.
  The build for `wasip1` ends with "out of bounds memory access". The
  build for `wasip2` first prints a wrong syntax error from the corrupted
  heap, and then ends with "unreachable".

The build for `wasip2` is 15.6 MB, or 7.6 MB with `-no-debug`. The build
for `wasip1` is 15.7 MB, or 7.6 MB with `-no-debug`.

Under wasmtime, TinyGo gives both builds a mode with no permission bits.
So `[[ -r file ]]` and `[[ -x dir ]]` are false, and `cd /tmp` fails with
"Permission denied". The build of Go for `wasip1` reads the bits, and
`cd /tmp` works there, but `cd /etc` fails with "Value too large for
defined data type". W31 left these faults, and BACKLOG.md holds them.

## The browser build

hail runs in a web browser, so that a person can try it from the
documentation without installing it (D20). On 2026-11-28 the same three models
answered questions on this build, and agreed on the design below. The
questions that stay open are in [PLAN.md](PLAN.md).

- The build is for `GOOS=js`. WASI is a second backend for runtimes, and not
  the base for the browser.
- hail runs in a Web Worker. ghostty-web draws the terminal on the main thread
  of the page. The two exchange the bytes that the user types, the output,
  the size of the terminal and the interrupt as messages. The design named
  xterm.js first. On 2026-11-29 the maintainer chose ghostty-web, which is
  in the section below.
- Under `GOOS=js`, a goroutine that waits on a channel lets the event loop of
  the browser run. So the handler of a message can feed standard input, and
  the build needs no `SharedArrayBuffer`.
- rline gets its terminal from the host page: the bytes that the user types,
  the size, and an event when the size changes. rline v0.12.0 takes such a
  terminal through `rline.WithTerminal` (rline's D79). W19 uses it.
- A browser has no signals. Ctrl-C reaches hail as an interrupt event, and
  hail cancels the command that runs, as it does for `SIGINT`. The host tells
  Ctrl-C apart from the copy of a selection.
- Files live in the private storage of the browser (OPFS) or in memory.
  Storage can be cleared, so the page offers export and import. Two tabs must
  not write one file. The page uses Web Locks, or keeps the state of each tab
  apart.

### Paths and the file interface

The shell keeps every path as a path of the operating system: its working
directory, `$PWD`, and the arguments of a command. An external command gets
those strings as they are. The package `vfs` turns a path into a file system
and an `io/fs` name only to do work on a file (D23, W21).

A name of `io/fs` cannot hold "..", and the kernel resolves ".." after it
follows symbolic links. So `vfs` cleans a path as text, except at "..". There
it makes the path before the ".." physical, by reading each symbolic link,
and then takes the parent. A path with no ".." costs no system call. The
logical paths of `cd -L` and `$PWD` are text, and the interpreter cleans them
itself before it asks `vfs` for a file.

### Files in the browser

Standard Go under `GOOS=js` sends each call of the `os` package to a
`globalThis.fs` object in the page. TinyGo does not. Its browser target
emulates files in `syscall/file_emulated.go` and `os/file_other.go`, as
found on 2026-11-28. So a shim for `globalThis.fs` cannot serve a TinyGo
build.

So hail reaches files through types and interfaces of its own, built on
`io/fs` and compatible with it (D23). One implementation sits on the `os`
package, and one on the storage of the browser. `io/fs` has no interface to
write, so hail adds small ones in the style of `io/fs`. This fits D7, where
the directory is already a field of the shell state. Astra and DeepSeek both
proposed an interface of this kind over the shim.

Go and TinyGo both build the browser build. The page ships the build of
TinyGo, because its file is smaller (D22).

### How W19 builds the hail side

W19 built the part of hail on 2026-11-29. The shared repository of D21 does
not exist yet. The host page is in hail until it does, in the section below.
The API below is what a page calls:

- Before the page runs the module, it sets a function
  `globalThis.hailReady`. hail calls it from the event loop of the page,
  with an object that has one method, `start`. `app/main_js.go` holds the API.
- `start` takes the command line, the environment, the working directory,
  files to write first, the size of the terminal, a function `output` that
  takes the bytes that the terminal shows, and a function `exit` that takes
  the exit status. It returns a session.
- A session has four methods: `input` takes the bytes that the user types,
  `resize` the new size, `interrupt` a Ctrl-C, and `close` the end of the
  input.
- Every shell of one module shares one file system in memory, a `vfs.Mem`.
  hail makes the working directory and `/tmp` in it.
- Without `globalThis.hailReady`, the module runs as a command, as
  `go_js_wasm_exec` runs it under node.

The package `console` holds the terminal. A terminal of Unix has a line
discipline in its kernel: while no program reads keys in raw mode, it
echoes each key, keeps the line until Enter, and turns Ctrl-C into SIGINT.
A page has no kernel, so a `console.Console` does this work. rline reads
keys from it through `rline.WithTerminal`, and turns its raw mode on and
off. The shell reads descriptor 0 from it while a command runs, and writes
descriptors 1 and 2 to it. It turns each new line of the output into a
carriage return and a new line, as a terminal does in both modes, because
rline leaves that to the terminal. Ctrl-C in the other mode calls
`Shell.Interrupt`, as SIGINT does on Windows, and wakes a builtin that
waits for a line.

`app/main.go` takes what it takes from the process through a `host`: the
command line, the environment, the standard descriptors, the directory,
the namespace of files and the terminal. A build for a system fills it
from its process, and `app/hosted.go` fills it for a page. So the browser build
runs the same startup as every other build, and the tests run a hosted
shell under Go and TinyGo on Linux. A hosted shell reads `config.yaml`
through the files of the page, where the page writes one with `z: true`
(D59). It handles no signal.

A page runs hail on the thread of its event loop. The runtime of Go goes
back to the page only when every goroutine waits, so a loop that never
waits, such as `while :; do :; done`, would keep the page from giving hail
Ctrl-C. Under `GOOS=js`, the shell sleeps for one millisecond each time it
ran for 50 ms (`interp/yield_js.go`). A sleep of a nanosecond does not do,
because the runtime does not go back to the page when the timer is already
due.

TinyGo cannot switch to another goroutine while JavaScript that Go called
calls Go again. So hail calls `hailReady` through `setTimeout`, and the
page must not call `start` from inside a call that came from hail.

bash writes a new line after "^C" when Ctrl-C stops a command. A hosted
shell writes it too, in the interrupt that `app/hosted.go` gives the console.
Without it, rline drew the next prompt after "^C", over the end of the
prompt. hail on a terminal of Linux does not write it yet.

An applet of a hosted shell gets the console as its terminal
(`app/hostterm.go`). The part `Terms` of its host finds the console behind
the files of the applet, through `applet.HostFiler`, so `stty`, `clear`
and hail nano see a terminal. A session of the terminal claims the input
of the console (`Console.Claim`). While an applet holds it, the read that
the line editor of the shell keeps waiting takes no key, as a terminal
gives its input to the group of the foreground only. Only the newest
claim reads keys. An applet that runs hail nano keeps its own claim, and
nano takes every key until it ends. Ctrl-C of the page
ends the context of an applet of the foreground with SIGINT, as SIGINT
ends it on a terminal.

A page cannot start a process. So `hail`, `sh`, `bash` and `rbash` start a
new shell in the process of the shell, with the files, the directory, the
environment and the terminal of the command (`app/nested.go`). This holds
in every build where `proc.CanStart` is false, under WASI too. An applet
that runs `sh -c`, such as `\!` of usql, gets a shell this way (D52).

Four gaps stay open:

- `test -t`, `read -p` and `read -e` test for a terminal through an
  `*os.File`, so the shell does not see the console as a terminal there.
- A script file runs only through `.`, because the shell starts a file
  as a process.
- The files live in memory and end with the module. The adapter for OPFS,
  export and import belong to the shared repository.
- hail sets `COLUMNS` and `LINES` before it reads each command. bash sets
  them at once when the size changes, through readline. So after a resize
  at the prompt, the first command sees the old size.

### The host page

The maintainer decided on 2026-11-29 to build the host page inside hail, in
the folder `web/`, until a maintainer names the repository of D21. The
folder imports no package of hail, so that it moves there as it is.
[CONTRIBUTING.md](../CONTRIBUTING.md) says how to build, serve and test it.

- `web/main.go` is the tool that packs the page. It builds hail with TinyGo
  for `js/wasm`, with `-no-debug` and `-stack-size=8MB` (D22, D28), or with
  Go after `-go`. It copies `wasm_exec.js` from the toolchain that built the
  module, because the file of Go and the file of TinyGo differ. It writes
  the page from `web/static`, and it serves the folder with the content
  type `application/wasm` after `-serve`.
- `index.html` loads ghostty-web and `page.js`. `page.js` draws the
  terminal, sizes it to the window with the fit addon of ghostty-web, and
  starts `worker.js` in a Web Worker. The worker loads `wasm_exec.js` and
  `main.wasm`, and calls the API of `main_js.go`.
- `session.json` holds the title, the first line that the page shows, the
  style of the colors, and the options of `start`: the command line, the
  environment, the directory and the files. For hail, the files are a home
  directory with a welcome file. The file stays in hail when the folder
  moves.
- The tool writes `theme.json` from the style of `session.json`, and
  `page.js` gives its colors to ghostty-web and to the page. The tool
  imports the module styles of transit, and no package of hail.
- After `exit`, a key starts a new shell in the same module, which finds
  the files of the last one.

The page and the worker exchange these messages. The page sends `start`
with the URLs of the runtime and the module and the options, `input` with
the bytes that the user typed, `resize` with the columns and the rows,
`interrupt` for Ctrl-C, and `close`. The worker sends `output` with the
bytes that the terminal shows, `exit` with the exit status, `log` with a
line that the runtime wrote to the console, such as a panic, and `error`
when the module did not load or crashed. The worker transfers the buffer of
each output, so that no copy is made.

A typed key reaches the worker as a message, and the handler of the message
calls `input` of the session. Under `GOOS=js`, a goroutine that waits for a
line lets the event loop of the worker run, as in a page. So typing works
in a worker with no change to the hail side, and no `SharedArrayBuffer`.

ghostty-web is the terminal emulator of Ghostty, built to WebAssembly by
Coder, with the API of xterm.js. Its module holds the WebAssembly of the
terminal inline, 423 KB, so the page loads one file from cdn.jsdelivr.net.
An import map pins release 0.4.0 and holds the SHA-384 of each file that the
page loads. The page can move to the WebAssembly of Ghostty itself when
Ghostty publishes a build with a renderer and input. The `ghostty-vt.wasm`
of Ghostty has only the parser and the state of the screen.

ghostty-web differs from xterm.js in three ways that the page meets:

- It reads keys from `keydown`, and takes text from an `input` event only
  at the end of a composition. Text that a tool inserts with no key does
  not reach it.
- Its handler of keys takes `true` to mean that the page handled the key,
  where xterm.js takes `false`.
- It throws a `RangeError` on an empty write. So `main_js.go` does not
  call `output` with no bytes, and `page.js` drops an empty output.

ghostty-web copies a selection when the mouse lets it go. Ctrl-C with a
selection clears it. Ctrl-C with no selection goes to hail as an interrupt.
A paste goes to hail, in brackets when the line editor asked for them.

### Where the plumbing lives

The host page, the protocol with the Worker, the console package in Go, the
adapters for files and a tool that packs the build go in a new `xo`
repository, which hail and usql share (D21). It holds only the plumbing. Its
name is open question 2 in [PLAN.md](PLAN.md).

The maintainer decided on 2026-12-06 that usql is an applet of hail. In
the browser build it is a command inside hail, and not a separate module
that the page loads. The page ships the build of TinyGo (D22), so usql has
to build with TinyGo there. W119 finds out whether it does, and what it
adds to the size.

### What the browser build is not

usql can run in a browser with the same design. At the request of the
maintainer, the notes on that went to usql on 2026-11-28, and usql filed them
as its W84. A SQLite driver for the browser, and the choice of how to build
one, belong to usql and are outside the scope of hail.

## Tests

hail has three sources of tests:

- The YAML cases of brush, which state a script and its input. Most record no
  output. brush runs each case under the shell and under bash, which brush
  calls the oracle, and compares the two. hail keeps the answers of the
  pinned bash as golden files instead, so that a machine with no bash runs
  every case (D25). The cases are MIT. hail copies them with the notice of
  brush, and runs them with a harness of its own. On Linux, FreeBSD and
  NetBSD the harness runs the cases that need a terminal on a
  pseudo-terminal, with the protocol of brush (W26, W35). It kills each
  process that a case leaves in its session, and compares the parts of an
  answer that hold the date by their form, because a golden answer holds
  the time of the recording. The facts of the host in a golden answer, such
  as the limits of resources, the paths of programs, the user and the name
  of the host, are those of the host that runs the harness (W32).
- The tests of GNU bash, in `tests/*.tests` with `*.right` files that hold
  the expected output. They are under the GPLv3 (D8).
- Differential tests, which run one script under hail and under a pinned
  release of bash, and compare the output, the errors and the exit status.

### The license of the bash tests

The models agreed on the result and differed on the reason. GPLv3 files can sit
beside MIT files, but they keep their license. A folder or a separate module
does not change a license. The clean way is that the repository never commits
them. A test fetches a pinned release of bash, at a pinned hash, into a
directory that git ignores, and runs from there. This keeps the repository
under one license (D8).

### Other tests

- The parser has fuzz tests. Each input must parse or fail without a panic
  or a hang.
- The REPL has tests that drive a pseudo-terminal and compare against golden
  transcripts, as `cli_test.go` does in usql.
- A test that needs bash skips when bash is not on the path.

## The configuration file

An interactive hail reads `config.yaml` from its directory under
`os.UserConfigDir`, which is `~/.config/hail` on Linux. It never reads a
bashrc, except under the names `bash` and `sh` (D19). When the directory
does not exist, hail makes it, with a `config.yaml` whose keys are
commented out, as usql does (D59).

The models agreed that the file holds settings, not code. It names:

- The prompt, the options of `set -o` and of `shopt`, and the aliases.
- The environment variables to set.
- The history file, its size, and its policy.
- The key bindings and the colors of the editor. The key bindings are the
  lines of an inputrc file, and apply after the inputrc file of the user
  (D14, D27). The colors come from a style of transit, which
  `editor.style` names, as the section on the colors of the line says.
- A list of bash scripts to source, which is where functions go.

The models did not agree on when the file applies:

| Model | Answer |
| --- | --- |
| Gemini | Always, unless hail is started as `bash` or with a flag for compatibility. Then hail reads the bash startup files. |
| DeepSeek | For an interactive shell only. `--norc` and `--posix` turn it off. |
| Astra | For an interactive shell only. A setting for the user must not change how a script runs. |

The maintainer took the answer of DeepSeek and Astra. A script run by hail
behaves the same on every machine. `BASH_ENV` and `ENV` work as in bash, and
are separate from `config.yaml`.

The maintainer also took a part of the answer of Gemini. Started under the
name `bash`, hail reads the startup files of bash by the rules of bash, and
not `config.yaml`. Started under the name `sh`, it acts as bash does under
that name, in POSIX mode. D19 holds all of these rules.

### What hail calls itself

The models gave three answers on `$BASH_VERSION` and `$BASH`:

| Model | `$BASH_VERSION` | `$BASH` |
| --- | --- | --- |
| Gemini | A bash version with `(hail)` after it | Not stated |
| DeepSeek | A bash version with `(hail)` after it, unset with `--posix` | The path of hail |
| Astra | Unset. Set `HAIL_VERSION` instead | Unset. Set `HAIL` instead |

Many scripts test `$BASH_VERSION` before they use a feature of bash. Unset, a
script takes its POSIX path or stops. Set, a script trusts hail with every
feature of that release.

The maintainer chose to report the version of the release of bash that hail
follows, in the form that bash uses (D9). `$HAIL_VERSION` holds the version
of hail, for a script that must behave differently under hail.

`$BASH` holds the path that started hail, as bash finds it from its name:
the name made absolute when it holds a slash, or else the first match in
`PATH`. hail takes that path only when it leads to its own binary, such as a
link named `bash`, so that `"$BASH"` starts hail under the same name.
Otherwise `$BASH` holds the path of the binary.

## The layout

hail follows usql: the command is `main.go` in the root, and each part is a
package in its own folder. `main.go` calls `app.Main`, so that another
module can build hail with commands of its own (W86). The names are proposals:

| Package | Holds |
| --- | --- |
| `syntax` | The tokenizer, the parser and the AST, ported from brush-parser |
| `expand` | Word expansion: tilde, parameter, command substitution, field splitting, quote removal |
| `arith` | Arithmetic expansion and `(( ))` |
| `pattern` | Patterns, extglob and the matching of `case`, `[[ == ]]` and HISTIGNORE. A module of its own, with no dependency (D40) |
| `regex` | The regular expressions of POSIX, as glibc reads them, for `=~` and the applets. A module of its own, with no dependency (D86) |
| `glob` | The expansion of a pattern into the names of files, through `vfs` |
| `interp` | The shell state, the interpreter, subshells and the table of file descriptors |
| `vfs` | The file interface of hail, built on `io/fs`, with its implementations (D23) |
| `builtins` | The builtins, ported from brush-builtins |
| `proc` | Processes, process groups, job control and signals, one file per platform. Under TinyGo, the spawner of D24 |
| `env` | The configuration file and the directories, as `env` is in usql |
| `repl` | The prompt, history, completion and colors, through rline and transit |
| `console` | The terminal of the browser build, which a host page feeds (W19) |
| `internal/compat` | The harness that runs the YAML cases and the tests of bash |
| `web` | The host page of the browser build and the tool that packs it, until the repository of D21 exists (W19) |
| `test` | A module of its own, for the tests that need modules that hail does not need, such as chromedp |

## Where the bytes of a build go

These are the sizes of 2026-12-25 for Linux on amd64, built by Go 1.27.5
with `CGO_ENABLED=0`, `-trimpath` and `-ldflags='-s -w'`, as a release is.
1 MB is 10^6 bytes:

| Part | Size, MB | What it holds |
| --- | ---: | --- |
| The shell | 12.3 | The build with `no_applets` |
| The applets without Python and Perl | 19.5 | The largest groups are SSH (2.5), curl and wget (1.4), jq (1.0), brotli (1.0), the tools for processes (0.7) and 7z (0.7) |
| Python | 25.1 | 19.6 of code with its tables, 2.6 of its library as a zip file, 2.9 of the memory at its start |
| Perl | 30.8 | 13.2 of code with its tables, 10.3 of its library as a zip file, 7.3 of the memory at its start |
| The default build | 87.7 | |

turtlebox of charmbracelet/turtle has 107 names and no shell, and is 6.7 MB.
hail with only the applets of these names was 16.9 MB on the same day, and
12.3 MB of that is the shell. A Go program that prints one line is 1.5 MB. So
the shared programs cost about the same in both, 4.6 MB in hail and 5.2 MB in
turtlebox.

In the build without Python and Perl, 16.2 MB is code and 10.3 MB is the table
that Go keeps for each function (`.gopclntab`). Go needs that table to grow a
stack, to collect garbage and to print a trace, so `-s` and `-w` keep it.

Four things decide what a change costs:

- The linker removes each method that nothing calls. It stops doing so when
  one reachable function looks up a method by a name that is not a constant.
  `text/template` does this. A call of it in hail adds 1.9 MB to the build
  without Python and Perl. No package of hail does this today.
- An import runs the `init` functions of a package, and the linker keeps all
  that they use. An import of `net/http` costs 0.3 MB for this reason, even
  for one function.
- `slices.SortFunc` compiles again for each type of struct. The package
  `internal/ptrsort` sorts through pointers, which share one copy.
- A regular expression in a variable of a package compiles at each start of
  hail, for every applet. Compile it at its first use.

`go build -ldflags=-dumpdep` prints which symbol keeps which other symbol, and
`go tool nm -size -sort size` prints the largest symbols of a build that has
its symbols.

## Risks

The models ranked the risks in this order. The ranking of Astra comes first,
because DeepSeek gave the same list in a different order:

1. TinyGo. Each feature that needs a process, a signal or the terminal must
   be proven under TinyGo, not only compiled.
2. The meaning of bash. Expansion, quoting, redirection, `errexit`, traps and
   subshells interact in many ways.
3. Job control and the terminal. A race over the terminal leaves the user with
   a broken terminal or a shell that hangs.
4. Security. A configuration file and the variables `ENV` and `BASH_ENV` run
   code. Fuzz tests and the tests of bash run untrusted scripts.
5. Scope. hail must name the release of bash that it follows, and the
   platforms that it supports, and keep a public count of what passes.

## What the other repositories need

| Repository | Change |
| --- | --- |
| rline | After a resize, draw a line that wraps with the new layout, so that no row of the old draw stays on the screen (backlog 89 of rline). rline v0.15.0 gave the items before it: the prompt written once (rline D90), the layout of readline for a line that wraps (rline D91), the double press of completion (rline D92), and `RunAtPrompt` that can end the line (rline D94). |
| inputrc | Write `DefaultBinds` as a table of strings and a loop, and not as a map literal of 1,482 entries. This saves 60 KB (W236). |
| transit | Fix each case of the shared set that the bash grammar colors wrongly. Run its tests under TinyGo. |
| ox | Put `//go:noinline` before each function that returns an option of a flag, such as `Short`, `Bind` and `Spec`, and before each method of `FlagSet` that adds a flag. Go copies these functions into each of the declarations of flags in hail, and without the copies the default build is 1.25 MB smaller (W236). ox v0.7.0 reads long options as bash does (ox D54), and ox v0.7.1 keeps a backslash in a default as written. |

Each change goes to that repository, through a session there, and not into
hail.

[brush]: https://github.com/reubeno/brush
[ox]: https://github.com/xo/ox
[rline]: https://github.com/xo/rline
[transit]: https://github.com/xo/transit
[tinygo]: https://tinygo.org
[usql]: https://github.com/xo/usql
