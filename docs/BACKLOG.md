# Backlog

This file records the work that is known and not done. Each item names what
it touches, so that the work can start without finding the context again.

## How to refer to an item

Every item has an identifier of the form `W` followed by a number. Three rules
govern it:

1. Identifiers are append only. A new item takes the next unused number.
2. An identifier is never reused.
3. An identifier is never renumbered.

The numbers W162 to W199 are not in use. The items of 2026-12-25 start at
W200, because work that was lost before it was committed can have used the
numbers between.

An item that is finished or abandoned keeps its heading and gains a status
after a colon, as in `## W1. Set up the repository: Done`. The statuses are
`Done`, `Dropped` and `Superseded by Wn`. A heading with no status is open.

The decisions of this project are a separate series, `D1`, `D2` and so on, in
[decisions/](decisions/README.md). Do not mix the two series.

## W1. Set up the repository: Done

Set up the repository for coding agents as every `xo` repository is (D1):
README, AGENTS, CLAUDE, CONTRIBUTING, the skills, the decisions, this file and
the plan. Write the design in [DESIGN.md](DESIGN.md) from what three models
said.

## W2. Prove TinyGo first: Done

Build a small program with TinyGo 0.44.0 that does each of these, on Linux and
on macOS, and on Windows where the step applies:

- Starts a process with `os/exec`, with a pipe between two processes.
- Puts a child in a process group and gives it the terminal.
- Receives `SIGINT` and `SIGCHLD` through `os/signal`.
- Reads a line with rline on a real terminal, releases the terminal to a
  child, and takes it back.
- Colors a line of bash with transit.
- Parses a command line with ox and loads a YAML file.

Record the size of each binary. A step that fails becomes an item for the
repository that owns it.

`internal/cmd/probe` holds the program. CONTRIBUTING.md says how to run it.

On 2026-11-29, D30 made TinyGo a target only on Linux and WebAssembly, so
the steps on macOS and Windows no longer apply. The steps on Linux were
done on 2026-11-28, as the notes below say.

### What was found on 2026-11-28, on Linux on amd64

| Step | Go 1.27.4 | TinyGo 0.44.0 |
| --- | --- | --- |
| `pipe`: two processes and a pipe, through `os/exec` | ok | fails: `files setting not implemented` |
| `spawn`: the same, with a directory and a process group, through raw system calls | ok | ok |
| `signal`: `SIGINT` and `SIGCHLD` through `os/signal` | ok | ok |
| `color`: a line of bash colored by transit | ok | ok |
| `config`: a command line parsed by ox, with a YAML file | ok | ok |
| `terminal`: rline on a pseudo-terminal, which gives the terminal to a child in its own group and takes it back | ok | ok, with the child started as in `spawn` |

The binary of the probe is 11.5 MB with Go and 13.0 MB with TinyGo. Without
debug information, it is 8.3 MB with Go (`-ldflags='-s -w'`) and 7.0 MB with
TinyGo (`-no-debug`).

TinyGo cannot start a child for a shell through `os/exec`. Its
`os.StartProcess` works on Linux only. There it refuses a directory, any
`SysProcAttr` and any file, and `exec.Cmd` always passes the files. On every
other platform it returns `operation not implemented`. A child started with
raw system calls, as `spawn` does, works under TinyGo on Linux: the pipe, the
directory, the process group, and the terminal in the foreground. The
maintainer chose a spawner of hail's own for TinyGo (D24), which W22 builds.

Two lessons from the probe:

- A shell gives the terminal to the group of a child in the parent and in the
  child, as bash does. `spawn` first did it only in the child, and the parent
  read the old foreground group before the child ran.
- `exec.Cmd.Start` under Go waits until the child calls `execve`, so the
  foreground is set when it returns. A spawner of hail's own must give the
  same promise, or say that it does not.

### What is not done

- The probe ran on Linux only. It is not run on macOS, the BSDs or Windows.
  `spawn` has system calls for Linux only.
- The terminal step ran on a pseudo-terminal driven by a script, not by a
  person in a terminal emulator. It did not test Ctrl-C, Ctrl-Z or a resize.

## W3. Pin brush and bash, and list what each holds: Done

Pin a release of brush, and the release of GNU bash that brush follows (D11).
Write `docs/PORT.md` with a row for each crate and module of brush and the
package of hail that it goes to, and the count of YAML cases and of bash test
files. Record the hash of each fetched archive.

[PORT.md](PORT.md) holds the result, from 2026-11-28: brush
`brush-shell-v0.5.0` and bash 5.3 at patch level 0. The YAML cases of brush
record no output, contrary to what this item first said. brush runs bash as
an oracle beside each case, and compares the two. The maintainer chose golden
files for hail (D25), which W23 records.

## W4. Port the parser: Done

Port the tokenizer, the parser and the AST of brush-parser into `syntax`. Port
its tests. Add a fuzz test: every input parses or fails, with no panic and no
hang. The parser answers complete, incomplete or wrong, for the PS2 prompt.

Done on 2026-11-28. The package `syntax` ports the tokenizer, the tree, the
word parser, the parser, the parser of `test` and the check of
brush-interactive, in about 17,400 lines with 295 tests. All 222 snapshots of
brush-parser match. `CheckInput` answers `InputComplete`, `InputIncomplete` or
`InputInvalid` (D5). Against brush-parser itself, all 3,592 scripts of the
YAML cases give the same tokens and the same tree, and all 8,870 words give
the same pieces. The four fuzz tests found one fault of brush, which W25
holds.

## W5. The harness for the YAML cases of brush: Done

Write `internal/compat`, which reads the YAML cases of brush, runs each under
hail, and compares the output, the errors, the exit status and the files in
the directory with the golden files of W23 (D25). 203 cases give their
expected output in the case itself. The harness runs no bash. It prints a
count of what passes, by file. Keep the notice of brush with the copied
cases.

Done on 2026-11-28. `internal/compat` runs a case and compares two answers
as `comparison.rs` of brush-test-harness does, and `internal/cmd/compat`
prints the counts by file. The recorder of W23 runs cases through the same
code. On 2026-11-28:

- bash 5.3, the bash that wrote the golden files, passed all 3,588 cases that
  have a golden answer, so the harness and the files agree.
  `TestHarnessAgainstBash` checks this when `HAIL_COMPAT_BASH` names that
  bash.
- zsh passed 63 and failed 3,525, so the harness finds differences.
- The cases of `cases/brush` failed 84 times under bash. They test what brush
  adds, such as `brushctl`, its flags and the hooks of zsh. Each decision on
  whether hail gives one of them is a decision of its own.

The harness gives the shell the arguments that bash gets. It does not pass
`additional_test_args`, which name flags of brush alone, such as
`--input-backend=reedline`.

## W6. Run a script: Done

`hail -c 'text'` and `hail script.sh` run simple commands, external commands,
pipelines, redirections, variables, functions, `if`, `for`, `while` and
`case`. The table of file descriptors and the shell state exist (D6, D7), and
hail reaches files through the interface of W21 (D23).

Done on 2026-11-28, in the packages `interp` and `expand` and in `main.go`.
The YAML cases gave 970 passes with a Go build of hail and 972 with a TinyGo
build, of 3,865, where both gave 0 before. The two builds differ only in
`compat/builtins/kill.yaml`, because the runtimes of Go and TinyGo handle
SIGQUIT and SIGUSR1 differently (W11).

- `interp` holds the state of the shell, the table of descriptors, the
  executor and the builtins that a script needs first, such as `echo`, `cd`,
  `export`, `local`, `set` and `.`. A subshell, and each stage of a pipeline,
  runs on a copy of the state (D6). `exit`, `return`, `break` and `continue`
  are error values that stop at the boundary they belong to.
- `Run` reads one line at a time and runs each complete command before it
  reads the next, so a late syntax error stops only there, as in bash. That
  is the core of W28.
- `expand` does quotes, `$name`, `${name}`, the special parameters, field
  splitting and quote removal (D26). An expansion that it does not do yet
  stops the script with an error, so that no wrong text runs.
- `&` runs in the foreground, `exec cmd` runs the child and exits, and hail
  reads no startup file yet. `-r` is refused, because a restricted shell with
  no restrictions is worse than none.
- Two readings of the parser differ from bash: `${!}` comes out as text, and a
  here-document tag written as `$'...'` does not parse.
- Each line parses the text of the command again from its start, and standard
  input is read one byte at a time. W28 and W17 replaced the first. The
  second stays, so that hail never reads past the end of a command, as in
  bash.

## W7. Expansion: Done

Brace, tilde, parameter, command substitution, arithmetic, field splitting,
globbing with extglob, and quote removal, in `expand`, `arith` and `pattern`.
Read the parts of each word with `syntax.ParseWord` when it expands, and
report a fault in a word then, as bash does (D26).

Done on 2026-11-28, in the new packages `arith` and `pattern`, in `expand`
and in `interp`. The YAML cases gave 1,579 passes with a Go build and 1,582
with a TinyGo build, where W6 gave 970 and 972.

- `expand` does every form of `${...}`, indirection, tilde and brace
  expansion, and globbing in the order of bash.
- `interp` holds indexed and associative arrays. An associative array keeps
  the hash table of bash, so its keys list in the order of bash. The
  builtins `declare`, `typeset` and `let` came with it, and PIPESTATUS,
  FUNCNAME, BASH_SOURCE, BASH_LINENO, BASH_VERSINFO and GROUPS.
- `arith` reads and evaluates in one pass, as bash does, so its errors come in
  the order of bash and with its text.
- `pattern` matches on bytes with the set of reachable positions, so no
  pattern takes exponential time. It does extglob, and globbing through `vfs`.
- The three cases of `shopt-failglob.yaml` that passed before now fail. They
  passed because W6 refused every glob, and they need `shopt` (W8).
- Command substitution still stops the script (W9). Length and matching work
  on bytes, so a UTF-8 locale is not supported yet.

## W8. Builtins: Done

Port the builtins of brush-builtins. `printf`, `read`, `test` and `[[ ]]`
first, because scripts use them most.

On 2026-11-28 a run of the YAML cases on a build of W8 in progress grew
without end in memory, and the host froze. The cases with a trap DEBUG ran
the trap again in each stage of a pipeline of its handler, because a copy of
the shell state forgot which traps were running. Since then every run of hail
is contained (rule 15 of AGENTS.md): the harness runs inside a scope of
systemd with limits of tasks and memory, and `contrib/contain.sh` does the
same for any other run. Under those limits the same cases stop at the limit,
and the host stays up.

Done on 2026-11-28, in `interp` and `expand`. The YAML cases gave 2,760
passes with a Go build and 2,763 with a TinyGo build, where W7 gave 1,580 and
1,582. No file lost a case. The two builds differ only in `kill.yaml`, by the
same signals as in W6.

- A subshell keeps the record of the traps that run, so a trap does not run
  again in the subshells of its own action. `TestTrapNotRerunInSubshell`
  checks this. The trap DEBUG of a pipeline stage that is a simple command
  runs in the parent before the stage starts, as in bash.
- The builtins live in `interp`, one file for each builtin or small family,
  as `builtin_*.go`. Each reads or changes state that `interp` does not
  export. `test` and `[` are in `builtin_testcmd.go`, and `[[ ]]` is in
  `extendedtest.go`. Each file names the file of brush that it follows.
- `printf` formats by hand, with `%b`, `%q`, `%(fmt)T` and `-v`. `read`
  reads one byte at a time, so that it never takes input past the delimiter.
  `test` reads its arguments as bash does, with the errors of bash. `=~`
  turns the ERE into a Go regexp, and sets BASH_REMATCH.
- Traps EXIT, ERR, DEBUG and RETURN run where bash runs them, with `set -E`,
  `set -T` and `extdebug`. A signal that hail sends to itself with `kill`
  runs its trap.
- Also: `eval`, `shopt`, `command`, `type`, `hash`, `alias`, `getopts`,
  `wait`, `kill`, `umask`, `ulimit`, `mapfile`, `enable`, `builtin`,
  `caller`, `times`, the stack of folders, `declare -n` and `export -f`, the
  dynamic variables such as RANDOM, SECONDS and BASHPID, and the special
  builtins of POSIX mode. `help` prints the synopsis of bash and one line of
  text of hail.
- Left for later: command and process substitution (W9), `&` and jobs (W11),
  history, `bind` and completion (W10), and aliases that hold a keyword
  (W24). The parser reads `@(...)` in `[[ ]]` only with extglob on, and bash
  5.3 reads it always.

## W9. Subshells and substitutions: Done

Subshells, command substitution, process substitution, background functions
and coprocesses on goroutines (D6). Name each case that must start a copy of
hail, and build that path.

Done on 2026-11-28, in `interp`, `expand` and `proc`. The YAML cases gave
3,169 passes with a Go build and 3,172 with a TinyGo build, where W8 gave
2,760 and 2,763. No case that passed before fails. The two builds differ
only in `kill.yaml`.

- Command substitution runs the subshell on the goroutine of the caller, and
  a second goroutine reads its output. `expand` calls the hook
  `Config.Subst`. Process substitution gives `/dev/fd/N`, as a word and as
  the target of a redirection. A coprocess sets the array NAME and NAME_PID.
- A job of `&`, a background function, a process substitution and a
  coprocess each run on a goroutine, with a process ID that hail makes. These
  IDs start at 2^22, above any real ID on Linux, macOS and the BSDs, so that
  `kill` never reaches a real process with one. `wait` takes IDs and job
  specs, `-n` and `-p`.
- Two cases start a copy of hail: a child with a umask that differs from the
  umask of hail, and a child with limits of `ulimit`. The copy, the starter
  of `proc`, sets the umask and the limits and then runs the child with
  execve. While the umask or the limits differ, each command costs one more
  execve.
- Subshells nest to 256 levels, and 4,096 run at once. Past either limit,
  hail prints the error of bash, `fork: Resource temporarily unavailable`.
  `interp/runaway_test.go` and `main_test.go` run each way to recurse
  without end, under a cap of time, and check that it stops at the limit.
- A change to a descriptor in a function, such as `exec 3>file`, now stays
  after the function. Reads and writes on files loop until done, because the
  writes of TinyGo can be short without an error.
- Left for later: `jobs`, `fg`, `bg`, process groups and signals from other
  processes (W11), and process substitution on Windows (W12). The parser
  fails on `${ cmd; }` of bash 5.3, on `\"` in backquotes in double quotes,
  and on a few forms inside `$( )`. Under TinyGo, a goroutine of a pipeline
  stage crashes at about five levels of nested command substitution (W30).

## W10. The REPL: Done

Read lines with rline, expand `PS1` and `PS2`, keep the history, complete
commands, files and variables, and color with the bash grammar of transit.
Write the pseudo-terminal tests with golden transcripts.

Done on 2026-11-28, in the new packages `repl` and `env`, in `interp` and in
`startup.go`. The YAML cases gave 3,487 passes with a Go build and 3,490 with
a TinyGo build, where W9 gave 3,169 and 3,172. No file lost a case.

- `repl` reads lines with rline, now v0.11.0 with xo/inputrc v0.9.0, colors them with transit, and finds
  the context for completion in the tokens of transit. Without a terminal,
  `-i` reads one byte at a time from standard input.
- `interp` expands every prompt escape of bash, with `PS0`, `PS4` and
  `${x@P}`, and runs PROMPT_COMMAND as a string or an array. It keeps the
  history as bash does, with `history`, `fc` and `!` expansion, and holds
  `complete`, `compgen`, `compopt` and `bind`. `bind` works on a model of
  the keymaps of readline. rline v0.11.0 can change bindings while it runs,
  and hail does not use that yet.
- `startup.go` reads the startup files by the name and the mode of hail
  (D19). `env` reads `config.yaml` with ox. The keys are `prompt`,
  `prompt2`, `env`, `set`, `shopt`, `aliases`, `history`, `editor` and
  `source`. They are a first draft for W15.
- 24 sessions on a pseudo-terminal compare the screen after each step with a
  golden transcript in `testdata/pty`. Each step waits at most 10 seconds and
  each session at most 60, and the test kills the process group at the end.
  The sessions run on Linux only.
- rline v0.10.0 and v0.11.0 and xo/inputrc v0.9.0 took the changes that
  hail asked for. hail keeps every copy of a line in the history, adds a line
  to it itself, sorts completions by text, gives `read -e -i` its text, and
  reads keys of inputrc as bytes. rline still writes "exit" on the prompt
  line at the end of input when bracketed paste is on, where bash writes it
  on the next line.
- Left for later: job control and Ctrl-Z (W11), the key bindings of
  `config.yaml` and `bind` on the API of rline v0.11.0 (W15), and signals
  and the terminal on Windows (W12). Three golden answers hold the user, the host or
  the date of the recording, and fail on another machine.

## W11. Job control on Unix: Done

Process groups, the terminal in the foreground, `jobs`, `fg`, `bg`, `wait`,
`disown`, and the traps of real signals.

Done on 2026-11-28, in `interp`, `proc` and `repl`. The YAML cases gave
3,563 passes with a Go build and 3,564 with a TinyGo build, where the step
before gave 3,498 and 3,501. No case that passed before fails.

- A job of `&` and a coprocess run under a keeper, a copy of hail that holds
  a real process ID and a process group for the job (D29 proposes this).
  With `set -m`, a pipeline or a subshell in the foreground also gets one,
  so that Ctrl-Z stops it.
- `jobs`, `fg`, `bg`, `disown`, `suspend`, `wait -f` and `wait -n` work with
  every job spec of bash, and hail prints the notices of bash, also at once
  with `set -b`. `huponexit` sends SIGHUP to the jobs.
- hail catches signals from other processes, runs their traps, and dies of a
  fatal signal with the default action, after the trap EXIT. Ctrl-C ends a
  `read` from the terminal. `proc` can ignore or reset signals in a child.
- `wait -n` passed or failed at random, because the runtime of Go runs the
  newest goroutine first. The shell now yields after it starts a job.
- One case still differs between the two builds: the runtime of Go replaces
  a signal that was ignored at start with its own handler, so a Go build can
  trap it.
- Left for later: jobs and signals on Windows (W12), the modes of the
  terminal after a job stops, and "There are stopped jobs." at exit. rline
  needs a way for hail to run a trap while `ReadLine` waits, so that a trap
  of WINCH at the prompt runs at once.
- On 2026-11-29, rline v0.14.0 gave that way, `RunAtPrompt`. At the prompt,
  hail now acts at once on the signals that readline catches, such as WINCH,
  INT and TERM, and prints the notices of `set -b`. A trap of another signal,
  such as USR1 or CHLD, runs after Enter and before the command, as in bash
  5.3. bash writes the output of such a trap after the typed line and does
  not draw the line again. rline draws the prompt and the line again below
  the output.


## W12. Windows: Done

`PATHEXT`, CRLF, quoting for a program and for `cmd.exe`, `#!` lines, Ctrl-C
to a process group, job objects, and process substitution through a
temporary file (D12). `test -x` decides by the extension and `PATHEXT`,
because `vfs.Access` on Windows reads only mode bits (W21). Run the YAML cases
on Windows.

Done on 2026-11-29, with a Go build, tested in `hail-win11` over SSH. The
YAML cases gave 3,299 passes, 494 failures and 72 skips in the VM, through
`contrib/vm/hail-vm.sh compat win`. 217 of the failures also fail on Linux.
Most of the rest cannot pass on Windows: Unix paths, stopped jobs, `ulimit`,
FIFOs and signals between processes.

- hail finds a program through PATHEXT, and `test -x` follows the rule of
  Cygwin: an extension in PATHEXT, or a file that starts with `#!` or `MZ`.
  A `#!` line runs its interpreter as Git for Windows does.
- Arguments are quoted by the rules of MSVCRT. A `.bat` or `.cmd` file runs
  through `cmd.exe` with the quoting of Rust against BatBadBut.
- hail drops a CR before LF in the text it reads as commands, as Git Bash
  5.3 does, and `$(...)` drops trailing CRs.
- Process substitution uses a temporary file (D12). Each child runs in a job
  object, so `kill` of a job ends its tree. Ctrl-C reaches a group, and a
  job of `&` starts in a group of its own.
- The REPL works on the console through rline. Windows cannot stop a
  process, so Ctrl-Z, `fg`, `bg` and `suspend` do not work. A job keeps the
  process ID that hail makes, and a keeper of D29 is for Unix only.
- TinyGo 0.44 builds hail for Windows, but the program stops at start: its
  runtime for Windows has no `syscall.loadlibrary` and no `os/signal`, and
  runs every goroutine on one thread. A TinyGo build for Windows waits for
  TinyGo.
- Open for a maintainer: a program gets no descriptor above 2, a `#!` script
  for sh with no sh in PATH runs under hail, an exit code of n times 256
  reads as signal n, and `>>` is a seek to the end and not an atomic append.


## W13. WebAssembly with WASI: Done

Build for `wasip1` and `wasip2` with Go and with TinyGo. Builtins and
functions run. An external command fails with a clear message. CI does not
test these builds (D17), so write down how a person tests them. W19 is the
build for a browser.

Done on 2026-11-29 for `wasip1`, in `main`, `interp` and `proc`. W31 holds
`wasip2`. Go 1.27.4 and TinyGo 0.44.0 both build it, and wazero 1.12.0 runs
both builds. Builtins, functions, expansion, arithmetic, redirections to
files and pipelines between builtins and functions run. An external command
fails with status 126 and "cannot execute: this build of hail cannot start
a process" before the shell makes a pipe for it (`proc.CanStart`).
`interp/errno_table.go` gives the text of glibc for an error number, where
Go said "Try again" and TinyGo "errno 6". hail takes `$PWD` as its directory
under WASI, because TinyGo starts in "/". `TestWASI` builds with both
compilers when `HAIL_WASM_TEST` is set, and CONTRIBUTING.md says how a
person runs it.

- The TinyGo build is 15.2 MB, or 7.4 MB with `-no-debug`. The Go build is
  19.3 MB.
- At `-stack-size=8MB` under the scheduler `asyncify`, a function 1,000
  levels deep ends hail with "out of bounds memory access", and 256 nested
  command substitutions use up the heap of 4 GB. 12 MB passes the first,
  and no size passes the second. The build keeps 8 MB (D28), and DESIGN.md
  holds the table. A maintainer decides whether to limit the depth in this
  build.
- node 22.23.5 crashes in the collector of V8 on the TinyGo build. deno
  2.9.8 runs it.

## W14. The tests of GNU bash: Done

Fetch the pinned release of bash into a directory that git ignores, and run
its `tests/*.tests` against `*.right` (D8). Print a count of what passes.

Done on 2026-11-29, as `--bash-tests` of `internal/cmd/compat`, with the
logic in `internal/compat`. CONTRIBUTING.md says how to run it. The tool
reads the tests from a build of bash outside the repository, and copies
them to a temporary folder for each run. It runs the 86 scripts `run-*` as
`make check` runs them, under the pinned bash and then under the shell.
`$THIS_SH` is a link named `bash` to the shell, and on Linux each test has
a new pseudo-terminal as its input and its controlling terminal. Each test
runs in a session of its own with a time limit, and the tool kills what is
left in the session. It prints, for each test, whether it matches the
`*.right` files and whether it matches what the pinned bash printed on the
same host.

- bash 5.3 matches the `*.right` files in 82 tests. The other 4 depend on
  the host: the numbers of the signals, the locales that are installed, and
  the printf of the C library.
- A Go build of hail matches bash in 23 tests, differs in 62, and runs out
  of time in 1, `procsub`. A TinyGo build matches in 23, differs in 61, and
  runs out of time in 2, `procsub` and `jobs`.
- The first cause of each failure of the Go build: parsing 14, builtins
  and options 13, messages 10, variables and arrays 6, globbing 6, jobs and
  descriptors 6, the printing of commands 4, expansion 4. The two largest
  single causes are a process substitution inside a word, such as
  `f=<(cmd)`, and an error in a compound assignment of an array, which bash
  reports when the assignment runs and hail reports as a syntax error.
- The run fixed printf with a width past the range of an int, which used
  8 GB, getopts with a local OPTIND, which never ended, fc -0, which
  started an editor, and the messages of arithmetic bases, of dirs, pushd
  and popd, of a duplication that gives no word, and of the arithmetic of
  ${x:offset}.
- The scope of `compat.Contain` sets OOMPolicy=continue, so that a shell
  that runs out of memory no longer stops the run.
- The runner leaves POSIX mode when `sh` is bash, and sets `LANG=C.UTF-8`.
  CONTRIBUTING.md says why.

## W15. The configuration file: Done

Read the startup files by the name and the mode of hail (D19): `config.yaml`
with ox for an interactive shell, and the startup files of bash under the
names `bash` and `sh`. Read the inputrc file of the user, then the key
bindings of `config.yaml` (D14). Set `$BASH_VERSION`, `$BASH_VERSINFO`,
`$BASH` and `$HAIL_VERSION` (D9).

Done on 2026-11-28, in `env`, `interp` and `repl`. The YAML cases did not
change: 3,487 passes with a Go build and 3,490 with a TinyGo build.

- `config.yaml` keeps the keys of W10 and adds `editor.bindings`, a list of
  lines of an inputrc file that hail reads after the inputrc of the user
  (D14). D27 proposes this format.
- `bind` keeps its model of the keymaps of readline, which is what `bind -p`
  and the other listings print, and what a subshell or a shell with no
  terminal uses. Each change also goes to the session of rline v0.11.0, at
  once or when the session starts, through `interp.KeyBinder`. `set -o vi`
  sets the editing mode of rline.
- hail adds bash's own keys that rline lacks as its own commands, such as
  `\e/` and `\C-x\C-e`. 27 functions of bash are still missing in rline. A
  key bound to one does nothing, and hail says why.
- `$BASH` follows the rule of bash, so a link named `bash` gives the path of
  the link. `set -o ignoreeof` sets IGNOREEOF to 10, as in bash.
- `--rcfile` has a meaning only under the name `bash`. Under any other name,
  hail accepts it and reads `config.yaml`. A maintainer decides whether to
  change this.
- rline still needs: a readline command run after a command of hail, the
  terminal for a `bind -x` command while it runs, the mark and the numeric
  argument of the line, and a way to add text to the kill ring.
- On 2026-11-29, hail moved to rline v0.14.0. Ctrl-X Ctrl-E runs the line
  through `Line.AcceptAndRelease`, in emacs and vi mode. hail adds
  `display-shell-version` and `dabbrev-expand`, and a long line wraps as in
  bash. The YAML cases gave 3,606 passes with a Go build, the same as
  before. A TinyGo build gave 3,598 to 3,601, against 3,603 to 3,605 before.
  The case of `tostop` passes now under both compilers.
- The cases that fail now under TinyGo come from a fault of rline v0.14.0.
  rline writes the prompt again each time it draws the line. With fast keys,
  the harness sees that copy of the prompt and sends the next key while the
  command still runs, and the key is lost. A copy of rline that writes the
  prompt only when it is not on the screen passes each of these cases 10
  times in 10.
- On 2026-11-29, hail moved to rline v0.15.0, which has all of those
  items (rline D90 to D94). The YAML cases gave 3,607 passes with a Go
  build and 3,608 with a TinyGo build. Each case that failed at random
  under TinyGo passed 10 times in 10 under both compilers. A long line now
  wraps as in bash, and a trap that runs `exit` at the prompt ends the
  shell through the loop of `repl`. rline still draws a line that wraps
  with the old layout after a resize (backlog 89 of rline).

## W16. CI: Done

A workflow that tests with Go on Linux on amd64 and arm64, on macOS and on
Windows, and with TinyGo 0.44.0 on Linux, and that runs the harness (D16,
D17).

Done on 2026-11-29, in `.github/workflows/test.yml`,
`.github/workflows/release.yml` and `.github/actions/user-systemd`, with the
shape of the workflows of kenshaw/iv. D30 holds the decision of the
maintainer that TinyGo needs to work only on Linux and WebAssembly.

- test.yml tests with Go, with `CGO_ENABLED=0`, on Linux on amd64 and
  arm64, on macOS and on Windows. It fails when a build links `runtime/cgo`.
  It tests with TinyGo 0.44.0 on Linux, leaving out the tools under
  `internal`, and builds and vets the release targets that no runner tests.
- The job `wasm` builds both WebAssembly builds with each compiler and runs
  their tests, and the test of the page in `test/` (D32).
- The job `compat` runs the YAML cases under a Go build and a TinyGo build,
  and fails when the count of passes falls below a floor in the job. On
  Ubuntu 24.04 in a container, 3,577 cases passed with Go and 3,578 with
  TinyGo, where the host that recorded the golden files gives 3,606 (W32).
  The floor is 3,570 until the first run on GitHub.
- A hosted runner has no manager of systemd for the user. The action
  `user-systemd` turns on linger for the runner. If that fails,
  `contrib/contain.sh` and `compat.Contain` limit only the count of
  processes, and each job has a time limit.
- release.yml builds eight Go targets and the two TinyGo WebAssembly builds
  for a tag, and drafts a release. Go 1.27 stamps the version from the tag.
- `-race` needs cgo, so CI runs no race detector. No linter runs yet. A
  maintainer chooses a `.golangci.yml`, as iv, ox and rline have.

## W17. Measure size, speed and memory: Done

Record the size of the binary, the time to start, and the memory of a run of
the YAML cases, for Go and for TinyGo. Measure again at each release.

Done on 2026-11-29, in `internal/cmd/bench`, `syntax`, `expand` and `interp`.
CONTRIBUTING.md says how to run the tool. It runs scripts under hail, bash
and brush, and prints the time and the peak memory of each. The YAML cases
gave 3,606 passes with a Go build, the same as before, and 3,601 with a
TinyGo build. The cases that fail now under TinyGo are the ones of the
fault of rline in W15.

- A `.bashrc` that sources the completion script of warp-cli took 48
  seconds with a Go build and 190 with a TinyGo build. It now takes 0.6 and
  1.2 seconds, and bash takes 0.4. The fault was in the Reader of W28.
- Expansion parsed each word again at each use. A cache of 4,096 parsed
  words made the scripts of strings 4 times faster. `${#a[@]}` copied the
  array at each use, and now asks for its length.
- On one host, in the median of 5 runs, a Go build took from 0.16 to 6.8
  times the time of bash, and a TinyGo build from 0.42 to 12 times. The
  slowest scripts parse or source large files. A subshell is faster than in
  bash, because it runs on a goroutine (D6).
- `-c true` takes 0.6 ms in bash, 1.7 ms in a Go build and 1.1 ms in a
  TinyGo build. It needs 10.3 MB in a Go build, and at most 3.8 MB in a
  TinyGo build and in bash.
- Over the 3,793 YAML cases that need no terminal, the median peak memory
  is 3.6 MB for bash, 10.1 MB for a Go build, at most 5.6 MB for a TinyGo
  build and 7.2 MB for brush.
- A Go build is 15.1 MB, and 10.7 MB with `-s -w`. A TinyGo build is 17.7
  MB, and 8.9 MB with `-no-debug`.
- A TinyGo build runs about twice as slowly as a Go build. Half of that is
  its collector and half is `-opt=z`. With `-opt=2`, most scripts run 10 to
  35 percent faster, and the binary is 28.5 MB. A maintainer decides
  whether to use it, and whether to raise GOGC in a Go build.

## W18. Prompts in rline: Done

rline measures a prompt without the bytes between `\[` and `\]`, and draws
it with an empty marker (D15). The change goes in rline, through a session in
that repository. W10 needs it.

On 2026-11-28 the session of rline answered. rline v0.8.1 already takes an
empty marker, drops the bytes 0x01 and 0x02, which bash puts in place of
`\[` and `\]`, and gives the escape sequences that it knows no width, such as
colors and a window title. Two parts are missing in v0.8.1: other text between
0x01 and 0x02 counts in the width, such as the `\x1b(B` that `tput sgr0`
writes, and a prompt with a new line is measured as one row. rline wrote and
staged both as its D71 the same day, together with the places where bash 5.3
draws the whole prompt again, such as after clear-screen and after a list of
completions. D71 waits for the maintainer, and so does a release. W10 starts
on v0.8.1, and moves to that release when it lands. A prompt whose last line
is wider than the terminal still breaks the redraw, which is item 84 of the
backlog of rline.

Done on 2026-11-28: the maintainer accepted D71 of rline, and rline v0.9.0
holds it. W10 requires v0.9.0.


## W19. The browser build: Done

Build hail for `GOOS=js` with Go and with TinyGo, and ship the build of
TinyGo on the page (D20, D22). The host page, which runs hail in a Web Worker
and draws the terminal with xterm.js, comes from the shared repository of D21.
The design is in [DESIGN.md](DESIGN.md), under The browser build. It needs
W20, W21 and the shared repository, whose name is open question 2 in
[PLAN.md](PLAN.md).

The side of hail was done on 2026-11-29, in the new package `console`, in
`main`, `repl` and `interp`. The page waits for the repository of D21. Go
and TinyGo both build for `js`, and node runs both builds through
`app/testdata/wasm/host.cjs`, which plays the page. A page sets
`globalThis.hailReady`, and calls `start` with the command line, the
environment, the directory, files, the size and the functions `output` and
`exit`. The session takes `input`, `resize`, `interrupt` and `close`. The
shells of one module share a `vfs.Mem`. A `console.Console` keeps a line
discipline of its own, and rline reads it through `rline.WithTerminal`.
`main.go` takes its process through a `host`, so a hosted shell runs the
same startup, and `hosted_test.go` runs one under Go and TinyGo on Linux.
The shell sleeps 1 ms after each 50 ms of work, so that Ctrl-C stops a loop
that never waits. `TestBrowser` builds with both compilers when
`HAIL_WASM_TEST` is set.

- With `-no-debug`, the TinyGo build is 7.4 MB, or 1.5 MB with brotli. The
  Go build is 19.2 MB, or 3.0 MB. A default TinyGo build is 15.1 MB, so D22
  holds only with `-no-debug`.
- `test -t`, `read -p` and `read -e` do not see the console as a terminal,
  because they test an `*os.File`.
- A script file runs only through `.`.
- The files end with the module. OPFS, export and import wait for the
  repository of D21.

The host page was built on 2026-11-29 in `web/`, until the repository of
D21 has a name (D31). `go run ./web` builds hail with TinyGo, or with Go
after `-go`, copies `wasm_exec.js` from the same toolchain, writes the page,
and serves it after `-serve`. ghostty-web 0.4.0 draws the terminal, from
cdn.jsdelivr.net with a hash of each file, and hail runs in a Web Worker.
`TestPage` in the module `test/` drives the page in headless Chrome through
chromedp, with both compilers, when `HAIL_WASM_TEST` is set.

- With `-no-debug`, the TinyGo module is 7.4 MB, 2.1 MB with gzip and 1.5 MB
  with brotli. ghostty-web adds 682 KB, or 193 KB with gzip.
- ghostty-web drops text that comes with no key press, such as the text of
  a keyboard on a phone. The page sends such text itself, and an
  autocorrection is ignored, because the terminal holds no text to replace.
- `main_js.go` drops empty writes, which ghostty-web refuses. A hosted shell
  writes a new line after "^C". A native hail does not yet, as bash does.
- After a resize, `COLUMNS` changes one command late.

## W20. A terminal from a host in rline: Done

rline takes its terminal from a host, such as a web page: the bytes that the
user types, the size, and an event when the size changes (D20). Today rline
falls back to its mode with no terminal under `GOOS=js`. The change goes in
rline, through a session in that repository. W19 needs it.

Done on 2026-11-28 in rline v0.12.0, as `rline.WithTerminal` (rline D79). The
same release writes a new line at the end of input when bracketed paste is
on, as readline does (rline D78). It also writes "^C" after the start of the
line, which the session `interrupt-line` shows, and rline will fix that.


## W21. The file interface of hail: Done

Write the types and interfaces through which hail reaches files, built on
`io/fs` and compatible with it (D23). Add small interfaces to write, create,
remove and rename, in the style of `io/fs`. Decide how the path of a shell,
absolute, relative or with a drive on Windows, becomes the name for a file
system. Write the implementation on the `os` package and one in memory for
tests. W6 needs it, and W19 adds the one on the storage of the browser.

Done on 2026-11-28, as the package `vfs`, in about 2,500 lines. `vfs/doc.go`
holds the design. A file system is an `fs.FS`, and writing goes through
`OpenFileFS`, `MkdirFS`, `RemoveFS`, `RenameFS`, `SymlinkFS` and `AccessFS`.
`OSNamespace` and `Mem` turn an absolute path into a file system and a name.
They clean the path as text, except at "..", where they follow symbolic links
first, as the kernel does. `fstest.TestFS`, one table of behavior tests and
the tests of ".." pass on both backends, under Go, the race detector and
TinyGo. `go vet` passes for Linux, macOS, FreeBSD, Windows, wasip1 and js.
Three gaps stay open:

- `fs.Sub` drops the write interfaces. Add `fs.SubFS` to both backends if a
  caller needs a writable sub tree.
- A path that ends in "/" loses the slash, so `vfs` does not report ENOTDIR
  for `file/`. The interpreter checks the slash itself.
- On Windows, `Access` reads only mode bits, so `test -x` finds no
  executable file. W12 decides it by the extension, through `PATHEXT`.

## W22. The spawner for TinyGo: Done

Write the spawner of D24 in `proc`, behind `//go:build tinygo`, from
`internal/cmd/probe/spawn_linux.go`. It takes the descriptors of the child,
its directory, its environment, its process group and the terminal for that
group. It returns after the child calls `execve`, or with the error of
`execve`, as `exec.Cmd.Start` does. A pipe with `O_CLOEXEC`, on which the
child writes the errno of a failed step, gives that promise, as the runtime
of Go does. The probe has no such pipe yet.

Write it for Linux first, on raw system calls. Then macOS and the BSDs, on
calls into the C library of the system, and then Windows, on `CreateProcess`.
A platform without a spawner reports that it cannot start a child. The same
tests run against `os/exec` under Go and against the spawner under TinyGo.

Done on 2026-11-28, as the package `proc`. `proc.Start` takes the path, the
arguments and an `Attr`: the directory, the environment, the files of the
child, the process group and the terminal to give to it. It returns after
the child calls `execve`, or with the error of the step that failed, and a
failed start leaves no child behind. Under Go it uses `os/exec`. Under TinyGo
on Linux it uses the spawner, with a pipe that reports the error of the child
and the descriptors moved in two passes. Elsewhere under TinyGo, and on wasip1
and js, it returns `ErrNotSupported`. The same 19 tests pass under Go, the race
detector and TinyGo, on a pseudo-terminal too, where the test of the
foreground runs. Each piece of the spawner was broken on purpose once, and a
test failed each time.

What W22 found and settled:

- TinyGo opens a file without close-on-exec, so a file that hail opens
  reached every child. `vfs` now opens every file with `O_CLOEXEC` on Unix,
  and a test checks it under TinyGo. The spawner also marks every descriptor
  above the files of the child as close-on-exec, through `close_range`, which
  needs Linux 5.11 or later.
- A nil entry in `Attr.Files` closes that descriptor in the child under both
  compilers, as bash does for `cmd 2>&-`. Under Go this relies on how
  `os/exec` passes a nil `*os.File`, which it does not document, and
  `TestNilCloses` fails if Go changes it. On Windows a nil entry gives the null
  device.
- The spawner calls `dup3` in the child after the fork, which D7 allows,
  because D7 forbids it only on the descriptors of hail. A test that searches
  the source for such calls exempts `proc`.
- The spawner assumes the signal set and the `sigaction` layout of Linux on
  amd64, arm64 and 386. Linux on MIPS differs, and the file says so.

## W23. Record the answers of bash to the YAML cases: Done

Write the tool of D25. It runs each YAML case of brush under the bash 5.3 of
[PORT.md](PORT.md), built from the pinned archive, and writes a golden file
for the case: the output, the errors, the exit status and the files left in
the directory. Each file names the release of bash that wrote it.

Run each case as the harness of brush runs it: no startup files, a new
temporary directory, and the input and the arguments of the case. Fix `HOME`,
`LANG`, `TZ` and the other variables that change an answer, and run the tool
twice to make sure that the second run writes the same files. Keep the fields
of a case that limit where it runs, such as `incompatible_os`, `skip` and
`min_oracle_version`. A case that needs `pty` records through a
pseudo-terminal.

Add a test that fails when a golden file names another release of bash than
the pin. W5 needs the files.

Done on 2026-11-28. `internal/cmd/golden` records, `internal/compat` holds the
types of the cases and of the golden files, and
`internal/compat/testdata/golden/compat` holds the 122 golden files, which
take 1.4 MB. Of the 3,658 cases, 3,588 are recorded and 70 are skipped: 40
set `skip`, 29 need a pseudo-terminal (W26), and 1 needs bash 5.2 or earlier.
No part is unstable, and two recordings were the same, byte for byte. One
case, "Background job started in a pipeline stage", is marked `timed_out`: a
job that it starts in the background holds the errors of bash open past the
time limit of 2 seconds. `TestGoldenFilesNameThePinnedBash` fails when a file
names another release of bash, or holds other cases than its YAML file.

## W24. Expand aliases while reading: Done

bash expands an alias while it reads a command, so an alias can hold the
start of a construct, such as `alias begin='if true; then'`, and a definition
takes effect from the next command that bash reads (D5). brush-parser expands
no alias. brush expands one when it runs a simple command, in
`tokenize_alias_body` of `brush-core/src/interp.rs`, and W4 ports the parser
of brush as it is. Move the expansion into the reading of `syntax`, through a
source of tokens that the parser reads from, and add cases from the tests of
bash that show the difference.

Done on 2026-11-28 with W28. The tokenizer of `syntax` expands an alias
while it reads, as bash does, through `ParserOptions.Aliases`, which interp
sets when `expand_aliases` is on. An alias can hold reserved words and
operators, a text that ends in a blank makes the next word a candidate, and
an alias that is still being read does not expand again. The expansion at
run time of brush is gone. `docs/PORT.md` names this as a place where the
port departs from brush.

## W25. Nested parentheses take exponential time: Done

brush-parser takes time that grows four times with each two "(" that it
cannot match, and the port does the same, as the port follows brush fault for
fault. On 2026-11-28, 26 "(" before a control byte took 0.94 seconds in
brush-parser and 0.68 seconds in the port, and each two more took four times
as long. bash answers at once. The cause is the backtracking between an
arithmetic command, `((`, and a subshell, `(`. FuzzParse in
`syntax/fuzz_test.go` found it, and skips such inputs until this is fixed.
Fix it in the port, with a cache of the rules that the two constructs share,
and report it to brush.

Done on 2026-11-28. The rule `arithmetic_expression_piece` keeps its result
for each token, so a second call at the same token reads nothing again. 26
"(" now take 31 microseconds, where they took 649 ms, and 1,000 "(" take 17
ms. The port still gives the trees and the errors of brush-parser for all
3,592 scripts and for 56,154 short inputs made of "(" and ")". FuzzParse no
longer skips these inputs. The issue for brush is drafted, and a maintainer
posts it.

## W26. Record the cases that need a pseudo-terminal: Done

29 YAML cases of brush set `pty`, and `internal/cmd/golden` skips them. Give
the recorder a pseudo-terminal, from `/dev/ptmx` through `golang.org/x/sys`,
and port the protocol of the harness of brush for such a case: a line
`#expect:` waits for text, `#send:` sends a key such as `ctrl+c`, and
`#expect-prompt` waits for the prompt `test$ `. The harness of brush cleans the
output with `make_expectrl_output_readable`, in `util.rs` of
brush-test-harness, and the recorder must clean it the same way.

Done on 2026-11-28, in `internal/compat`, `internal/cmd/golden` and
`internal/cmd/compat`. The 29 cases with `pty` now run, in a pseudo-terminal
of 80 by 24, with the protocol of the harness of brush (`#expect:`, `#send:`,
`#expect-prompt`), and their output is cleaned as brush cleans it. Their
golden answers come from the pinned bash 5.3, built in `/var/tmp/hail-bash`
after a check of its SHA-256. A Go build passes 26 of them, and the
harness now counts 3,598 passes with each build.

- bash reads the clock through the vDSO, so no time can be fixed for it. The
  two cases that print the date compare it by its form: digits, blanks and
  the case of letters.
- Each case runs in its own session, and the harness kills every process of
  that session when the case ends. When the harness made its own scope of
  systemd, it also kills what is left in the scope at the end.
- A follow-up on the same day fixed an exported `_` and a fatal error in
  `eval` in an interactive shell, and made the cases of `ulimit -u` and
  `ulimit -a` compare with the limits of the harness, which the kernel sets
  at boot. hail also moved to ox v0.7.0, which refuses a long option after a
  short one and `--norc=1`, as bash does. Eight more cases pass: 3,606 with
  a Go build and 3,605 with a TinyGo build.
- On 2026-11-29, hail moved to ox v0.7.1, which keeps a backslash in a
  default as written. `internal/cmd/compat` now gives ox the folders of the
  cases in the form of the host, and no longer turns a backslash of Windows
  into "/".
- Two faults are in rline. It reads the settings of the terminal once, so a
  change by `stty`, such as `tostop`, lasts only until the next prompt. It
  draws the prompt and the line again at the end of each line, so a pty case
  can send a key before the command runs, and a Ctrl-D that arrives outside
  raw mode is lost. Under load this makes some pty cases fail at random.


## W27. Options with "+" on the command line, in ox: Done

bash takes `+o name` and `+O name` on its command line, to turn an option or
a `shopt` option off. ox v0.2.0 reads a word that starts with "+" as an
argument. Three YAML cases use these forms. The change goes in ox, through a
session in that repository (rule 7 of AGENTS.md), and hail then moves to that
release of ox.

Done on 2026-11-28 with ox v0.5.0, whose `AllowPlus` lets a short flag take
"+" and tells the hook the sign. Each option of `set`, `-o`, `-O` and
`--posix` is a hook that hail applies in the order of the command line. Nine
cases of `arguments.yaml` now pass: 3,496 with a Go build and 3,499 with a
TinyGo build. ox v0.6.0 then took the last three differences: each word
that starts with "+" is read as options, a letter takes its value only from
the next word, and `-o` or `-O` with no name lists the options. Three more
cases pass: 3,498 with a Go build and 3,501 with a TinyGo build. ox still
reads a long option after a short one, and takes `=value` on `--norc`, where
bash refuses both.


## W28. Read and run one command at a time: Done

bash reads a script one command at a time, and runs each command before it
reads the next. So a syntax error late in a script stops the script only
there, after the commands before it ran, and an alias that a command defines
takes effect from the next command that bash reads (W24). brush-parser reads
the whole program first. Make the interpreter read through the parser one
complete command at a time, with the incremental answer of `CheckInput` (D5),
and add cases that show the difference.

Done on 2026-11-28 with W24, in `syntax/reader.go` and `interp`. A
`syntax.Reader` reads one complete command at a time, with the options of
the shell at that moment, and never reads past the new line that ends it.
Scripts, `-c`, standard input, `.`, `eval`, traps and the REPL all read this
way. Six more cases pass: 3,569 with a Go build and 3,570 with a TinyGo
build. The parser still gives the trees of brush-parser for all 3,592
scripts of the YAML cases. A function of 3,000 lines now reads in 0.075
seconds, where the old loop took 16.

- On 2026-11-29, W17 found that the Reader parsed the whole of an open
  function again at each line in some scripts, so its time grew with the
  square of the length. The count of open constructs went wrong after a
  `case` inside an item of another `case`, and never closed the brace body
  of `for x in a; { ...; }`. The second fault could also read past the end
  of a command. The count now follows bash, and also counts an open array
  and a line that ends in `|`, `&&` or `||`. The completion script of
  warp-cli, 9,410 lines, read in 37.6 seconds with a Go build and now reads
  in 0.029. `syntax/reader_time_test.go` fails when the time grows faster
  than the length.

## W29. Read every form of ${...} as bash does: Done

brush-parser reads `${!}`, `${x~}`, `${x~~}` and a malformed `${...}` as plain
text, and reads `[k]+=v` inside `( )` as a value. W7 works around them:
`expand/fallback.go` turns that text back into the results of bash, and
`interp` splits `[k]+=v`. W6 found a here-document tag written as `$'...'`
that does not parse. Fix each reading in `syntax`, with a test that names
what bash does and with a comparison against brush-parser that shows the
difference, and remove the workarounds.

Done on 2026-11-28, in `syntax`. `${!}` and `${!:-x}` use `$!`, `${x~}` and
`${x~~}` toggle the case, a malformed `${...}` is a piece that reports a bad
substitution when hail reaches it, `[k]+=v` in `( )` appends, and a tag of a
here-document written as `$'...'` ends at the tag that bash uses.
`expand/fallback.go` and the split of `[k]+=v` in interp are gone. Two more
cases pass: 3,571 with a Go build and 3,572 with a TinyGo build. The tests
that compare with brush-parser list each of these 16 inputs as a departure.
In one full run under load, the case "a signal sent to the shell's process
isn't its command substitution's" failed with a Go build. It passed 15 of 15
runs alone, on this build and on the one before.

## W30. The stack of a goroutine under TinyGo: Done

Under TinyGo, a stage of a pipeline runs on a goroutine with a small fixed
stack. Arithmetic that recurses 1,024 levels deep, as bash allows, such as
`a=b; b=a; echo $((a)) | cat`, crashes the TinyGo build there, and a deep
recursion of shell functions in a stage has the same limit. The main
goroutine reports the error of bash. Choose between a larger stack, through
the flag `-stack-size` of TinyGo, which every build of hail then needs, and a
lower limit of depth under TinyGo, and test the choice under TinyGo.

Done on 2026-11-28. The maintainer chose a larger stack, and every build and
test with TinyGo passes `-stack-size=8MB` (D28). Under TinyGo 0.44.0 on Linux
each goroutine is a thread with a stack of that size, and the default is 64
KiB. At 8 MB a goroutine reaches the depths of the main thread: 1,024 levels
of arithmetic, 256 levels of subshells and of command substitution, and
about 1,760 levels of functions. The pages of a stack are used only when the
recursion reaches them, so 4,000 jobs that wait in `read` use about 515 MB.
`TestGoroutineStack` fails on a TinyGo build without the flag. hail now has
FUNCNEST, with the error of bash. The builds for WebAssembly take each stack
from the heap, so W13 and W19 size it by test.

The golden answer of the case "Date format: glibc flags and modifiers" in
`prompt.yaml` was recorded in the morning, and the case fails in the
afternoon. W26 makes the recorder and the harness use a fixed time.

## W31. WebAssembly with WASI preview 2: Done

Build hail for `wasip2` with TinyGo. Go 1.27.4 has no port for it. TinyGo
builds `wasip2` as Linux on 32-bit ARM with the tag `wasip2`, so every file
for `linux` or `unix` builds there. rline imports `golang.org/x/sys/unix`,
which does not compile there, and `interp/pipe_wasm.go` is left out because
the architecture is ARM. W13 found on a scratch copy that one rewrite of the
build lines compiles both: `unix` becomes `(unix && !wasip2)`, `linux`
becomes `(linux && !wasip2)`, and `wasip1` becomes `(wasip1 || wasip2)`.
That touches 65 files of hail and 14 of rline, so rline needs a session of
its own (rule 7). The link needs `wasm-tools`, and a run needs wasmtime. The
maintainer decided on 2026-11-29 that hail builds for `wasip2`.

Done on 2026-11-29. rline v0.15.1 leaves `wasip2` out of its files for
`golang.org/x/sys/unix` (rline's D95). TinyGo 0.44.0 builds hail for
`wasip2`, wasm-tools 1.263.0 links it, and wasmtime 51.0.0 runs it.

- `internal/cmd/wasip2tags` gives a build line the tag `wasip2` where
  TinyGo and hail disagree, as in `unix && !wasip2` and `wasip1 || wasip2`.
  A second run changes nothing. Its test fails when a line needs the tag.
  It changed 62 files.
- `pwd_wasip1.go` and `interp/pipe_wasm.go` became `pwd_wasi.go` and
  `interp/pipe_memory.go`, because TinyGo left them out by their names.
- TestWASI runs the build under wasmtime. CI builds and tests it in the
  job `wasm`, and release.yml ships it.
- The build is 15.6 MB, or 7.6 MB with `-no-debug`.
- The exit of WASI 0.2.0 carries no number, so wasmtime exits with 0 or 1.
  `$?` in the shell holds the real status.
- Without a mounted `$PWD`, hail starts in "/".

## W32. Golden answers that hold the facts of one host: Done

Some golden files of the YAML cases hold facts of the host that recorded
them: the path `/usr/sbin/ls`, the home directory, the user ID, the time
zone and `ulimit -n`. Another host passes fewer cases, as Ubuntu 24.04 did
in W16. Make the harness substitute these facts, as it does for the limits
of W26, or record such cases in a fixed environment, so that every host
gives the same count.

Done on 2026-11-29, in `internal/compat`. `HostFacts` puts the facts of
the host that runs the harness in the golden answers of the cases that
`hostFactCases` names:

- The folders and the count of folders that a search of PATH finds.
- The contents of `env`, and the help of `ls`.
- The name of the host.
- The user, its ID, its home directory and its login shell, from
  `/etc/passwd`.
- The date in the zone of `/etc/localtime`.

`hostLimitCases` now names 16 cases of ulimit, for Linux, FreeBSD and
NetBSD. The harness reads the soft limit of open files from a child,
because the runtime raises its own (D35). In an Ubuntu 24.04 container with
another user, host and limits, the count rose from 3,571 to 3,595. Left:
which shell `/bin/sh` is, and the facts of a user that `/etc/passwd` does
not name.

## W33. FreeBSD and NetBSD: Done

Build hail with Go for FreeBSD and NetBSD, and test it in VMs of the project
`hail` (docs/VMS.md).

Done on 2026-11-29, in `proc`, `interp` and `vfs`, with the VMs
`hail-freebsd` (FreeBSD 14.5) and `hail-netbsd` (NetBSD 11.1). Every Go test
passes on both. The YAML cases gave 3,489 passes on FreeBSD and 3,452 on
NetBSD, where the bash of each system gives 3,516 and 3,562. Each case that
hail fails there and passes on Linux also fails under the bash of that
system: the golden files hold facts of the Linux host (W32), and the
numbers of signals and the programs of the BSDs differ. On Linux the step
gave 3,614 passes with a Go build and 3,615 with a TinyGo build.

- `proc` decodes the status of wait4 itself, because Go reads a stop by
  SIGSTOP as a continue on macOS and the BSDs, and stopped jobs hung.
- hail dies of a signal such as SIGUSR1 with its default action, through
  sigaction, as it does on Linux.
- `ulimit` lists the resources of bash on each system, and prints
  `unlimited`.
- On FreeBSD, `exec -a` starts the child through the starter, because Go
  replaces a long argv[0]. Process substitution uses a named pipe in
  TMPDIR when `/dev/fd` names only 0, 1 and 2, as bash does there, through
  the new `vfs.Mkfifo` (D23).
- NetBSD lacks `CLOCK_MONOTONIC` in x/sys, and `kill -l` lists its
  real-time signals. `.` of a directory prints "is a directory", as bash
  does.
- The incus agent works in neither VM, so `contrib/vm/hail-vm.sh` reaches
  them over SSH. Neither has systemd, so the script limits processes,
  memory and time with `ulimit` and `timeout`.

## W34. The words of the signals of each system: Superseded by W75

hail prints the descriptions of signals that glibc gives, such as "Stopped
(signal)" for SIGSTOP in jobs and in the notice of a job. bash prints the
words of the C library of its system: on FreeBSD, "Suspended (signal)" for
SIGSTOP and "Suspended" for SIGTSTP. Give interp/jobctl.go a table for
FreeBSD and NetBSD, from their sys_siglist, and test it in the VMs of
docs/VMS.md against the bash of each system.

Done on 2026-11-29. interp/sigtext_bsd.go and sigtext_other.go give the
words of the C library of macOS, FreeBSD and NetBSD, checked against the
bash of each VM. On macOS, strsignal adds the number, as in "Terminated:
15", and hail prints the same.

## W35. A pseudo-terminal for the harness on the BSDs: Done

internal/compat opens a pseudo-terminal only on Linux (pty_linux.go), so
FreeBSD and NetBSD skip the 30 YAML cases that need one. Both systems have
posix_openpt. FreeBSD names the device with the ioctl FIODGNAME, and NetBSD
with TIOCPTSNAME. Add pty_freebsd.go and pty_netbsd.go, and run
`hail-vm.sh compat freebsd` and `compat netbsd`.

Done on 2026-11-29. `pty_freebsd.go` opens the terminal with
`posix_openpt` and names it with FIODGNAME. `pty_netbsd.go` uses
`/dev/ptmx`, TIOCGRANTPT and TIOCPTSNAME. The kernel of NetBSD 11.1 copies
out a `struct ptmget` of 40 bytes, but `unix.Ptmget` of x/sys has names of
1,024 bytes, so the harness reads it with a type of its own.
`session_bsd.go` waits for the end of a shell with kqueue, which does not
reap it. The 30 cases now run in both VMs. hail passes 3,565 on FreeBSD and
3,526 on NetBSD, where it passed 3,506 and 3,472. The bash of each system
passes 3,577 and 3,620.

## W36. The name of the terminal without /proc: Done

ttyName in interp/prompt.go reads /proc/self/fd/N for `\l`, so `\l` is tty
on macOS and the BSDs. Find the terminal another way there, as ttyname(3)
does: the device number of descriptor 0, looked up in /dev and /dev/pts
through vfs.

Done on 2026-11-29. devName in interp/prompt.go looks up the device number
of the terminal in /dev/pts and /dev when /proc is missing.

## W37. ulimit -n after the runtime raised it: Done

The runtime of Go raises the soft limit of open files to the hard limit as
hail starts, and gives children the old limit. So `ulimit -n` in hail shows
the raised limit, where bash shows the soft limit that it got: 1024 against
3403 in hail-netbsd. Any host whose soft limit is below its hard limit shows
this, Linux too. Find a way to report the old limit, or record the choice
in a decision.

On 2026-11-29: Go 1.27 raises the limit before main runs and keeps the old
limit in a private variable, which it gives to each child. On macOS, `ulimit
-n` shows 10240 where bash shows 256. hail can read the old limit only with a
raw system call in a package that Go starts before `syscall`, through a
`//go:linkname` and a call number for each system and architecture. TinyGo
does not raise the limit. A maintainer must choose that read or a decision
that records the difference.

Done on 2026-11-29: the maintainer chose to record the difference (D35). TinyGo 0.44 raises the limit too,
which the harness found on the same day, so D35 holds for both builds.

## W38. The last column of kill -l: Done

bash ends each entry of `kill -l` and `trap -l` with a tab, also the last
one, and then writes a new line. signalColumns in interp/builtin_trap.go
ends the last entry with the new line alone.

Done on 2026-11-29. kill -l and trap -l end a short last row with a tab
and a new line.

## W39. ulimit and kill -l on macOS: Done

interp/ulimit_bsd.go serves macOS and the other systems of the BSD family.
It lists fewer resources than bash on macOS (no -l, -m or -u), and gives a
pipe size of 8 where PIPE_BUF of macOS is 512 bytes. It names
unix.RLIMIT_AS, which OpenBSD lacks, so GOOS=openbsd does not build.
Compare `ulimit -a` and `kill -l` with the bash of hail-macos.

Done on 2026-11-29. interp/ulimit_darwin.go lists c d f l m n p s t u v
with a pipe size of 1, as bash does in hail-macos. interp/ulimit_openbsd.go
leaves out -v, and the cross job of CI builds and vets GOOS=openbsd.

## W40. Read scripts as the tests of GNU bash expect: Done

The tests of GNU bash 5.3 in the area of parsing found places where
brush-parser reads a script differently from bash. Fix each one in `syntax`,
with a test that names what bash does, and list each departure in
`syntax/brush_test.go` and docs/PORT.md.

Done on 2026-11-29, in `syntax`, `expand` and `interp`, as the first step
of the chain of compatibility:

- A process substitution after the text of a word is part of the word, as
  in `f=<(cmd)`, and its descriptor stays open until the command ends.
- An error in the value of an array drops the rest of the line, and the
  script goes on with status 1. In POSIX mode the shell exits.
- The `)` of a case pattern does not end `$(...)`, and a line `EOF)` ends a
  here-document in `$(...)`, with the warning of bash.
- `esac` without a `(` is no pattern. `${#-}` and `${#?}` are lengths, and
  `${#%}` and its kin are bad substitutions.
- A `'` in a double-quoted `${x+word}` is text in POSIX mode.
- `a=(...)` after a name other than the declaration builtins, `eval` and
  `let` is a syntax error. `a[1 + 1]=x` is one word.
- A bad name in `for` is an error when the loop runs.

The files posix2, posixexp2, quote, more-exp and procsub of the tests of
bash now match bash, and the lines that differ in the area went from 1,373
to 523. The YAML cases gave 3,614 passes with a Go build and 3,615 with a
TinyGo build. W41 and W42 hold the choices that are left.

## W41. A process substitution that starts a word: Done

hail reads `<(a)b`, `<(a)<(b)` and `a=(<(x))` as brush does: a process
substitution that starts a word is an operator and a subshell, and the text
after it is another word. bash keeps one word. Reading every `<(` as a word
adds about 30 departures from brush in the tokens. The maintainer decided
on 2026-11-29 to follow bash (D34).

Done on 2026-11-29, in chain step 1b. hail reads `<(a)b`, `<(a)<(b)` and
the element `<(a)` of `a=(<(a))` as one word. The parser joins the tokens of
brush from the text of the input. A process substitution that is a whole
word stays as brush reads it, so no YAML token changed.

## W42. The command substitution ${ cmd; } of bash 5.3: Done

bash 5.3 adds `${ cmd; }`, which runs `cmd` in the shell itself and
expands to its output, and `${| cmd; }`, which expands to `$REPLY`. hail
reads both as bad substitutions (W29), so the test comsub2 of bash fails
in all of its 205 lines. It is a feature across `syntax`, `expand` and
`interp`. The maintainer decided on 2026-11-29 that hail adds it (D34).

Done on 2026-11-29, in chain step 1b. hail runs `${ cmd; }` and
`${| cmd; }` in the shell itself, as a function with no name, as bash 5.3
does. comsub2 went from 205 lines of difference to 4. The rest are the line
numbers inside a substitution of several lines, which bash counts in a
reprinted copy of the text.

## W43. The styles of transit for the line: Done

Color the line with the styles of transit, with onedark as the default, and
show it in the documentation, with recordings as brush has.

Done on 2026-11-29, in `repl`, `env`, `main.go` and `web`. D33 proposes the
keys and the options. `editor.style` in `config.yaml` names a style or a
style file, `editor.styles` changes one kind of word over it, and
`--list-styles` and `--preview-style` list and show the 168 styles. The
browser page takes its colors from the same style. `repl/bundled.go` holds
the entries that the line needs, so a Go build grows by 104 KB and the
TinyGo build for the browser by 75 KB. `docs/demos` holds five recordings of
vhs and a screenshot, each from a real run of hail, and README.md shows
them. CONTRIBUTING.md says how to make them again.

- transit could give a way to link one style without the whole bundle of
  JSON, so that hail can drop `repl/bundled.go` (rule 7).
- `console.Console` reports no palette, so rline draws the browser build in
  256 colors, not the exact colors of the style.
- A hosted shell reads no `config.yaml`, so only the colors of the page
  follow `session.json`.
- rline writes `1;37m` and then `22m` for a bright color in 8 colors, which
  drops the brightness. That is a change for rline.

## W44. Expand words as the tests of GNU bash expect: Done

The tests of GNU bash 5.3 in the area of expansion and arithmetic found
places where hail expands a word differently from bash. Fix each one, with
a test that names what bash does.

Done on 2026-11-29, in `expand`, `arith`, `syntax` and `interp`, as the
second step of the chain of compatibility:

- A word shaped like an assignment in the arguments of a command expands
  `~` after `=` and `:`, outside the POSIX mode. A tilde prefix ends only
  at `/`, `:` or the end of the word.
- `${!x}` of a parameter that is not set is empty. `$@` and `$*` follow
  bash with an empty or unusual IFS, in patterns and in `${x:-word}`.
- `${@@A}`, `${a[@]@A}` of an empty array, `${a@a}` of an attribute
  without a value, and `${ref@A}` of a name reference follow bash.
- `declare -p`, `@Q` and `@K` quote bytes that are not UTF-8 and C1
  controls in octal. In a UTF-8 locale, `${#x}`, `${x:o:l}` and the case
  changes count and change characters, not bytes.
- An index in arithmetic is evaluated once in `a[i++]++` and its kin, and
  is expanded as bash 5.3 does in `let` and in `((...))`.
- Six more departures from brush in `syntax`, listed in docs/PORT.md.

The files arith, tilde and tilde2 of the tests of bash now match bash, for
31 of 86, and the lines that differ in the area went from 425 to 251. The
YAML cases gave 3,623 passes with a Go build and 3,624 with a TinyGo build.

## W45. Expansion details left after the compatibility chain

Expansion still differs from bash 5.3 in places that rest on bash internals
or on other areas:

- Patterns match bytes and not UTF-8 characters, in `${x#?}` and in case
  changes with a pattern.
- With `assoc_expand_once`, the expansion of `((...))` does not quote
  subscripts with a backslash (array27).
- `$*` beside `$@` in a here-document body collapses spaces in bash.
- `${u:-${y/a/$@}}` in double quotes joins with single spaces in bash.
- `~=~` ends the tilde prefix at `=~`.
- Under `bash -c`, an error in an array index in arithmetic ends the shell.
- The `\001` and `\177` leaks of bash in dollar-at-star9 and exp8 are not
  copied.

## W46. Windows paths in the text of the shell: Done

On Windows, `$PWD` and the file of a process substitution use "\". `eval`
and `read` without -r remove those backslashes. Git Bash shows `/c/...`, or
`C:/...` with `pwd -W`. A file of a process substitution with "/" breaks
`cmd /c type`, which TestWindowsNative showed. A maintainer must choose the
form of a path in the text of the shell on Windows.

The maintainer decided on 2026-11-29 that hail shows a path as Git Bash
does, as in `/c/Users` (D36). A path with no drive, such as `/tmp/x`,
names a path under the install root of hail. Where that root is waits for
open question 4 of docs/PLAN.md.

Done on 2026-11-29, in chain step 2c (D36). Each rule was measured against
Git Bash 5.3.15 in `hail-win11` first:

- The shell shows `/c/...` in `$PWD`, `pwd`, `dirs`, the prompt and the
  file of a process substitution, and `pwd -W` shows `C:/...`. hail reads
  `/c/x`, `C:/x` and `C:\x`. The os backend of vfs turns the form of the
  shell into the path of Windows.
- hail converts the eight variables that Git Bash converts as it starts
  (PATH, ORIGINAL_PATH, LD_LIBRARY_PATH, HOME, SHELL, TMPDIR, TMP and
  TEMP), and converts them back for every child.
- A program of Windows gets its arguments and its other variables
  converted by the rules of msys2_path_conv.cc of MSYS2. A program of
  MSYS2 or Cygwin, found from its imports, gets them as they are.
- `vfs.InstallRoot` is the root `/`. It is the folder of hail.exe until
  question 4 of docs/PLAN.md is answered.

- `/tmp` names the temporary folder of the user, which the starting
  environment of the shell gives, as GetTempPath finds it. `type -P`,
  `command -v`, `type` and `hash` hide the `.exe` that the lookup adds.

The YAML cases on Windows went from 3,317 to 3,356, and the Go tests pass
on Windows and macOS. Left: `test -x` and `test -f` of a program named
without `.exe`, which Git Bash finds, and a path under the root shown
under `/`, which waits for question 4 of docs/PLAN.md.

## W47. Syntax errors, aliases and select in the parser: Done

Done on 2026-11-29, in chain step 1b:

- The Reader parses the command of each `$(...)` and `${ }` as it reads
  the script. A syntax error in it ends the shell with the message and the
  status of bash.
- In POSIX mode, the aliases inside them expand as the script is read.
  `set -o posix` turns on the options that bash turns on.
- `select` runs as in bash, and `for x in;` loops over no words.
- The pattern after `==` in `[[ ]]` is read with extglob on.
- A reserved word where a command starts is a syntax error at that word.

Left: the error token of the parser for a few inputs, such as `((X=([))]`
and `case x in esac|in`, and the blank that bash reads at the end of the
text of an alias.

## W48. A here-string is copied whole into the pipe of a child: Done

A child that gets a here-string or a here-document on standard input
through `childFiles` gets a pipe, and a goroutine copies the whole text
into it, even when the child reads none of it. So in
`{ x=$(seq 3); read q; } <<< 5`, `q` is empty, where bash gives 5. bash
shares one file and its offset. Chain step 7 takes it.

Done on 2026-11-29, in the parallel round of the chain (area E). A
here-document or a here-string stays in memory until a child gets it. The
text that is left then moves into a pipe, which the shell and each child
share (`docFile` in interp/fd.go). `{ x=$(seq 3); read q; } <<< 5` gives
5, as in bash.

## W49. `$'...'` and `$"..."` in here-documents and prompts

bash does not parse the body of a here-document or the text of a prompt.
So in a `${...}` word there, `$'x'` stays a `$` and a single-quoted string,
and `$"x"` expands as `$x`. hail decodes both. Five YAML cases show it, in
nested_words.yaml, prompt.yaml and here.yaml. Other YAML cases of expansion
left on 2026-11-29:

- An unterminated `$(` in a prompt gives an empty prompt in bash.
- `"$[ "1" + 2 ]"` is a bad substitution in bash.
- The `)` of a here-document in `$(( $(cat <<EOF` ends the substitution.
- bash 5.3 drops `"$y"y` in `"${u:-x"$y"y}"`.

## W50. Patterns and globbing after the compatibility chain: Done

Done on 2026-11-29, in the parallel round of the chain (area D). The bash
tests extglob, globstar and posixpat now match bash, and the lines of
difference in the tests of the area fell from 3,046 to 219.

- `pattern.Glob` ports glob_filename and glob_vector of bash. A run of
  `**` counts as one. Names that start with "." follow skipname and
  FNM_PERIOD. The whole list is sorted as GLOBSORT says.
- GLOBIGNORE splits as split_ignorespec does, and its patterns do not
  match "/", except with a `*` at the end.
- A "/" between "[" and "]" makes the "[" plain. Bracket expressions follow
  BRACKMATCH, with the collating symbols of POSIX.
- In a UTF-8 locale, a pattern matches characters, and bytes when the
  pattern or the text is not valid UTF-8. IFS holds characters (W45).
- The parser rewrites a `$'...'` in a `${...}` as extquote asks.
- In POSIX mode, the target of a redirection is not expanded as a pattern.

Left:

- GLOBSORT by atime, ctime and blocks uses mtime and the size, because
  pattern has no stat details of the platform.
- nosort keeps the order of names that vfs gives, which is sorted.
- Locale collation, such as that of en_US.UTF-8, is not done.
- In a here-document, a pattern inside the word of `-`, as in
  `${u-${x#$'no'}}`, is still read as ANSI-C text.
- The W45 items on `$*` in a here-document, `~=~` and `${u:-${y/a/$@}}`
  stay open.

## W51. Permission bits of files in the TinyGo builds for WASI

Under wasmtime 51.0.0, TinyGo 0.44.0 gives the builds for `wasip1` and
`wasip2` a file mode with no permission bits. So `[[ -r file ]]` and
`[[ -x dir ]]` are false, and `cd /tmp` fails with "Permission denied".
`vfs/os_access_other.go` checks the bits of the owner. The build of Go
reads the bits, but `cd /etc` fails there with "Value too large for defined
data type", and with "Errno 61" in the TinyGo build for `wasip1`. Find what
wazero gives, and decide how the WASI builds check access.

## W52. Variables, attributes and arrays as bash 5.3 has them: Done

Done on 2026-11-29, in the parallel round of the chain (area A). The lines
of difference in the bash tests of the area fell from 1,052 to 365.
appendop, assoc, attr and dynvar now match bash.

- A subscript in arithmetic expands once and gets the quoting of
  expand_array_subscript. array_expand_once and assoc_expand_once are one
  option.
- An associative array reads `(k1 v1 k2 v2)` as pairs, and its table has
  the sizes of bash, so `hash`, BASH_ALIASES and BASH_CMDS list in the
  order of bash.
- declare, export, readonly and local follow bash in their messages,
  their listings and their errors on readonly arrays.
- Name references name their target in messages, and a bad value ends the
  command.
- `set -k`, localvar_inherit and the temporary environment of a function
  call follow bash.
- SHELLOPTS, BASHOPTS and PPID are readonly. BASH_ARGV0 sets `$0`.
  POSIXLY_CORRECT turns POSIX mode on and off.
- The parser reads `[k ey]=v` after `declare` as one word, ends a key where
  skipsubscript ends it, and reads `a=(4*3)/2` as one scalar word.

## W53. `{var}` redirections: Done

`exec {fd}>file`, `: {x}>file` and `cmd {x}<file` do not work, because the
parser reads `{fd}` as a word. bash assigns the new descriptor to the
variable, and says "cannot assign fd to variable" for a reference that
cannot take it. This cuts off the rest of nameref11.

Done on 2026-11-29, in area E. The field `FdVar` of the redirections
holds the name, a departure from brush. The new descriptor is the lowest
free one from 10, and stays open unless varredir_close is on. The printer
of bash prints it as `{v}>> file`.

## W54. Leftovers of variables after the parallel round: Done

Done on 2026-11-30 by W66, except the brace expansion in
`"${a["{2..6}"]}"`, which moved to W67.

- Name references: chains through elements (nameref15), "removing nameref
  attribute" when an array is assigned to a reference, `declare -p` of an
  unset reference, mapfile and read into a reference to an element
  (nameref18), and readonly references (nameref17).
- In POSIX mode, assignments before a special builtin inside a function,
  such as `a=3 readonly a`, reach the caller (varenv12, varenv23).
- `declare -a` with no names shows DIRSTACK and BASH_ARGC as bash stores
  them, `()`, not as hail computes them.
- `${A[*]:-X}` (array22), and brace expansion over quotes inside
  `"${a["{2..6}"]}"`.

## W55. Print commands as bash does: Done

Done on 2026-11-29, in the parallel round of the chain (area C).
`syntax/ast_string_bash.go` ports print_cmd.c of bash. `declare -f`,
`type`, exported functions and `--pretty-print` print with it, and it
reprints a command substitution as parse_comsub does. The lines of
difference in the bash tests of the area fell from 314 to 67, and
arith-for, cond, cprint, heredoc and set-x now match bash.

- The messages of `[[ ]]` and of the arithmetic `for` follow bash.
- set -x quotes as bash does, and traces a command before its
  redirections.
- Here-documents with `<<-` and tabs, and the warnings of a here-document
  that does not end, follow bash.
- Line numbers in compound commands and in a command substitution of
  several lines follow bash.
- `for`, `select` and the arithmetic `for` take a brace group as the body.
- A script that is a folder or a binary file gives the message of bash and
  status 126.

Left: SHELLOPTS and BASHOPTS from the environment, the printing of `{fd}`
and of `=` in `[[ ]]`, the line numbers of `${ command; }` over several
lines, and the message of comsub-eof6. Job text and BASH_COMMAND still use
the printer of brush.

## W56. Builtins of bash 5.3: Done

Done on 2026-11-29, in the parallel round of the chain (area B). The lines
of difference in the bash tests of the area fell from 1,858 to 411.
complete, dbg-support, dirstack, histexpand, printf, read, set-e and test
now match bash.

- A script with `set -o history -H` expands each line as shell_getc of
  bash does, and the expansion ports histexpand.c of readline.
- The traps DEBUG and RETURN run around functions, `.`, `for`, `for ((`
  and `case` as bash runs them. extdebug turns on `set -T` and `set -E`.
- `test` and `[` port the parser of test.c.
- printf has `%n`, `%lc` and `%ls`, a `%q` that follows the locale, and
  errors with line buffering.
- read, caller, `.` with -p, exit, return, break, eval and enable follow
  bash 5.3.
- `hash` and `complete -p` list in the order of the tables of bash.

Left: the texts of `help`, which would copy the documentation of bash
under the GPL, and restricted mode (`set -r`), which hail refuses on
purpose. Interactive history over a pipe needs the line editor of rline.

## W57. Jobs, descriptors and traps of bash 5.3: Done

Done on 2026-11-29, in the parallel round of the chain (area E). The lines
of difference in the bash tests of the area fell from 390 to 68. coproc,
posixpipe and trap now match bash.

- A coprocess gets the descriptors 63 and 60, as in bash.
- `wait -n` finds a later job that ends first. fg, bg, disown and wait
  read their operands as bash does. A job spec runs as a command, and a
  job that stops becomes the current job.
- BASH_TRAPSIG is set while a trap runs. return and exit in a trap take
  `$?` from before the trap.
- set -e and ERR apply inside a stage of a pipeline that is not a simple
  command.
- `time` and `!` come in any order, and TIMEFORMAT works.
- command_not_found_handle runs in a subshell, and execfail follows bash.
- `$?` is 130 after Ctrl-C at the prompt, and COLUMNS and LINES follow a
  resize while a line is read.

## W58. A hang of TinyGo builds when a child starts during a collection: Done

Done on 2026-11-29, in area E. The spawner of TinyGo allocated while it
blocked every signal, and the collector waited for that thread forever.
The prompt after `{ sleep 0.3 & }` and the YAML cases "bg on a job already
in the background" and "CHLD trap runs for each background job" failed in
3% to 20% of the runs, and none fail now. `proc/TestStartWhileCollecting`
holds the fix. A stop also reaches `$?` with its signal under TinyGo, which
CI run 46241109449 showed.

## W59. Leftovers of jobs and descriptors after the parallel round

- `exec .` through an empty element of PATH says "Is a directory" in bash.
- `bash -i script` names the shell after its basename in the warnings of
  job control.
- `. binary-file` gives status 126 in bash.
- `%1 &` runs bg in bash.

## W60. The stack of a level of a function under TinyGo

Each level of a recursive shell function holds about 7.5 KB of the stack
of a TinyGo build: `runSimple` 1,576 bytes, `call` 888, `runPipeline` 712,
`withRedirects` 344, and more. With `-stack-size=8MB` (D28), a function
recurses about 1,050 levels in a stage of a pipeline, and TestGoroutineStack
asks for 1,000. On 2026-11-29 the merge of the parallel round passed that
limit, and `simpleWords` moved the expansion of the words out of
`runSimple` (2,120 bytes before). Shrink the frames on the path of a call,
or give FUNCNEST a default under TinyGo, so that a change does not break
the test again. `objdump -d` of the build shows the size of each frame in
the `sub` of its prologue.

## W61. Run ~/.bash_logout under the names bash and sh: Done

Done on 2026-11-30. The maintainer decided that hail started as `bash` or
`sh` runs `~/.bash_logout` as bash does, and D19 holds the rule.
`Config.LogoutFile` of `interp` names the file, and `main` sets it under the
two names. TestLogoutFile compares nine ways to end a shell with bash 5.3.

## W62. Give the texts of the help of bash in a build with a tag: Done

Done on 2026-11-30. The maintainer decided that the texts of the help of
GNU bash, which are under the GPL, are only in a build with the tag
`gnubash`, and D38 holds the rules. `internal/cmd/gnutexts` writes them
from a built bash 5.3 into two files that git ignores. `interp/help_gnu.go`
ports `help.def` of bash, and the help of ox replaces the usage of bash in
any other build. CI builds bash 5.3 and tests the tag in the job `gnubash`.

## W63. A hashed program that is not there, on Windows

After `hash -p /nosuch/x cat`, bash reports
`/nosuch/x: No such file or directory` and returns 127. On Windows, hail
reports `cat: No such file or directory` and returns 126, as run
46293588661 of CI showed on 2026-11-29. The case "hash order, hits and
checkhash" in `interp/builtins_compat_test.go` skips on Windows until this
is fixed. Find the path that the error takes in `startEnv` and
`winCommand` of `interp`, in the Windows VM (docs/VMS.md).

## W64. The restricted shell and the name rbash: Done

Done on 2026-11-30. The maintainer decided that hail gives the restricted
shell of bash, and D39 holds the rules. `interp/restricted.go` holds the
state and the checks, and each builtin calls them. `-r` and the name
`rbash` start restricted after the startup files. TestRestricted and
TestRestrictedAsBash compare hail with bash 5.3, and the test `rsh` of bash
matches.


## W65. kill -s CONT acts as bg: Done

Done on 2026-11-30. The test `jobs` of bash failed in about half of its
runs. After `kill -s CONT %2`, `jobs` listed the job as stopped until the
shell saw it go on. `kill_pid` of bash marks the job running in the
background at once, as `bg` does, and `signalJob` of `interp` now does the
same while job control is on. A case of TestJobBuiltins covers it.

## W66. Name references and declarations against the tests of bash: Done

Done on 2026-11-30. The tests `nameref`, `varenv`, `getopts`,
`quotearray` and `errors` of bash now match bash 5.3, and `array` differs
only in the two cases of W67. The changes:

- An error "not a valid identifier" for the value of a name reference
  names the command that runs, as `builtin_error` of bash does. A
  coprocess, mapfile and `read -a` drop the attribute of a name reference
  with no value, with a warning, and a coprocess reports a readonly array.
- `declare -n` checks the value before it makes the variable, refuses a
  readonly variable, and allows `-i`. `+n` and `+r` keep a readonly name
  reference. An array assignment through a reference drops the attribute
  of a reference that it reaches. `+=` checks the joined value.
- In a function, `declare` through a local name reference makes the target
  local, and `-g` follows the global reference. `select` assigns through a
  reference.
- `$r` with no braces, for `declare -n r='a[@]'`, expands as `"${a[@]}"`.
  `${@:0}` holds `$0` with no positional parameters. A quoted `"$*"` is
  null when IFS joins its elements to nothing.
- `BASH_ARGV` and `BASH_ARGC` hold the arguments of the shell after the
  first read outside a function. A list of the variables shows `DIRSTACK`
  empty until a read.
- `shopt localvar_unset`, `BASH_COMPAT` for `unset a[@]`, the width of
  `shopt -o name`, the trap EXIT of `exit` in a function, the environment
  past a local with no value, and the assignments before a special builtin
  in a function in the POSIX mode follow bash.

TestNamerefCompat in `interp` holds a case for each.

## W67. Leftovers of declarations and arrays: Done

- Brace expansion over quotes inside `"${a["{2..6}"]}"` (array.tests).
- The syntax error of `declare -a ''=(a b)` names the token `(` in bash,
  and `newline` in hail (array2.sub).
- A word is a declaration utility by the command name as it is written,
  and not after a word that expands to nothing (declare.yaml). A function
  that hides `declare` gets the name of a compound assignment.
- `export -a v=new` on a local of a function leaves an exported, empty
  global array after the function returns (export.yaml).
- An invalid identifier of `export` in a stage of a pipeline ends the
  stage with status 4 (export.yaml).
- `+=` and `declare -a` on a variable that the shell computes, such as
  `BASH_SUBSHELL+=2` and `declare -a RANDOM`, start from its value
  (declare.yaml, export.yaml).

## W68. Complete the text after = and : as bash does: Done

Done on 2026-11-30. Tab after `export KUBECONFIG=$HOME/Downloads/` or
`echo --file=Dow` rang the bell. bash completes the text after the last
character of `COMP_WORDBREAKS` in the word, as readline does with
`rl_completer_word_break_characters`, and hail completed the whole word.
`Shell.BreakWord` in `interp` now moves the start of the word, and the
line editor replaces from there. The text after the `=` of an assignment
in the place of a command completes as the name of a file. Cases of
TestCompleteDefaults cover it.

## W69. compgen -f takes the quotes off its word in an interactive shell: Done

Done on 2026-11-30. After `source /etc/bash.bashrc`, which loads
bash-completion, Tab after `ls ~/Down` rang the bell. bash-completion
quotes the word with `printf %q`, so `compgen -f` gets `\~/Down`. In an
interactive shell with line editing, bash takes the quotes and the
backslashes off the word of `compgen -f` before it reads the directory,
in `pcomp_filename_completion_function` and the directory hook of
bashline.c. A shell with no line editor completes the word as it is, and
`compgen -d` never takes them off. `filenameWord` in `interp` now does the
same. TestCompgenDequotes covers it.

## W70. Make pattern a module of its own, with MatchHistIgnore: Done

Done on 2026-11-30, as D40 says. `pattern/` has its own `go.mod` and
needs only the standard library, `glob` holds the expansion into the
names of files, and `pattern.MatchHistIgnore` matches HISTIGNORE for
`interp` and for `rline/config`. HISTIGNORE now keeps a colon inside a
bracket expression or quotes in its pattern, and inside a form of extglob
when extglob is on, as `split_ignorespec` of bash does, so `[[:space:]]*`
works. rline found that the first version kept the colon of a form of
extglob with extglob off, where bash splits it. The tag
`pattern/v0.1.0` waits for a maintainer, and then the `replace` in the
`go.mod` of hail goes. The maintainer tagged it on 2026-12-02, and the
`replace` went on 2026-12-05.

## W71. Fix the differences from bash left after W66, in five chains: Done

Done on 2026-11-30, in five chains whose branches were merged together:

- Parser errors and quoting: the bash tests array, braces, comsub-eof,
  comsub-posix, exp-tests, exportfunc and parser. A `$(` that does not
  close is parsed when it expands, `((` that is two subshells is found by
  reading ahead, and a declaration builtin is known by the command word as
  it is written. `$'…'` and `$"…"` in prompts and here-documents follow
  bash (W49).
- Builtins and the search of PATH: the bash tests alias, builtins,
  dirstack and mapfile, and the YAML cases of command, hash, path_search,
  cd, umask, times, set, echo, export and declare. hash follows
  phash_search and search_for_command of bash.
- Expansion and start-up: the bash tests func, dollars, new-exp,
  invocation and execscript. SHELLOPTS and BASHOPTS come from the
  environment, `\U` past U+10FFFF writes the old forms of UTF-8, file
  names that are not UTF-8 work, and `-D` and `--dump-po-strings` work.
- Traps, signals and pipelines: the bash test redir, which ran past its
  time limit, and the YAML cases of trap, functrace, pipeline,
  redirection and callstack. A shell that ends waits for its jobs to start
  their programs (DESIGN.md).
- The loadable builtin strmatch and Big5: the bash tests glob-bracket and
  glob-test (D41).

W67 is done by this work. W71 also fixed two items of W59, `exec .`
and `. binary-file`.

## W72. The differences from bash that need a decision or another repository

These remain after W71:

- A working directory that was moved or removed. `pwd`, and a command that
  runs in such a directory, need an open handle on the directory in the
  state of the shell, with support in `vfs` and in the spawners of Go and
  TinyGo. Three YAML cases.
- `bind -q`, `-P` and `-p` with no HOME. bash reads the inputrc file of the
  real user, and hail reads none on purpose. One YAML case.
- "Basic variables" lists every variable, and `HAIL_VERSION` is always in
  the list. Some computed variables differ in their attributes.
- "Basic -s usage" needs `$BASH` and `$0` to name the same file, which
  holds only when hail is installed as bash.
- Signals under Go: the runtime takes the handlers of the signals before
  hail starts, so hail cannot see that a signal was ignored at its start,
  and every signal shows as caught. A signal to the group of a shell with
  no terminal reaches its subshells only with job control. Three YAML
  cases.
- The bash test history pipes Ctrl-R and Ctrl-O into an interactive bash,
  which edits even on a pipe. rline cannot edit without a terminal. This
  needs a change in rline.
- The bash test comsub2: the line numbers of commands in `"${ …; }"`
  follow no regular rule of bash.
- A here-document whose body holds the `)` of a command substitution
  inside arithmetic, which bash ends at that `)`. One YAML case.
- Messages: some forms of "bad substitution", errors that bash prints
  twice in prompts, and line numbers after a command abandoned in a
  function.

## W73. Measure hail with the suites of Oils, of POSIX shells and of real programs: Done

Done on 2026-11-30, as D42 says, in three chains. The first runs after
W71, with hail built with Go:

| Suite | Cases that give the answers of bash |
| --- | --- |
| Oils spec tests 0.38.0 | 2,650 of 2,732 |
| yash 2.61, POSIX tests | 8,573 of 10,939 |
| smoosh | 174 of 186 |
| modernish 0.16.5 | 166 of 532 |

Of the tests that pass under bash, hail passes 467 of 480 of bats-core
1.14.0, and 33,184 of 33,193 of git 2.56.1. Before W71 it passed 466 and
33,134. bash-completion 2.18.0 does not run under hail. W74 lists what the
suites found.

## W74. The differences from bash that the external suites found: Done

Done on 2026-11-30 by W77, apart from what W78 lists. The first list of
this item named the harness of modernish, the double echo of the reader
with no line editor, the trap EXIT under set -e, the differences of the
Oils specs, and the tests that need a real process, which D44 now skips.

## W75. Give the texts and values of glibc on every Unix system: Done

Done on 2026-11-30, as D43 says. interp/sigtext_bsd.go and
sigtext_other.go are gone, so the text of a signal is that of glibc on
every system. errno_table.go now gives the texts of glibc on macOS and the
BSD systems too, and `command -p` searches `/bin:/usr/bin` everywhere. This
reverses W34.

## W76. Run a subshell as a process of its own, if a need comes

hail runs each subshell, command substitution, stage of a pipeline and job
of `&` in a goroutine (D6). On 2026-11-30 the maintainer chose to keep that,
and to skip the tests that need a real process (D44). If a need comes, this
item holds what a process would fix:

- The signal tests of yash, which send a signal to `$PPID` from a subshell,
  and the tests of job control. Most of the 2,366 cases of yash that
  differ.
- `$BASHPID`, `exec` that replaces the process, `$!` that names the
  program, a job of `&` that outlives its script, and the descriptors that
  `/proc/$$/fd` lists. Tests of bats-core, git and smoosh.

A process would cost the start of a copy of hail for each subshell, and
TinyGo cannot fork (D24).

## W77. Fix the differences that the external suites found, in five chains: Done

Done on 2026-11-30. The first measures after the merge, with hail built
with Go:

| Suite | Before | After | Skipped by D44 |
| --- | --- | --- | --- |
| Oils spec tests | 2,650 of 2,732 | 2,727 of 2,735 | 1 |
| modernish | 166 of 532 | 528 of 528 | 4 |
| bats-core | 467 of 480 | 476 of 479 | 1 |
| smoosh | 174 of 186 | 175 of 183 | 3 |
| bash-completion | 13 of 1,745 | 538 of 1,745 | 0 |
| YAML cases | 3,730 of 3,740 | 3,730 of 3,739 | 1 |
| git | 33,184 of 33,193 | 33,184 of 33,185 | 8 |
| yash | 8,573 of 10,939 | 7,531 of 9,068 | 1,873 |

The bash tests stay at 84 of 86. The changes:

- modernish: a `continue` in the condition of `while` skips the body, as
  in bash. Its harness died at `harden` because of that. SIGPIPE of a
  write goes to the shell that wrote, `=~` matches characters of UTF-8,
  and a descriptor that a redirection closed stays closed.
- The reader with no line editor writes no second echo, as bash writes
  none. `set -o emacs` and `vi` turn the line editor on and off at once.
  The errors of a trap name the trap, and a variable that the shell
  computes, such as RANDOM, gets its value when a script reads it.
- The parser and arrays, as the Oils specs found: a reserved word after an
  assignment is a command name, `${###}`, subscripts that nest, `=~` as one
  word, the order in which an array literal evaluates, slices, and
  `readonly -p name`.
- Builtins and traps: umask, `$LINENO` in traps, PIPESTATUS, `kill -l 0`,
  NUL bytes in `read`, printf, `cd`, `pushd`, `type -p`, `command -p`,
  compgen, `declare -F`, `wait -n`, `ulimit -n`, and the status of an exec
  error. Under set -e the trap EXIT sees the stack of functions, and the
  trap of SIGINT runs as soon as SIGINT ends a program.
- After an error of an expansion or an assignment, the text of eval or .
  goes on with its next command, and set -e ends the shell where bash ends
  it.
- The D44 lists in every harness.

## W78. What the external suites still find

- bash-completion: on 2026-12-03, hail moved to rline v0.16.0, v0.17.0
  and v0.18.0, which edit on a terminal with `TERM=dumb` as readline does.
  hail also follows bash in the quotes of a word to complete: the text of
  readline as $2, the dequoting of `compgen -f` and `compgen -d` in a
  function, the directory hook that does not expand a directory that
  exists, the quotes of a completed file name, and the name that a list
  shows. A subscript also skips quotes inside `${...}` inside quotes, as
  the completion of tmux has them, and `compgen -W` matches its word
  dequoted. rline v0.18.0 keeps a backslash at the end of the line until
  hail says whether the line goes on, so `echo a\`, Enter, `b` runs
  `echo ab` (rline's D146). With `TERM=dumb`, it also echoes the keys that
  arrive with a later key, such as a word and Tab in one write (rline's
  D147). 1,652 of the 1,745 tests that pass under bash now pass under
  hail, up from 538. Most of the 93 that were left had one cause: `set`
  showed the live BASH_CMDS, and bash shows it as the last read left it.
  On 2026-12-25, with that fixed, hail passes 1,765 of the 1,773 tests of
  release 2.19.0. The 8 that are left are in feh, help, kcov and pylint,
  and in the unit tests of `command_offset` and `quote_compgen`.
- When the matches have no common prefix, Tab in `c1 1` keeps the `1`, as
  readline does. rline v0.19.4 brought this on 2026-12-25.
- A word that starts with `#`, such as `ls #<Tab>`, completes as a
  comment: hail keeps the `#` and puts the name after it.
- Ctrl-C in `read -e` gives up the whole command line in bash, and runs
  the trap of SIGINT. hail ends only the read, with status 1, and runs the
  rest of the line.
- The order of a glob under LC_COLLATE needs the collation of glibc.
- A command in a working directory that was removed (git t2501, W72).
- bats: "referencing unset parameter in teardown" names the command one
  step early.
- The Oils specs: 4 cases, among them the warning of an invalid LC_CTYPE.
- Smaller: `bad substitution` names only the parameter, `LINENO` and
  `BASH_SUBSHELL` are missing from `declare -p`, `(jobs)` lists the jobs of
  the parent, and a foreground job that Ctrl-C ends runs the trap of
  SIGINT outside a loop.


## W79. The signal tests of yash

On 2026-12-02, 1,521 cases of yash differed from bash under a build of hail
with Go. 1,503 of them are in the signal tests, `sig*-p.tst`. A second run
under a build with TinyGo sorted them into three groups:

| Group | Cases | Cause |
| --- | --- | --- |
| Differ only under Go | 970 | The runtime of Go hides which signals hail started with ignored |
| Differ under both builds | 533 | The logic of traps in hail |
| Differ only under TinyGo | 112 | A child that should die from a signal survives |

The runtime of Go puts its own handler on every signal before hail starts.
It keeps a record of an ignored signal only for SIGHUP and SIGINT
(interp/sigentry_gc.go). So a build with Go that starts with SIGTERM,
SIGUSR1, SIGPIPE or SIGQUIT ignored cannot know it. This happens when bash
runs `trap '' TERM` and then starts hail, and when hail starts hail. About
910 of the 970 cases have this cause. Pure Go has no way around it. The
linker refuses a `go:linkname` into the runtime since Go 1.23, and an entry
point of its own needs flags that `go install` does not pass. The rest of
the 970 come from `signal.Reset` after `signal.Ignore`. That pair leaves a
signal other than SIGHUP and SIGINT ignored, so `trap '' TERM; trap - TERM`
does not give SIGTERM its default action back.

Most of the 533 cases are interactive shells and their children. A child
does not get the default action after `trap -` or a trap command changes a
signal that the shell started with ignored. A `trap -` in a subshell does
not reach the programs that the subshell starts. hail also always handles
SIGPIPE, so `trap - PIPE` does not let SIGPIPE end the shell.

The 112 cases name a child that should die from SIGTERM, SIGUSR1, SIGUSR2,
SIGHUP or SIGINT, and that survives under TinyGo only.

Two chains worked on the second and the third groups on 2026-12-02:

- A program now starts with the signal actions that bash gives it. This
  holds for a program that a subshell starts after a trap of its own.
- `trap -` after `trap ''` gives back the default action under Go too.
  hail calls `signal.Notify` and then `signal.Stop` in place of
  `signal.Reset`.
- Under TinyGo, a SIGPIPE that another process sends ends the shell. A
  write of hail to a closed pipe, or to the pipe of a keeper, does not.
- After a program ends, a shell that is not interactive waits for a signal
  that has no trap, under both builds.

After these changes, 7,686 of 9,067 cases give the answers of bash under
Go, and 9,003 under TinyGo. These cases are left:

- About 190 cases under Go, where hail started with a signal ignored. This
  is the cause in the runtime of Go above.
- About 190 cases under Go, where another process sends SIGPIPE. A build
  with Go leaves SIGPIPE to the runtime, which ignores a SIGPIPE that does
  not come from a write of hail. If hail catches it, about 50 cases more
  pass, but about 35 fail where hail started with SIGPIPE ignored. The
  maintainer decided on 2026-12-06 that a build with Go does not catch it.
  A shell that ends from a SIGPIPE that it should ignore is a worse fault
  than a shell that ignores a SIGPIPE that should end it. A shell often
  starts with SIGPIPE ignored: systemd starts each service so by default,
  and a program of Python passes it to `os.system`. Another process rarely
  sends SIGPIPE. The build with TinyGo, which is the build for embedded
  use, already does what bash does. These cases stay as a limit of a
  build with Go.
- 16 cases under Go of SIGURG. The runtime of Go uses SIGURG to stop a
  goroutine, so a trap of SIGURG does not run reliably.
- About 8 cases under TinyGo, where a child must die from a signal. They
  fail in some runs only.
- 1 case of SIGTSTP.

## W80. The inventory of the applets: Done

Make the list of candidates of D47 from the pinned releases: the commands
that GNU coreutils builds, and the applets in the source of BusyBox, such as
the lines `//applet:` of the release. The table of BusyBox in
[APPLETS.md](APPLETS.md) comes from a page older than BusyBox 1.38.0, so
new applets such as `sha384sum`, `vmstat` and `lsblk` need a tier. Write
`applets/manifest.yaml` with the tier, the reason, the reference program
and its release, and the test suite to fetch for each name. Where two
programs of a command are common, the reference is the one that Arch Linux
installs (D51). A name of either list with no row fails a test.

Done on 2026-12-06, in `applets/manifest.yaml`, `applets/manifest_test.go`
and `contrib/fetch-applet-sources.sh`. The pins are GNU coreutils 9.12,
BusyBox 1.38.0 and toybox 0.8.15, and "The pinned releases" in
[APPLETS.md](APPLETS.md) lists them. coreutils gives 109 names and BusyBox
440. They share 93, so the manifest has 456 rows. The test reads the names
from the sources as text, and runs no script of them. The tags and the
sizes of D50 wait for the generator (W81) and for W88.

## W81. The package applet and its generator: Done

Write the package `applet` of D49: `Command`, `Invocation`, `Result`, the
files, the parts of `Host`, the runner and the registry. Write the shared
messages of GNU, such as `Try 'cp --help' for more information.`. Write the
shared entry point, such as `applet.Main`, that runs one applet as a whole
process, for a link to hail and for a standalone binary (D54). Add to the
manifest the flags of the reference that each applet does not take (D47).
Write `internal/cmd/appletgen`, which writes `applets/all` and the list of
known names from the manifest (D50), and add it to rule 13 of AGENTS.md.
Write the analyzer of D49 and D56 in `go/analysis`: the calls that D49
forbids, `unsafe`, `go:linkname`, mutable state of a package, `init` with
side effects, a `go` statement outside `applet.Go`, and imports that are not
on the allowed list. Run it on `applet` and `applets` in CI. Move the parts
of `interp` that applets reuse, such as `printf`, `test` and `strftime`,
into packages that both can import.

On 2026-12-07 the package `applet`, its entry point `applet.Main`,
`internal/cmd/appletgen` and the list of known names are in place, and
every applet of the manifest that is not of the tier Out or Later uses
them. The parts of `interp` that the applets share moved to
`internal/cformat`, `internal/errtext`, `internal/sigdie` and
`applets/internal/date`.

The maintainer approved the analyzer of D49 and D56 on 2026-12-07. Later
that day `internal/cmd/appletvet` was in place. It needs
`golang.org/x/tools` v0.53.0, which is now in the `go.mod` of hail. No
package of hail imports `golang.org/x/tools`, so the builds of hail by Go,
by TinyGo and for WebAssembly do not change. The tool checks every package
under `applet` and `applets` except two harnesses of tests. A CI step runs
it on Linux with the tag `applets`. Each rule names the decision that it
comes from. The rules refuse the calls of D49, the file functions of
AGENTS.md rule 12, and a start of a process that rule 14 and D57 do not
allow. They refuse a call that goes around the clock or another part of
`Host`, and `unsafe` and `go:linkname`. They refuse a write to a variable
of a package after init, an `init` with side effects, a `go` statement,
and an import that is not on the allowed list. D49 also asks the analyzer
to find the calls in what an applet imports. The tool does this through
the allowed list: an import is another package that the tool checks, or a
package on the list, which a person read.

The first run found six applets that broke a rule. diff and taskset now
use `inv.Now` and `inv.PID`, and top and watch start their goroutines
through `applet.Go`. The goroutines of sort recover a panic and wait, and
the timer of timeout runs beside its child. Both have exceptions with
reasons in `internal/cmd/appletvet/exceptions.go`, as do the files of the
system in `applet`. Two problems remain. The goroutines of top and watch
that read the standard input can outlive the applet, which D49 does not
allow. The `Clock` of `Host` has no timer, which timeout needs.

## W82. Dispatch by the identity of the file: Done

Do D48 in `runExternal` and `lookPathIn` of `interp/command.go`: record the
identity of the binary at start-up, compare each file that the search finds
with it through `vfs`, and run the applet in place of `start`. Revalidate a
hashed path with one `stat`. Run the applet only when the kernel runs the
file with no change of rights or rules, and hold the binary of hail open
from start-up (D56). Keep `hail`, `sh`, `bash` and `rbash` out of the known
names. Make the wrappers find a file on `PATH`, never a function, an alias
or a builtin. In `main.go`, before the starter, run an applet by the name of
the binary as a whole process, without the start-up of the shell, and end by
the signal that ended the applet. Fail a known name that the build lacks
with status 127. Check the name before the starter: a binary under the name
of an applet never reads `--hail-starter` or another option of hail. Start
the starter and the keeper with `argv[0]` set to `hail`, through
`/proc/self/exe` on Linux, and make them check that their parent is the same
binary with the same user and group IDs (D48). Move the request of the
starter from its arguments to a pipe that hail opens for it, and read the
parent ID again after the check (D56). Test, in a container as root with a
sudoers rule such as `user ALL=(root) /usr/bin/ls *`, that `sudo ls
--hail-starter -- /bin/sh` through a link runs `ls` with those operands and
starts no shell, and that `sudo cp` through a link gives what GNU `cp` gives
under `sudo`. Add the form `hail --applet=cp`, and the options
`applet_fallback` and `applet_process` of `shopt`, only in a build that
holds an applet. `applet_fallback` is off by default. `applet_process` is
on by default in an interactive shell and off in a script, and a shell of
root or a confined shell runs every applet as a copy of hail, whatever the
option says (D48). Test each default, and a script run as root. Test `type`, `command -v`,
`hash`, `exec`, `command -p` and a GNU `cp` installed over a link, against
bash.

On 2026-12-07 the main function runs an applet before the starter (D48).
A link with the name of a known applet runs that applet as a whole
process, with every argument, and hail reads none of its own options. The
first argument `--applet=NAME` runs the applet `NAME` with the arguments
after it. A known name that the build lacks, and a name after `--applet=`
that is not an applet, print `hail: NAME: command not found` and fail with
status 127, as the maintainer decided on 2026-12-07. A build
with `-tags applets` holds every applet, and a build of hail registers `[`
under the tag of its package. The rest of this entry is still to do: the
dispatch in `runExternal`, the check of the parent of a starter, the pipe
of the starter, and the options of `shopt`.

On 2026-12-09 the rest of this entry is in place, except the tests with
`sudo` as root. The main function gives the shell the applets of the build
and opens `/proc/self/exe`, or the path of the executable on the other
systems. `interp/appletfile.go` runs a file in the shell when it is that
binary under the name of an applet, it has no set-ID bit, the user can run
it, and the checks of the system pass. On Linux, those checks are no mount
with `noexec`, no file capabilities and no confining security module. The
same stat checks a hashed path again. A wrapper finds its program with the
search of `execvp`. It runs the applet in the shell only when it gives the
program no attribute of a process. The starter and the keeper start as
`hail --hail-starter` through `/proc/self/exe`, check their parent, and
read the request from a pipe on descriptor 3. The options of `shopt` exist
in a build with an applet, with the defaults of D48. Tests in
`dispatch_linux_test.go`, `interp/appletfile_linux_test.go` and
`proc/request_test.go` compare `type`, `command -v`, `hash`, `exec`,
`command -p` and a GNU program over a link with bash. They also run a link
named `ls` as `ls --hail-starter -- /bin/sh`, a starter under `sh`, a shell
of root in a user namespace, and a binary on a bind mount with `noexec`.
These parts are still to do:

- The tests in a container as root with `sudo` and a sudoers rule.
- The checks of the system on macOS and the BSD systems. `vfs` gives no
  flags of a mount there, so every file runs as a program, as D56 asks.
- Landlock and seccomp. hail cannot see either, and treats a process under
  them as not confined.
- `timeout` runs its program as a process, also when the program is an
  applet, until W83 makes a read of an applet end with its context.

## W83. Applets as jobs: signals, stops, statuses and panics: Done

Give an applet a context that a signal to its job cancels, with the signal
as the cause. Make the descriptors that only the applet holds unblock a read
when the context ends. Turn `EPIPE` into the end by SIGPIPE, as D49 says,
and follow the action of SIGPIPE in the shell. Add the gate that stops an
applet at a read, a write or a sleep on SIGTSTP and SIGSTOP, and releases it
on SIGCONT, `fg` and `bg`. Give a job of an applet a keeper where D29 gives
one. Catch a panic with status 134, print one line, and print the stack only
in a build with the tag `appletdebug` (D56). Add `applet.Go`. Test `yes |
head -1`, Ctrl-C on `cat`, Ctrl-Z on `sleep` and `kill %1`, against bash
with GNU coreutils.

Built on 2026-12-10, with W128:

- `interp/appletctl.go` runs each applet of the shell on a goroutine of
  its own, with a context that `context.WithCancelCause` makes. The shell
  waits on the queue of signals of its process, and on the queue of the
  shell at the top when the applet runs in the group of hail in the
  foreground. SIGINT and SIGQUIT end the context unless the shell ignores
  them. A signal that ends a subshell ends the context of an applet in it.
  The cause is an `applet.SignalCause`, and the status is 128 and the
  number of the signal.
- In a shell with job control, an applet of the foreground runs as a job
  with a keeper, as `( list )` does, when the field `job` of
  `applets/manifest.yaml` asks for it. The maintainer chose on 2026-12-10
  that only such applets start a keeper: `job: always` for `less`, `more`,
  `top`, `watch`, `sleep` and `yes`, and `job: stdin` for an applet that
  reads its standard input when that input is a terminal, such as `cat` and
  `head`.
  `appletgen` writes the field into `applet.Known` as `Info.Job`. Ctrl-C
  and Ctrl-Z reach such a job through the group of the keeper, and `fg` and
  `bg` let it go on. Any other applet runs in the process of the shell, and
  starts no copy of hail. `TestShortAppletNoKeeper` makes sure of both.
- A read of a descriptor that is not a regular file waits in poll, with a
  pipe that the end of the context and a stop of the job make readable.
  So a stopped `cat` does not read the line that the shell reads.
- The gate of a job holds an applet at its next read, write and sleep, and
  at the next wait of its session of the terminal. The shell waits up to
  250 ms for the applet to reach the gate before it reads the next line.
- A write that fails with EPIPE ends the context with SIGPIPE, unless the
  shell ignores SIGPIPE.
- A panic in `Run` or in a task of `applet.Go` prints one line, and the
  status is 134. A build with the tag `appletdebug` also prints the stack.
  `applet.Main` does the same for an applet that runs as a whole process.
- `TestAppletJobSignals` drives an interactive hail and bash 5.3 with GNU
  coreutils on a pseudo-terminal: Ctrl-C on `cat`, Ctrl-Z on `sleep` with
  `fg`, `kill %1`, and `cat /dev/zero | head -c 1 | wc -c` with
  `PIPESTATUS`. `TestAppletScriptSignals` does the same in a script, and
  checks the panics.

A known difference from bash, which the maintainer accepted on
2026-12-10: an applet in the group of hail also takes SIGINT and SIGQUIT
from the queue of the shell at the top. So `kill -INT $$` in a script also
ends an applet that runs in the process of the shell. bash gives that
signal to the shell alone, and its child goes on.

Left out:

- An applet with no field `job`, such as `seq`, does not stop on Ctrl-Z
  in an interactive shell, as it runs in the process of the shell. Ctrl-C
  still ends it. A maintainer can give such an applet the field `job`. The
  maintainer gave `yes` the value `always` on 2026-12-10.
- The test binary of the root package has a `yes` that ends by SIGTERM for
  other tests, so the tests write to the closed pipe with `cat /dev/zero`
  and not with `yes`.
- `timeout` still runs an applet as a process (W82).
- An applet that is blocked in a write to a full pipe does not stop until
  the write ends.
- bash prints the notice `Terminated` when `wait` takes a job that `kill`
  ended. hail prints no such notice, for a program as for an applet. This
  is older than the applets.

On 2026-12-10 `go test -race` found two races, which CI does not run:

- The runner of an applet copied an input that is not a file of the
  system into the pipe of a program, in a task that nothing stopped. The
  bytes that the program did not read stayed in the pipe and were lost,
  and the copy for the next program read the same input at the same time.
  The input now becomes a shared input of the invocation. The runner stops
  the copy when the program ends, takes back what is still in the pipe,
  and gives it to the next program or to the applet, as programs that
  inherit one descriptor read it. A program that goes on alone keeps the
  copy until the input ends. Under TinyGo a write to a pipe can take part
  of its bytes and return no error, so the copy writes until every byte is
  in the pipe.
- `stopForeground` set the channel of the job table of a job without the
  lock of the job, while the task that watches the program read it. Both
  now hold the lock.

The test of a short applet at the prompt now runs `tac </dev/null` before
`tac` on the terminal, so that the keeper of the job of `tac` is not
still in the session when the other counts, as in a build with `-race`.

## W84. The parts of vfs that applets need: Done

Add the small interfaces of D49 to `vfs`, on the backend on `os`, the
backend in memory and the backend of the browser: change of mode, owner and
times, hard links, `mknod`, truncation, sync, extended attributes, the
statistics of a file system, `O_NOFOLLOW` and `O_DIRECTORY`, and operations
relative to an open directory. Find out whether TinyGo builds `os.Root`, and
use it on `os` where it does. Give the files of an applet `Stat`, `Seek`,
`Truncate`, `Sync` and the test for a terminal.

On 2026-12-29 every interface of the list is in `vfs`, and the applets use them. `OpenDir` gives the
operations relative to an open folder. TinyGo 0.45 has no `os.Root`, so only the backend on Windows
uses it, and the others call the functions of the system that end in "at".

## W85. The changes to ox for GNU programs

A maintainer starts a session in the ox repository for each change (rule 7
of AGENTS.md). The list is in "Flags and help" of APPLETS.md: flags with a
short name only, the old numeric options, errors that carry their kind, the
texts of getopt, permutation with `POSIXLY_CORRECT`, and `--help` and
`--version` that a command turns off or takes only alone, and fuzz
targets for the parser of ox (D55). Draft the ox
command of each applet of tier 1 with `ox/_tools/oximport`, and keep only
the names and kinds of the flags. Write the help of each applet in the
words of hail, and the tool that writes the texts of the reference programs
for the tag `gnuapplets` into files that git ignores (D53).

On 2026-12-29 ox has these changes, such as `Getopt`, `ShortOnly` and `Abbrev`, and its parser has fuzz
targets. Still to do: the tool that writes the texts of the reference programs for the tag `gnuapplets`.

## W86. The main function as a package, and a build with Python and Perl: Done

Move the main function of hail into a package that another module can
import, and keep `main.go` as the call to it. Make the module
`github.com/xo/hail/full` of D50, which builds hail with every applet and
Python and Perl. Make sure that `go mod tidy` in the root module adds no module
of those two.

The first part was done on 2026-12-11. Package main is now the package
`app`, and `main.go` at the root calls `app.Main`. `app.WithApplets` adds
commands, such as `usql` (D52), and `app.WithFiles` gives the files of
the browser build. The tests of the package main moved with it, under
`app/`, with `app/testdata/pty` and `app/testdata/wasm`.

The second part was done on 2026-12-19, in W160. The module
`github.com/xo/hail/full` is in the folder `full/`. Its `go.mod` requires
hail with a `replace` to `..`, and its package main calls `app.Main` with
`app.WithApplets` for Python and Perl. `go build -tags applets,guests` in
`full/` gives every applet, Python and Perl. On 2026-12-25 the module and its
tags went away, and every build holds every applet (D76, W225).

## W87. The cases of the applets and their harness

Define the YAML cases of D51 under `testdata/applets`. Extend
`internal/cmd/golden`, or write a tool beside it, to record the answers of
the reference on Linux, with the tree of files after the run. Run each case
on the file system in memory in `go test` and through a link to hail on a
real directory. Write `contrib/fetch-coreutils-tests.sh`,
`contrib/fetch-busybox-tests.sh` and `contrib/fetch-toybox-tests.sh`, and a
script for the suite of each other reference that the manifest names, which
fetch the suites outside the repository, and run them with links to hail
first on `PATH`, as D42 holds. Run the YAML cases, the tests of GNU bash and
the suites of D42 again with a build that holds every applet, with links to
it first on `PATH` (D51). Add a fuzz test that compares an applet with
the reference on Linux.

On 2026-12-07 every applet has its cases under `testdata/applets`, with
the answers of its reference that `internal/cmd/appletgolden` recorded.
`go test` runs each case on the file system in memory. A case can name a
terminal, a locale and a time zone (W122), and the modes of its files keep
the setuid, setgid and sticky bits.

Later on 2026-12-07 the cases also ran on a real folder.
`appletgolden -build hail` builds hail with `-tags applets` and makes a
link to it for each applet, and `appletgolden -check` runs each case
through the link of its name, with the links first on `PATH`. The links
give the same answers as the standalone binaries of W107: on 2026-12-09,
8,354 cases passed, 62 were skipped and none failed. W107 lists the 17
cases that have `skipreal`, and why. CI runs the cases through the links
of the Go build and of the TinyGo build.

`contrib/applet-suites.sh` runs the suites of GNU coreutils 9.12, BusyBox
1.38.0 and toybox 0.8.15 with the links first on `PATH`, and again with
the programs of the host, and compares the two (D42, D51). The results
of 2026-12-09 are below. A test is lost when it passes with the
programs of the host and fails under hail. The files by applet are in
`WORK/results`.

- coreutils: under hail, 358 tests passed, 188 failed, 2 gave an error
  and 103 were skipped. With the programs that coreutils built, 578
  passed, none failed and 73 were skipped. 220 tests are lost. The most
  are in `cp` (25 of 59 lost), `tail` (24 of 37), `ls` (13 of 52), `rm`
  (12 of 45), `mv` (11 of 43), `dd` (11 of 21), `du` (9 of 29), `sort`
  (7 of 27), `split` (6 of 15), `chmod` (5 of 15) and `df` (5 of 12).
  Every test of `cut`, `expand`, `factor`, `tr` and `unexpand` that
  passes on the host fails under hail. Many of these tests compare the
  messages of GNU word for word. Two faults that they show: `true
  --version > /dev/full` exits with 0, where GNU exits with 1, and the
  message of `yes` on an error of writing differs from GNU's.
- BusyBox: under hail, 551 tests passed, 96 failed and 11 were skipped.
  With the programs of the host, 565 passed and 84 failed, because many
  tests check options that only BusyBox has. 17 tests are lost: `cut`
  (5: `-F` and a newline as the delimiter), `tar` (5: lists of files to
  leave out, an archive of zeroed blocks, `--overwrite` and a folder
  that cannot be written), `cmp` (2), `xxd -p -r` with bad characters
  (2), `diff` of the standard input twice (1), `pidof` (1) and `xargs -I`
  with empty lines (1). In one run, `diff -urN` hung on a folder that
  holds a fifo, until the time limit of 600 seconds stopped it.
- toybox: under hail, 1,554 tests passed, 110 failed and 3 were skipped.
  With the programs of the host, 1,611 passed and 57 failed. 57 tests
  are lost. Most are in `tar` (32 of 73 lost: an empty `-T`, times,
  modes, links, long names and `xz`). The others are `diff` (3: line
  formats and a symbolic link with `--no-dereference`), `chmod`, `find`,
  `gzip`, `tail -f` and `xargs` (2 each), and `cut`, `dd`, `grep`,
  `gunzip`, `head`, `killall`, `lsattr`, `mkdir`, `pidof`, `readlink`,
  `taskset` and `touch` (1 each). The test of `diff` ran until the limit
  of 600 seconds, under hail and on the host.

`appletgolden -fuzz` compares an applet with its reference on random
runs (D55, W109). It takes the flags from the help of the applet, gives
them values from a list for each applet, and adds words that are not
flags. It makes the input and the files at random, gives each run 10
seconds and 1 MB of output, and writes each run that differs as a case.
It knows `cat`, `cut`, `head`, `sort`, `tr`, `uniq` and `wc`. On
2026-12-09, 3,000 runs of each, with the seed 7, found these faults:

- All seven: GNU reads `--=` as an abbreviation of every long option,
  and says that it is ambiguous. The applets say "unrecognized option".
  The fault is in the reading of the options, in `applet.Parse` or in ox.
- `cut`: `-F` turns on `-w`, so `-d` with `-F` gives "-d and -w are
  mutually exclusive", where GNU takes the two. `-O --` takes `--` as the
  end of the options, where GNU takes it as the value of `-O`. `-b '1 2'`
  gives other bytes than GNU, and with `-w`, a `-d` of more than one byte
  gives another message.
- `head`: a number after an operand, as in `head --lines f2 -1`, gives
  "invalid trailing option -- 1", where GNU first says that `f2` is not a
  number. `-n -` quotes `-` where GNU quotes the empty string. GNU takes
  `---` and the applet does not.
- `sort`: `-C` with an extra operand names `-c` in the message, and so
  does "options '-co' are incompatible". GNU opens every input and the
  output before it sorts, so it names a missing file before a folder, and
  makes the file of `-o` even when the input fails. A separate value of
  `-y` that is not all digits is an option again in GNU. `--batch-size
  18446744073709551616` is too large in GNU and taken by the applet.
- `tr`: GNU tr stops at the first operand, so `tr a -d` translates to
  `-d`. The applet reads `-d` as an option. With the flags and the
  operands mixed, 1,237 of 3,000 runs differ, most of them for this
  fault. `-fuzz` now puts the flags of `tr` first, and then 200 of 3,000
  runs differ: an extra operand adds the line "Only one string may be
  given when deleting without squeezing repeats", `[a*3]` in the first
  string fails where GNU takes it, `-c '[:alpha:]' 0-9` passes where GNU
  refuses it, and `-t -s '\t' ''` squeezes where GNU does not.
- `uniq`: `-f`, `-s` and `-w` refuse `-0`, which GNU reads as 0. A bare
  `--all-repeated` before `--all-repeated=append` gives "ambiguous
  argument ''", where GNU names `append`. A count of characters to skip
  past the largest number gives other lines than GNU.
- `wc`: an empty name gives "'': No such file or directory", where GNU
  says "invalid zero-length file name".

Still to do: fix the faults above, give `-fuzz` more applets, and run the
tests of GNU bash and the suites of D42 with the links first on `PATH`.

## W88. Measure the size, the start and the memory of applets

Extend `internal/cmd/bench` to record, for Go and for TinyGo: the size of
the stripped binary with no applet, with each applet alone, with `-tags
applets`, with each large program (D52), and with all; the time to run an applet through
a link that another program runs; the time to run an applet in the shell;
and the memory of a pipeline of ten applets. On 2026-12-06 a copy of hail
took 1.9 ms to start and a C program 0.3 ms. The maintainer decided on
2026-12-06 that no build has a limit of size for now, so CI records the
measures and fails on none. The maintainer also decided on 2026-12-06 that
TinyGo builds the release for embedded use. The measures of TinyGo are the
measures of that release, and the measures of Go show what the other
builds cost.

On 2026-12-09 `contrib/applet-sizes.sh` measured the builds on Linux on
amd64. It gives the size of each file, and the size after `strip`. CI
runs it on the standalone binaries and on hail with every applet, under
Go and under TinyGo, and fails on none. The sizes in MB:

| Build | Size | Without symbols |
| --- | ---: | ---: |
| hail, Go | 17.39 | 12.44 |
| hail with `-tags applets`, Go | 28.69 | 20.66 |
| hail, TinyGo | 27.08 | 7.65 |
| hail with `-tags applets,noasm`, TinyGo | 51.82 | 10.79 |
| The smallest standalone binary, `lsattr`, Go | 6.66 | 4.57 |
| The median standalone binary, Go | 7.68 | 5.26 |
| The largest standalone binary, `file`, Go | 9.29 | 6.46 |
| The 177 standalone binaries together, Go | 1,364 | 935.8 |
| The smallest standalone binary, `lsattr`, TinyGo | 5.30 | 0.72 |
| The median standalone binary, TinyGo | 9.03 | 1.77 |
| The largest standalone binary, `file`, TinyGo | 14.90 | 2.37 |
| The 177 standalone binaries together, TinyGo | 1,575 | 304.2 |

Without symbols, some binaries of TinyGo are: `true` 1.71, `cat` 1.75,
`sort` 1.85, `grep` 1.86 and `ls` 1.90. The applets add 8.22 MB to hail
under Go and 3.14 MB under TinyGo. A TinyGo binary is larger than a Go
binary before `strip`, because it holds more debug data.

Still to do: the time to run an applet, and the memory of a pipeline of
ten applets.

## W89. An image for embedded use in incus

Write a script under `contrib/` that builds an incus container image with
hail built by TinyGo with `-stack-size=8MB`, a link for each applet, and the real `sed` and `awk`, and no BusyBox.
Run in it `make`, `git`, a GNU `xargs` and the external suites of D42 over
the links. Record the size of the image beside one of the same tools on
BusyBox and on GNU coreutils with bash.

## W90. The applets of tier 1: Done

Write the applets of tier 1 in APPLETS.md, and the applets of the builtins
of bash, with their cases, under Go and TinyGo. Each passes its golden cases
on Linux and on each VM, and its part of the suite of GNU coreutils.

## W91. The text applets of tier 2: Done

`seq`, `od`, `split`, `join`, `comm`, `tsort`, `factor`, `numfmt`,
`cksum`, `strings`, `hexdump`, `xxd`, `uuencode`, `uudecode`, `dos2unix`,
`unix2dos`, `getopt`, `gunzip`, `zcat`, `bunzip2` and `bzcat`, with their
cases. `join` and `comm` follow the C locale.

## W92. The file and system applets of tier 2: Done

`truncate`, `mknod`, `shred`, `touch` without `-d`, `chmod`, `chown`,
`chgrp`, `rm`, `ln`, `readlink`, `realpath`, `id`, `groups`, `stat`, `du`,
`mktemp`, `shuf`, `logname`, `hostid`, `tree`, `which`, `run-parts`,
`mountpoint`, `flock`, `logger`, `mesg`, `cal`, and the applets of `/proc`
in the table of BusyBox: `pgrep`, `pkill`, `pidof`, `killall`, `free`,
`fuser`, `sysctl`, `dmesg`, `lsmod`, `chattr`, `lsattr`, `ipcs`, `ipcrm`,
`renice`, `clear`, `reset` and `time`. `rm -r` walks with operations
relative to an open directory (W84).

## W93. An engine for POSIX regular expressions with back references: Done

`grep`, `expr`, `csplit`, `nl -b p`, `tac -r` and `find -regex` need BRE and
ERE of POSIX with back references, matched leftmost longest, with the
messages of glibc. The package `regexp` of Go has no back references. Port
an engine under the MIT or a BSD license, such as the regex of musl, which
comes from TRE, into a module of its own, as D40 made `pattern`. Then let
`=~` of `interp/regex.go` use it, and remove the error for back references.
Then write `expr`, `csplit`, and the parts of `nl` and `tac` that wait for
it.

The engine is the package `regex`. On 2026-12-06 the maintainer decided that
it is a package of the main module, with no module and no tag of its own,
so that `go install` of hail needs no `replace` line. `=~`, `grep`, `expr`
and `find -regex` use it.

## W94. ls, dir, vdir and dircolors: Done

Columns for the width of the terminal, the quoting styles, `--color` and
`LS_COLORS`, the formats of time, `-l` with users and groups, and sorting in
the C locale. Find out the license of the database of `dircolors` before
hail copies it.

The database is under the GNU all-permissive license: copying, with or
without changes, is allowed if the notice stays. `applets/internal/colordb`
holds it with its notice.

## W95. cp, mv and install: Done

Sparse files, reflinks, hard links, `-a` and `--preserve`, `--backup`, the
same file twice, `-r` with links, and `mv` across file systems. `install -s`
runs `strip` through `proc`. A preserve that a file system cannot do fails
as GNU fails, and never reports success.

## W96. sort: Done

Keys, `-n`, `-g`, `-h`, `-V`, `-M`, `-R`, stability, `-S` with temporary
files, `--merge` and `--check`, in the C locale. A locale other than C and
UTF-8 prints a message, and never sorts by bytes without one.

## W97. date, and touch -d: Done

The grammar of `-d` of GNU, the extensions to `strftime` such as `%-d`,
`%:z` and `%N`, `TZ`, and `--rfc-3339`. Share the parser with `touch -d`.

## W98. grep, egrep and fgrep: Done

On the engine of W93: `-r`, context, binary files, `-o`, `-c`, `-l`, the
colors of `GREP_COLORS`, and the exit statuses.

## W99. find and xargs: Done

The walk and the expression of `find`, `-exec`, `-execdir` and `-ok`
through the dispatch of D48, and `-printf`. `xargs` with `-0`, `-n`, `-L`,
`-I`, `-P` and the limits of the command line.

## W100. The archivers: Done

`gzip`, which compresses to bytes that differ from GNU gzip, and `tar` with
the formats of GNU, `--transform`, sparse files and safe extraction.

## W101. The processes: Done

`ps` with its three syntaxes of options, `top`, `vmstat` and `watch`, from
procps-ng.

## W102. ip: Done

Netlink in pure Go, and the output and `-json` of iproute2, for `ip addr`,
`ip link`, `ip route`, `ip rule` and `ip neigh`, then the others.

## W103. The wrappers and the other applets of tier 3: Done

`env` and `timeout`, which run their program through the dispatch of D48.
`nice`, `nohup`, `chroot`, `setsid`, `chrt`, `taskset`, `ionice`,
`setarch`, `linux32` and `linux64`, which start their program as a real
process: add each attribute to `proc.Attr`, and set it in the starter and
in the spawner of TinyGo. Then the other applets of tier 3: `tail -f`
and `tail -F`, `dd`, `stty`, `df`, `fmt`, `pr` and `ptx`.

## W104. usql and other large programs

Link `usql` as an applet that runs as a copy of hail (D52), and make it take its
invocation (D49) in its own repository. Then the other programs that a
maintainer chooses, such as `iv`, `kubectl` and `podman-remote`, each as a
copy of hail (D52). `iv` comes from `github.com/kenshaw/iv`, built with the
tag `noblitz` so that it has no cgo, and it parses with ox already. Draft
each other front end with oximport. Audit the `init` functions of a program
before it goes into hail (D56). Record the size that each adds (W88).

## W105. A VM for OpenBSD: Done

Add `hail-openbsd` to the incus project `hail`, to `contrib/vm/hail-vm.sh`
and to [VMS.md](VMS.md), as the VM for NetBSD is. Run the tests of hail and
the golden cases of the applets there.

On 2026-12-25 the VM `hail-openbsd` exists, and VMS.md says how it was made.
No run of hail is in this item yet. W212 holds the runs of the applets.

`hail-vm.sh test openbsd` runs the tests and the golden cases there.

## W106. patch: Done

Write the applet `patch` with the scope that "patch" of APPLETS.md lists:
unified diffs, the creation and removal of a file against `/dev/null`, and
the flags of toybox and of BusyBox. Give the messages, the files `.rej` and
`.orig` and the statuses of GNU patch 2.8 (D47, D51). Read the `patch` of
toybox for the approach. Compare with the `patch` of BusyBox, and read none
of its code, because it is under the GPL. Write cases for a clean patch, an
offset, fuzz, a failed hunk, a reversed patch with and without `-N`, `-R`,
`-p`, `-d`, `-E`, `--dry-run`, a new and a removed file, and lines that end
in CR and LF. Fetch the tests of GNU patch outside the repository, as D42
holds, and record how many pass in the scope.

## W107. The standalone binaries of the applets

Make `internal/cmd/appletgen` write `applets/cmd/<name>/main.go` for each
applet of tier 1, 2, 3 or Wrapper whose milestone finished, each a call to
the entry point of W81 in the package `applet` (D54). Make every tool and
test that takes each folder under `applets/` as an applet skip `cmd`, `all`
and `internal`. Make the binary `test` answer as `[` when its
`argv[0]` is `[`. Add a test that fails when a file differs from what the
generator writes. Build every binary with Go and with TinyGo in CI, and run
the golden cases of D51 through each, inside `contrib/contain.sh`. Give
W88 the size of each binary.

On 2026-12-07 `internal/cmd/appletgen` writes a folder under
`applets/cmd` for each of the 177 applets, and CI builds each one with
TinyGo, with the tag `noasm`.

Later on 2026-12-07 the golden cases ran through each binary.
`appletgolden -build` builds the binaries with Go or with TinyGo into a
folder, and `appletgolden -check` runs each case in a new temporary
folder through the binary of its name, and compares the answer with the
golden one. A case on a terminal runs on a pseudo-terminal. The tool runs
inside limits of its own, and gives each run 20 seconds and 16 MB of
output. CI runs it on Linux, through the binaries of Go in the job of each
system and through the binaries of TinyGo in the job "Test the TinyGo
applets". That job is apart from the job of TinyGo, because the builds
of TinyGo took more than 39 of its 45 minutes.
CONTRIBUTING.md tells how to run it.

Through the binaries of Go, 17 cases failed at first. The 17 fail on a
real folder and pass in memory, because the run in memory hides a fault.
Each now has `skipreal` with its reason. On 2026-12-09, 8,354 cases
passed through the binaries of Go and through the binaries of TinyGo,
none failed, and 62 did not run: 45 have `skip` and 17 have `skipreal`.
The causes of the 17:

- `env --ignore-signal` (3 cases). A whole process cannot ignore a
  signal for the program that it runs. `applet.ProcessRunner` fails with
  "no copy of hail can set the signals of the program". In memory, the
  runner of the cases ignores the attribute.
- `mkdir -p` and `install -d` and `-D` under a umask that takes the bits
  of the owner (4 cases). The applet gives the mode of a parent less the
  umask, and the kernel takes the umask of the process from it again. A
  parent gets 500 or 700, not 700 or 755, and `mkdir -p a/b` then fails.
  The same fault can hit an applet in the shell, when the umask of hail
  at its start takes those bits.
- `mv` of a directory over a directory (3 cases). `vfs` renames with
  `os.Rename`, which refuses a directory as the target with EEXIST.
  rename(2) replaces an empty directory, and gives ENOTEMPTY for a full
  one.
- `unshare` (7 cases). In a whole process, `-p` without `--fork` unshares
  the PID namespace of the process itself, and then the Go runtime cannot
  start a thread and ends with "fatal error: newosproc". `--propagation`
  and `--mount-proc` need the starter, which a standalone binary does not
  have. A link to hail has it since W293. In memory, `wraptest.User` runs
  the cases.

`-skipped` also runs the cases with `skip`. Four of them pass on a real
folder: `cksum` "debug", `diff` "not minimal", `pr` "pr -m -t x y nofile
x" and `timeout` "the status 124 of the program". The reasons of the
first three are maybe out of date. `split --filter` writes its line
"executing with FILE" before the output of the filter, where GNU writes
it after, and `tar -j` in a whole process fails with "bzip2: Cannot exec:
Unsupported operation".

Still to do: fix the faults above and remove their `skipreal`.

## W108. The fuzz harness and a fuzz target for each applet

Write the harness of D55 in the package `applet`: it turns the bytes of the
fuzzer into the arguments, from the flags of the ox command of the applet
and from words that are not flags, the standard input, the environment and
a tree of files in memory. Make the backend in memory record each
operation. Check the nine properties of D55 on each run. Give each applet
a fuzz target when it lands, with seeds for numbers, formats and names.
Add a job of CI on a schedule that runs each target for a short time, and
keep each input that broke a property under `testdata/fuzz`. Make sure
that TinyGo runs the seeds as normal tests.

On 2026-12-29 some applets have fuzz targets of their own, for the formats that they read. Still to do:
the harness for every applet, the check of the nine properties, and the job of CI on a schedule.

## W109. Fuzzing the applets against GNU

Write a tool beside `internal/cmd/golden` that runs the same arguments,
input and tree under the GNU program in a temporary directory and under
hail through a link, and compares the standard output, the standard error,
the status and the tree after the run (D55). Run it on Linux as a user
without rights, through `contrib/contain.sh` or in the image of W89, with
the golden cases as seeds. Turn each answer that differs into a YAML case
with a golden answer, after a review.

On 2026-12-29 `appletgolden -fuzz` does this for the applets that it knows. W87 lists the faults that it
found, and what is still to do.

## W110. The privileged mode of bash: Done

Done on 2027-01-01. hail follows bash 5.3.20 when its real and effective IDs differ, and
with `-p` and `set +p`. D56 lists what bash does and the two differences.
`TestPrivilegedAsBash` compares both in a user namespace. In a container, a fixture with
the set-user-ID bit ran `/bin/sh -c` with a hostile environment. hail v0.5.0 ran a
function of the user and the command in `PS4` as root. bash and the new hail ran none.

The work found two more faults, and both are repaired:

- As root, hail ran the command substitutions of a `PS4` from the environment. bash
  ignores that `PS4`. Under sudo it needs a rule that keeps the environment.
- In a folder that the user cannot enter by its path, as after `sudo -u`, hail started no
  program and opened no file. It now uses the working directory of its process, as bash
  does.

## W111. The probes and canaries of the security tests: Done

Done on 2027-01-01. `internal/cmd/privtest` holds the probe, the canaries, the fixture with
the set-user-ID bit and the harness. The probe writes its arguments, directory,
environment, IDs, groups, capabilities, umask, limits, ignored signals and descriptors. Each
canary writes to a folder of root when something of the user runs as root.

## W112. The matrix of launchers on Linux: Done, but for pkexec and systemd

Done on 2027-01-01. `contrib/privileges.sh` runs 162 cases in two containers of podman, one
with GNU bash 5.3.20 and the programs of Ubuntu 24.04, and one in which hail stands for
them. It runs `sudo` with three sets of rules, `su`, doas, `runuser`, `setpriv`,
`sudoedit`, cron, a forced command of sshd, a set-user-ID fixture, wrappers such as `env`
and `xargs`, and rules that allow one program only. podman replaces incus, because it
needs no root and no cluster.

hail v0.5.0 had 49 holes there. Nearly all came from `PS4`. The hail of W110 has none, and no
difference in the rights, the environment or the descriptors of a program. The matrix also
found these faults, which are repaired:

- `xargs` gave its command an empty pipe and not `/dev/null`.
- A script without a line `#!` lost the options of an exported `SHELLOPTS` and did not read
  `BASH_ENV`. In a shell with `-p` and other effective IDs, it ran the functions of the user.
- `GLOBIGNORE` from the environment had an effect, and has none in bash.

What is left: `pkexec` and a systemd unit, which need the VM `hail-linux`, and a job of CI
that runs the script on a schedule.

## W113. The matrix on FreeBSD, NetBSD, OpenBSD and macOS

Run the cases of W112 that each system supports in its VM: `su` and `sudo`
on FreeBSD and NetBSD, with doas from their packages, doas and `su` on
OpenBSD (W105), and `sudo` and `su` on macOS. These systems have no
`/proc`, so the identity of hail and the check of the parent of the starter
work differently there, and the matrix tests both. Run one VM at a time,
never in the incus projects `ivy`, `topi` or `default`, and stop each VM
after its run. Ask a maintainer before a test changes a setting of the
system in the macOS VM.

## W114. Attacks on dispatch and on the starter

Test the rules of D48 and D56 on Linux: swap a link to hail and a program
with `renameat2(RENAME_EXCHANGE)` while hail runs it, put a link in a
directory that others can write and in a relative entry of `PATH`, use
`exec -a`, the cache of `hash`, a binary that a package replaced, hard
links, bind mounts and mount namespaces. Mount a file system `noexec`, deny
execution with an ACL, set file capabilities, and confine hail with
AppArmor and SELinux in a VM. A run in which an applet runs where the
kernel refuses the file, or with other rights, is a failure. Run the
starter and the keeper with an unrelated parent, a parent of another user,
a request that is malformed or too long, and no pipe. Run `sudo ls
--hail-starter -- /bin/sh` under a rule that allows only `ls`. Pass every
option of hail to every applet.

## W115. The wrappers against GNU

Run the probe of W111 through `env`, `env -i`, `nice`, `nohup`, `timeout`,
`xargs`, `chroot`, `setsid`, `find -exec`, `-execdir` and `-ok`, nested
and in pipelines, as hail and as GNU, and compare what the probe saw. Put a
function, an alias, a builtin, a script without a line `#!` and a file that
is not executable under the name of the program. A wrapper of hail that
runs one of them where GNU does not, or that passes a descriptor of hail,
is a failure.

## W116. Races on trees under root

In a mount namespace, race `rm -r`, `cp -R`, `mv`, `chmod -R`, `chown -R`,
`chgrp -R`, `install`, `tar` and `patch` against a process that swaps a
directory and a symbolic link. Add the hard links and absolute names of an
archive, names with `..`, temporary files that another user can guess,
sticky directories and mount points. Give the errors `ENOSPC`, `EDQUOT`
and short writes. A change outside the tree that GNU does not make is a
failure. Run on ext4, tmpfs, btrfs and xfs, and on the backend in memory.

## W117. The environment of the Go runtime

Find out what the secure mode of each pinned Go and TinyGo does with
`GODEBUG`, `GOTRACEBACK`, `GOGC`, `GOMAXPROCS` and `GOMEMLIMIT`. Test them
under `sudo -E`, a rule with `env_keep`, and a weak `env_reset`, with a
fixture that crashes and one that allocates. Do the new start of D56 where
the runtime does not ignore them, and as root with equal IDs, which the
maintainer decided on 2026-12-06. Test that hail as root under `sudo -E`
with `GOTRACEBACK=crash` starts once more without the variable, and that
its children do not get it. Make sure that an applet under its own
name reads no `config.yaml`, no `HAIL_*` and no option of `shopt`, whatever
`HOME` and `XDG_CONFIG_HOME` are.

## W118. The install root on Windows is C:\hail: Done

The maintainer decided on 2026-12-06 that the root `/` of the shell on
Windows is `C:\hail` (D36). Before, it was the folder of the executable of
hail. `vfs.InstallRoot` now gives `C:\hail`, and TestInstallRoot in
`vfs/msys_test.go` checks that `/etc/x` names `C:/hail/etc/x`. hail does
not make the folder.

## W119. usql as an applet of the browser build

The maintainer decided on 2026-12-06 that usql is an applet of hail, and in
the browser build a command inside hail, not a separate module. The page
ships the build of TinyGo (D22). Find out whether usql builds with TinyGo
for the browser, with which drivers, and what it adds to the size of the
page. Report it to a maintainer before the work that links it in. The
browser runs no process, so the copy of hail of D52 does not apply there.
usql makes the changes that it needs in its own repository (rule 7 of
AGENTS.md).

## W120. The applet file on xo/magic: Done

Write the applet `file` on `github.com/xo/magic`, which the maintainer
chose on 2026-12-06. The reference is file 5.48. The command line of
file(1) is in `applets/file`, with ox: the flags, `-f`, `-F`, `-0`, `-N`,
`-n`, the padding of the names, the messages and the statuses. magic adds
the interface for the kind of a file and the text of a file that cannot be
opened, which the maintainer asked for on the same day ("file" in
APPLETS.md). Until it ships, the applet detects the bytes of each file with
`magic.Detect` and names a directory, a link and a special file itself.
Then it moves to the interface. Record the answers of file 5.48 with
`internal/cmd/appletgolden`, and measure what magic adds for W88.

On 2026-12-07 the applet `file` detects with `magic.Detect`, as this
entry says until magic ships its interface. It moves to that interface
when magic v0.10.0 ships.

On 2026-12-09 the applet `file` moved to `magic.DetectFS` of magic
v0.10.1. The applet gives DetectFS the files of the invocation through
vfs. DetectFS names the kind of each file, a link, a broken link, a file
that cannot be read and the numbers of a device. `-E` uses
`magic.WithErrors`, `-Z` uses `magic.WithUncompressNoReport`, and `-P
bytes=0` uses `magic.WithLimit(0)`. The applet still reads the standard
input. Three differences between magic and file 5.48 stay, and the applet
handles each so that it prints what file 5.48 prints:

- DetectFS gives no Apple code and no extensions for a file that is not
  regular or that it cannot open, as file does since its commit 5eff9dd8
  (magic's D71). file 5.48 reads such a file in those forms, and so does
  the applet.
- magic follows file at commit b693eed3, after 5.48, which makes a file
  that it cannot open an error with `-E` (magic's D48). file 5.48 prints
  "regular file, no read permission", so the applet leaves out
  `magic.WithErrors` for such a file.
- A Result of DetectFS gives "" both for a form that failed and for the
  NULL of libmagic. file 5.48 prints the NULL for `-E --mime-encoding` on
  a broken link, so the applet leaves out `magic.WithErrors` for that
  case.

magic prints the text of the system for an errno other than ENOENT and
EACCES, which on Windows is not the text of glibc. The applet gives magic
each error with the text of glibc.

On 2026-12-10 the applet moved to magic v0.10.2. With `magic.WithErrors`,
magic now returns a `*magic.DetectError` that names each form that failed
(magic's D72). A form that did not fail keeps its answer, which is "" for
the NULL of libmagic. So the applet now gives `magic.WithErrors` for a
broken link in the form `--mime-encoding` too, and the third difference
above is gone. The applet still gives magic each error with the text of
glibc, because magic gives that text only for the common errors of
Windows.

On 2026-12-10 the maintainer moved the reference of `file` to file at
commit 43504829, after 5.48, and the applet to magic v0.10.3, which
follows that commit (D51). The manifest gives the commit, and
`appletgolden` records the answers of `file` only with `-commit`. Three
changes of file after 5.48 changed the answers of the applet:

- A UTF-16 file that ends in half of a surrogate pair is data, not text.
- `-P` reads its number as strtol does, with the errors "Not a number",
  "Trailing junk in number" and "Out of range number", and no longer cuts
  the number to 32 bits (commit b693eed3).
- With `-E`, a file that file can stat and cannot read is the error
  "Unreadable file" (commit ac156c8b). The applet no longer leaves out
  `magic.WithErrors` for such a file, so no difference with magic stays.

On 400 files of a Linux host, the applet and file at the commit gave the
same answers in the default form and with `-i`, `-E`, `--mime-encoding`
and `--extension`. `-P indir=0` and `-P name=0` make file fail on any
text, and the applet ignores both, because magic gives no option for those
limits. file 5.48 does the same, so this is not new.

## W121. The applets of compression that Go lacks: Done

The maintainer said on 2026-12-06 that the formats of compression that Go
lacks can have applets: `unxz`, `xzcat`, `unlzma`, `lzcat` and `unzstd`,
and others that a maintainer chooses. They use `github.com/ulikunitz/xz`
and `github.com/klauspost/compress/zstd`, the pure Go modules that
`github.com/xo/magic` uses, and not the packages of magic, which only decode
for its detection. klauspost/compress builds with TinyGo only with the tag
`noasm`, so the build of each such applet adds that tag under TinyGo. A
decompressor gives its applet when it streams the exact bytes in bounded
memory. A compressor, such as `xz` or `zstd`, gives its applet only when its
bytes match the reference, as for `gzip` (D47). Move each row out of the
tier "Later" as its applet lands.

On 2026-12-07 `unxz`, `xzcat`, `unlzma` and `lzcat` are applets of the
tier 2. `xz` stays in the tier Later until its bytes match the
reference. No zstd applet is in the manifest yet.

D63 changed the rule for a compressor on 2026-12-19. `xz` and `lzma`
compress since W156, and W203 added `zstd`.

## W122. The inputs of an applet beyond its flags: Done

The maintainer asked on 2026-12-06 that the tests check what the reference
does on a terminal, in a UTF-8 locale, with a time zone and with its files
of configuration. "What an applet reads beyond its flags" in APPLETS.md
lists the inputs and the facts checked on the host. Three parts:

1. The framework. `inv.IsTerminal` knows only a real `*os.File`, so a test
   cannot say that stdout is a terminal. Make it ask `Host.Terms`, so that
   a fake gives a terminal and its size for each descriptor. Give the
   applets the locale (C or UTF-8, by category), the time zone through vfs,
   and a helper that adds the options of a variable such as `GZIP` before
   the command line. The parts 1 and 2 were done on 2026-12-07. A zone name that vfs
   lacks comes from `time/tzdata`, which the maintainer chose on that day.
2. The tests. A case gets fields for a terminal on stdin, stdout or stderr
   with its rows and columns, and for the locale and `TZ`. The recorder
   runs the reference on a pseudo-terminal of that size, with `onlcr` and
   `echo` off, and stderr on its own pipe. The harness gives the applet a
   fake terminal of the same size. A golden file keeps the escape sequences
   as they are.
3. An audit of every applet against its reference, family by family: the
   colors of `ls`, `grep`, `diff`, `cal`, `xxd`, `dmesg`, `ip` and `tree`,
   the columns of `ls` on a terminal, the variables of each reference, and
   the files of configuration. `cal` and `xxd` color by default on a
   terminal and the applets do not yet.

Part 3 was done on 2026-12-07. The colors of `ls`, `grep`, `diff`,
`cal`, `xxd`, `dmesg`, `ip` and `tree`, the variables of each reference
(such as `BLOCK_SIZE`, `POSIXLY_CORRECT`, `TZ` and the locale) and the
files of configuration (such as the toprc of `top`) were checked against
the references, with cases for each.

## W123. Benchmarks of the applets: Done

The maintainer asked on 2026-12-06 that every applet where it makes sense
is measured against its reference when the applets are written, and made
faster in the obvious cases. A benchmark runs an applet and its reference
on the same large inputs, such as `sort`, `grep`, `wc`, `cut`, `tr`, `md5sum`,
`gzip`, `tar` and `find` on files of 100 MB and trees of 100000 files. It
records the time, the memory and the speed of each, under Go and TinyGo.
`internal/cmd/bench` (W17) measures hail against bash and brush, and can
take this work. An applet that is many times slower than its reference gets
a profile and a fix. `tac -r`, whose time grew with the square of its
input, is one such case.

On 2026-12-07, `internal/cmd/bench --applets` measured about 170 cases of
the applets against GNU, on text files of 100 MB, random data of 100 MB
and a tree of 100000 files. CONTRIBUTING.md tells how to run it. The
fixes of that day:

- `grep -F -f` with 100 strings took 80 times as long as GNU grep. The
  package regex now finds a list of plain strings with the automaton of
  Aho and Corasick, and grep is faster than GNU on that case.
- The package regex also finds one plain string, with or without `-i` and
  `-w`, without a matcher. `grep -i` and `grep -w` took 14 and 24 times
  as long as GNU, and now take about the same time.
- `sort` with keys found each key again in each comparison, and used a
  stable sort when it did not need one. It now finds the keys once, and
  reads each number of `-g` once. `sort -g` went from 19 times the time
  of GNU to the same time, and `sort -k3,3n` from 14 times to 6. `sort`
  and `sort -u` with no key went from 8 times to 4.
- `cmp` compared the files one byte at a time, and took 21 times as long
  as GNU cmp. It now skips the equal bytes that its buffers hold, and is
  faster than GNU cmp.
- `numfmt` filled a buffer of 4 KB four times for each number, and took
  29 times as long as GNU. It now takes about 9 times as long.
- `tar -c` read `/etc/passwd` and `/etc/group` again for each file. It
  now reads them once for each user and group.
- `cat -n`, `tr`, `strings`, `od`, `cut`, `seq`, `cksum`, `base64 -d`
  and `base32 -d` worked one byte or one number at a time through a slow
  path. Each of them now takes from 1 to 3 times the time of GNU.
- `wc` under TinyGo took 14 times as long as GNU. It now takes the same
  time.
- `tac` read a whole file into memory. It now reads a regular file from
  the end in blocks, as GNU tac does. `bunzip2 -c` held the whole output
  in memory. It now writes it a piece at a time, as bzip2 does, also
  after an error.
- A second round on the same day changed how files are walked, copied
  and sorted. The entries of a `vfs.Dir` now give the kind of file that
  readdir gives, and call lstat only for Info. `find` takes that kind
  when no test needs more, and calls lstat in the open folder when one
  does. `ls -R` no longer calls lstat. `find tree` went from 10 times the
  time of GNU to 1.5, `ls -R` from 6.5 to 2.3, and `du` from 1.8 to 1.3.
  `cat` and `cp` copy a file to a file with copy_file_range on Linux,
  through `vfs.CopyFileRange`, as GNU does. `cat` now takes the time of
  GNU, and `cp` of a large file under TinyGo went from 17 times to 1.2.
  `bunzip2` without `-c` writes its file a piece at a time, and its peak
  memory on 100 MB went from 409 MB to 17 MB. `sort` keeps the first 16
  bytes of the first key, or its number, beside each line, sorts on up
  to 8 threads as `--parallel` allows, and holds 512 MiB before it uses
  temporary files. `sort` went from 4.4 times the time of GNU to 1.2,
  and `sort -k3,3n` from 6.5 to 1.1.
- A third round on the same day changed `diff`, `fmt`, `tac -r`, `cut -b`,
  `head -n -N`, `shuf` and `factor`. Each number below is the time of
  hail under Go, then under TinyGo, as a share of the time of GNU.
  `diff` hashes its lines into classes, takes out the lines that only one
  file holds, and stops its search at a limit of cost, as the manual of
  GNU diff tells. Its output is the same as that of GNU diff on the bench.
  `diff` went from 8.8 and 22.6 to 1.4 and 3.1, and its peak memory from
  1.1 GB to 680 MB. `fmt` cuts a paragraph into pieces of 998 words or
  5000 bytes, as GNU fmt does, and went from 6.9 and 54.9 to 1.6 and 3.5.
  `tac -r` reads the separator in the syntax of Emacs, as GNU tac does,
  and tries a match only at a byte that can start one. It went from 5.3
  and 9.4 to 0.5 and 0.8. `cut -b` writes each range of bytes in one
  piece, and went from 4.2 and 5.1 to 1.1 and 1.8. `head -n -N` went from
  3.5 and 7.2 to 1.5 and 2.7. `shuf` reads its input into one buffer and
  holds a permutation in an array, and went from 3.5 and 4.7 to 1.7 and
  2.8. `factor` factors a number below 2^64 with no `math/big` and no
  division, and went from 3.4 and 6.8 to 0.8 and 0.9.
- A fourth round on the same day changed `tree`, `cp`, `sort -c`,
  `sort -m`, `numfmt` and `cksum`, with the numbers given as in the third
  round.
  `tree` opens each folder and calls lstat in it, and went from 1.6 and
  2.4 to 1.1 and 1.5. `cp -r` and `cp -a` take the lstat of each entry
  from the read of its folder, and do not look for a file in a folder that
  they made. They went from 1.6 and 1.5 to 1.3 and 1.3. `sort -c` and the
  merges of `sort` find the keys of a line once, as the sort itself does,
  and compare a line with no key as bytes. `sort -c` went from 1.5 and 3.7
  to 1.2 and 3.0, and `sort -m` from 1.5 and 2.7 to 1.1 and 2.4. `numfmt`
  computes an integer below 2^53 with integers, and uses `math/big` only
  where a long double could round near a point that changes the output. It
  went from 9.3 and 14.5 to 0.5 and 0.5, and gives the same output as GNU.
  `cksum` computes its CRC with the CRC of `hash/crc32`, which has the
  same polynomial with its bits reversed and uses an instruction of the
  CPU, on the bytes with their bits reversed. Under TinyGo it takes 16
  bytes at a time from tables. The sums read files in pieces of 256 KB.
  `cksum` went from 4.7 and 4.6 to 2.0 and 3.3, and `sum -s` from 3.4 to
  2.4 under both. `tree --fromfile` now shows the mode 0000, the size 0,
  the owner 0 and the time 0 for a node of the list, and the size 0 for
  the list itself, as tree 2.3.2 does. `tree -J` writes a size of `-h` or
  `--si` as a string, and `--device` takes three columns, as tree 2.3.2
  does.

These cases are still slow, and need more than a small fix:

- `numfmt` computes a number with a fraction, or above 2^53, with
  `math/big`, as the long double of GNU needs.
- `grep` with a back reference runs a matcher at each place of the text.
  It took about 12 times as long as GNU. W253 made it faster.
- `cksum` reverses the bits of each byte before the CRC of `hash/crc32`,
  and that takes most of its time. Under TinyGo it has no instruction of
  the CPU for the CRC.
- `cp -r` opens and makes each file by its whole path. A walk that opens
  and makes the files in the open folders needs more calls in `vfs.Dir`.
- `unxz`, `xzcat` and `lzcat` take about 3.5 times as long as xz. The time
  is in the decoder of the module `github.com/ulikunitz/xz`.
- `fmt` puts one word less than GNU fmt in some pieces near 5000 bytes,
  and the rule of GNU there is not known. On 10 MB of words, about 5600
  of 148000 lines differ. A first line of over 5000 bytes with `-c` or
  `-t` also differs, as GNU fmt drops a word there.

## W124. The size and the speed of hail beside bash, brush and uutils

The maintainer asked on 2026-12-09 for a comparison of size between bash
with the programs that the applets follow, brush with the tools that it can
hold, and hail built with Go and with TinyGo, with and without upx. The
maintainer also asked to run each of them on a small suite of real
scripts, with bash as the oracle, and to measure the time.
`internal/cmd/bench` does both, with `--sizes` and `--suite`.
CONTRIBUTING.md tells how to run them.

brush 0.5.0 has no program of its own for coreutils. The feature
`experimental-bundled-coreutils` of `brush-shell` links 81 tools of uutils
coreutils 0.12.0 into the binary of brush. brush registers each as a
builtin, and the builtin starts a copy of brush as `brush --invoke-bundled
NAME`, so each tool runs in a process of its own. A builtin of brush wins
over a tool of the same name. uutils 0.12.0 also builds one program,
`coreutils`, for its 106 tools on Linux, and a program for each tool.

The measures of 2026-12-09 ran on an AMD Ryzen 9 9950X with 32 threads,
under Linux 6.18, with no other load. hail was built with Go 1.27.4 and
TinyGo 0.45.0 and `CGO_ENABLED=0`, and packed with upx 5.2.0. bash and
the references are the programs of Arch Linux on the host. brush and uutils
were built in release mode with Rust 1.100.0. The profile of brush strips
its binary. The sizes are in MB of 10^6 bytes:

| What | Files | Size | Without symbols | upx --best | upx --lzma |
| --- | ---: | ---: | ---: | ---: | ---: |
| bash | 1 | 1.20 | 1.20 | - | - |
| The shared libraries of bash | 4 | 3.31 | 3.31 | - | - |
| The references of 171 applets | 165 | 10.98 | 10.98 | - | - |
| The shared libraries of the references | 33 | 18.78 | 18.78 | - | - |
| bash, the references and their libraries | 200 | 31.33 | 31.33 | - | - |
| brush | 1 | 7.95 | 7.95 | - | - |
| brush with uutils | 1 | 17.56 | 17.56 | - | - |
| uutils, one program for every tool | 1 | 15.01 | 13.77 | - | - |
| uutils, one program for each of 106 tools | 106 | 184.83 | 163.21 | - | - |
| hail, Go | 1 | 17.39 | 12.44 | 4.33 | 3.36 |
| hail, Go, applets | 1 | 28.76 | 20.70 | 7.85 | 6.14 |
| hail, TinyGo | 1 | 27.08 | 7.65 | 1.63 | 1.29 |
| hail, TinyGo, applets | 1 | 51.98 | 10.82 | 3.07 | 2.45 |
| The 177 standalone applets, Go | 177 | 1364.48 | 935.90 | - | - |
| The 177 standalone applets, TinyGo | 177 | 1575.06 | 304.27 | - | - |

The host lacks the reference of 7 applets: `arch`, `hd`, `ipaddr`,
`iplink`, `ipneigh`, `iproute` and `iprule`. The libraries of the
references include `libc` (2.22), `libcrypto` (6.02), `libbfd` (1.36),
`libsystemd` (1.35) and `libm` (1.27). bash loads `libc`, `libreadline`,
`libncursesw` and the dynamic linker. The output of `--sizes` lists all 34
libraries, and the size of each standalone applet beside its reference.

upx makes hail slow to start, because it unpacks the whole program on each
start. Each build gave the right answer to `-c 'echo ok'`, and each build
with applets to a pipeline of `sort` and `tr` in its process. The median of
21 runs, in milliseconds:

| Program | Plain | upx --best | upx --lzma |
| --- | ---: | ---: | ---: |
| bash `-c 'echo ok'` | 0.5 | - | - |
| brush `-c 'echo ok'` | 1.3 | - | - |
| brush with uutils `-c 'echo ok'` | 1.5 | - | - |
| hail, Go, `-c 'echo ok'` | 1.7 | 36.0 | 145 |
| hail, Go, applets, `-c 'echo ok'` | 1.9 | 43.1 | 242 |
| hail, TinyGo, `-c 'echo ok'` | 1.2 | 18.9 | 61.0 |
| hail, TinyGo, applets, `-c 'echo ok'` | 1.5 | 30.8 | 111 |
| `true` of GNU | 0.3 | - | - |
| `true` of uutils, one program for the tool | 0.4 | - | - |
| `true` of brush with uutils, through `--invoke-bundled` | 0.8 | - | - |
| `true`, a standalone applet, Go | 0.8 | - | - |
| `true`, a standalone applet, TinyGo | 0.3 | - | - |
| `true`, a link to hail, Go, applets | 1.3 | 42.8 | 246 |
| `true`, a link to hail, TinyGo, applets | 0.5 | 29.9 | 110 |

The suite has 23 scripts in `internal/cmd/bench/testdata/suite`. Each runs
only builtins and programs that hail has as applets. A shell named `+a`
is a build with applets, with a folder of links to it first on PATH, so
that it runs each applet in its own process. The other shells run the
programs of the host. brush+uu is brush with uutils. The table gives the
median of 5 runs of bash in milliseconds, and the time of each other shell
as a multiple of it:

| Script | bash, ms | brush | brush+uu | Go | Go+a | TinyGo | TinyGo+a |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| arrays | 51.7 | 1.85 * | 1.90 * | 1.82 | 1.87 | 3.70 | 3.14 |
| buildtree | 347 | 1.61 | 3.03 | 0.87 | 0.22 | 1.32 | 0.43 |
| checksums | 89.1 | 1.99 | 2.07 | 1.80 | 1.72 | 5.11 | 4.38 |
| completion | 261 | 1.70 | 2.33 | 0.69 | 0.48 | 1.19 | 0.91 |
| configure | 20.1 | 1.31 | 2.24 | 0.90 | 0.49 | 1.37 | 0.73 |
| csv | 10.4 | 1.86 | 3.38 | 1.14 | 0.82 | 1.72 | 1.18 |
| debug | 2.8 | 2.03 * | 3.01 * | 1.62 | 1.73 | 2.28 | 1.89 |
| deps | 393 | 0.28 | 0.30 | 0.37 | 0.38 | 0.60 | 0.60 |
| diffpatch | 24.6 | 1.64 | 2.80 | 1.25 | 0.66 | 2.01 | 1.24 |
| errors | 6.7 | 1.01 * | 1.48 * | 0.85 | 0.63 | 1.21 | 0.79 |
| getopts | 57.7 | 2.25 | 2.29 | 2.25 | 2.27 | 4.42 | 4.93 |
| ini | 9.4 | 1.45 | 2.57 | 0.98 | 0.71 | 1.55 | 1.04 |
| jobs | 213 | - * | 1.16 * | 1.12 | 1.08 * | 1.40 | 1.42 * |
| logsummary | 82.2 | 2.16 | 2.28 | 2.05 | 2.01 | 4.96 | 4.50 |
| numbers | 40.1 | 1.07 | 1.29 | 1.01 | 0.97 | 2.59 | 1.62 |
| smallfiles | 247 | 0.17 * | 0.21 * | 0.70 | 0.30 | 1.15 | 0.64 |
| strings | 48.1 | 2.27 | 2.31 | 2.61 | 2.73 | 6.14 | 5.62 |
| subprocs | 360 | 1.47 | 2.63 | 0.78 | 0.16 | 1.19 | 0.29 |
| tarball | 18.2 | 1.37 | 1.78 | 1.20 | 0.72 | 1.64 | 1.13 |
| template | 243 | 0.26 | 0.30 | 0.44 | 0.40 | 0.81 | 0.76 |
| testlib | 50.2 | 1.10 | 1.76 | 0.75 | 0.36 | 1.06 | 0.59 |
| textfmt | 8.2 | 2.15 | 3.03 * | 1.07 | 0.76 | 2.06 | 1.27 |
| wordfreq | 59.0 | 2.37 | 2.41 | 1.98 | 1.99 | 4.23 | 4.04 |

\* The answer differs from that of bash. brush is faster than bash on
`deps` and `template`, which run many command substitutions of functions.
On `smallfiles` brush stops early, after an error.

Every shell, with the builds of hail that upx packed. The sum is of the
medians of the 23 scripts. The geometric mean is of the multiples of the
time of bash. The peak memory is the median and the largest of the medians
of the scripts. bash and TinyGo stayed under the 5.8 MB of the helper that
starts each shell on most scripts:

| Shell | Sum, ms | Geometric mean | Peak RSS, MB | Largest peak, MB | Passes |
| --- | ---: | ---: | ---: | ---: | ---: |
| bash | 2642 | 1.00 | <= 5.8 | 7.5 | oracle |
| brush | 2832 | 1.27 | 8.9 | 13.6 | 18 of 23 |
| brush+uu | 4337 | 1.67 | 11.2 | 16.1 | 17 of 23 |
| Go | 2407 | 1.09 | 20.9 | 22.9 | 23 of 23 |
| Go, upx --best | 4080 | 2.28 | 24.6 | 25.7 | 23 of 23 |
| Go, upx --lzma | 8738 | 5.10 | 24.1 | 25.9 | 23 of 23 |
| Go+a | 1736 | 0.77 | 25.8 | 29.1 | 22 of 23 |
| Go+a, upx --best | 3324 | 2.02 | 31.2 | 34.7 | 22 of 23 |
| Go+a, upx --lzma | 10922 | 6.61 | 30.2 | 32.9 | 22 of 23 |
| TinyGo | 4390 | 1.91 | 5.9 | 9.1 | 23 of 23 |
| TinyGo, upx --best | 5072 | 2.69 | 7.4 | 12.9 | 23 of 23 |
| TinyGo, upx --lzma | 6675 | 4.04 | 7.5 | 13.0 | 23 of 23 |
| TinyGo+a | 3286 | 1.33 | 6.4 | 11.0 | 22 of 23 |
| TinyGo+a, upx --best | 4408 | 2.46 | 10.2 | 14.8 | 22 of 23 |
| TinyGo+a, upx --lzma | 7481 | 4.65 | 10.3 | 14.6 | 22 of 23 |

brush failed these scripts, with and without uutils:

- `arrays`: `(( ))` on an associative array reads an empty value.
- `debug`: `local -n` does not work.
- `errors`: an ERR trap does not run, and a trap on TERM in a subshell
  ends brush with the status 143.
- `jobs`: `wait -n` is not implemented. brush gave no answer in 30
  seconds.
- `smallfiles`: `(( ))` fails on a key that holds `@`.
- `textfmt`, under uutils only: `fmt -w 50` and `pr -3` lay out the text
  in another way.

The faults of hail that the suite showed, and the checks after it:

- An applet that runs in the process of the shell opens `/dev/fd/N`,
  `/dev/stdin` and the other names of `/dev/fd` as the descriptors of the
  process of hail, not of the shell. `cat <(echo hi)` fails with `No such
  file or directory`, and `echo hi | cat /dev/stdin` prints nothing.
- `exec 7< file; cat /dev/fd/7 | head -c 20` never ends in a build with
  applets, and the shell then ignores SIGTERM. Only SIGKILL ends it.

Both faults were fixed on 2026-12-09. An applet in the shell now opens the
names of `/dev/fd` as the descriptors of the command. On Linux it opens the
real descriptor again through `/proc/self/fd`, as a child does, so each
open of a regular file has an offset of its own. On the other systems it
shares the descriptor, as `/dev/fd` of the BSDs and of macOS does. The
second fault came from the first, as `cat` read a descriptor of hail that
never ends.

The check of SIGTERM found that a shell that is not interactive ignored a
signal that ends it while it waited for a pipeline, a subshell `( )` or a
command substitution, in every build. bash ends at once then. The shell at
the top now acts on the signal while it waits for these, and while it
waits for an applet in its process, which runs on a goroutine of its own.
A subshell on the goroutine of the shell at the top acts on the signals of
that shell too. `TestAppletDevFd` and `TestSignalWhileWaiting` test this.

`internal/cmd/bench` now gives up on the output of a run 2 seconds after
the helper ends, and kills what a run leaves in its scope. A coprocess of
brush with uutils lived on in a process group of its own, held the output
open, and stopped the whole suite.

Still to do: run `--sizes` and `--suite` in CI, which needs brush and
uutils there.

## W125. A late stage misses a signal to the group of its job under TinyGo

`TestGroupSignalReachesStage` runs `f | cat` in an interactive shell,
where `f` runs `sh -c 'kill 0'`. bash prints `status=143 143`. A build by
TinyGo prints `status=143 0` when the host is busy: `cat` ends with 0, as
if the signal never reached it. The failure is older than the applets. The
test binary of e05fe74 fails the same way on two CPUs that two busy loops
hold, and passes on a host at rest.

The stage of `f` runs on a goroutine of the shell, and `runStages` lets it
run before the shell starts `cat`. `sh` can then signal the group of the
job before `cat` joins it. The keeper of the job gets the signal and gives
it to each stage, and `waitProgram` forwards a signal that waits in the
queue of a stage to its program when the program starts. One of these
steps fails under load, and the cause is not known yet.

On run 48257933934 of CI the test failed with `TestHostedInteractive` and
`TestInteractive/job-stop-loop`, while TinyGo built the packages of the
applets beside them. The job `tinygo` now leaves those packages to the
job `unit-tinygo`, as it did before the applets came, and the three tests
passed there before. Still to do: find the step that loses the signal, fix
it, and make the two tests of the terminal wait for their screen in a way
that a slow host does not break.

## W126. The applet more: Done

The maintainer decided on 2026-12-09 that the pagers are applets, and
reversed the decision of 2026-12-06 that kept them out. `more` follows the
`more` of util-linux 2.42.4 (D51), in `applets/more`. It pages its files or
its standard input, reads its keys from the terminal, and acts as `cat`
when its standard output is not a terminal. The cases on a terminal compare
the screens that the reference draws.

An applet that waits for a key needs Ctrl-C and Ctrl-Z to end or stop its
read, which W83 gives. The option `applet_process` of `shopt` is on by
default in an interactive shell, so `more` from the prompt runs as a copy
of hail, a process of its own (D48).

On 2026-12-09 `applets/more` was in place, with 132 cases that match
`more` of util-linux 2.42.4 under Go and TinyGo, in memory, through the
standalone binaries and through a link to hail. A case on a terminal now
gives its keys in `keys:`, and the recorder sends each key when the output
is quiet. `!`, `:!` and `v` print "Command not available in secure mode",
as util-linux does with `MORESECURE=1` (D56). A search for a lone `[`
gives the message of the package `regex`, which differs from that of
util-linux. W128 holds the rest: a resize, Ctrl-Z, and a read of a key
that ends when the context ends.

## W127. The applet less: Done

`less` follows less 710 (D51), in `applets/less`, with the scope of the
`less` of BusyBox and the options that scripts and users use most: the
moves forward and back through a file or a pipe, the searches `/` and `?`
with their marks, `-R`, `-S`, `-F`, `-X`, `-N`, `-i`, the follow mode `F`,
several files, and the variable `LESS`. W126 gives the reason for the
decision, and W83 the need of the reads.

On 2026-12-09 `applets/less` was in place, with 82 cases that draw the
same bytes as less 710 under Go and TinyGo. Its `--version` prints
`less 710`, because the library of regular expressions that less names
after it is not pinned. The keys that run a program or write a file act as
less does with `LESSSECURE=1` (D56). `LESSOPEN`, lesskey files, tags and
the log files of `-o` are not supported. The help is the text of hail. Its
raw mode worked on Linux only, because `Host` changed the settings of a
terminal on Linux only. W128 holds the rest: the other systems, a resize,
Ctrl-Z, and a read that ends when the context ends. On 2026-12-10 `less`
moved to the session of W128, which sets the raw mode on every system with
a terminal.

## W128. A session of the terminal in Host: Done

Give an applet a session of its terminal in `Host`: a read with a deadline,
and the events of a resize, a hang up and a resume. A test gives a session
that it drives. On Windows, the session turns on the VT mode of the
console. W83 comes with it, so that a read of an applet ends when its
context ends, and Ctrl-Z stops an applet in the process of the shell.
Then move `top`, `watch`, `more` and `less` to the session, so that each
follows a resize. hail nano needs the session first (D58, W129).

Built on 2026-12-10. The section "The session of the terminal" in
`docs/APPLETS.md` holds the API:

- `inv.OpenSession(in, out)` returns an `applet.Session`. `Next` returns
  one event: the keys, the end of a time on the clock of the invocation, a
  resize, a stop, a resume or a hang up. `SetMode` takes a portable `Mode`,
  and `Close` gives the terminal back its mode. `applet.EscapeWait` is 40
  ms.
- `Host.Terms` opens the session when it has the method `OpenSession`.
  `applet/session_unix.go` serves Linux, macOS and the BSD systems through
  `golang.org/x/sys/unix`, with poll on the terminal and on a pipe that
  wakes it. `applet/session_windows.go` serves the Windows console in VT
  mode. WASI and the browser give `errors.ErrUnsupported`.
- `Size` and `IsTerminal` of `Host` now work on macOS, the BSD systems and
  Windows. `Attr` and `SetAttr` stay on Linux, because `stty` reads the bits
  of Linux.
- `applettest.Terms` opens a session of a test. `applettest.Console` is a
  terminal that a test drives, with `Type`, `Resize`, `Stop`, `Continue`
  and `Hangup`, and waits with a bound. The terminal of a case and the
  recorder of `appletgolden` did not change.
- `less` reads its keys through the session, and the work-around with
  VTIME is gone. `more`, `top` and `watch` follow a resize, and give the
  terminal back its mode and leave the screen at a stop. Their tests drive
  a console.
- `applet/session_linux_test.go` drives a session on a pseudo-terminal.

Left out:

- No test runs the session on macOS, the BSD systems or Windows. The
  builds and `go vet` pass for them. The VMs of `docs/VMS.md` can run them.
- `watch` runs its command again at once after a resume, and does not
  draw the last screen again.

## W129. hail nano: Done

The maintainer decided on 2026-12-09 that hail gives a small editor in
the manner of GNU nano, as the applet `nano` (D58). On 2026-12-10 the
maintainer said that it is a simple editor, and not a full replacement of
GNU nano. [EDITOR.md](EDITOR.md) holds
its specification and its design. It needs W128 first, and
`go-runewidth` on the allowed list of `appletvet`. EDITOR.md gives the
steps of the work.

On 2026-12-10 the first version was in `applets/nano`, with each of the
14 points of "What the first version does" in EDITOR.md:

- `go-runewidth` is on the allowed list of `appletvet`. The applet makes a
  `runewidth.Condition` of its own, because the init of the module reads
  the environment of the process.
- The row of `nano` in the manifest has the new field `spec`, which names
  `docs/EDITOR.md` in place of a reference program. `appletgen` gives it
  the version line `hail nano`, and the test of the manifest checks that
  the file exists.
- The text is a piece table with one slice of pieces and an index of the
  lines. The undo joins a run of typed keys into one change. In the
  process of the shell, the editor refuses a file over 128 MB, and the
  undo keeps 32 MB of pieces and drops its oldest changes past that.
- The screen is a grid of cells with a diff, from terminfo through
  `xo/terminfo` or a fixed set of VT100 sequences. A long line moves
  sideways with `<` and `>` at its edges.
- The keys come from the session of W128, with the wait of 40 ms after a
  lone Escape, and bracketed paste as one change.
- A save writes in place and truncates, and asks when the file changed on
  disk. A hang up or a signal with changes that are not saved writes
  `NAME.save`, or `NAME.save.1` and on when that file exists.
- The tests drive the whole editor on `applettest.Console` through a model
  of the terminal, compare the piece table with a slice of bytes, and make
  each step of a save fail. The fuzz targets cover the random keys, the
  decoder of keys, the piece table and the search. They pass under Go and
  TinyGo. A run of the standalone binary and of hail on a pseudo-terminal
  opened, edited, saved and left the editor.
- The maintainer answered question 3 of PLAN.md on 2026-12-10: the applet
  reads `config.yaml` itself, when it is there, at the path where hail
  finds it. `env.PathFrom` finds the path from the environment of the
  invocation, by the rules of `os.UserConfigDir`, and `env.Dir` of the
  shell now calls it with the environment of the process. `env.Section`
  decodes the section `nano`. `appletvet` lets an applet call these two
  functions of `env`, and no other. The editor does not read the file in
  restricted mode.
- `applet.Mode` has the field `Flow`, which keeps the flow control of
  Ctrl-S and Ctrl-Q (IXON) on Linux, macOS and the BSD systems. `less`,
  `more`, `top` and `watch` keep it, and hail nano turns it off, so that
  `^S` and `^Q` reach the editor.

Left out:

- A key of the section `nano` that is true turns its flag on, and the
  command line cannot turn that flag off for one run, because a flag that
  is on or off takes no value.
- There is no file of YAML cases for `nano`. The cases compare an applet
  with its reference program, and `nano` has none. The tests of
  `applets/nano` check the specification.
- No test runs the editor on macOS, the BSD systems or Windows. The
  builds, `go vet` and `appletvet` pass for them.
- Each frame copies each line on the screen. A line of many megabytes
  is slow to draw.

## W130. Applets and usql in the browser build: Done

Done on 2026-12-11, for the demo of usql on a web page (D52). In a hosted
shell:

- An applet gets the console as its terminal, through the part `Terms` of
  `app/hostterm.go`. `stty`, `clear` and hail nano find it, and
  `inv.OpenSession` opens a session on it. A session claims the input of
  the console, so that the line editor of the shell takes no key of the
  applet (`Console.Claim`, `Claim.Read`).
- `Session.Terminal` gives the terminal of a session to a line editor, such
  as `rline.WithTerminal`, on every system.
- Ctrl-C of the page ends the context of an applet of the foreground with
  SIGINT.
- `hail`, `sh`, `bash` and `rbash` start a new shell in the process of the
  shell, wherever `proc.CanStart` is false (`app/nested.go`).
- `go run ./web -vendor` writes the files of ghostty-web beside the page,
  after it checks each SHA-384, so that the page loads nothing from another
  host.

Tests in `app/hosted_test.go` and `console/console_test.go` cover each
part. In the browser, hail nano opened a file, saved it and gave the prompt
back, and a nested `hail` ran and ended with its status.

## W131. $$ is -1 in the browser build

In the browser build, `$$` of the shell and of a nested shell is `-1`,
because the process of the page has no ID. bash gives a positive number.
Give the shell of a page a made-up ID above 1, as a job of hail gets one
without a keeper, and a new one for each nested shell.

## W132. The applet sdiff: Done

The maintainer asked on 2026-12-11 for `sdiff` of GNU diffutils 3.12 as an
applet, in `applets/sdiff`, with its flags, its output, its statuses and
the merge of `-o`. APPLETS.md, in the section "sdiff", gives the design
and the two ways in which the applet differs from GNU sdiff.

- The applet runs the applet `diff` in its own process, as GNU sdiff runs
  GNU diff: `diff -y` without `-o`, and `diff --sdiff-merge-assist` with
  `-o`. The applet `diff` now takes `--sdiff-merge-assist`, and starts
  each of its messages with a space under it, as GNU diff does.
- Under `-y`, the applet `diff` now writes the lines of a hunk that `-B`
  or `-I` ignores as GNU diff writes them, with the marks `(` and `)` for
  the lines that do not pair up. Before, it wrote them with no mark. It now
  writes the files when every change is ignored, and the line
  `diff FLAGS A B` before two files of a directory that are the same. It
  wrote nothing and no line in those cases before.
- The merge reads the commands `l`, `r`, `1`, `2`, `s`, `v`, `q`, `e`,
  `eb`, `ed`, `el`, `e1`, `er` and `e2` from the standard input. The
  commands that start with `e` run `EDITOR`, or `ed`, through the runner on
  a temporary file in `TMPDIR` or `/tmp`.

On 2026-12-11 `testdata/applets/sdiff.yaml` held 94 cases, 42 of them of
the merge, and 3 that are skipped for the help and the version. The cases
of the commands that start with `e` set `EDITOR` to a script of the case.
The test of the applet runs a program of the same name in its place. 16
new cases of `diff` cover the fixes above. Both sets match GNU diffutils
3.12 under Go and TinyGo. A unit test runs a merge with each command and
checks the output file and the file that the editor gets.

## W133. The applet icdiff: Done

The maintainer asked on 2026-12-11 for the applet `icdiff`, the same
program as icdiff 2.0.10, and for its script `git-icdiff`
as a second name. D51 makes it the reference. It is icdiff at the tag
`release-2.0.10` under Python 3.14. `contrib/fetch-applet-sources.sh`
fetches it, and `appletgolden` records its answers with the fetched
`icdiff` first on `PATH`.

The code of icdiff and of Python is under the PSF license. The maintainer
decided on 2026-12-12 that the applet is written from the behavior of
icdiff, and not from its code. On that day `applets/icdiff` was written
again by an agent that had not read that code. It used the cases, the
answers of icdiff, the help and the README of icdiff, and the page of
`difflib` in the documentation of Python.

On 2026-12-12 `applets/icdiff` was in place, with 138 cases. The cases
that print the help skip the comparison with the golden file, because the
applet has no `--encoding` and no `--output-encoding`. A unit test compares
that help with the help of icdiff without those two options. Of the other
130 cases, 128 match icdiff under Go and TinyGo, in memory and through the
standalone binaries. The case of `--version` adds the line of hail (D53).
The case that reads `/dev/stdin` runs only through the binaries, where it
matches. The suite `icdiff` of `contrib/applet-suites.sh` runs
the cases of `test.sh` of the release, and 50 of its 51 cases pass through
a link to hail. The case that fails uses `--encoding`. `appletgolden -fuzz`
found no difference from icdiff in 4000 random runs with each of three
seeds.

These differences from icdiff remain:

- `-E` takes the `\b` of Go, which knows only the words of ASCII. It
  refuses some patterns that Python takes, such as a possessive
  quantifier, a count of repeats over 1000 and `\N{...}`, with the status
  2. A `$` that more of the pattern follows, as in `x$\n`, never matches.
- The warning of Python for `[[` in a pattern is not written.
- A message about an ambiguous option, such as `--e`, does not list
  `--encoding` or `--output-encoding`.
- The applet takes a value of `--cols` or `--tabsize` over 2^20 as 2^20.
- `git-icdiff` does not expand the characters of a glob in the value of
  the pager.

The tests ran on Linux only. The cases have not run on macOS, Windows or
the BSDs.

## W134. z: Done

Done on 2026-12-12. The maintainer asked on 2026-12-11 for `z` as a
builtin of hail in Go, which runs no script and changes the directory as
`cd` does (D7). The builtin `z` in `interp/builtin_z.go` follows z.sh of
rupa/z at commit d37a763, which `applets/manifest.yaml` pins (D51):
`--add`, `--complete`, `-c`, `-e`, `-h`, `-l`, `-r`, `-t` and `-x`, the
data file `~/.z` (D116 moved it), `_Z_DATA`, `_Z_MAX_SCORE`, `_Z_EXCLUDE_DIRS`, `_Z_OWNER`,
the aging of the ranks and the matching rules. `interp/zawk.go` holds the
rules of awk that z.sh depends on.

The maintainer chose on 2026-12-12 that the key `z: true` of `config.yaml`
turns `z` on, so that it is off by default. It then sets the completion of
z.sh, and `BeforePrompt` records the working directory before each prompt,
in Go, as the hook that z.sh adds to `PROMPT_COMMAND` does. The hook reads
`_Z_NO_PROMPT_COMMAND` and `_Z_NO_RESOLVE_SYMLINKS` before each prompt,
where z.sh reads them once. The builtin writes the list of `z -l`, the help
of `z -h` and its messages to the standard error, as the function `_z` of
z.sh does. The maintainer chose this on 2026-12-12. hail makes no alias
`z='_z 2>&1'`, which sends them to the standard output in bash, so
`_Z_CMD` changes only the help of `z -h`.

`internal/cmd/golden --z` records the answers of `_z` of z.sh under bash
to the 57 cases of `testdata/z/cases.yaml`. `TestZ` of `interp` compares
the builtin with them under Go and TinyGo, and `TestZRecord` tests the
record before a prompt. The session `config-yaml-z` of `app` records two directories on a
terminal and goes back to one.

What is not done:

- A pipe after `z -l`, as in `z -l | less`, takes the list in bash,
  because the alias of z.sh adds `2>&1`. The builtin writes the list to
  the standard error, so the pipe does not take it. Write
  `z -l 2>&1 | less`.
- A working directory that holds `:` breaks the expression of `sed -i` in
  z.sh, and sed then fails or runs other commands. The builtin reads the
  whole directory as the expression.
- A tie in `z -l` sorts byte by byte, as `sort -n` does in the C locale.
  In another locale, `sort` orders ties by the rules of that locale.
- A regular expression that gawk takes and the package `regex` refuses,
  or the other way, gives another answer.

## W135. The files of a system in the browser build: Done

The maintainer asked on 2026-12-11 that the browser build look less
broken. Before, `which cp` found no file, `ls /bin` failed, and `clear`
failed with `'xterm-256color': unknown terminal type.` because the page has
no terminfo database. A hosted shell now writes these files into the file
system of the page when it starts (`app/hostedfs.go`):

- `/usr/bin/hail`, a short text file with mode 0755 that stands for the
  binary of hail.
- A symbolic link to it in `/usr/bin` for each applet of the build, for
  each command of `app.WithApplets`, and for `sh`, `bash` and `rbash`.
- `/bin`, a symbolic link to `usr/bin`, as on a system whose `/bin` is in
  `/usr`.
- `/usr/share/terminfo/x/xterm-256color`, which `app/hostedterminfo.go`
  encodes in the format of tic. It holds the capabilities of
  xterm-256color of ncurses 6.6 that `clear`, `reset`, `less`, `more` and
  hail nano read, and the ones that programs read most often.

The shell writes a file only where none exists, so that a page can give
its own. It opens `/usr/bin/hail` as its binary. The interpreter runs the
applet of a link to a binary that hail holds in memory, as it runs the
applet of a link to the real binary (D48). The checks of the kernel, such
as a file system mounted noexec, do not apply to such a file, because no
kernel runs it.

`TestHostedSystemFiles` and `TestTerminfoEntries` in `app` cover each part
under Go and TinyGo. In the browser, `which cp` printed `/bin/cp`,
`ls /usr/bin` listed 186 commands, and `clear`, `reset`, `less` and hail
nano drew with the entry. W136 gives the page a user.

## W136. A user in the browser build: Done

The maintainer asked on 2026-12-11 for a user in the browser build, named
`user`, with the IDs 1000, and for a `root` user and the usual users and
groups. Before, the owner of each file showed as -1, `$UID` was not set,
and `id` and `whoami` failed with "unsupported operation", because a
process of the browser has no IDs.

- `/etc/passwd` and `/etc/group` hold the users and the groups of
  base-passwd of Debian 12, such as `root`, `daemon`, `bin` and `nobody`,
  and the user `user`. Its group is `user`, with the ID 1000, and it is in
  the groups `audio`, `video`, `plugdev` and `users`. Its home is
  `/home/user` and its shell is `/bin/hail`.
- `Mem.As` of `vfs` gives the files of a `Mem` to another user. A hosted
  shell writes the files of the system as root, through one view, and runs
  as `user`, through another. `/usr`, `/etc`, `/root` and `/tmp` belong to
  root, with the modes of Linux. `/home/user` and the files of the page
  belong to `user`. `user` cannot write to `/etc`.
- `/sbin` is a link to `usr/bin`, and `/usr/sbin` a link to `bin`, as on
  Arch Linux, so that `/usr/sbin/nologin` of `/etc/passwd` names a file.
- `interp.Config.Users` gives the part `Users` of the host to the
  applets, and its IDs to the shell: `$UID`, `$EUID`, `$GROUPS`, `$SHELL`,
  `\u` and `\$` of a prompt, `~`, and the tests `-O` and `-G`. Without it,
  the shell reads the IDs of the process, as before. The tests `-O` and
  `-G` now read the owner of a file in memory on every system.

`TestHostedSystemFiles` in `app` and `TestMemAs` in `vfs` cover each part
under Go and TinyGo. In the browser, `id` printed
`uid=1000(user) gid=1000(user) groups=1000(user),29(audio),44(video),46(plugdev),100(users)`,
`ls -l /` showed root as the owner of each folder, and `touch /etc/x`
failed with "Permission denied". The times that `ls -l` shows are in UTC,
because the page sets no time zone.

## W137. The applet awk, on goawk: Done

The maintainer decided on 2026-12-12 that `awk` is an applet that runs
GoAWK, the module `github.com/benhoyt/goawk`, and that it does not have to
give every answer of GNU awk. "awk" in [APPLETS.md](APPLETS.md) holds the
decision and the differences.

- `applets/awk` parses the flags with ox and gives GoAWK the standard
  files, the environment and the file system of the invocation.
- `system()`, `cmd | getline` and `print | cmd` are off, because GoAWK
  starts a command with `os/exec`. They need a hook in GoAWK to run
  through the runner of the invocation. W146 turns them on.
- The manifest gives `awk` the tier 3 and the reference GNU awk 5.4.1.
  The applet does not print the version line of GNU awk.

The 61 cases in `testdata/applets/awk.yaml` that run pass under Go and
TinyGo against the answers of GNU awk 5.4.1. Ten more record a difference
and are skipped. `TestOwnAnswers` checks the messages of the applet where
it differs.

## W138. The applet sed, on Go.Sed: Done

The maintainer asked on 2026-12-12 for `sed` as an applet, in
`applets/sed`, on the engine of Go.Sed (`github.com/rwtodd/Go.Sed`), which
need not match GNU sed in every case. On the same day the maintainer
decided that hail keeps a copy of the package `sed` of Go.Sed, under the
MIT license, in `applets/sed/internal/gosed`, and changes it there with the
package `regex` of hail. APPLETS.md, in the section "sed", gives the design
and the differences from GNU sed 4.10.

- The applet reads its flags with ox, and its files, `-f` and `-i` through
  the invocation. The copy of Go.Sed runs the script.
- The copy reads POSIX expressions through the package `regex` of hail,
  with the flags `I` and `M`, the last expression for `//`, and the
  replacements of GNU sed: `&`, `\1` to `\9`, `\n`, and `\L`, `\U`, `\l`,
  `\u` and `\E`.
- The lexer of the copy no longer runs on a goroutine, so an error with
  more than 128 tokens after it no longer stops the applet for ever.
- `r` and `w` reach their files through the invocation. `--sandbox`
  refuses them, as in GNU sed.
- The copy keeps carriage returns and a last line without a newline,
  follows GNU sed for the text of `a`, `i` and `c`, and ends every file at
  `q` with `-s` and `-i`.
- The maintainer asked on 2026-12-12 for `Q`, `T` and `FIRST~STEP`. The
  copy has them, and a range that ends at a line number before its first
  line now ends after one line, as in GNU sed.
- The maintainer then asked on 2026-12-12 for the exit status of `q` and
  `Q`, as in `q5`, and for `ADDR,+N`. The copy has them. A range now
  follows GNU sed when `N` reads past the line number that starts or ends
  it, and `c` works in a block.
- The maintainer then asked on 2026-12-12 for `ADDR,~N` and `0,ADDR`. The
  copy has them, and the address `\cREc` with another delimiter. With
  `-s` and `-i`, each file now starts the ranges again, as in GNU sed.
- The maintainer then asked on 2026-12-12 for `R`, `W` and `z`. The copy
  has them.
- The maintainer then asked on 2026-12-12 for `e`, `F` and `l`. The copy
  has them, and `-l` sets the length of the lines of `l`. `e` runs
  `sh -c` through the runner of the invocation.
- The maintainer then asked on 2026-12-12 for `v` and the flag `w` of
  `s`. The copy has them. The flags of `s` and the labels of `b`, `t` and
  `T` now end at a closing brace, as in GNU sed.
- The maintainer then asked on 2026-12-12 for the flag `e` of `s` and for
  `-z`. The copy has them.
- The maintainer then asked on 2026-12-12 that with `M` a `.` and a
  bracket that starts with `^` not match a newline, as in GNU sed. The
  package `regex` has the flag `NotNewline` for this.
- The maintainer then asked on 2026-12-12 for `--debug`. The copy prints
  the program and the trace as GNU sed 4.10 does. A block can now have
  no address.
- The maintainer then asked on 2026-12-12 for the escapes `\dNNN`,
  `\oNNN`, `\xHH` and `\cX`, and for a delimiter in a bracket. The copy
  reads an expression as GNU sed 4.10 does, and the escapes give their
  characters in an expression, a replacement, `y` and a text.
- The maintainer then asked on 2026-12-12 for `-E` to hold only for the
  expressions after it, as in GNU sed. The engine takes the number of
  lines at the start of the program whose expressions are basic ones.
- The maintainer then asked on 2026-12-12 to close the remaining
  differences from GNU sed in one chain. A new lexer reads each `-e` and
  `-f` on its own, as GNU sed does. It requires a separator after a
  command, and gives the messages of GNU sed 4.10 with their places in
  bytes. `--posix` refuses the extensions of GNU and warns about the
  escapes of `s`, and so does `POSIXLY_CORRECT` for the warnings. The
  package `regex` has the flags `ParenError`, `ParenOrdinary`, `NoGNUOps`,
  `LimitedOps` and `InvalidDup` for the syntax of each mode. The engine
  takes the pieces of the program in place of the number of lines of
  basic expressions.
- `internal/cmd/appletgolden` now gives the reference its plain name as
  argv[0] when it reads its version, as the cases do. GNU sed names itself
  by argv[0] in its version.

On 2026-12-12 `testdata/applets/sed.yaml` held 370 cases. 366 of them
match GNU sed 4.10 under Go and TinyGo, in memory, through the standalone
binary and through a link to hail. 4 are skipped, for the help, the
version and the usage of hail (D53). Unit tests in
`applets/sed/internal/gosed` cover the replacements, the text of `a`, `i`
and `c`, the long scripts and `r` and `w`, and a test in `regex` covers
the flags of the modes of GNU sed.

The reader of scripts checks the syntax in the order that GNU sed checks
it. It is new code in Go, written from the order of the checks and tested
against the output of GNU sed, and it reads no source of GNU. The
maintainer decided on 2026-12-12 that this does not port code of GNU.

No difference from GNU sed 4.10 is known. Nothing is open.

## W139. Commands and devices that the browser build lacks: Done

The maintainer asked on 2026-12-12 that a command that the browser build
cannot run still be listed in `/usr/bin`, and fail with a message that
names a native build. A user of the page types `ps aux` out of habit.
Before, `ps` failed with `Syscall.Open: O_DIRECTORY is not supported on
Windows`, the text that Go gives on js for a file of `/proc`. `free`,
`pgrep` and `top` failed the same way, `vmstat` printed zeros, and `uptime`
was not found. The maintainer also asked on the same day for `/dev/null`,
`/dev/zero` and the other simple devices. Before, `cmd < /dev/null` failed
with `No such file or directory`.

- A row of `applets/manifest.yaml` with `browser: false` names such a
  command. "Packages and build tags" in [APPLETS.md](APPLETS.md) gives the
  rule. 47 rows have it: the applets `ps`, `top`, `free`, `pgrep`, `pkill`,
  `pidof`, `pmap`, `pwdx`, `vmstat`, `killall`, `fuser`, `sysctl`,
  `dmesg`, `lsmod`, `ipcs`, `ipcrm`, `ip` and its five names, `ionice`,
  `renice`, `chrt`, `taskset`, `nice`, `setsid`, `unshare`, `setarch`,
  `linux32`, `linux64`, `setpriv`, `chroot`, `nohup`, `timeout`, `time`,
  `logger`, `df` and `hostid`, and the names `uptime`, `w`, `who`,
  `users`, `last`, `lsof` and `mount`, which are not applets yet. Each
  failed in the browser on 2026-12-12, or printed nothing true.
- The browser build leaves out the code of those applets. In its place,
  `applets/all/lacking_js.go` adds a command that writes `ps: not
  available in the js/wasm build of hail: try a native build` and ends
  with the status 126. W142 changes the message.
- A hosted shell writes `/dev/null`, `/dev/zero`, `/dev/full`,
  `/dev/random` and `/dev/urandom`, owned by root with the mode 0666 and
  the device numbers of Linux, and the links `/dev/stdin`, `/dev/stdout`,
  `/dev/stderr` and `/dev/fd` to `/proc/self/fd`. The shell reads those
  four names itself.
- `vfs.Mem` gives each memory device of Linux what Linux gives
  (`vfs/memdev.go`). `/dev/zero` and `/dev/full` read as zero bytes,
  `/dev/full` refuses each write with ENOSPC, and `/dev/random` and
  `/dev/urandom` read as random bytes. Any other device reads as an empty
  file and drops each write, as before.

`TestMemDevices` in `vfs` and `TestHostedDevices` in `app` cover the
devices. `TestBrowser` runs `ps aux` and `uptime` in the js build under
node, with Go and TinyGo. In the browser, each of the five devices worked,
and `ps`, `top` and `uptime` gave the message.

Not covered: `uname`, `hostname` and `dnsdomainname` still fail in the
browser with `Uname: unsupported operation`. They could give a system of
the page, as W136 gives a user. W140 does this. The page has no
`/dev/tty`.

## W140. A system in the browser build: Done

The maintainer asked on 2026-12-12 that `uname` and `hostname` report a
system for the page. Before, `uname`, `hostname`, `dnsdomainname` and
`hostid` failed with `Uname: unsupported operation`, because the browser
has no uname(2), and `$HOSTNAME` was not set.

- A host page makes up a system (`pageSystem` in `app/hostedfs.go`), a
  part System of type `applet.NamedSystem`. Its kernel is `Linux`, as the
  files of the page are those of Linux (W135, W136). Its host is `hail`,
  its machine `wasm32`, the release of its kernel the version of hail, and
  its version `#1 hail in a web page`. So `uname -a` prints
  `Linux hail 0.1.0 #1 hail in a web page wasm32 GNU/Linux` in the build of
  v0.1.0. `nproc` counts the processors that Go counts.
- The page writes `/etc/hostname` and `/etc/hosts`, as the installer of
  Debian 12 writes them for the host `hail`. `hostname -f` prints `hail`,
  `hostname -i` prints `127.0.1.1`, and `hostid` prints `007f0101`, as it
  does on such a system.
- `interp.Config.System` gives the part to the applets. The shell takes the
  name of the host from it too, for `$HOSTNAME` and `\h` of a prompt. A
  nested shell gets the same part.
- `hostid` works in the browser now, so its row of the manifest lost
  `browser: false` (W139).

`TestHostedSystem` in `app` and `TestNamedSystem` in `applet` cover it,
under Go and TinyGo. In the browser, each command printed what this item
says, and a prompt of `\u@\h:\w\$ ` showed `user@hail:~$`.

## W141. The version of hail in a program that embeds it: Done

The usql session found on 2026-12-12 that the demo of usql-site, which
embeds hail v0.1.1, printed the version of usql-site as the release of the
kernel in `uname -a` (W140). The maintainer asked for a fix on the same
day.

`app.version()` and `applet.Version()` took the version of the main module
of the build. In the program of hail, that module is hail. In a program
that embeds hail, such as usql, it is the embedding program. So there
`hail --version`, `$HAIL_VERSION`, the `--version` of each applet and the
release of the kernel of the page all named the version of that program.

`applet.Version()` now takes the version of the module
`github.com/xo/hail`, from the dependencies of the build when hail is not
the main module, and from its replacement when a `replace` replaces it. A
replacement by a directory has no version, so it gives `(devel)`.
`app.version()` calls it. TinyGo does not record a `replace`, so a TinyGo
build gives the version that the embedding program requires.

`TestModuleVersion` in `applet` covers it, under Go and TinyGo. A small
program that embeds hail found hail in the dependencies of its build, with
Go and with TinyGo. hail and a standalone applet still give the version of
hail.

## W142. The message of a command that the browser build lacks: Done

The maintainer asked on 2026-12-12 that a command that the browser build
lists and cannot run write `hail: <name>: command not available in
$GOOS/$GOARCH build`, for consistency (W139). Before, `ps` wrote `ps: not
available in the js/wasm build of hail: try a native build`.

`addLacking` in `applets/all/lacking_js.go` now writes `hail: ps: command
not available in js/wasm build`, and still ends with the status 126. The
message names the command as the manifest lists it, even when the user
types its path, such as `/usr/bin/ps`. `TestBrowser` in `app` runs `ps` and
`uptime` under Node and checks the message.

## W143. A commented config.yaml, z in the browser build, and shopt hailz: Done

The maintainer asked on 2026-12-12 that hail write its configuration file
as usql does, that the browser build turn on z, and that an option of
`shopt` turn on z. D59 holds the rules. The usql session asked on the same
day for z in the demo of usql.app, which embeds hail.

- `env/defaults/config.yaml` is the default file, with every key commented
  out and set to its default, and the section `nano`. `env.DefaultConfig`
  returns it.
- `createConfigDir` in `app/configdir.go` makes the directory and writes
  the file, when the directory does not exist. `startup.config` calls it
  before it reads the file.
- A page reads `config.yaml` through its files. `env.LoadFS` gives ox the
  files with `ox.ConfigFS`, which ox v0.10.2 added at the request of hail.
  hail moved from ox v0.9.1 to v0.10.2.
- `pageConfig` in `app/hostedfs.go` writes
  `/home/user/.config/hail/config.yaml` with `z: true`, owned by the user
  of the page.
- `shopt -s hailz` and `shopt -u hailz` turn z on and off, with its
  completion and the record of directories. `EnableZ` sets the option.
  Every build takes the name, and a build that holds an applet also lists
  it. `interp.IsShopt` now takes whether the build holds an applet.

Tests:

- `TestDefaultConfig` in `env` makes sure that the default file sets
  nothing, and that it holds each key of `Config`.
- `TestCreateConfigDir` in `app` covers the first start, the modes, and a
  directory that exists.
- `TestHostedConfig` and `TestHostedConfigOwn` cover the file of a page,
  its owner and its modes. They also cover z in the shell of the page, and
  a page that gives its own file.
- `TestShoptHailz` and `TestShoptHailzListed` in `interp` cover the option.
- The transcript `complete-file` of the terminal tests now lists the
  `.config` directory that the first start makes in the home directory.

## W144. The dependencies on 2026-12-15: Done

The maintainer asked on 2026-12-15 to update every dependency before the
release v0.1.4.

- magic moved from v0.10.3 to v0.10.4, which follows file at commit
  10b79dc6. The reference of the applet `file` moved to that commit too
  (D51). The answers of file to the cases did not change.
- transit and its modules `grammars/bash` and `styles` moved from v0.8.2
  to v0.9.0. The bundled styles in `repl/bundled.go` name v0.9.0.
- go-runewidth moved to v0.0.33, klauspost/compress to v1.21.0,
  `golang.org/x/crypto` to v0.61.0, `golang.org/x/sys` to v0.51.0,
  `golang.org/x/tools` to v0.54.0 and `golang.org/x/mod` to v0.44.0.
- In the module `test`, cdproto moved to v0.161.8.

The probe passes under Go and TinyGo, as rule 13 of AGENTS.md asks after a
change to the version of transit.

## W145. A resize of the console before the keys: Done

`TestHostedAppletTerminal` failed under TinyGo in CI on 2026-12-16. Its
applet read the Enter key that the test typed after a resize of the
console, and found no resize. `consoleSession.Next` in `app/hostterm.go`
waits for the keys and for a resize in one `select`. When the read of the
keys ended before the `select` started, both were ready, and `select`
picked one at random. Under TinyGo each goroutine is a thread, so the read
often ended first.

`Next` now gives a resize that waits before the keys of the same read, and
gives the keys at the next call. `TestConsoleSessionResizeFirst` in `app`
resizes the console and types a key 100 times. Before the fix, it failed
under TinyGo on the seventh pass.

## W146. A copy of GoAWK, and the commands of awk: Done

The maintainer decided on 2026-12-18 that hail keeps a copy of GoAWK, with
the hook `Config.Exec` of benhoyt/goawk#329, and follows the commits of
GoAWK (D60). The copy turns on `system()`, `cmd | getline` and
`print | cmd` in the applet awk.

- `applets/awk/internal/goawk` holds the packages of GoAWK v1.33.0 that the
  applet uses, their tests and `LICENSE.txt`. `upstream.txt` names the
  commit. go.mod no longer names the module.
- The copy has no `os/exec` and no default of the operating system. A
  `Config` with no `Exec` runs no command, and `Config.Now` gives the
  clock to `srand()`. `host_test.go` gives the tests of GoAWK the parts of
  the operating system. Five places in the tests of GoAWK changed: the
  cases of `ShellCommand`, the test of the streams of `os/exec`, the test
  of `os.Root` under TinyGo, and two lines that failed `go vet`.
- The applet runs each command as `/bin/sh -c LINE` through the runner of
  the invocation, and gives the status of GNU awk. Four cases of
  `testdata/applets/awk.yaml` run commands, through a shell in memory, in
  place of two cases that were skipped. `TestCommandStatus` checks the
  status of an exit and of a signal.
- `appletvet` checks the copy, with exceptions for `reflect`, a
  `*rand.Rand` of each run, and the goroutine of a command of a pipe.
- `contrib/goawk.sh` lists and applies the new commits of GoAWK.
  CONTRIBUTING says when to run it.

The tests of the copy and of the applet pass under Go. The tests of the
applet pass under TinyGo. Under TinyGo, four cases of `TestInterp` of the
copy fail on the format of NaN and on `%c` of 256. That code is the same as
in the module. A script under hail gives the same answers as GNU awk for
each form of command, its exit status and a signal.

## W147. Errors, directories and functions of GNU awk in awk: Done

The maintainer asked on 2026-12-18 for two groups of work on the applet
awk. The first group makes the applet answer as GNU awk where it differed.
The second adds the functions of GNU awk that scripts use most. Each change
in the copy of GoAWK has a comment that starts with `hail:` (D60).

- An error at run time names its line and the input, as in
  `awk: cmd. line:3: (FILENAME=- FNR=1) fatal: division by zero attempted`.
  `internal/compiler/lines.go` in the copy keeps the line of the first
  opcode of each statement. `execute` reads it only when it returns an
  error, through `atLine`. A `defer` in `execute` made each call of a
  function of the program use more stack, and under TinyGo the test of
  the limit on the depth of calls ran out of stack.
  `interp.Error` gains `Line`, `Input` and `Unwrap`.
- A directory operand gives the warning of GNU awk and is skipped, through
  the new `Config.SkipOperand`.
- `%c` of a number out of the range of a byte converts through `int64`, so
  Go and TinyGo give the same byte.
- `gensub` is a builtin of the copy, because its first argument can be a
  regular expression. A third argument that is not "g" and less than 1
  gives the warning of GNU awk through the new `Config.Warning`.
- `strftime`, `systime`, `mktime`, `and`, `or`, `xor`, `compl`, `lshift`
  and `rshift` are Go functions of `Config.Funcs`, in
  `applets/awk/gawk.go`. They read the clock and the zone of the
  invocation, and `strftime` uses `applets/internal/date`.

Three cases of `testdata/applets/awk.yaml` that were skipped and 28 new
cases run against GNU awk 5.4.1. The sign of NaN still differs between Go
and TinyGo, as GoAWK marks it.


## W148. ip on macOS and the BSD systems: Done

On 2026-12-19 a maintainer found that `ip a` and `ip r` on macOS failed
with `Cannot open netlink socket: Operation not supported`, and chose that
`ip` read the routing socket there. Only Linux has rtnetlink.

- `applet/netconfig_bsd.go` gives NetConfig to macOS, FreeBSD, NetBSD,
  OpenBSD and DragonFly BSD. It reads the links and their addresses, the
  routes, and the caches of ARP and of the neighbors of IPv6 through
  sysctl, with `golang.org/x/net/route`, a new module of go.mod. It
  decodes the counters and the state of each link from the structs of
  `golang.org/x/sys/unix`. On macOS it reads the state of the carrier with
  the ioctl `SIOCGIFMEDIA`, as `ifconfig` does for its status. It changes
  nothing: a change, `ip rule` and a namespace fail as before.
- `applet/netconfig_route.go` turns each object into the numbers of Linux
  that `ip` prints. It follows iproute2mac, which runs `ip` on macOS, where
  iproute2 has no answer: a link with an address of 6 bytes is Ethernet,
  a tunnel is `link/none`, and an entry of the ARP cache is a neighbor and
  not a route. A route of a local address, of broadcast or of multicast
  goes to the table `local`, as on Linux. A route of macOS bound to a
  link, which repeats a route that is not bound, is left out. Each
  address is permanent, with no end to its lifetime.
- `netconfig_route_test.go` runs the conversion on a dump of a Mac, on
  every system. `netconfig_bsd_test.go` reads the kernel on macOS and the
  BSD systems.

On 2026-12-19, `ip a`, `ip r`, `ip n` and `ip -s link` in the VMs of
macOS 15, FreeBSD 14.5 and NetBSD 11.1 gave what `ifconfig`,
`netstat -rn`, `netstat -ibn`, `arp -an` and `ndp -an` gave there. The
runs found three faults, now fixed:

- macOS leaves an old number of an error in each entry of the ARP cache.
  The part read that as a failed message and dropped the entry, so `ip n`
  was empty.
- FreeBSD dumps the caches of neighbors of one family at a time, and
  refused a dump of every family with `EINVAL`.
- `golang.org/x/sys/unix` holds struct if_data of FreeBSD 10, whose
  counters have the size of a long. FreeBSD 11 and later have counters
  of 64 bits, so `netconfig_freebsd.go` holds that struct itself.

OpenBSD and DragonFly BSD have no VM, and the part has not run there.
DragonFly BSD does not build hail, because of `vfs`.

## W149. The applets on macOS and the BSD systems: Done

On 2026-12-19 a maintainer asked for a run of every applet in the VMs of
macOS 15, FreeBSD 14.5 and NetBSD 11.1, through `appletgolden -check` and
the links of one build of hail. The run found seven faults, now fixed:

- A link opened with `O_NOFOLLOW` fails with `ELOOP` on Linux and
  OpenBSD, with `EMLINK` on FreeBSD and DragonFly BSD, and with `EFTYPE`
  on NetBSD. `vfs` gave only `ELOOP` the meaning of a link, so `ls ld`, of
  a link to a directory, failed. `vfs/os_nofollow_unix.go` turns the other
  two into `ELOOP` when the path is a link.
- `link()` on macOS and the BSD systems follows a symbolic link, so `link`
  and `ln` made a hard link to its target. `vfs/os_link_bsd.go` calls
  `linkat` with no flags, which links the link itself, as on Linux.
- `stat -f` and `df --output=fstype` failed, because `vfs` had no Statfs
  there. A file of each system reads `statfs` or `statvfs1`. These systems
  name the kind of a file system, such as `apfs`, `ufs` or `ffs`, and the
  new field `TypeName` of `vfs.Statfs` holds that name.
- NetBSD lets `read` take the raw entries of a directory. So `sed`,
  `sort`, `xxd`, `dd`, `csplit`, `dircolors`, `file -f`, `find
  -files0-from` and `tree --fromfile` printed them. On NetBSD
  `Invocation.OpenFile` gives a directory opened to read a `Read` that
  fails with `EISDIR`, as on Linux.
- `flock --fcntl` needs `F_OFD_SETLK`, which only Linux has. These systems
  take the lock of the process with `F_SETLK`. That lock ends when any
  descriptor of the file closes, and does not conflict with another lock
  of the same process.
- `mv --exchange` calls `renamex_np` with `RENAME_SWAP` on macOS. FreeBSD
  and NetBSD have no such call, and the option fails there as before.
- `fallocate` uses `F_PREALLOCATE` and `F_PUNCHHOLE` on macOS,
  `posix_fallocate` and `fspacectl` on FreeBSD, and `posix_fallocate` and
  `fdiscard` on NetBSD. FreeBSD has no way to keep the size, so `-n`
  fails there. FFS of NetBSD refuses `posix_fallocate`, so `fallocate`
  fails there unless the file system takes it.

A second run on the same day found no new failure. The cases that still
fail there differ for reasons that the cases do not cover: the size and
the link count of a directory, the block size, the name of the file system,
the order of the entries of a directory, the group `wheel` of a new file,
and the cases that need a terminal, which `appletgolden` opens only on
Linux.

## W150. The applets on Windows: Done

On 2026-12-19 a maintainer asked for the same run on Windows 11, after
W149. The first run failed 1278 cases. The faults, now fixed:

- An applet that runs as a whole process takes its working directory and
  its path variables in the forms of MSYS, such as `/c/Users`, as the shell
  does (D36). It gives a child the forms of Windows. `applet/winpath.go`
  converts them. A search of `PATH` tries the extensions of `PATHEXT`, and
  a file without one runs when it starts with `#!` or `MZ`, as in Cygwin.
- Windows does not remove or rename a file that is open. `gzip`, `bzip2`,
  `xz`, `dos2unix` and `sed -i` now close the input first.
- `vfs` turns the errors of Windows into the numbers of Unix, as Cygwin
  does. It reads link targets with forward slashes, removes and renames a
  read-only file, and sets the times of a link itself for `touch -h`.
- `vfs.OpenDir` works on Windows, on `os.Root`. It opens a directory
  through its parent, because `os.OpenRoot` does not let another handle
  remove the directory, and `rm -r` failed.
- `vfs.FileID` gives the identity of a file, its device and inode, and
  its number of links. On Windows it reads the serial number of the volume
  and the index of the file. `ls -RL`, `tree -l`, `du`, `cp` into itself,
  `find`, `pwd`, `tail -F` and the walk of the applets find loops and hard
  links with it. `vfs.SameFile` uses it.
- `vfs.Statfs` works on Windows, for `df` and `stat -f`.
- On Windows a directory opened to read gives `EISDIR` on a read, as on
  NetBSD in W149.
- `chown` and `chgrp` with an empty owner changed nothing but failed,
  because Windows gives no owner. They now report the ownership as kept.
- `chmod -L` changed a link that the walk followed through its parent,
  which fails with `ELOOP`. This was a fault on every system when `chmod`
  ran as a whole process. It now changes the file by its path, as `chown`
  does.
- `mv` of a directory into itself fails with `EINVAL` before the rename.
- `pgrep -F` and `sync` work without locks and without a handle to write.

The cases have a new field `skiprealos`, which skips a case on a real
folder of one system and keeps its run in memory. 449 cases skip on
Windows. They need what Windows lacks: the modes, block counts and owners
of Unix, signals, sessions, nice values, file locks, named pipes, the
attributes of ext2 and `/bin/sh`. Some depend on the sorted order of NTFS.
The last run passed 8137 cases and failed none.

Left for later:

- `ls`, `stat` and `tree` could show the modes that Git Bash shows, with
  the execute bit from the extension or the first line of a file.
- `fallocate` has no version for Windows.
- A program without an extension that is not a script cannot fall back to
  `/bin/sh` on Windows.

## W151. The applets column, colrm, look and rename: Done

A maintainer asked on 2026-12-19 for `column`, `colrm`, `look` and
`rename` of util-linux 2.42 as applets, in `applets/column`,
`applets/colrm`, `applets/look` and `applets/rename`. APPLETS.md, in the
section "column, colrm, look and rename", gives the tiers, the layout of
`column -t` and the ways in which the applets differ from util-linux.

- `column` fills columns, or rows with `-x`, and makes tables with `-t`,
  `-J` and `-K`. It takes `-s`, `-o`, `-c`, `-n`, `-N`, `-R`, `-H`, `-T`,
  `-W`, `-E`, `-O`, `-d`, `-e`, `-l`, `-L`, `-m`, `-S` and
  `--wrap-separator`. The last of `-t`, `-x`, `-K` and `-J` sets the mode,
  as in util-linux.
- `colrm` counts a tab to the next stop of 8 and a backspace as one column
  back, as util-linux does.
- `look` searches with the binary search of 4.4BSD. Without a file it
  reads the file of `WORDLIST`, or `/usr/share/dict/words`, through the
  file system of the invocation.
- `rename` renames through the file system of the invocation. The rename
  of Go refuses a directory as the new name, so the applet gives the
  errors of rename(2), and replaces an empty directory as rename(2) does.
- `applets/internal/ulopt` holds the parts that the four share: the
  message of a wrong flag, and the numbers of `strtoul`.

`appletgolden -fuzz` now knows `column`, `look` and `rename`. On
2026-12-19 the four files of cases held 296 cases. 9000 random runs of
each of the three, on three seeds, differed from util-linux in three ways
only:

- `--=`, which glibc reads as an abbreviation of every long flag.
- `-C`, which the applet does not take.
- A rename to or from `/`, whose error depends on the file systems of the
  host.

## W152. The applets envsubst, sponge, ts, uuencode and uudecode: Done

On 2026-12-19 a maintainer asked for five applets. `envsubst` and `sponge`
went into the list `other` of the manifest, as tier 1. `ts`, `uuencode`
and `uudecode` moved from later to tier 2. Each reads its standard input,
so each has the job `stdin` (D29, W83).

- `applets/envsubst` follows envsubst of GNU gettext-runtime 1.0. The new
  reference `gettext` of the manifest names it.
- `applets/sponge` follows sponge of moreutils 0.70. It writes into the
  file itself, and not through a temporary file and a rename.
- `applets/ts` follows ts of moreutils 0.70. It reads the clock of the
  invocation, and reads the timestamps of `-r` with its own rules in
  place of Date::Parse of Perl. APPLETS.md lists where the two differ.
- `applets/uuencode` holds `uuencode` and `uudecode`, which follow GNU
  sharutils 4.15.2. They read their arguments as AutoOpts does, and read
  no `.sharrc`.

moreutils prints no version, so `appletgolden` names the release that
the manifest pins in the golden files of `sponge` and `ts`. The goldens
came from the programs of Arch Linux on the host: gettext 1.0-2,
moreutils 0.70-1 and sharutils 4.15.2-6. The 153 cases pass in memory
under Go and TinyGo. Through the standalone binaries and the links to
hail, 152 pass and one case of `sponge` skips, because root can write a
file of mode 444.

## W153. The applets unzip and zip: Done

On 2026-12-19 a maintainer asked for `unzip` and `zip` as applets on
archive/zip of Go. They follow Info-ZIP UnZip 6.00 and Info-ZIP Zip 3.0.
`unzip` moved from tier Later to tier 3, because Go reads the format.
`zip` is a new name in the list `other`. Both are in the package
`applets/zip`. "unzip and zip" in [APPLETS.md](APPLETS.md) gives the
design and the differences from Info-ZIP.

- `unzip` lists, tests and extracts, with `-l`, `-v`, `-Z`, `-Z1`, `-t`,
  `-p`, `-d`, `-o`, `-n`, `-q`, `-j`, `-x` and the wildcards of Info-ZIP.
  An extraction never writes outside its folder, and never writes through
  a symbolic link of the archive, as `tar` does.
- `zip` adds, replaces, updates and deletes members, with `-r`, `-j`,
  `-q`, `-0` to `-9`, `-x`, `-m`, `-u`, `-f`, `-@`, `-d`, `-y`, `-D` and
  `--out`.
- Under D63, `zip` writes the bytes of Go. The cases of `zip` write the
  archive outside the working folder, with `../a.zip` or `--out`, so that
  the golden answers hold no bytes of an archive. Info-ZIP Zip 3.0 wrote
  the archives of the cases of `unzip`, so the cases check that the
  applet reads them. A unit test runs Info-ZIP on a real folder, when it
  is on `PATH`, and checks the round trip in both directions.
- `appletgolden` reads the version of Info-ZIP with `-v`, because Info-ZIP
  reads `--version` as a group of short flags. `appletgen` gives the lines
  `UnZip 6.00` and `This is Zip 3.0`.

## W154. who, users, pinky, uptime and w: Done

`who`, `users` and `pinky` follow GNU coreutils 9.12. `uptime` and `w`
follow procps-ng. Each was Later in the manifest, and is now tier 2. The
section "utmp and the sessions of systemd-logind" of
[APPLETS.md](APPLETS.md) gives the design.

- `applets/internal/utmp` reads the records of the utmp file of glibc and
  the sessions of systemd-logind. It applies the rules of gnulib to the
  default file: it drops a user process that no longer runs, and adds a
  record of the boot when the file has none.
- `applets/who` holds `who`, `users` and `pinky`. `applets/uptime` holds
  `uptime` and `w`.
- The cases of `who`, `users`, `pinky` and `w` give a utmp file of their
  own. Their golden answers come from GNU coreutils 9.12 and from
  procps-ng 4.0.8 with `-any`. The host has 4.0.8, and `src/w.c` is the
  same in 4.0.7. `uptime` has no cases, because its answer depends on the
  time up of the host. Its unit tests give it a `/proc` in memory.
- The unit tests hold what the references wrote in a namespace of mounts,
  with fixed files over `/proc/uptime`, `/proc/loadavg`, `/run/utmp`,
  `/run/systemd/sessions`, `/dev/pts`, `/etc/passwd` and `/home`.

What differs from the references:

- `uptime -c` takes the time up from `/proc/uptime`, and procps-ng from
  `CLOCK_BOOTTIME`.
- `who --lookup` and `pinky` do no lookup of the name of a host.
- `pinky` and `w` read `/etc/passwd` only, with no NSS.
- When a session of systemd-logind has no file, `w -t` prints a login
  time of 0, where procps-ng prints a number that it did not set.
- A usage error of `uptime` and `w` prints a line that names `--help`, and
  not the whole help.

## W155. The applets pstree and lsblk: Done

Both rows of the manifest had the tier Later. `pstree` now has the tier 2
and follows psmisc 23.7. `lsblk` has the tier 3 and follows util-linux
2.42. Neither is in the browser build. "pstree and lsblk" in
[APPLETS.md](APPLETS.md) says what each does and what is off.

- `pstree` reads `/proc` with the reader of the applet `ps`. It draws the
  default tree with the merged children, as in `2*[sleep]`, and supports
  `-a`, `-c`, `-g`, `-l`, `-n`, `-p`, `-s`, `-T`, `-u`, `-A`, `-G`, `-U`,
  and a process ID or a user as the operand.
- `lsblk` reads `/sys/block`, `/sys/dev/block`, `/proc/self/mountinfo` and
  `/proc/swaps`, with the properties of udev. It supports the default
  columns, every column of `-o` and `-O`, `-a`, `-b`, `-d`, `-D`, `-e`,
  `-f`, `-i`, `-I`, `-J`, `-l`, `-m`, `-n`, `-N`, `-p`, `-P`, `-r`, `-S`,
  `-t`, `-v`, `-y`, `-z`, `--sysroot` and device operands. The names of
  the types of partitions came from util-linux.
- `applets/pstree/testdata/proc` holds a `/proc` of 77 entries.
  `applets/pstree/testdata/caseNNN.out` holds what psmisc printed with it
  mounted on `/proc` in a namespace of a user, for 112 cases.
- `applets/lsblk/testdata/sysroot.yaml` holds a system with SATA, USB,
  NVMe, RAID, LUKS, LVM, loop, DVD, zram and RAM disks.
  `applets/lsblk/testdata/caseNNN.out` holds what `lsblk --sysroot` of
  util-linux printed with it, for 107 cases.
- The cases in `testdata/applets` hold the errors and the systems with no
  devices. Their answers do not depend on the host.

Left for later: the flags of each applet that "pstree and lsblk" lists as
not supported.

## W156. Compression in bzip2, xz and lzma, and gzip under D63: Done

On 2026-12-19 a maintainer asked that `bzip2`, `xz` and `lzma` compress,
and that `gzip` leave tier 3 under D63. The rows `gzip`, `bzip2`, `xz`,
`lzma`, `unlzma`, `lzcat` and `xzcat` are now in tier 2.

- `bzip2` follows bzip2 1.0.8. The package `applets/bzip2` holds `bzip2`,
  `bunzip2` and `bzcat`, with the passes of the flags, the messages and
  the statuses of bzip2.c. It compresses with
  `github.com/dsnet/compress/bzip2`, which is under the BSD license.
- `xz` and `lzma` follow XZ Utils 5.8.5. They compress with
  `github.com/ulikunitz/xz`, and the applet writes the container of `.xz`
  itself, with the checks none, CRC32, CRC64 and SHA-256 and
  `--block-size`. The raw format reads and writes LZMA2 with the preset.
  `xz --list` reads the index of each stream from the end of the file, and
  writes the table, the table of `-v` and the lines of `--robot`.
- `gzip` compresses as before. `gzip -lv` now writes the method, the check
  and the time, `-q` hides the heading and the totals of `-l`, and the
  last of `-q` and `-v` wins, as in GNU gzip.
- `applettest.RoundTrip` runs the reference when it is on the path. Each
  package checks that the reference reads what the applet writes, and
  that the applet reads what the reference writes.
- The golden answers hold no compressed bytes of the applets, except for
  no data, where the bytes are the same. The cases that decompress hold
  bytes that the applet wrote.

docs/APPLETS.md, under "Compressors", lists what differs from the
references. The module of `xz` and the copy of the writer of `bzip2` build
and run under TinyGo.

Left for later:

- `xz -lvv`, which reads the header of each block.
- The chains of filters of `xz`, such as `--x86` and `--lzma2=dict=`.

On 2026-12-19 the maintainer decided that hail copies only the writer of
`github.com/dsnet/compress/bzip2` and drops the module, because the module
is not maintained. Its only tag is from 2019. The copy is in
`applets/bzip2/internal/bzip2w`, at commit 39efe44ab707, with the license
of dsnet. It holds the writer, the transforms and the prefix encoder, and
not the reader. Each change of hail in it has a comment that starts with
`hail:`, and the copy does not follow the module. Its tests write with the
copy and read with `compress/bzip2`.

## W157. wget, nc and netcat: Done

The applets `wget`, `nc` and `netcat` reach the network. Before W157, the
host gave an applet only connections that write, for `logger`. Two new
parts of `Host` hold the network now (D49): `Resolver` looks up the
addresses of a name, and `Sockets` opens connections, listeners and
sockets of datagrams over TCP, UDP and sockets of Unix. Each socket closes
when the context of the applet ends. `inv.TLSClient` starts TLS on a
connection and returns each fault of the certificate of the server.
`inv.ReadInput` reads the standard input until a channel closes, for the
copy of `nc` in both directions.

- `wget` follows GNU Wget 1.25.0. It speaks HTTP/1.1 itself, and keeps the
  files, the exit statuses and the lines of `-nv` and `-S` of wget (D64).
  docs/APPLETS.md lists the flags that are in and out.
- `nc` and `netcat` follow OpenBSD netcat 1.239 of Debian, in connect mode
  and listen mode, over TCP, UDP and sockets of Unix.
- A build by TinyGo on Linux makes the system calls of the sockets itself,
  because the package `net` of TinyGo has no sockets of Unix, no local
  address and no `CloseWrite`. Its `crypto/tls` sends data without TLS, so
  `inv.TLSClient` fails there, and `wget` has no HTTPS. The other builds
  of TinyGo and the WebAssembly builds have no sockets.
- `internal/errtext` gives the text of glibc for the errors of sockets on
  every system, such as "Connection refused".
- The tests of both packages run the reference and the applet against
  servers on 127.0.0.1, and need no other network.

Left for later:

- `wget` has no recursion, no FTP, no cookies and no authentication other
  than Basic.
- `nc` has no proxy, and no options of sockets such as `-T` and `-I`.

## W158. The applet jq, on gojq: Done

The maintainer decided on 2026-12-19 that `jq` is an applet that runs
gojq, the module `github.com/itchyny/gojq`, with the exception to rule 2
of D47 that `awk` has (D62). "jq" in [APPLETS.md](APPLETS.md) holds the
decision and the differences.

- `applets/jq` reads its command line as jq 1.8.2 reads it. It writes
  each value, the colors of `JQ_COLORS` and the messages as jq writes
  them.
- hail imports gojq v0.12.21 and keeps no copy. The options of gojq give
  it the input, the environment and the modules from the invocation. A
  module that the applet loads first hides `now`, `localtime`,
  `strflocaltime` and `strptime` of gojq, which read the clock and the
  zone of the process.
- The manifest gives `jq` the list `other`, the tier 3 and the reference
  jq 1.8.2. `appletvet` allows gojq and `github.com/itchyny/timefmt-go`.

The 143 cases in `testdata/applets/jq.yaml` that run pass under Go and
TinyGo against the answers of jq 1.8.2. Fifteen more record a difference
and are skipped. `TestOwnAnswers` checks the answers of the applet where
it differs, and `TestClock` checks the clock and the zone.

## W159. The applet curl: Done

The maintainer decided on 2026-12-19 that `curl` is an applet with the
flags that scripts use most, over HTTP and HTTPS (D64). Its reference is
curl 8.24.0. Its row in `applets/manifest.yaml` has the list `other` and
tier 3. The section "curl" of [APPLETS.md](APPLETS.md) lists what is in and
what is out.

- `applets/curl` writes each request itself and reads each response with
  `http.ReadResponse` of net/http. It records the bytes of the headers as
  they come, so that `-i` and `-D` write them as the server sent them.
- The applet reaches the network through the part `Sockets` of the host,
  and starts TLS through `inv.TLSClient`. W157 added both for `nc` and
  `wget`. This worktree holds a copy of those files of W157, which must be
  the same when the two merge. `internal/cmd/appletvet` allows them the
  rules network, system and import.
- `internal/cmd/appletvet` allows the functions of net/http that read the
  bytes that an applet hands them, such as `ReadResponse` and
  `ParseTime`. It refuses the client, the transport and their variables.
- `applets/curl/compare_test.go` runs the curl of the host and the applet
  against the same servers of httptest on 127.0.0.1, over HTTP, HTTPS, a
  proxy and a Unix socket. The YAML cases cover the faults of the
  arguments and connections to a closed port. No test needs the internet.
- Under TinyGo the applet speaks HTTP. HTTPS fails with the status 1, as a
  curl built without TLS fails, because the crypto/tls of TinyGo sends the
  data without TLS on a host.

Left for later:

- The certificate of a client, `--cert` and `--key`, needs a field in
  `applet.TLSOptions`.
- HTTP/2, brotli, zstd and the expansion of `{}` and `[]` in a URL.

## W160. Python and Perl as applets: Done

Add `python3`, `python` and `perl` to the module `full`, as D65 decides. On
2026-12-25 they moved to `guests/` in the main module (D76, W225). Each is an `applet.Command` that runs as a copy of hail (D52).

Done on 2026-12-19, with go-python v0.4.0 (pythonwasm2go v0.4.0) and
go-perl v0.4.0 (perlwasm2go v0.3.2):

- `full/main.go` is the package main of the module `full` (W86). The files
  `full/guest_python.go` and `full/guest_perl.go` add each one behind
  its tag, `guest_python`, `guest_perl` or `guests`.
- `full/guests/python` has a front end of its own on the API of go-python.
  The package `cli` of go-python starts each interpreter in the directory
  `/`, and unpacks the standard library into a new directory under the
  temporary directory at each start without removing it. The applet starts
  in the directory of the process, keeps the library in memory at
  `/usr/lib/hail/python3.14`, and adds `-m`, a program on the standard
  input and `-u`.
- go-python has no `subprocess._fork_exec` and no `os.system`, because
  CPython on WebAssembly has no fork. A short program of Python gives
  both through `os.posix_spawn` before the program runs, so that
  `subprocess.run(["ls"])`, `cwd=` and `os.system` work.
- `full/guests/perl` reads the command line of perl in `switches.go`,
  because go-perl keeps its own reader in an internal package. It takes
  the switches of perlrun except `-d`, `-D`, `-u` and `-V`, and the
  variable `PERL5OPT`. The program is the process (`HostProcess`), with
  `fork`, the descriptors of the process and the system logger.
- The tests in `full/` run each one as a copy of the test binary, with
  a limit of time, and compare it with the `python3` and the `perl` of the
  host where they are on PATH. They cover `-c`, a script with arguments,
  the standard input, `-m`, `import json, re, os, subprocess`, `sys.exit`,
  an uncaught exception, `perl -e`, `-ne`, `-lane`, `-F`, `-pi`, `-0777`,
  `-M`, `system`, `exit`, `die`, a signal, and both through the
  shell from a link on PATH. The job `full` of CI builds and tests the
  module on Linux, and vets it for Windows and macOS.

The sizes on Linux on amd64, in MB, for W88:

| Build of `full` | Size | Without symbols |
| --- | ---: | ---: |
| `-tags applets` | 30.42 | 21.50 |
| `-tags applets,guest_python` | 67.45 | 46.69 |
| `-tags applets,guest_perl` | 70.35 | 52.44 |
| `-tags applets,guests` | 107.24 | 77.52 |

Python adds 25.19 MB without symbols, and Perl 30.94 MB. On the same
host, `python3 -c pass` took 0.05 s and 74 MB of memory, and `perl -e 1`
took 0.10 s and 42 MB. Perl unpacks its standard library once for each
user, 38 MB under `~/.cache/go-perl`.

What does not work:

- A child of Python or of Perl does not start through `proc` (D65). Each module
  starts it in its own code, with `os/exec` or `syscall.StartProcess`.
- `python3` has no interactive mode. A command line with no program
  reads the program from the standard input only when that is not a
  terminal.
- `-B`, `-b`, `-d`, `-E`, `-I`, `-O`, `-P`, `-q`, `-R`, `-s`, `-S`, `-v`,
  `-x`, `-W` and `-X` of python change nothing.
- An error of a child in Python gives the numbers of errors of WASI, as
  in `[Errno 44] No such file or directory`, where CPython gives 2.
- subprocess cannot give a child `preexec_fn`, a session, a process group,
  a user, groups or a umask.
- `sys.executable` and `$^X` name the program only when a link named after
  it started it. Under `hail --applet=python3` `sys.executable` is empty,
  and `$^X` names hail.
- perl ends with status 255 for a command line that it refuses, where
  perl gives the value of `errno`, such as 25.
- Perl is not in the builds for 32 bits (D65), and neither of the two is in a
  build of TinyGo or of the browser.

A fix for 32 bits is open upstream as goccy/go-perl#29. When it is in a
release of go-perl, Perl can go into the builds for 32 bits.

## W161. A universal build for macOS in each release: Done

The maintainer asked on 2026-12-20 for a universal build for macOS in each
release. A universal binary holds the code for amd64 and for arm64, and
macOS runs the half for its processor.

- The job `build_for_macos_universal` of `.github/workflows/release.yml`
  runs on a macOS runner after the job `build`. It takes the two archives
  for darwin, joins the two binaries with `lipo`, and archives the result
  as `hail-VERSION-darwin-universal.tar.bz2` with `LICENSE`. Only macOS
  has `lipo`, so this is the one job of a release that does not run on
  Linux.
- The job makes sure that the binary holds `x86_64 arm64` and that it
  prints the version of the tag. It runs the half for arm64, and the half
  for amd64 through Rosetta when the runner has it.
- The release keeps the two archives for darwin. The workflows `APT`,
  `RPM` and `Homebrew` do not read an archive for darwin, so they do not
  change.
- On 2026-12-20 the steps that join and archive ran on Linux against the
  darwin archives of v0.2.0, with `llvm-lipo` in place of `lipo`. The
  universal binary ran in the macOS VM, which is on x86_64. Its half for
  arm64 keeps the ad hoc signature that Go gives it. The next tag runs the
  half for arm64 on the runner.

## W200. An archive changed the mode of a file outside the folder: Done

The applets `tar` and `unzip` had this fault of security. With `-p`, `tar`
set the mode of a folder of the archive at the end of the run. An archive
could hold a symbolic link `x` to a path outside, and then a folder `x/`. The
mode of the folder then went to the file outside. A link `x` that was on the
disk before the run gave the same result, in `tar -p` and in `unzip`.

- `tar` had the fault from v0.1.0 to v0.2.0, and `unzip` in v0.2.0. The
  builds of a release and the packages hold no applets, so they were not
  affected. Only a build with `-tags applets`, with the tag of one of the two
  applets, or from `applets/cmd` was.
- A folder of the archive now replaces a link in its place. `tar` gives a
  mode at the end only to the folder that it found or made. `unzip` leaves
  the mode and the time of a folder that was there before.
- `TestExtractInside` in `applets/tar` and two cases of `unzip` hold it.
- The release v0.2.1 is prepared with this fix alone.

The same review found that `tar` removed a file that the archive holds twice,
as `tar -cf a.tar f f` writes a file with more than one link. `tar` now keeps
it, as GNU tar does.

## W201. debootstrap under hail: Done

On 2026-12-25 debootstrap 1.0.145 installed Debian trixie, with the variant
minbase, into a disk image. hail and its applets ran the script. The tree
was the same as that of a control run without hail. The control run took
228 s, and hail took 250 s. The run found these faults, now fixed:

- `tar` as root gives a file the owner and the set-user-ID, set-group-ID and
  sticky bits of the archive, as GNU tar does. It takes `--same-owner`,
  `--no-same-owner` and `--no-same-permissions`.
- In `tar`, a hard link to a symbolic link is that link too. A file or a
  link replaces an empty folder, and a folder replaces a file.
- `unzip` leaves the mode and the time of a folder that was there before, as
  Info-ZIP does.
- `grep -E` with many simple branches, such as `^a|^b|c$`, was slow. The
  package `regex` compares such branches directly (`regex/texts.go`). A
  search of 56 MB went from 12.6 s to 1.3 s. The whole run took 397 s before
  this change.

One difference was left then. When an archive holds two links with one name, GNU
tar keeps the first and hail kept the last. W328 closed it.

## W202. The applets ar and cpio: Done

`ar` follows GNU binutils 2.47, and `cpio` follows GNU cpio 2.15. Both were
in the tier Later, and are now in tier 3. "ar and cpio" in
[APPLETS.md](APPLETS.md) says what differs.

- `ar.yaml` holds 94 cases and `cpio.yaml` 214. `TestObjects` of `ar` checks
  the table of symbols with a C compiler, when there is one.
- `TestReference` of `cpio` compares the bytes of new archives in all eight
  formats, and extracts each archive with both programs.
- `TestSafe` and `FuzzRead` of `cpio` check that nothing outside the folder
  changes.

Left for later: thin archives, scripts of MRI and `-l` in `ar`, and archives
on another host or on several volumes in `cpio`.

## W203. The applets zstd and lz4: Done

`zstd`, `unzstd` and `zstdcat` follow Zstandard 1.6.0. `lz4`, `unlz4` and
`lz4cat` follow LZ4 1.11.1. "Compressors" in [APPLETS.md](APPLETS.md) says
what differs.

- `github.com/klauspost/compress` was an indirect module and is now a direct
  one. PLAN.md asks a maintainer about it.
- The round trips run both ways for each format and for levels from
  `--fast` to `--ultra -22`. `TestMemory` checks the memory for headers of a
  hostile file.
- On 240 MB of files, zstd took 0.6 s at `-3` and the applet 3.1 s. The
  applet took 0.9 s to decompress, and zstd 0.8 s. These are single runs on
  a busy machine.
- Under Go and TinyGo the tests pass.

W217 holds what is left.

## W204. The applets brotli, lzip, compress and uncompress: Done

`brotli` follows brotli 1.2.1, `lzip` follows lzip 1.26, and `compress` and
`uncompress` follow ncompress 5.0. "Compressors" in
[APPLETS.md](APPLETS.md) says what differs.

- `github.com/andybalholm/brotli` is a new module. PLAN.md asks a maintainer
  about it. Its reader fails on a good stream whose last bytes come in a
  short read, so the applet never gives it a short last piece. `TestChunks`
  covers this. The fault can go to the project of the module.
- The tests of each package run the reference both ways when it is on
  `PATH`. The tests pass under Go and TinyGo.
- hail has two readers of `.Z`. `applets/gzip/unlzw.go` follows GNU gzip and
  `applets/compress/lzw.go` follows ncompress. They differ on damaged data,
  because the references do, so both stay.

W218 holds what is left.

## W205. The wrappers of the compressors, zipinfo and funzip: Done

The package `applets/zwrap` holds nine applets for the scripts of gzip 1.15,
five for those of bzip2 1.0.8 and seven for those of XZ Utils 5.8.5.
`applets/zip` holds `zipinfo` and `funzip` of Info-ZIP UnZip 6.00.
"Compressors" and "zipinfo and funzip" in [APPLETS.md](APPLETS.md) say what
differs. The work also changed other applets:

- `gzip`, `gunzip` and `zcat` read `.Z` files. The first line of `--version`
  is that of GNU gzip.
- `cmp` with `-l` and `-s` is an error. `cmp -s` of a folder gives its
  message. `-q` of `grep` wins over `-c`, `-l` and `-L`.
- `less.Run` takes a filter that gives the text of a file.

Left for later: `gzexe`, `bzegrep` and `bzfgrep`.

## W206. The applet 7z: Done

`7z` follows 7-Zip 26.06. "7z" in [APPLETS.md](APPLETS.md) says what it does
and what differs.

- `7z.yaml` holds 165 cases. `TestReference` checks the round trip both ways
  for 17 sets of switches. It skips when no `7z` is on `PATH`.
- `FuzzRead` reads random data as each type, and `FuzzOpen` as `.7z`.
- `TestLateAttributes` and `TestLinkPlace` check that no mode, time or link
  goes outside the folder of the extraction.
- The review found that an empty answer to "Enter password:" wrote plain
  data and said nothing. `7z` now encrypts with an empty password, as 7-Zip
  does. `TestEmptyPassword` covers it.

W219 holds what is left.

## W207. The applets ssh-keygen, ssh-agent and ssh-add: Done

They follow OpenSSH 10.6p2. "The programs of SSH" in
[APPLETS.md](APPLETS.md) gives the design. The package
`applets/internal/sshkey` holds the keys, `known_hosts`, `authorized_keys`,
the certificates and the client of the agent.

- `applet.Invocation` has the new field `Self`, the command that starts the
  applet as a process of its own. `WatchSignals` and `GuardMemory` serve
  `ssh-agent`, and do nothing for an applet in the shell. PLAN.md asks a
  maintainer about them.
- `TestInterop` of `ssh-agent` runs `ssh-add` of hail and of OpenSSH against
  both agents, and compares the answers.
- The tests pass under Go and TinyGo.

W216 holds what is left.

## W208. The applets scp, sftp and sftp-server: Done

They follow OpenSSH 10.6p2, over SFTP version 3 and over the old protocol of
rcp. `applets/internal/sftp` holds the protocol.

- `TestCompare` of `scp` and `sftp` runs OpenSSH and the applet on the same
  tree. `TestServerReplies` compares the bytes of the answers with
  `sftp-server` of OpenSSH.
- `FuzzServe`, `FuzzClient` and `FuzzSink` give random data to each side.
- The tests pass under Go and TinyGo.

W216 holds what is left.

## W209. The applets ssh and sshd: Done

They follow OpenSSH 10.6p2. `applets/internal/sshconf` reads both
configurations, and `applets/internal/sshpipe` copies a forwarding.

- `applets/ssh` runs against `sshd` of OpenSSH. `applets/sshd` runs each test
  with the applet `ssh` and with `ssh` of OpenSSH.
- On 2026-12-25 a script ran `ssh-keygen`, `ssh-agent`, `ssh-add`, `sshd`,
  `ssh`, `scp` and `sftp` of one build of hail against each other. All 12
  checks passed. A server with a changed key was refused.
- The tests pass under Go and TinyGo. The run on FreeBSD found that the PATH
  of a session lacked `/bin`, where FreeBSD keeps `cat` and `ls`. It holds
  `/bin` now.
- Under TinyGo, a write to a socket whose other side is gone ended the whole
  process with SIGPIPE. `applet/sockets_tinygo_linux.go` and
  `applet/network_tinygo_linux.go` now send with MSG_NOSIGNAL. This also
  fixes `nc` and `logger`.

W214, W215, W216 and W223 hold what is left.

## W210. The process applets on FreeBSD, NetBSD, macOS and Windows

`ps`, `pgrep`, `pkill`, `pidof`, `killall`, `kill`, `pstree`, `pwdx`, `pmap`,
`fuser`, `free`, `uptime`, `w`, `vmstat`, `top`, `renice` and `tail --pid`
read the processes of these systems. "The process commands outside Linux" in
[APPLETS.md](APPLETS.md) gives the design and the limits. The code is there.
This item stays open until W212 holds the results of each system.

- `applet/hostprocs.go` writes the files of `/proc` from what a system
  gives. `procs_freebsd.go`, `procs_netbsd.go`, `procs_darwin.go` and
  `procs_windows.go` hold the calls.
- The files `procdecode*.go` read the structures. They build on every
  system, so their tests run on Linux.

Left for later: threads, sockets in `fuser`, logged-in users outside Linux,
and a part for DragonFly BSD. W220 added the part for OpenBSD.

## W211. The system applets outside Linux, and cygpath

`uname`, `arch`, `hostid`, `df`, `sysctl`, `dmesg`, `setarch` and `lsblk` run
on macOS, Windows and the BSD systems, and Windows has `cygpath` (D73, D74).
"The system commands outside Linux" in [APPLETS.md](APPLETS.md) gives the
tables. The code is there. This item stays open until W212 holds the results
of each system.

- `hostid` on FreeBSD printed a wrong number, because it read the text of
  `/etc/hostid`. It asks the kernel now.
- `dmesg` on NetBSD reads the seven digits after the point of a time.
  `TestMicroseconds` holds the case that 2.2770000 is 2.277 s.
- `go build` for DragonFly BSD failed in `vfs/os_stat_bsd.go`, and works now.
- The rule `init` of `internal/cmd/appletvet` took a function that only the
  code of another system calls for one that only `init` calls. A function now
  counts only when `init` reaches it.

W220 holds what is left.

## W212. Run the applets of W210 and W211 on the real systems

Run the tests of the packages that W200 to W211 changed in each VM of
[VMS.md](VMS.md), and compare each applet with the program of the system.
This table holds the results:

| System | Date | Tests of the packages | Beside the programs of the system |
| --- | --- | --- | --- |
| FreeBSD 14.5 | 2026-12-25 | Pass | `uname`, `df`, `dmesg`, `lsblk`, `ps`, `pgrep`, `pidof`, `pkill`, `pwdx`, `pmap`, `renice`, `fuser`, `free`, `vmstat`, `uptime`, `top` and `setarch -R` agree. `sysctl` shows 7,961 of 7,975 values. |
| NetBSD 11.1 | 2026-12-25 | Pass | `uname`, `df`, `dmesg`, `lsblk`, `ps`, `pgrep`, `pidof`, `pkill`, `pwdx`, `renice`, `free`, `vmstat`, `uptime` and `top` agree. `fuser` says that it cannot read the open files. `setarch -R` fails, because the system has no such setting for a program. `sysctl` lacks the names under `user`, and writes times and averages as FreeBSD does. |
| OpenBSD 8.0 | 2026-12-26 | Pass | `uname`, `df`, `lsblk`, `dmesg`, `ps`, `pgrep`, `pkill`, `pidof`, `pwdx`, `free`, `vmstat`, `uptime` and `top` agree. `fuser` says that it cannot read the open files. `sysctl` shows 39 of 395 names. W220 holds the limits. |
| Windows 11 | 2026-12-25 | Pass | `uname`, `hostid`, `df`, `lsblk`, `ps`, `pidof`, `pwdx`, `renice`, `fuser`, `free` and `uptime` agree with the values of PowerShell. `ssh`, `scp` and `sftp` work with an OpenSSH server on Linux. `cygpath` agrees with Git Bash on 56 of 75 paths, and W220 lists the rest. `pgrep -x ping` does not find `PING.EXE`, and PLAN.md asks about it. `dmesg` is unsupported, and `sysctl -a` prints nothing. |
| macOS | No VM | | |
| DragonFly BSD | No VM | | |

The runs found these faults, now fixed:

- FreeBSD: the `PATH` of a session of `sshd` had no `/bin`, so `cat` and `ls`
  were not found.
- NetBSD: `free` and `uptime` failed, and `vmstat` and `top` showed zeros. The
  kernel gives `vm.uvmexp2` the size 0 when a call asks for its size.
- NetBSD: the uptime and the times of `ps` were wrong. `kern.boottime` holds
  nanoseconds there, and hail read microseconds.

- OpenBSD: `uname -v` did not name the build of the kernel, as in
  `GENERIC.MP#27`.
- Windows: the times of the processors were 0 in `vmstat` and `top`. Windows
  takes only a buffer of whole records.
- Windows: `fuser` complained about a file that the system does not hold,
  such as a file in memory.
- Windows: `ssh`, `scp` and `sftp` ended at once, because Windows has no IDs
  of Unix. hail now takes the user from `USER` or `USERNAME`.
- Windows: a missing socket of `ssh-agent` gave the message for a dead
  network.
- All systems: `tar` deleted a file that the archive holds twice as a hard
  link.

`TestSystemProcs` in `applet` now reads the processes and the counters of the
host, so that a run on each system finds such a fault. The `ssh-keygen` of
NetBSD 11.1 cannot write an encrypted key in the form PKCS8, and fails at
some other steps with keys of its own. The tests skip those steps there.

Checks that a run must also hold:

- FreeBSD: a jail, a user with `security.bsd.see_other_uids=0`, `dmesg` with
  `kern.msgbuf_show_timestamp` at 0, 1 and 2, and `lsblk` with geli, gmirror
  and ZFS.
- NetBSD: `dmesg` with `kern.log_ts_prec` at 0, 7 and 9, and `lsblk` as root
  on wedges.
- Windows: `ps` in Git Bash, Windows Terminal and `cmd`, and `lsblk` without
  the rights of an administrator.
- macOS: that the binary starts, `sudo dmesg`, and the times on arm64.

## W213. The applets rar and unrar: Done

`rar` and `unrar` follow RAR 7.30 of RARLAB, on `compress/rar` of
`github.com/xo/magic` v0.13.0. "rar and unrar" in [APPLETS.md](APPLETS.md)
says what they do and what differs.

- `rar.yaml` holds 158 cases and `unrar.yaml` holds 212.
  `TestReference` checks the round trip both ways for 17 sets of switches. It
  skips when no `rar` is on `PATH`.
- `TestSafe` extracts hostile archives, and `FuzzRead` reads and changes
  random data.
- `TestPrompt` checks that a terminal does not echo a password.

W230 holds what is left.

## W214. A terminal in sshd, and the escape character of ssh

`sshd` refuses a request for a terminal, so `ssh HOST` from a terminal does
not work with it. Open a pseudo-terminal for a session, pass on the size of
the window, and give the session its own process group. Then make the escape
character of `ssh` and a stop with Ctrl-Z work.

## W215. One reader of the key files of SSH

`applets/internal/sshconf/keyfile.go` and `applets/internal/sshkey` both read
private keys. Make `ssh` and `sshd` use `sshkey`. Under TinyGo, `ssh` reads
only an unencrypted key in the form of OpenSSH
(`applets/internal/sshconf/parsekey_tinygo.go`), to keep the signature of
ML-DSA out of its build. `ssh-keygen` and `ssh-agent` hold that code and
build under TinyGo, so the reason is only the time of the build. Measure
that time before the change (W223).

## W216. What the programs of SSH lack

- `sftp`: a line editor, and a SIGINT that ends only one command.
- `ssh-keygen` and `sshd`: lists of revoked keys in the format KRL.
- `ssh-add` and `ssh-agent`: constraints on the destination.
- `ssh-agent`: a check of the user of a client.
- `ssh`: the shared connection of ControlMaster, and compression.
- `sshd`: certificates of users, `~/.ssh/rc` and `PerSourcePenalties`.
- Keys of a FIDO device and PKCS #11, which need hardware or a library.

## W217. What zstd lacks

- `--patch-from` with a search for matches at a long distance. That needs a
  writer of blocks in hail or in the module.
- `--train` and its forms. The package `dict` of klauspost/compress is a
  possible base.
- `-b`, the benchmark, of `zstd` and of `lz4`.

A maintainer says first which of these are wanted.

## W218. What brotli and lzip lack

- `brotli -D`, a dictionary, and a window above 24 bits when it writes. Both
  need work in `github.com/andybalholm/brotli`.
- `lzip`: a search that uses `-m`, and the line of progress.

## W219. What 7z lacks

- Reading PPMd, Deflate64 and the filter for RISC-V, and AES in a zip
  archive.
- Writing BZip2, so also a new `.bz2`. `applets/bzip2/internal/bzip2w` can do
  it from a shared place.
- Volumes, self-extracting archives and the switch `-u`.

## W220. What the system applets lack outside Linux

Done on 2026-12-26: hail reads the processes, the counters and the kernel
messages of OpenBSD. `applet/procs_openbsd.go`, `applet/kernlog_openbsd.go`
and `applet/procdecode_obsd.go` hold the reader. The package `unix` of
`golang.org/x/sys` has no names for most of the tables, so the reader calls
`sysctl(3)` of libc by number, through `unix.Syscall6`. Go sends that one
call to libc on OpenBSD.

What is left:

- The processes of DragonFly BSD. hail has no reader for them, so `ps`,
  `pgrep`, `free` and the others that need one fail there.
- `fuser` on OpenBSD. The kernel gives the device and the inode of each open
  file, of the program and of the root folder of a process, and no path. An
  applet that compares inodes can find the users of a file. The same numbers
  can serve `killall` with the path of a program.
- `sysctl` on OpenBSD reads a fixed table of names and sets nothing. The call
  of the reader of processes can also set a value.
- `lsblk`: swap and ZFS on FreeBSD, the sizes on OpenBSD and DragonFly BSD,
  and the model of a disk.
- `cygpath` on Windows. Git Bash makes the letter of a drive upper case,
  resolves `..`, writes `a//b` with one separator, and gives `NUL` for
  `/dev/null`. hail does none of these. hail also has another root folder,
  `C:\hail`, which is right (D36).
- `hostid` on Windows has no reference. PLAN.md asks about its number.

## W221. Samples from the real systems for the tests

The tests of the parsers of W210 and W211 read samples that were written by
hand, from the source and the headers of each system. Record the same data in
each VM of [VMS.md](VMS.md), and put it in the tests. Remove the names and the
addresses of the host first.

## W222. go vet fails for Windows on 386: Done

`GOOS=windows GOARCH=386 go vet` fails in `proc/proc_windows_test.go` and
`interp/sighub_windows.go`. The status 0xC000013A does not fit an `int` of 32
bits there. No release holds a build for this system.

On 2026-12-27, `go vet ./...` passes for this system, and CI builds hail for it.

## W223. The time of a TinyGo build with the programs of SSH

TinyGo passes the arrays of ML-DSA by value, and LLVM needs minutes for its
signature. The build and the test of `applets/ssh` took 305 s on 2026-12-25,
and of `applets/sshd` 195 s. A build of hail with `-tags applets,noasm` took
1017 s, while two other builds ran. Measure the whole build alone, with and
without the programs of SSH, and make sure that the limits of time in CI hold. If they do not, find out
which code links ML-DSA.

## W224. More systems

Work before 2026-12-24 also planned these parts, and none of them is in
hail: a table of the applets for each system, ports to Plan 9 and AIX, and
the processes of illumos, Solaris and AIX. A maintainer says first which of
them are wanted.

## W225. Every applet in every build: Done

Make every build hold every applet, with Python and Perl, and remove the module
`full` (D76). Run them by default in a shell with the name `hail`.

Done on 2026-12-25:

- `internal/cmd/appletgen` writes the tags `no_applets`, `applet_NAME` and
  `no_applet_NAME`. The manifest has a row for `perl`, `python` and `python3`,
  and the fields `guest` and `bits64`.
- `full/guests` is now `guests`, and the tests of `full/` are in the root.
- `applet_fallback` is on under the name `hail` (`Config.AsHail` in `interp`).
- `test.yml` has no job `full`, and its job `cross` has a job for each system.

The tests cover each name of the shell, a restricted shell, and the lists of
`shopt`. The YAML cases give the same count as before, 3,730.

## W226. An applet that type and command -v can find: Done

Under the name `hail`, an applet runs with no file on `PATH`, and `type cat`
and `command -v cat` still say that there is none (D48, D76). So a script that
asks `command -v python3` first does not use the applet.

The maintainer decided on 2026-12-27 that `type cat` prints `cat is an applet of
hail`, and that `command -v cat` prints the name alone, as for a builtin. This
holds where the shell runs the applet and `PATH` has no file for the name. An
applet that the build does not hold is still not found.

## W227. The users of macOS: Done

macOS keeps most users in Open Directory and not in `/etc/passwd`. On
2026-12-25, `whoami` and `logname` found no name for a normal user, `ls -l` and
`id` wrote numbers for users and for some groups, and `ssh` ended with "No user
exists for uid 501". Ten tests of `applets/ssh` failed for this reason.

`applet/users_darwin.go` now asks the C library after the files, with no cgo.
On macOS 15.8.3, on 2026-12-26, `id`, `groups` and `whoami` gave what the
programs of the system give, `~user` gave the home directory, and the tests of
`applets/ssh`, `applets/id`, `applets/ls` and `applets/chroot` passed.

## W228. TinyGo for WASI with every applet

A build of TinyGo for `wasip1` or `wasip2` holds the shell alone (D76). With
every applet, `wasm-opt --asyncify -Oz` took 31 GB for `wasip1` on
2026-12-25, and with `-no-debug` it went past 12 GB for both targets. The
browser build with its applets fits in the 16 GB of the runner. Find out which
applets cost the most, and whether another level of `-opt` needs less.

## W229. Partial writes of a standalone applet under TinyGo

A standalone applet that TinyGo builds can lose output that goes into a pipe.
So can a link to such a build of hail that another program starts.
A write to a full pipe waits. When the garbage collector of TinyGo stops that
thread with a signal, the kernel returns the part that it wrote. `os.File` of
TinyGo returns this part with no error, and `io.Copy` then stops. Go writes
the rest.

On 2026-12-25 a standalone `ssh` wrote 20,000,000 bytes into a slow pipe. The
build of TinyGo delivered between 1,388,544 and 13,959,168 bytes in six runs,
and gave no message. A link `ssh` to hail lost output in the same way. The
build of Go delivered every byte each time. An applet with one thread is not
known to lose output.

In the shell, an applet writes through `fileWriter` of `interp`, which writes
until every byte is out, and the same test lost nothing. A standalone applet
and such a link write to `os.Stdout`. The
releases hold no native build of TinyGo. The fix is a writer for
`applet.Process` that does what `fileWriter` does. `ProcessRunner` must still
find the `*os.File` in it, to give the file to a child.

## W230. What rar lacks

Done on 2026-12-27:

- `-mt` sets `WriterOptions.Goroutines` of magic. Without it, `rar` takes as
  many goroutines as the processors and the memory allow. 24 files of 1 MB
  pack in a fifth of the time, and one large file in about three quarters of
  it. The archive has the same bytes for every number.
- The switches `-log`, `-lim`, `-mc`, `-oi3`, `-oi4` and `-sc`, and the command
  `i`. "rar and unrar" in [APPLETS.md](APPLETS.md) says what differs from
  RARLAB, and holds the measurements.

What is left:

- `-os` on Windows, which saves the streams of NTFS. magic can write them with
  `CreateStream`. It needs a way to read the streams, and a test on Windows.
- One large file. RARLAB with 16 threads packs it about 10 times as fast. The
  archive of a file of programs is 22 % larger with hail. The work is in magic:
  code the blocks of one file at the same time at the default level, and take
  less memory for each goroutine.
- `-mcd-` or `-mce-` alone, a named filter in a solid archive of RAR 5, and the
  order and the memory of text compression. magic has no option for them.

## W231. shasum and gzcat: Done

macOS has the commands `shasum` and `gzcat`, and scripts for it use them. The
maintainer decided on 2026-12-25 that hail has both. Neither GNU coreutils
nor BusyBox has these names, so they are in the list `other` of the manifest.

Done on 2026-12-25:

- `shasum` follows release 6.04 of Digest::SHA, in `applets/sum`. "shasum" in
  [APPLETS.md](APPLETS.md) says how it works and what differs.
- `gzcat` is a second name of `zcat`, in `applets/gzip`. "Compressors" in the
  same document says what the `gzcat` of macOS does in another way.
- `appletgolden -fuzz` knows `shasum`.

The golden answers come from the reference. CONTRIBUTING.md says how to get
the reference of `gzcat`.

## W232. A slash after the name of a file

hail opens `a/` when `a` is a regular file. `cat a/` of the applet and
`read v < a/` read the file, `echo y > a/` writes over it, and `[ -e a/ ]` is
true. The kernel of Linux refuses this name with "Not a directory", and so do
bash and the reference programs. The path loses the slash before hail opens
it. The namespaces of `vfs` must keep it, and refuse the name when it is not a
folder. Found on 2026-12-25 by a comparison of `shasum` with its reference on
random runs.

## W233. The applet bc: Done

The maintainer decided on 2026-12-25 that `bc` is an applet, with the exception
to rule 2 of D47 that `awk` has (D77). "bc" in [APPLETS.md](APPLETS.md)
holds the design and the differences from GNU bc 1.08.2.

- `applets/bc` holds a grammar for `goyacc`, a small machine, and arithmetic on
  `math/big` that Ctrl-C can stop.
- `appletgolden -fuzz` runs random programs under the applet and under GNU bc.
  In 15,000 runs on 2026-12-25, 7 differed, each in a way that APPLETS.md
  lists or in the messages after a syntax error.

The 142 cases in `testdata/applets/bc.yaml` pass under Go and TinyGo against
the answers of GNU bc. `TestAnswers` checks the answers that differ, and
`TestStop` checks that a stop ends each long operation. On a busy host,
`scale=2000; 4*a(1)` took 0.03 s, and 2.0 s in GNU bc. A loop of a million
additions took 0.14 s, and 0.45 s in GNU bc.

Left for later:

- The suites of BusyBox and toybox did not run with the applet.
- On a terminal, the applet has no editing of lines and no history.

## W234. The dependencies on 2026-12-25: Done

The maintainer asked on 2026-12-25 to update what hail follows.

- magic moved from v0.10.4 to v0.13.0, which follows file at commit
  30349adc. The reference of the applet `file` moved to that commit too
  (D51). file now names values that tabs or semicolons separate, and the
  files of Affinity. No earlier case changed its answer, but for the path of
  the reference in the case `the version`.
- transit and its modules `grammars/bash` and `styles` moved from v0.9.0 to
  v0.14.0. Only the version in `repl/bundled.go` changed.
- ox moved from v0.10.2 to v0.10.3. The help that ox writes for an applet
  now makes the column of the flags as narrow as the longest flag.
- rline moved from v0.19.0 to v0.19.4. On a terminal of eight colors, a
  bright color stays bright. An emoji with U+FE0F takes 2 columns.
- go-runewidth moved to v0.0.34 and `golang.org/x/crypto` to v0.62.0. In the
  module `test`, chromedp moved to v0.24.9 and cdproto to v0.162.7.
- CI moved to wasmtime 52.0.1, wasm-tools 1.264.0 and nFPM 2.49.2, and to
  `actions/cache@v6` and `acifani/setup-tinygo@v3`. The workflows for apt
  and rpm now use the same `actions/checkout@v7` and `actions/setup-go@v7`
  as the others.

The cases `separated values`, `the mime type of separated values` and
`files of Affinity` in `testdata/applets/file.yaml` cover the new rules of
file.

## W235. What the check of the upstreams of the shell left

On 2026-12-25, the commits of brush after 0.5.0, the 20 patches of bash 5.3
and the new releases of the suites of D42 were run against hail. These
differences from bash are left:

- `kill -0 $!` just after `wait` gives 0. bash gives 1. The process that
  holds the place of the job still runs.
- An error in the index of an array, as in `eval 'echo $((a[1+]))'` in a
  function, ends the whole command in bash. hail goes on with status 1.
- `shopt -u globasciiranges` compares code points, and not the order of the
  locale.
- `kill -USR1 $$ $$` runs the trap two times. bash runs it once.

## W236. A smaller build

docs/DESIGN.md tells where the bytes of a build go. On 2026-12-25 the default
build went from 87.99 MB to 87.70 MB, and the build without Python and Perl
from 32.08 MB to 31.78 MB. The changes were a small reader of ELF in place of
`debug/elf`, the package `internal/ptrsort`, and patterns and tables that
applets now make at their first use.

The rest needs other repositories. The sizes are those of copies that were
changed and built, except where the text says otherwise:

- ox: no inlining of the options of a flag, 1.25 MB.
- inputrc: `DefaultBinds` as a table, 60 KB.
- brotli: `http.go` in a package of its own, so that the coder does not import
  `net/http`. When curl also reads a response without `net/http`, this saves
  0.3 MB.
- go-perl and perlwasm2go: the library as one archive in the format zstd and
  the memory at the start compressed. From the sizes of the compressed files,
  this saves 10 MB, and 2.5 MB more without the files `.pod`. perldoc and
  `use diagnostics` need some of these files.
- go-python and pythonwasm2go: the same, 2.9 MB.

## W237. GoAWK as a module

The maintainer decided on 2026-12-25 that the copy of GoAWK (D60) stays for
now, and that hail moves to the module later. The copy follows commit
254dc8e70bd9, which has `Config.Exec`. A newer release than v1.34.0 must have
that commit. The module also lacks two things that the copy has:

- A function of the host that gets a regular expression and the place of an
  assignment. Without it, `gensub` does not work.
- The place in the program of an error while it runs. Without it, a message
  such as `division by zero attempted` has no line number.

Offer both to GoAWK, and move to the module when a release has them.

## W238. HTTPS in a build by TinyGo

D78 leaves `curl` and `wget` out of a build by TinyGo. When CI pins a TinyGo
that has tinygo-org/tinygo#5700 or #6768, do this:

- Remove `tinygo: false` from the two rows of the manifest, and run appletgen.
- Use `applet/tls_go.go` for both compilers, with its test of the chains of
  certificates.
- Use `applets/curl/suffix.go` for both compilers. The list of public suffixes
  needs net/http/cookiejar, which TinyGo 0.45.0 lacks. Without the list, a
  server of `a.co.uk` can set a cookie for `co.uk`.
- Find out which cipher suites the build offers. The AES of TinyGo 0.45.0 does
  not run in constant time.
- Measure the size and the time of the build.

## W239. Every address of a name in a build by TinyGo

`Lookup` of `systemSockets` in `applet/sockets_tinygo_linux.go` gives one
address for a name, because `net.LookupHost` of TinyGo gives one. If that
address does not answer, a program such as `nc` or `ssh` waits until its time
ends. A build by Go tries the next address. The fix reads every record of the
answer of DNS.

## W240. The speed of the text applets

[TURTLE.md](TURTLE.md) measures common commands under the programs of the
host, hail and turtlebox. On 2026-12-25, `grep -E '^[a-f]+.*xyz$'` on 100 MB
took 1.2 s in hail, 0.2 s in GNU grep and 0.1 s in turtlebox. `sed s/ab/X/g`,
`uniq -c` and `wc` were also slower in hail than in the faster of the other
two. Find out where the time goes, and start with `grep`, because it runs
the most often on large files. `contrib/bench-turtle.sh` repeats the
measurement.

## W241. The builtin printf computes with 64 bits: Done

Until 2026-12-27, the builtin `printf` of hail computed the conversions `%f`,
`%e`, `%g` and `%a` with a `float64`. bash uses the `long double` of C. So
`printf '%.0f' 18446744073709551615` gave 18446744073709551616 in hail, and
`printf '%g' 1e400` gave `inf`.

The builtin now computes with `internal/ldouble`, as the applet `printf` does. In
POSIX mode it computes with a `double`, unless the conversion has an `L`, as
bash 5.3 does. A number that is too small for its type is now an error too. hail
gives the answers of bash on Linux on amd64 on every system, also where the
`long double` of C has 64 bits.

On 2026-12-27, bash 5.3.20 and hail gave the same output, messages and status for
320,000 random calls, each in both modes and in the locales C and C.UTF-8. hail
read and wrote a point in every locale then. Since W328 it follows `LC_NUMERIC`, as
bash does.

The shell alone held `math/big` before, for the certificates (D83). So the change
adds at most 14 kB to it: 14 kB to the WASI build of TinyGo, 7 kB to that of Go
and 7 kB to the build of TinyGo for Linux. The build of Go for Linux became 16 kB
smaller. A `printf -v x '%.2f'` in a loop took 21 µs of processor time in place of
18 µs, and bash took 6 µs. The host was busy during this measurement.

## W242. curl and wget in the browser build: Done

The browser build listed `curl` and `wget` and could not run them. The function
`fetch` of the browser can carry their requests. On 2026-12-25 a test program
by Go and one by TinyGo got pages over HTTPS in Chromium, through `net/http`,
which uses `fetch` there. The body arrived in parts, as the server sent it.
On the same day, the maintainer accepted these limits:

- The browser refuses an answer from another site that does not allow it with
  the header `Access-Control-Allow-Origin`. raw.githubusercontent.com,
  api.github.com, PyPI, npm and proxy.golang.org allow it. github.com, go.dev,
  deb.debian.org and ftp.gnu.org do not. The message must name this cause.
- The browser follows a redirection itself. So `curl` without `-L` cannot show
  the status 302 and its `Location`.
- The browser sets `User-Agent`, `Referer`, `Cookie` and `Host`. A test of
  Chromium ignored the values of the program.
- For another site, a program sees only a few headers of the answer.
- There is no `-k`, `-x`, `--resolve`, `--cacert`, `--unix-socket`, and no
  time of a single step for `-w`. Each of them must fail with a message.

D80 holds the rules, and "curl and wget in a browser" in
[APPLETS.md](APPLETS.md) holds each option and each limit.

- `applet.Fetcher` is a new part of the host, `Host.Fetch`. `applet/fetch_js.go`
  is the part on `fetch`, through `syscall/js`. Outside js the part is nil.
- `applets/curl/fetch.go` and `applets/wget/browser.go` send the requests
  through it, and hold the options that fail, each with its reason.
- The rows of the two applets lost `browser: false`. `tinygo: false` now means a
  build by TinyGo outside a browser.
- js has no sockets and no TLS of Go, so its build has the empty parts of
  `applet/sockets_none.go` and `applet/tls_other.go`.

On 2026-12-25 the build of Go for the browser went from 52.8 MB to 54.2 MB, and
from 8.8 MB to 9.0 MB with brotli. The build of TinyGo went from 21.6 MB to
22.1 MB, and from 5.3 MB to 5.4 MB with brotli.

## W243. The tests of coreutils 9.13 that hail still loses

On 2026-12-25, 438 tests of the suite of coreutils 9.13 passed under hail,
137 failed, 4 gave an error and 120 were skipped. With the programs that
coreutils built, 615 passed and 84 were skipped. Many of the failed tests
compare messages, use the name `ginstall`, or need `strace`. These are faults
of hail that a user can meet:

- `tail -f` and `tail -F`: most of the 21 tests of `tail` that fail.
- `split -n r/N`, `sort -m` and `sort --batch-size` fail when they need more
  files than the limit of open files. GNU opens them again in turn.
- `sort --debug`, `date --debug` and `cp --debug` write fewer lines.
- `dd` does not multiply a value such as `2x4B`, and `conv=ascii` and
  `conv=sparse` differ.
- `shred -` and `cat FILE >> FILE` do not work as with GNU.
- `head` does not leave the offset of its input after the last line that it
  writes.
- In a folder that is gone, `ls`, `du`, `find` and `stat` say that `.` does
  not exist. GNU lists it.

## W244. What patch does not read

On 2026-12-25 the applet `patch` got context diffs, normal diffs, backups,
`-o` and `-r`. "patch" of [APPLETS.md](APPLETS.md) lists what is still out.
These parts are the ones that a user can meet:

- The extended headers of git for a rename, a copy and a mode. The applet
  ends with status 2 for them. `git diff` writes them often.
- `-t`, `--binary`, `-T`, `-Z` and `--merge`.
- A diff that is indented, and a line `Prereq:`, which the applet ignores.

`appletgolden -fuzz` does not know `patch`. The comparison on random runs of
2026-12-25 used a script outside the repository.

## W245. The applets open /dev/null on Windows: Done

On Windows, an applet did not open `/dev/null`, although the shell did for
`> /dev/null`. On 2026-12-25 `cat`, `cp`, `curl -o`, `dd`, `diff`, `sort -o`,
`tee` and `wget -O` failed with `No such file or directory` in `hail-win11`.

The os backend of `vfs` now names the device `NUL` for the shell and for the
applets. The device takes an open that cuts it to no length, and no applet can
replace it, remove it or change its mode. `TestAppletsNullDevice` in `interp`
runs applets on it in a shell on every system.

Only the name `/dev/null` works. The other devices of Linux, such as
`/dev/zero`, do not exist on Windows.

## W246. touch on a file of another user: Done

`touch /dev/null` of GNU works for every user who can write the file, because
it asks the system for the time of now. Until 2026-12-27, `touch` of hail gave the
system a time, which only the owner of a file can set.

`vfs.Now` is a time that `Chtimes` of `vfs` takes for the time of now. On Linux,
macOS and the BSD systems, the kernel sets it. On the other systems, `vfs` reads
the clock. `touch` uses it without `-d`, `-r` and `-t`, and for a `-d` that
describes now, such as `now` or `0 days`, as GNU does. With `-a` or `-m` alone,
each system asks for the owner of the file, and GNU fails too. No other applet sets
both times of a file to now.

The module of Perl gives hail a time and not the wish for now, so
`utime undef, undef, path` of Perl still needs the owner of the file.

## W247. Python and Perl on Windows: Done

Until 2026-12-26, `python3` and `perl` did not start on Windows. The shell gives
them its directory in the form of D36, such as `/c/x`, and their modules open
that path on the current drive. The tests of both ran on Unix only.

`guests/internal/host` now opens the files of both through `vfs`. Both start
programs through a copy of hail. Since 2026-12-27, Perl does this with
replacements of its own operators, which hail installs before the program
(D122). `TestPerlCommands` runs the same program on every system.
`TestInterpretersWindows` runs both from the shell of Windows. "Python and Perl"
of [APPLETS.md](APPLETS.md) holds the limits.

A hook in `Config` of `go-perl` that turns a path of the interpreter into one of
the host removes most of the limits. goccy/wasm2go#157, open since 2026-12-19,
adds a related hook, `WASIConfig.StartProcess`, one layer lower. The runtime
calls it on Linux and macOS only, and it does not turn paths into those of the
host. hail proposes nothing more to go-perl until the project answers there.

## W248. The users of Windows: Done

On Windows, `id`, `whoami`, `groups` and `logname` failed, because Windows has
no user IDs. `applet/users_windows.go` now reads the token of the process, and
gives the numbers of Git Bash. "Users outside Linux" of
[APPLETS.md](APPLETS.md) holds the rules and the limits.

## W249. fg can wait without end for a job that stops again at once: Done

The YAML case "fg notices a job it continued stopping again" starts a job that
stops itself two times. On 2026-12-26, on a host under load, `fg` did not return
in 1 of 24 runs of a build of 2026-12-25, and in 1 of 3 full runs of the cases
with a later build. The case passes on an idle host.

`fg`, `bg` and `kill -s CONT` sent `SIGCONT` first, and then recorded that the
job runs. The program could stop again between the two. The goroutine that waits
for the program then found a job that was still stopped, and recorded nothing. The
job then counted as running, and `fg` waited for a change that never came. On
2026-12-27, a script ran `fg` for one job up to 2000 times. Without the change,
each of 25 runs hung, after 326 calls of `fg` in all. With it, 50 runs made
100,000 calls, and each call returned.

The shell now records the new state first, as bash does. `changeMu` of the job
also orders each change that a process reports and each `SIGCONT` that the shell
sends. It closes three more gaps:

- The keeper of the job also reports that it went on. This report could come
  after the next stop of the program, and the shell then sent another `SIGCONT`.
  macOS reports it also for a keeper that never stopped. The shell now ignores a
  continue that it caused itself. On macOS, `fg` saw 561 of 1000 stops before the
  change, and sees all of them now.
- An old stop could reach the job after `fg`, and `fg` then returned while the job
  ran. The waiter now asks the system for the last change, with
  `Process.PollChange` of `proc`.
- Without job control, a job that `kill -s CONT` continued stayed stopped in
  hail, and its subshell never ran its next command.

The kernels of Linux, macOS, FreeBSD, NetBSD and OpenBSD all record a continue
before `kill` returns, and forget it at the next stop. `TestPollChange` checks both
rules, and `TestStopsAgain` runs `fg` for 1000 stops.

A loop now ends only when `SIGTSTP` stops a job of the foreground in it, as in
bash. Before, every signal that stops a program ended it.

## W250. Python shows the local time in UTC: Done

On 2026-12-26, `python3` of hail gave UTC as the local time on every system,
with `TZ` set and without it, because the C library of go-python for WebAssembly
knows no time zones. hail now gives the modules `time` and `datetime` the zone
that `Zone` of package `applet` finds (D121). `TestPythonZones` compares the
answers with those of the host.

`import zoneinfo` failed too, because the library of go-python does not hold the
module `_sysconfigdata__wasi_wasm32-wasi`. hail adds it. `zoneinfo` reads the
database of the system. On a system without one, such as Windows, it reads the
database that Go builds into hail.

## W251. date on Windows shows UTC: Done

On 2026-12-26, on Windows 11 with the time zone of New York, `date` of hail
showed UTC, because Windows has no `/etc/localtime`. `Zone` of package `applet`
now takes the zone of Windows from Go. The builtin `printf`, the prompt and the
history of the shell use the same function (D121). `TestSystemZone` compares
`date` with the clock of the system in January and in July.

On 2026-12-27, the test passed in the VM with Windows in the zone "Eastern
Standard Time". The VM itself is in UTC.

## W252. Make regex a module of its own, with Search: Done

`regex` is a module of its own since 2026-12-26 (D86). `Regexp.Search` takes the
options of `REG_NOTBOL` and `REG_NOTEOL` and a limit of steps. The tests hold
the answers of glibc 2.44. On 80,000 random expressions with these options, the
two matchers of the package gave the same match each time.

## W253. An expression with a back reference is slow, and can end without an error: Done

On 2026-12-26, `grep -E '(x+x+)+\1y'` of hail took 8.4 seconds for a line of 40
letters `x`, and GNU grep took 5 ms. `sed` of hail took as long. The matcher of
hail tries every way to match, up to 50 million steps at each start, and then
goes on as if there was no match. So the answer can also be wrong, with no
error.

Since 2026-12-27, the package has a new matcher for these expressions
(`regex/backref.go`), and a search that passes its limit gives an error (D120).
The matcher does five things that the old one did not:

- It looks first for up to four texts that each match holds, such as the `y`
  here (`regex/must.go`).
- A repetition of one character, such as `.*`, takes one entry of the stack.
- After the first steps, it makes a table of the places from which the rest of
  the expression can match. The table takes the expression of the group for
  each back reference (`regex/filter.go`).
- It keeps the states that failed, by the instruction, the place and the
  groups that a later back reference reads (`regex/memo.go`).
- What it learns from one start of a match serves the next start.

The table gives the seconds of `grep -c -E`, with a limit of 40 to 90 seconds a
run. `x40` is a line of 40 letters `x`. `n` is a line of random letters with no
letter twice in a row, and `r` a line of random letters, digits and spaces.
`big` is a text of 100 MB, for which the table has the seconds of the CPU. The
machine was under load.

| Expression | Text | Before | Now | GNU grep 3.12 |
| --- | --- | ---: | ---: | ---: |
| `(x+x+)+\1y` | `x20` | 0.17 | 0.00 | 0.00 |
| `(x+x+)+\1y` | `x40` | 8.69 | 0.00 | 0.00 |
| `(x+x+)+\1y` | `x1000` | more than 60 | 0.00 | 0.00 |
| `(x+x+)+\1y` | `x100000` | more than 60 | 0.00 | 0.01 |
| `(a*)*\1` | 100,000 `a` | 0.12 | 0.02 | more than 60, 3.0 GB |
| `(.*)\1` | `x100000` | 0.07 | 0.02 | more than 60, 6.3 GB |
| `(.+)\1` | `n100000` | 1.45 | 0.03 | 0.72 |
| `(.....).*\1` | `r10000` | 12.23 | 0.17 | 3.26 |
| `^(xx+)\1+y$` | `x100000` | 8.23 | 0.00 | 0.00 |
| `(x+)x*\1z?q` | `x1000` | 36.94 | 0.00 | 0.00 |
| `(foo).*\1` | `big` | 27.89 | 5.96 | 18.68 |
| `(o)\1` | `big` | 13.22 | 4.65 | 2.88 |
| `([a-z]+) \1` | `big` | 70.23 | 14.63 | 24.78 |
| `(q.*k).*\1` | `big` | 24.37 | 3.76 | 6.02 |
| `foo.*bar` | `big` | 2.27 | 2.30 | 0.39 |
| `\<foo\>` | `big` | 14.34 | 3.48 | 1.80 |
| `f(oo\|un)+` | `big` | 0.65 | 0.66 | 0.22 |
| `zzz` | `big` | 0.23 | 0.26 | 0.11 |
| `[0-9]+q` | `big` | 3.65 | 3.54 | 0.12 |

The last five have no back reference. Four of them still go through the package
`regexp` of Go, with no change but noise. `\<foo\>` goes through a matcher of
this package.

The answers did not change:

- The old matcher is in the tests, as `reference`. On 300,000 random expressions
  with back references, 3,580,857 searches gave the same match and the same
  groups. The old matcher reached its limit in 19,143 more. The searches ran
  with the table and the memory after the first steps, from the first step, and
  with the smallest memory. Two million runs of `FuzzMatchers` found no
  difference either.
- `regexec` of glibc 2.44 took 48,814 of 80,000 random expressions with a back
  reference and no `^` or `$`. It gave the same match and groups
  for 45,096, another match for 2,192 and another group for 1,133. For 393 it
  gave no answer in one second, or crashed. In the shortest cases, glibc misses the longest match, as for
  `(a+)+\1` on `aaab`, where it takes `aa` and not `aaa`. Or it differs for a
  repetition with an empty text: `()*\1` matches there and not in hail, and
  `(){2,}\1` matches in hail and not there.
- glibc refuses the other 31,186, because a back reference names a group of
  another branch, as in `(a)|b\1`. The package takes them, as before.
- `TestRandom` repeats the comparison on fewer expressions, and `FuzzMatchers`
  searches for a difference. `REGEX_RANDOM` and `REGEX_SEED` set the number and
  the seed.

## W254. glibc differs from regex for a ^ or a $ in a group: Dropped

On 2026-12-26, a comparison with `regexec` of glibc 2.44 on 80,500 random
expressions gave another match for 279 of them, and another group for 856. Each
of the 279 holds a `^` or a `$`. The shortest one is `(^.)+` on `cabb `: hail
finds `c`, and glibc, bash and GNU grep find no match. The package `regexp` of
Go gives the answer of hail there, and it looks like a fault of glibc. The
shortest expression with another group is `(a?$)*` on an empty text, where glibc
sets no group.

The maintainer decided on 2026-12-27 that hail does not follow glibc here.

## W255. The applet whois: Done

The maintainer asked for `whois` on 2026-12-26. `applets/whois` follows the
client of the whois package, release 5.6.6, and has no table of servers (D87).
"whois" in [APPLETS.md](APPLETS.md) lists what differs.

- The names of IDN go through `golang.org/x/net/idna`, which adds
  `golang.org/x/text` to `go.mod`. hail for Linux on amd64 grows by 262,144
  bytes with the applet.
- The golden cases name a closed port and read the query from `--verbose`. The
  tests of the package run the reference and the applet against servers on
  127.0.0.1. A network of the test gives the servers their real names, so no
  test reaches the internet.

Left for later:

- A server that answers in another character set than UTF-8 shows escapes on a
  terminal. RFC 3912 gives no way to learn the character set.
- The registries below a second label, such as `uk.com`, need `-h`.

## W256. The applets ping and ping6: Done

`ping` and `ping6` follow iputils 20250605. "ping" in
[APPLETS.md](APPLETS.md) says what is off. The new part `Pinger` of
`applet.Host` sends echo requests of ICMP with a time to live and gives back
the answers, with no root on Linux, macOS and Windows. `mtr` uses it too
(W257).

- An applet can catch SIGINT and SIGQUIT, through `Invocation.CatchSignals`.
  In the process of the shell, `interp` gives it the signals.
- `applettest.PingNet` is a network in memory with a clock of its own.
- The tests ran on Linux, macOS 15, Windows 11, FreeBSD, NetBSD and OpenBSD on
  2026-12-26. On the BSD systems, they ran as a normal user and as root.
- Open: the flags `-F`, `-m`, `-N`, `-r`, `-R`, `-S` and `-T`, and more than
  one destination.

## W257. The applet mtr

`mtr` follows mtr 0.96 (D88). "mtr" in [APPLETS.md](APPLETS.md) says what is
off. These parts are open:

- The probes of UDP and TCP (`-u`, `-T`, `-P`, `-L`). On Linux, `IP_RECVERR`
  gives the messages of the routers to a normal socket of UDP, with no root.
  A TCP probe needs a new socket for each request. macOS and the BSD systems
  give these messages to a raw socket only.
- The labels of MPLS (`-e`). They are in the extensions of a message of ICMP
  (RFC 4884, RFC 4950), which `Pinger` gives back only in part.
- A service for `-y` and `-z` that puts each field in a string of its own, in
  place of the character `|`. The resolver of Go joins these strings.
- mtr 0.97 is out (seen on 2026-12-30). Compare its changes with the applet, and move the pinned
  release.

## W258. The applets dig and drill: Done

`dig` follows BIND 9.20.32, and `drill` follows ldns 1.9.2. Both use the engine
`applets/internal/dnsclient` on the module of D89. "dig, drill and nslookup" of
[APPLETS.md](APPLETS.md) lists what is in and what is out. These parts are
left:

- `~/.digrc`. A maintainer decides whether `dig` reads it.
- TSIG, which is `-k` and `-y` of `dig` and `-y` of `drill`.
- HTTP/2 for `dig +https`. The applet speaks HTTP/1.1, which a server can refuse.
- The proof that a name does not exist, for `drill -S`.

The tests ran on Linux, macOS 15, Windows 11, FreeBSD, NetBSD and OpenBSD on
2026-12-26. They found two faults that `dig` shared with other applets:

- On macOS, a certificate of an unknown authority counted as wrong in another
  way, for `curl` and `wget` too. Go gives that fault as a text there.
- On Windows, a question to a port that no program reads waited until its time
  was over. Go turns the report of Windows off, and `Dial` turns it on again, for
  `nc -u` too.

## W259. The applet nslookup: Done

`nslookup` follows BIND 9.20.32, with arguments and with its own prompt, on the
engine of W258. It has no history and no completion, as the program of BIND.
The tests ran on the same systems as those of `dig`.

## W260. The next applets, in tiers

The maintainer chose these commands on 2026-12-26, after `whois`, `ping`, `mtr`,
`dig`, `drill` and `nslookup`. Tier A comes first. The letters give the order of
the work, and are not the tiers of D47.

| Tier | Commands | What the work needs |
| --- | --- | --- |
| A | `btop` | Done (W261). A screen of its own, with graphs, the mouse and the themes of btop. The numbers come from the same files as those of `top`. |
| A | `nmap` | Done (W265). The design in D93. |
| A | `ss`, `netstat` | Done (W262). One reader of sockets for both. The two write different formats. |
| A | `lscpu` | Done (W263). `/proc/cpuinfo` and `/sys/devices/system/cpu`. |
| A | `iostat`, `mpstat` | Done (W263). `/proc/diskstats` and `/proc/stat`, over time, as `vmstat` reads them. |
| B | `lsof` | Done (W286). Every kind of open file in `/proc`. `fuser` reads a part of it. |
| B | `lsns`, `lsmem` | Done (W287). `/proc/PID/ns`, and `/sys/devices/system/memory`. |
| B | `lspci`, `lsusb`, `lsscsi` | Done (W288, W301). They read `pci.ids` and `usb.ids` of the system, and use the copy in hail when there is none (D125). |
| C | `mount`, `umount` | Done (W289). The options of util-linux, and `fstab`. Most uses need root. |
| C | `losetup`, `blkid`, `findfs` | Done (W302). The options of util-linux, and one probe of superblocks that `mount` and `lsblk` share. |
| C | `nsenter` | Done (W303). A child with one thread enters the namespaces (D127). |
| C | `lzop`, `unlzop`, `lzopcat` | Done (W304). A compressor of LZO in pure Go, which `tar --lzop` uses too. |

D93 holds the design of `nmap`, and W265 its work.

The files of `/proc` and `/sys` are those of Linux. D90 says how far the work for
the other systems goes. W210 and W211 hold the calls that the applets use there
today.

The maintainer took these commands out on the same day: `ifconfig`, `route`,
`arp`, `nameif`, `iptunnel`, `tc`, `rfkill`, `wall`, `add-shell`, `remove-shell`,
`script` and `scriptreplay`.

## W261. The applet btop: Done

`btop` follows btop 1.4.8 (D91). "btop" in [APPLETS.md](APPLETS.md) says what is
in, what is off, and what each system gives. The new part `Counters` of
`applet.Host` gives the counters of the disks and of the network interfaces, and
the state of the machine. Its counters of the disks are those of `DiskIO`, which
`iostat` shows (W263).

These parts are open:

- GPUs, and the power that the processors use.
- The counters of the disks, the temperatures and the battery of macOS. They
  need calls to the framework IOKit without cgo.
- The temperatures on NetBSD and OpenBSD, which `envsys` and `hw.sensors` hold.
- The choice of a battery on a machine with two, with the option
  `selected_battery`.

## W262. The applets ss and netstat: Done

`ss` follows iproute2 7.4.0, and `netstat` follows net-tools 2.10. Both use the
part `SocketTable` of the host, which has a reader for Linux, macOS, FreeBSD,
NetBSD, OpenBSD and Windows. "ss and netstat" of [APPLETS.md](APPLETS.md) lists
what each system has, what is out and what differs. The flag `-r` needed the
metrics of a route, so `NetConfig` gives them on Linux.

The tests ran on Linux and on macOS 15 on 2026-12-26. On macOS, the lists had the
same sockets as those of the `netstat` of the system. The readers for FreeBSD,
NetBSD, OpenBSD and Windows ran on the same day in the VMs, where
`TestSystemSockets` in `applet` found its own sockets.

The part `SocketTable` can give `fuser` the sockets of TCP and UDP outside Linux:

- On macOS, FreeBSD, OpenBSD and Windows, each socket names its processes. On
  NetBSD, it names them to root only.
- macOS names one process for each socket, the last one that used it.
- For a Unix socket, `fuser` needs the file behind the path. The part gives the
  path only.

`fuser` did not change.

## W263. The applets lscpu, iostat and mpstat: Done

The three applets are from tier A of W260. `lscpu` follows util-linux 2.42.4,
and `iostat` and `mpstat` follow sysstat 12.8.0. "lscpu" and "iostat and mpstat"
in [APPLETS.md](APPLETS.md) say what each does on each system, and what differs.

- `applets/internal/smartcols` holds the tables and the JSON of `lsblk` and
  `lscpu`.
- `applets/internal/sysstat` holds what `iostat` and `mpstat` share, and the
  answers of sysstat to the files of a system that hail wrote.
- `applet.Host` has two new parts. `CPUs` describes the processors, and `DiskIO`
  counts what the disks do.
- `contrib/build-references.sh` builds `iostat` and `mpstat` of sysstat.

Left for later:

- The lines of `lscpu` about clusters of ARM. No answer of the reference on
  such a machine was at hand.
- The counters of the disks on macOS, which need IOKit.
- The flags of the processors in `lscpu` outside Linux.

## W264. The applets getfattr, setfattr, last and lastb: Done

`getfattr` and `setfattr` follow attr 2.6.0, and `last` and `lastb` follow
util-linux 2.42.4. "getfattr and setfattr" and "last and lastb" in APPLETS.md
say what each system has and what differs from the references.

Three parts of hail grew:

- `vfs` has the interface `Xattrs`, for Linux, macOS, FreeBSD, NetBSD and the
  file system in memory.
- `applets/internal/utmp` reads the log of logins of each system from its end.
- `applet.Host` has the part `Logins`, which reads the log on macOS through the
  C library, without cgo.

A golden case can set and record the attributes of a file with `xattrs`, and
leave out its tree with `notree`. The logs of the cases of `last` are in
`applets/last/canned_test.go`.

The binary of hail for Linux on amd64 grew by 310,723 bytes, or by 221,184 bytes
without symbols.

These parts are not done:

- The event log of Windows for `last`.
- Logs of big-endian machines.
- The attributes of a link itself, and of a device, a FIFO or a socket, on
  FreeBSD and NetBSD.

## W265. The applet nmap: Done

D93 says what the applet does. "nmap" in [APPLETS.md](APPLETS.md) says how it
does it and what differs from Nmap. The part `Sockets` of `applet.Host` now gives
the limit of open files, through `Invocation.MaxSockets`. `nc` and `nmap` share
the reader of `/etc/services`. These parts are for later:

- `-sU`, with a normal socket. A closed port answers with a message of ICMP,
  which each system limits to a few in a second, so the scan is slow.
- `-sS`, with a raw socket and root. Windows gives no raw socket for TCP.

## W266. The guest tmux: Done

D96 holds the rules, and "tmux" in [APPLETS.md](APPLETS.md) says how hail runs
it. W269 to W283 are the items of the port from its time in `xo/tmux`.

## W267. The licenses in a release: Done

The packages of a release held only the license of hail. The licenses of most
modules that hail links, such as the ISC license of tmux, ask for their notice
in each copy. The maintainer accepted on 2026-12-26 that the notices go in
before v0.4.0. `internal/cmd/licenses` writes them after the license of hail,
into the file `LICENSE` of each archive. The packages for apt and RPM take that
file from the archive. The tool fails when a module has no license.

Homebrew builds hail from its source, so its package does not hold the file.

## W268. The standalone binaries in cmd: Done

D95 moves the standalone binaries from `applets/cmd` to `cmd`, and adds those of
`python3`, `python`, `perl` and `tmux`. `TestStandalone` in the root builds the
four and runs them. On Linux on amd64, Perl takes 52 MB, Python 48 MB and tmux 17
MB with their symbols.

The standalone Python on Windows starts a program through the `hail` on `PATH`.
Without one, it starts no program, and the error says so.
`TestStandalonePythonWindows` covers both.

## W269. Set up the repository: Done

The documents, the decisions, the skills, CI, the build of C tmux, the tool
for the ledger and the tool for the regression scripts.

## W270. Run the throwaway programs of phase 1: Done

[TMUX.md](TMUX.md) has the results. One question is left: a second user on
Windows must not reach the socket. That needs a second account in the virtual
machine, so ask the hail session first.

## W271. Map the C code to the parts of the port: Done

`guests/tmux/internal/cmd/cmap` keeps `guests/tmux/docs/upstream/parts.tsv`, with a hash of each
function, table, type and macro of the C code. [TMUX-UPSTREAM.md](TMUX-UPSTREAM.md) says
how to use it. For most parts the table knows only the Go files of the whole C
file. When you port a change, write the one Go file into the last column.

## W272. Compare the port with the reference on the same input: Done

`TestSameInput` in `guests/tmux/internal/server` gives C tmux and the port the
same output of programs, commands and sizes. It splits the bytes at random
places, and compares `capture-pane -e`, the variables of the formats, what the
programs read and what a client in control mode reads. `TestSameTerminal` adds a
client in a terminal, with keys, the mouse and sizes, and compares what the
terminal shows. The seeds and the number of steps are fixed, so a fault comes
again. [CONTRIBUTING.md](../CONTRIBUTING.md) has the longer runs.

On 2026-12-26 about 3000 runs of 40 to 80 steps found five faults of the port. All are
corrected, and each has a test. W280 names the faults of C tmux that came out.
Some differences depend on the time only: a double click, a program that starts,
and an answer of the terminal that comes in two parts. A run that differs starts
two times more, and counts only when it differs each time.

## W273. List everything that a user can name: Done

`TestNames` in `guests/tmux/internal/server` compares `list-commands`,
`list-keys`, `show-options` and `show-hooks` with C tmux, with and without an
editor in the environment. The tests beside it compare the names of the formats,
of the commands of copy mode and of the features of a terminal with the C source.
On 2026-12-26 the option `utmp` was the only difference.
[TMUX.md](TMUX.md) names it.

## W274. Run the regression scripts in CI: Done

The job `regress` of `test.yml` runs all of them on Linux on amd64, in four
parts. It gets only the scripts of C tmux and does not build C tmux, so the
tests that compare the port with it still skip in CI.

## W275. Test on the BSDs and on Windows in virtual machines: Done

tmux shares the machines of hail (D105), which has the script
`contrib/vm/hail-vm.sh`. Agree each use with the hail session first. Go builds the tests on Linux, and
the machines need no Go.

The port is part of hail, and its tests run in the VMs of hail.

## W276. Publish releases: Dropped

A tag starts a workflow that builds the program for each system and publishes
the release, as in hail. It waits until there is a program to release.

## W277. Ship the manual: Done

`tmux.1` is the manual of tmux. The maintainer decided on 2026-12-27 that hail
shows the manual itself, also on Windows, which has no `man`, and that the
manual names the differences of [TMUX.md](TMUX.md).

`hail --manual=tmux` shows it (D130). "The manual" in [TMUX.md](TMUX.md) says how
the text is made and what it adds to hail. The standalone binary `cmd/tmux` does not
show it.

`less` did not work on a console of Windows. It read its keys from the standard error,
and took each terminal without an entry in a database as a dumb one. Now it reads the
keys from the console. On every system, a terminal without an entry whose name starts
with `xterm`, `screen` or `tmux` takes the strings of xterm, and so does a terminal of
Windows without `TERM`.

## W278. Correct the faults of `xo/terminfo` that the tests found: Done

`Printf` of v1.3.1 kept a number, a comparison and a character apart, and
`Decode` read an empty `acsc` as an absent one. v1.3.2 corrects both, as
terminfo D31 says, and the tests of `guests/tmux/internal/termcap` have no exception.

## W279. Read the database of terminals on each BSD: Done

Only OpenBSD 8.0 has `/usr/share/terminfo`. The other two have these files in
their base systems:

| System | Files in `/usr/share/misc` |
| --- | --- |
| FreeBSD 14.5 | `termcap` and `termcap.db` |
| NetBSD 11.1 | `terminfo` and `terminfo.cdb` |

The maintainer decided on 2026-12-27 that the port reads them. `xo/terminfo`
v1.4.0 reads the two text files, and `guests/tmux/internal/termcap` takes a
terminal from them before one of its own about 30.
`TestLoadAgreesWithTput` compares seven terminals with `tput` of the system.

## W280. Decide what to do with the faults of C tmux: Done

The tests that compare the port with C tmux found these faults of C at the
base. The maintainer decided on 2026-12-27 that nobody reports a fault to a
project that hail follows. This list keeps them.

- Some layouts crash the server. One way is to split a floating pane that is
  larger than its window: `new-pane -x 9 -Y 3`, then `resize-window -x 1 -y 20`,
  then `split-window -h -l 70%` in that pane. The port says that there is no
  space for a new pane.
- `list-keys -N` crashes after `unbind-key -a -T prefix`.
- `move-window -r` can run without end.
- `split-window -b -f` with a floating pane gives a wrong layout.
- `image_grid_free_line` frees the wrong images.
- A border has no table of hyperlinks, so the link of the cell before it does not
  end. The border is then a part of the link.
- A client whose terminal is narrower but higher than the window shows a place
  outside of the window when the cursor of a floating pane is above it. An
  example is `new-pane -x 40% -Y -2` with a window of 40 by 12 and a terminal of 20
  by 15. It then does not draw some changes. The port shows the top of the window.
- A character that replaced a tab still counts as a tab in a search with a
  regular expression, and a character that replaced the second half of a wide one
  counts as nothing. The search does not find such a character. The port does the
  same, because W281 follows C.
- The x bits of the socket show that a client is attached. After `SIGUSR1`, the
  new socket does not get them for a client that is attached already. The port
  does the same, because W281 follows C.
- customize-mode with its preview in a pane of 12 rows or less draws a list
  that is higher than its screen.

## W281. Close the small gaps: Done

C tmux decided each of them.

- A search of copy mode with a regular expression takes the flag of a tab from the
  same place as C. `TestSearchOverTabAgreesWithC` compares it.
- After `SIGUSR1`, the new socket has no x bits until the next client attaches or
  the last one detaches. `TestSocketModesAgreeWithC` compares it.
- `internal/char/tmuxtest` and `internal/key/reftest` are now a part of
  `internal/oracletest`.

## W282. Send more to a client on macOS: Done, no change needed

The port is not slower than C tmux on macOS. On 2026-12-26, a client of each
took 2 MB of output at 2.2 to 2.5 MB a second. Text through a pane took 0.73 to
0.75 seconds with the port, and 0.74 to 0.91 seconds with C tmux. The two
scripts that fail there, `image-kitty-dimensions` and
`image-resize-width-recovery`, fail in the same way with C tmux of the base
commit.

## W283. Run the scripts in full on the BSDs: Done

All 416 scripts ran on the three BSDs on 2026-12-26. [TMUX.md](TMUX.md) has the
results. One fault of the port came out of them, and it is corrected.

## W284. Move the port of tmux into hail: Done

D96 moves the code, the history, the decisions and the backlog of `xo/tmux` into
hail. The guest and the port are one package.

## W285. Make the guest tmux like the other guests: Done

The port came from a repository of its own, so it had its own form of things that
hail has. It now has the form of `guests/python` and `guests/perl`:

- The guest takes the arguments, the environment, the directory, the streams and
  the user from `applet.Invocation`. `guests/internal/host` holds the code that two
  guests share.
- The port keeps its packages for the width of a character, for `strftime`, for
  `fnmatch`, for JSON and for colors, because those of hail give other answers.
  "The guest and hail" in [TMUX.md](TMUX.md) has the numbers.
- `TestTmux` in the root runs the guest from the shell.

No test ran on Windows, macOS or the BSDs after this change. The code passes
`go vet` for each of them.

## W286. The applet lsof: Done

`lsof` follows lsof 4.99.7. "lsof" in [APPLETS.md](APPLETS.md) lists the options,
what each system gives, and what differs from the reference.

- `applets/internal/openfiles` is the one reader of open files. `fuser`, `ss` and
  `netstat` use it too.
- `FileProcs` of `applet` gives the status and the extended attributes of an open
  file, and `SocketTable` lists the sockets of ICMP and the addresses of Unix
  sockets in the kernel.
- Outside Linux, `hostprocs` gives the maps of files in one call. On macOS, a full
  listing took 14.7 seconds without it and 1.9 seconds with it.

Left for later:

- `-E`, the other ends of pipes and sockets.
- Pipes and other files without a path outside Linux, and the open files of NetBSD
  and OpenBSD.
- `fuser` for sockets outside Linux, which W262 names.

## W287. The applets lsns and lsmem: Done

Both are from tier B of W260, and follow util-linux 2.42.4. "lsns and lsmem" in
[APPLETS.md](APPLETS.md) says what differs, and why neither has an answer outside
Linux.

- `applets/internal/smartcols` now draws trees, writes pairs, reads a list of
  columns, and fits a table to a terminal. `lscpu` uses its reader of lists too. An
  unknown name in a list of `lscpu` now gives the message of the reference, which
  shows the rest of the list.
- `applet.Host` has the new part `Namespaces`.
- The tests compare both with the reference on systems that hail made up, on random
  systems, and on real namespaces that `unshare` makes. The tests that need the
  reference skip where it is not there.

Left for later:

- The filter `-Q` of `lsns`, and the move of `lsblk` to `smartcols`. W309 did both.

## W288. The applets lspci, lsusb and lsscsi: Done

The three applets are from tier B of W260. `lspci` follows pciutils 3.15.0,
`lsusb` follows usbutils 020, and `lsscsi` follows lsscsi 0.32. "lspci, lsusb and
lsscsi" in [APPLETS.md](APPLETS.md) says what each does on each system, and what
differs.

- `applets/internal/sysdev` holds the reader of `/sys` and of the lists of names.
  Its folder `sysdevtest` holds the trees of the tests and the script that
  records the answers of the references.
- `applet.Host` has three new parts, `PCI`, `USB` and `SCSI`.
- `contrib/build-references.sh` builds usbutils and lsscsi.

The parts for FreeBSD, NetBSD, OpenBSD and Windows pass `go vet`. No test ran
there on 2026-12-27. `TestSystemDevices` in `applet` and `TestLive` of each
applet read the real system.

Left for later:

- A copy of `pci.ids` and `usb.ids` in hail, which came with W301.
- `lsscsi` on the BSD systems and macOS.
- The configuration space on Windows and macOS, which needs a driver.
- The descriptors that only an open device of USB gives.

## W289. The applets mount and umount: Done

`mount` and `umount` follow util-linux 2.42.4. "mount and umount" in
[APPLETS.md](APPLETS.md) says what each system has and what differs. With them,
`debootstrap` needs neither program from the host.

- `applet.Host` has the new part `Mounter`, which makes the calls.
- `applets/internal/mounts` reads the table of mounts for `df`, `lsblk`, `mount`,
  `umount` and `mountpoint`. `df` and `lsblk` had a reader each before.
- `TestNamespace` in `applets/mount` makes real mounts in new namespaces, and
  compares the applets with util-linux there. It has the forms that `pacstrap` and
  `arch-chroot` use, with the options after the operands.

Left for later:

- Loop devices and real disks need root. `TestLoopDevice` runs only as root with
  `HAIL_TEST_MOUNT=1`, which the job for Linux in `test.yml` does. The other tests use
  a host in memory.
- `TestRealMount` does the same for macOS and the BSD systems. It passed on FreeBSD,
  NetBSD and OpenBSD on 2026-12-27, and did not run on macOS.
- `X-mount.subdir`, `X-mount.idmap`, `-N` and the file `/run/mount/utab`.

## W290. The applet gpgv: Done

`gpgv` checks OpenPGP signatures against a keyring of trusted keys, for
`debootstrap` and for scripts that check a download. It follows gpgv of GnuPG
2.4.9, with its messages, its status lines and its exit statuses. "gpgv" in
[APPLETS.md](APPLETS.md) says what differs, and D117 says why hail reads OpenPGP
itself.

- `applets/internal/pgp` reads packets, armor, keyrings and keyboxes, and checks
  a signature. `applets/internal/pgp/pgptest` makes the keys and the signatures
  of the tests.
- `applet.RawDescriptor` can read and write, for `--status-fd` and `-&N`.
- On 2026-12-27 `debootstrap` of Debian trixie ran to its end with this applet. The files
  were those of a run with gpgv, except for three logs and the cache of ldconfig, which
  differ in every run. With a keyring that lacks the key of the archive, `debootstrap`
  stopped with the status 1 before it fetched a package.

Left for later:

- Keys on the Brainpool curves and on secp256k1, and Ed448, which the packages
  of Go do not have (D117).
- Keys and signatures of the version 6 of RFC 9580, which GnuPG 2.4 does not
  have.

## W291. Report the jobs around PROMPT_COMMAND when bash does: Done

With `PROMPT_COMMAND='sleep 0.3'`, bash reports a job that ended meanwhile before
the next prompt. hail reported it one prompt later. bash 5.3 looks for the jobs
that changed at these points, and hail now does the same:

- Before `PROMPT_COMMAND`.
- After the last command of `PROMPT_COMMAND` and the commands of `PS1`, and before
  the prompt.
- After a `;` or a new line between two commands of a list, but not after `&&`,
  `||` or `&`, and not in POSIX mode.

The commands of `PROMPT_COMMAND`, a trap and a file of `.` report nothing while they
run, with `set -b` too. bash also ends the line before the notice of a job that
stopped, and `$(jobs)` in a prompt no longer hides a notice. With `set -b`, hail no
longer reports a job twice when `fg` waits for it. The sessions
`job-prompt-command`, `job-prompt-expand`, `job-list`, `job-notify-fg` and
`job-stop-background` of `TestInteractive` hold the answers, which equal those of
bash.

Two differences stay:

- bash also reports before `PS2`. hail does so without the line editor. With it,
  `rline` reads all lines of a command, and the notice comes when the command runs.
- In an interactive bash, `wait` with a process ID or a job reports the end of that
  job. hail reports nothing.

## W292. mountpoint does not see a bind mount: Done

`mountpoint` compared the device of a folder with the device of its parent. A bind
mount on the same file system, and a file that another file is mounted on, were no
mount points for it. `genfstab` of arch-install-scripts failed because of this. The
applet now asks the table of mounts, with the reader of `mount`. It keeps the old
rule for a system without a table.

## W293. unshare --map-auto: Done

`pacstrap -N` calls `unshare` with `--map-auto` as a user who is not root. The
applet now has `--map-auto`, `--map-subids`, `--map-users` and `--map-groups` in all
their forms, `--forward-signals`, `--monotonic` and `--boottime`. "unshare" in
[APPLETS.md](APPLETS.md) says what differs.

- `proc` runs `newuidmap` and `newgidmap`, while the starter or the child of TinyGo
  waits in its new user namespace. When one fails, hangs or is interrupted, no
  process stays behind.
- `--mount-proc` and `--propagation` now work with a map to an ID other than 0.
  They failed with EPERM before in a build by Go.
- `-U --setgroups deny` now writes `deny`. It did nothing before.
- `unshare --fork` as a whole process ignores SIGINT and SIGTERM, as util-linux does.
- `pacstrap -N` ran to its end with this applet, and gave the package list that
  util-linux gives.

Left for later: `--owner`, and a starter for the standalone binary that Go builds.

## W294. The applet findmnt: Done

`genfstab` calls `findmnt`. The applet follows util-linux 2.42.4, and "findmnt" in
[APPLETS.md](APPLETS.md) says what differs. The golden cases read tables of their own.
Another test compares the applet with util-linux on the mounts of the host and on random
tables. `genfstab` gave the same fstab with the applet as with util-linux, in 18 forms and
three more calls.

On 2026-12-27, `pacstrap -N`, `genfstab` and `arch-chroot -N` ran with `unshare`, `mount`,
`umount`, `mountpoint` and `findmnt` of hail. The new root had the packages, the files and
the modes that it gets with util-linux, and `genfstab` gave the same text.

- `applets/internal/mounts` now reads an fstab, the tags of a device and the optional
  fields of mountinfo too. `mount` uses the same reader, so it now also refuses a
  line whose last fields are no numbers, as util-linux does.
- The kind `Array` of a column in `applets/internal/smartcols` writes an array of JSON.

Left for later: `--poll` needs a wait for a change of `/proc/self/mountinfo`, which
`applet.Host` does not have.

## W295. The applet git: Done

D124 says what the applet is for and what it leaves out. "git" in
[APPLETS.md](APPLETS.md) lists its commands. With a `PATH` that had links to hail,
the compiler and `make` but no git, it fetched and built these projects on
2026-12-27: lua v5.4.7, zlib v1.3.1, jq 1.7.1 with its submodule, and fzf v0.60.0
with `go build`.

The scripts of jq and of fzf ask for `git describe`, so the applet has a small one, as
the exception of D124. With it, `jq --version` prints `jq-1.7.1`, and `make` of fzf
gets its version alone. `TestDescribeRandom` compares it with Git on random histories
with merges.

Those builds also asked for `git cat-file`, `git for-each-ref` and `git symbolic-ref`,
which the applet did not have. None of them stopped a build, but the version of a commit
without a tag was `(devel)`. W300 added them.

The tests pass on Linux, macOS, FreeBSD, NetBSD, OpenBSD and Windows 11. The first run
on Windows, on 2026-12-27, found these faults, which are now corrected:

- The applet made real links, and Git for Windows writes plain files. The applet now
  knows `core.symlinks` (D124).
- The address of a local repository was a path of the shell, such as `/tmp/src`.
- The repository of a submodule had no `core.filemode=false`, so Git found a change in
  each file that can run. `add` and `commit -a` also took the mode of such a file away.
- The applet did not read `core.autocrlf` in the system file of Git for Windows, and
  gave go-git only the value in the file of the repository.
- The applet did not read `~/_netrc`.
- An applet that runs as its own process could not start a script on Windows. The
  runner in `applet` now starts one through `sh` of `PATH`, or through hail
  (`applet/winscript.go`).

Two tests do not run on Windows: the one with the server `git http-backend`, and the one
that sends SIGINT.

## W296. Keep the history and the data file of z in the state directory: Done

Done on 2026-12-27, as the maintainer asked. D116 holds the rule. The history of hail
was `~/.bash_history` before, and the data file of `z` was `~/.z`.

Two faults of `z` went with it:

- On Windows, hail knows no owner of a file, so `z` left its own data file alone and did
  nothing. It now refuses a file only when it knows that another user owns it.
- `help z` wrote its text on one line.

## W297. An option that runs the applets before the programs on PATH: Done

Done on 2026-12-27, as the maintainer asked. `shopt -s hailapplets` turns it on. D118
holds the rules, and what the option does not reach.

## W298. Perl on the BSD systems

On 2026-12-27 the tests of Perl ran on FreeBSD, NetBSD and OpenBSD. `kill` had no
effect there, and hail now sends the signal. go-perl v0.4.0 has the numbers of errors
and signals only for Linux and macOS, so a program that compares `$!` with a number of
the host does not work there. That needs a change in go-perl.

## W299. A signal of a program that ends at once can arrive late

A program can send hail a signal and then end. hail runs the trap before the next
command, but it can miss a signal whose handler did not run yet. The comment of
`flushSignals` in `interp/sighub_unix.go` says how. On FreeBSD, `TestTrapOrder` ran 25
scripts 15 times on 2026-12-27, and 3 scripts printed the trap late or not at all. On
Linux this needs a heavy load.

## W300. The commands of git that go build and scripts of CI call: Done

Done on 2026-12-27, as the maintainer asked. The applet `git` got `cat-file`,
`for-each-ref`, `symbolic-ref` and the forms of `config` that write. "git" in
[APPLETS.md](APPLETS.md) says what is in, and D124 gives the reasons.

`go build` ran on 17 states of a repository: at a tag, after a tag, with a module in a
folder, after a merge, with a changed file, and in a shallow clone. The only git on
`PATH` was hail. `go version -m` printed the same as with Git 2.98.0 each time. The same
held for fzf v0.60.0, and its Makefile found the branch.

The tests compare each command with Git on fixed and on random repositories, and the
changes of a configuration on random files. `TestGoBuild` builds a module with the
applet as the only git.

The maintainer then asked for the flags and commands that builds and scripts need, also
when go-git does not have them. Rule 1 of D124 says how to decide. This came on the same
day:

- `tag` and `branch` list by the code of `for-each-ref`, with `--sort`, `--format`,
  `--merged`, `--contains` and `--points-at`.
- `archive` and `merge-base` are new. `go mod download` with `GOPROXY=direct` gave the same
  sums as with Git, for modules on GitHub and for the ones that `TestGoModDownload` makes.
- cmake, meson, npm, pip and an autotools project ran with hail as the only git. A log
  held each call, and "git" in [APPLETS.md](APPLETS.md) lists what came from it.
  `TestScripts` has these calls, and those of the action checkout, GitLab and Jenkins.
- Each command that stores a setting keeps the comments and the order of the file.
- `cat-file --batch-check` for 13,186 objects takes 0.2 seconds, and took 2.6. `--batch`
  takes 1.6 seconds, and took 3.5. Git takes 0.05 and 0.6 seconds.

What stays out, with the program that asks for it: `rebase` (`meson subprojects update`),
`stash` (ExternalProject of cmake, in a folder with changes), and `%w` in a format (a rule
for `ChangeLog` in some Makefiles).

## W301. A copy of pci.ids and usb.ids for lspci and lsusb: Done

Done on 2026-12-27, as the maintainer asked. D125 holds the rules, the license and the
form. `lspci` and `lsusb` show names on a system that has no list, such as macOS,
Windows and the BSD systems.

- `internal/cmd/deviceids` fetches the two lists, checks them and writes the copies.
- `internal/idlist` packs and unpacks them.
- `TestCarried` in `applets/lspci` and `applets/lsusb` makes sure that a list of the
  system comes first.

## W302. The applets blkid, findfs and losetup: Done

The three applets are from tier C of W260, and follow util-linux 2.42.4. "blkid, findfs
and losetup" in [APPLETS.md](APPLETS.md) says what each does on each system, which types
`blkid` knows, and what differs.

- `applets/internal/superblock` finds what a disk or an image holds. The folder
  `samples` holds 58 small images, packed. Most come from the `mkfs` programs of Arch
  Linux. The images of LVM2, md, ZFS, romfs, HFS+ and APFS are written by hand, because
  their programs need root or do not exist for Linux.
- `TestReference` compares each sample with `blkid` of util-linux. `TestReferenceDamage`
  does this for random changes of the samples.
- `applets/internal/disks` lists the devices and finds a tag. `mount`, `umount` and
  `findfs` no longer need the links of udev for `LABEL=` and `UUID=`. `lsblk` reads the
  content of a device that udev does not know.
- `mount` had a small probe of its own, which is gone.
- `applet.Host` has the new part `Loops`, which holds the calls of the loop devices.
  `mount -o loop` made them through `Mounter` before.

Left for later:

- `TestRealDevice` in `applets/losetup` sets up a loop device of the kernel. It needs root
  and `HAIL_TEST_LOOP=1`, which the job for Linux in `test.yml` does. The other tests use
  a host in memory.
- No test read a real disk. That needs root too.
- The types that APPLETS.md lists as missing.

## W303. The applet nsenter: Done

`nsenter` runs a program in the namespaces of another process. The applet follows
util-linux 2.42.4, and "nsenter" in [APPLETS.md](APPLETS.md) says what differs. D127 is
the proposal for the hard part: `setns` fails in a process with more than one thread.

- `proc.Enter` holds the namespaces that a child enters. `proc/spawn_linux.go` is the
  child of both compilers now.
- The part `NamespaceFiles` of the host opens a process, a namespace by its number, the
  namespace of a socket and the parent of a user namespace.
- The golden cases hold the messages for the options. `TestEnter` makes a target in new
  namespaces, and compares the applet with the `nsenter` of the host when that is
  util-linux 2.42.4. It runs the applet as a link to hail and as a standalone binary.

Left for later:

- A whole process can keep its process ID when it enters no user, time or PID namespace.
  D127 says how.
- `--follow-context` needs SELinux.

## W304. The applets lzop, unlzop and lzopcat: Done

Done on 2026-12-27, from tier C of W260. The applets follow lzop 1.04. The package
`applets/internal/lzo` reads and writes the format, and holds no code of LZO, which is
under the GPL. "lzop" in [APPLETS.md](APPLETS.md) names its sources, its levels and what
differs from lzop.

`tar` got `--lzop`, and reads an archive of lzop without the option. Three other changes
went into `tar`:

- `tar -A` and `tar -r` ended with a panic on a file with a size below zero in a header.
- `tar -zrf` and the like write the line "Try 'tar --help'" after the message, as GNU
  tar does.
- Two different options of compression give "Conflicting compression options" when one
  of them is `--lzop`.

The tests compare the applet with lzop where lzop 1.04 is on `PATH`: a round trip for
each level, the sizes around the end of a block, and 400 damaged files. There are fuzz
targets for the decoder, the header, the file, the round trip and the applet.

## W305. The programs of an applet get the state of the shell: Done

`ulimit -S -n 77; nice sh -c 'ulimit -n'` printed the limit of hail, and
`trap '' USR1; nice sh -c 'kill -USR1 $$'` ended the program. It was the same for every
applet that runs a program. The table in [APPLETS.md](APPLETS.md) says what a program gets
now.

- `applet.ProgramState` holds the limits, the signals and the process group of the job.
  The shell fills it once for each applet, from `childAttr`, which its own programs use.
- The descriptors above 2 did not reach the program. The descriptors 0, 1 and 2 were always
  pipes, so `env tty` printed `not a tty`. Both get the files of the shell now.
- `timeout` gives the signal that it sends its default action. Without this, a program
  that ignores SIGTERM runs on after its time. It also sends SIGCONT, so that a program
  that stopped takes the signal.
- `xargs -a FILE` keeps the standard input for the program, as its help says.
- A block of `ulimit -c` and `ulimit -f` was 512 bytes in every mode. bash has 1024 bytes
  outside the mode of POSIX.
- On macOS, NetBSD and OpenBSD, a child with only a soft limit did not start, because hail
  gave the system a hard limit that is too large.
- `TestWrapperState` runs 27 commands with each kind of state, and compares with bash.

Left for later:

- `env --list-signal-handling` lists only the signals that its own options change, and not
  those that the shell ignores.
- An applet that runs as a process of a hail built with Go did not know which signals it
  started with ignored, other than SIGHUP and SIGINT. D128 solves this.

## W306. FreeBSD can lose the stop of a job that fg continued: Done

On FreeBSD 14.5, `fg` could wait without end for a job that stops again at once. On
2026-12-27, 5 of 465 runs of the first script of `TestStopsAgain` hung. A run holds up to
1000 stops. The kernel sent `SIGCHLD` with `CLD_STOPPED`, but the `wait4` that waited did not
return.

The cause is a race between two threads that wait in `wait4`. One flag of the process,
`P_STATCHILD`, says that a child changed. Each thread clears it before it looks at its child.
Thread A looks at its child, and the child then stops. Thread B starts to look at another
child, and clears the flag. A finds no flag and sleeps, with the stop in place. hail has such
a thread for each program and for each keeper. The source of the kernel
(`sys/kern/kern_exit.c`) shows this order.

A probe in the VM saw 1,220,000 stops with one thread in `wait4`, and lost none. With one or
three more threads that waited for children that did not change, it lost 15 of 160,000. A
call with `WNOHANG` gave the stop each time. The same order in the source lets the race lose
the end of a child too, but no run showed that.

On FreeBSD, `proc` now asks with `WNOHANG` after each `SIGCHLD`, and does not block in
`wait4`. The kernel can send `SIGCHLD` up to about 1 ms before `wait4` gives the stop, so
`proc` asks again after pauses that grow. In the VM, the first script of `TestStopsAgain` then
ran 2400 times and did not hang. In the same round, the old code hung in 3 of 1200 runs.
`TestStopsWithOtherWaiters` checks this. One handler of `SIGCHLD` serves the whole process. A
first version called `signal.Notify` and `signal.Stop` for each change. With four runs at a
time, some runs of the script then took up to 17 seconds. They take about half a second now.

## W307. SIGCONT from another process does not reach a job that stopped itself: Done

A job that stops itself, as `sh -c 'kill -STOP $$'` does, runs under a keeper (D29). When
another process sent `SIGCONT`, the program went on, and the job stayed stopped: `jobs` showed
the old state, and the subshell of the job never ran its next command. `SIGCONT` to the `$!`
of a job of one command did not even reach the program. Also, hail ignored
`kill -STOP $BASHPID` in a subshell.

The section on job control in `docs/DESIGN.md` says how the job goes on now.
`TestOutsideContinue` sends one `SIGCONT` for each of 200 stops of a job, to its group and to
its `$!`. The job goes on once for each signal, as in bash. `TestOutsideContinueJobs` compares
the states with bash on a pseudo-terminal.

One difference to bash stays. When only a program of a list stops, as in
`{ sh -c 'kill -STOP $$'; echo; } &`, `jobs` of hail shows the job as stopped, and `wait`
warns about it. bash shows it as running, because its subshell runs.

## W308. One SIGINT from outside can run the trap of INT twice: Done

When an interactive hail waits for a key and another process sends it one `SIGINT`, the trap
of `INT` can run twice. bash runs it once. On 2026-12-27, 80 of 100 signals did this, each the
first signal of a new line. `SIGTERM` and `SIGHUP` do the same.

The cause is in rline v0.19.4. While it reads a line, rline catches the signals that end or
stop a program, besides hail. It takes the terminal out of raw mode, and then sends the
signal to the process again. hail gets the first copy and the second one. The terminal also
stays out of raw mode until the end of the line, so after one `SIGTERM`, which hail ignores,
the arrow keys and Tab do not edit the line. And because rline catches `SIGTTIN` and
`SIGTTOU`, hail no longer ignores them after its first prompt.

rline needs an option that names the signals that the program handles itself. With a trial of
such a change, 100 of 100 `SIGINT` ran the trap once, and 600 of 600 under load. hail must
then put the terminal back itself before a signal ends it. The change belongs in rline
(rule 7).

On 2026-12-29 rline v0.20.0 brought `WithHandledSignals`, and hail names each signal that it catches or
ignores. A trap then runs once for each signal, and the arrow keys edit the line after it. When a signal
ends hail at the prompt, hail closes rline first, so that the terminal gets its mode back.

## W309. Expressions that select the rows of a table: Done

`lsns`, `lsblk` and `findmnt` of util-linux take `-Q EXPR`, which shows only the rows for
which the expression is true. The maintainer asked for it on 2026-12-27, and for the move of
`lsblk` to `applets/internal/smartcols`. "The filters of lsblk, lsns and findmnt" in
`docs/APPLETS.md` describes the language and the differences.

- `lsblk` writes its tables with `applets/internal/smartcols`, and its own code for them is
  gone. No recorded answer changed. `LIBSMARTCOLS_JSON` now works there too.
- `applets/internal/smartcols` reads the expressions and applies them. It also has the
  counters, the color of a row and the names for a shell of `-y`.
- `lsblk` has `-Q`, `--highlight`, `--ct` and `--ct-filter`. `lsns` and `findmnt` have `-Q`.
  Those two have no counters in util-linux 2.42.4.
- The tests hold recorded answers. They also compare random expressions with
  libsmartcols, through a small program in C, and random runs with `lsblk --sysroot`,
  `findmnt -F` and `lsns`. A fuzz target covers the parser.

Left for later:

- `lsblk` does not fit its columns to the terminal (W317).
- `lsblk -T`, `-s`, `-x`, `-M`, `-E`, `-A`, `-w`, `--hyperlink` and `--properties-by`.

## W310. Move the pinned bash from 5.3.0 to 5.3.20: Done

The golden files hold the answers of bash 5.3.0. The systems have 5.3.15 to 5.3.20, and some
answers differ. The maintainer decided on 2026-12-27 to record the answers again with 5.3.20.
The maintainer sees each answer that changes before hail follows it.

The pin moved first, without a change of hail. `contrib/build-bash.sh` builds bash with its 20
patches, and CI uses it. [PORT.md](PORT.md) lists what each patch changes.

- No answer of the YAML cases changed, apart from the name of the release in each file. hail
  passes and fails the same cases as before: 3,730 passed, 9 failed.
- The answers of z.sh and the texts of the help are also the same.
- The test quotearray of bash now gives the same answer under hail, because hail followed
  patch 3 before.
- hail already gives the answers of bash with patches 1, 3, 4, 6, 7, 10, 11, 12, 14 and 18, where a
  script or a session shows a change.
- With patch 5, `( trap - INT; kill -INT $BASHPID; echo x ) &` ends by the signal, with status
  130. bash 5.3.0 crashed there, and hail went on. The maintainer decided on 2026-12-27 that hail
  follows 5.3.20. `TestAsyncIntAsBash` holds the answers.
- hail reports `5.3.20(1)-release` in `$BASH_VERSION`, as D9 asks. `${BASH_VERSINFO[2]}`, `\V` in
  a prompt, `help`, `--version` and Ctrl-X Ctrl-V follow it.

A SIGINT that reaches a subshell while it waits for a program does not end it now, unless the
program dies of SIGINT too. bash does the same. After this change, 3,731 YAML cases pass and 8 fail.
W316 holds what is left.

## W311. The logged-in users of the BSD systems and of macOS: Done

`who`, `users`, `pinky`, `uptime`, `w` and `top` read the logged-in users of FreeBSD, NetBSD,
OpenBSD and macOS. The maintainer decided on 2026-12-27 that they do. Before that,
`applets/internal/utmp` knew the file of Linux only, and the applets found no user there.

- `applets/internal/utmp` reads the file of each system, with the forms of the records that
  `last` already had (W264). `utx.active` of FreeBSD has one form more. "utmp and the sessions
  of systemd-logind" in [APPLETS.md](APPLETS.md) has a table of the files.
- `top` had a reader of its own for the file of Linux. It now uses the package, and counts the
  sessions of systemd-logind first, as `uptime` does. `top` of procps-ng 4.0.8 calls the same
  function of its library as `uptime`.
- The samples in `applets/internal/utmp/testdata` came from the real systems on 2026-12-27,
  with other names and addresses. `FuzzRead` reads random bytes as the file of each system.

On 2026-12-27, with two sessions of SSH, the applets gave the users, the terminals, the times
and the hosts that `who`, `w`, `uptime` and `last` of FreeBSD 14.5, NetBSD 11.1, OpenBSD 8.0
and macOS 15.8.3 gave.

These parts are not done:

- DragonFly BSD, which has no part for the processes yet (W220).
- NetBSD on big-endian machines. The numbers of its files have the order of the machine.

## W312. What the answers of 2026-12-27 change in the applets: Done

- `gzip` ends at the first damaged file, as GNU gzip does. `gunzip` and `zcat` do the same,
  and `zgrep` starts one `gzip` for each file. [APPLETS.md](APPLETS.md) says which error ends it.
- `nice -n -20` on Windows gives the priority class high, and not real time. The package
  `internal/winprio` holds the classes. Before, `nice` with a program failed on Windows, because
  `proc` had no niceness there. `proc` now starts the child in the class.
- `ps` and `top` on Windows show the name of the account of each process that Windows lets hail
  read. A user without a number, such as `DWM-1`, shows by its name. The names of the processes
  keep `.exe`. `pgrep` and `pkill` compare a name without `.exe` and without its case, as
  `killall` does. On 2026-12-27 in the VM, 11 of 135 processes hid their user from an
  administrator without the right to debug programs. `WTSEnumerateProcessesW` hid the same ones.
- `sshd` uses `WatchSignals`. It ends in order on SIGTERM, SIGQUIT, SIGINT and SIGHUP, removes the
  file of its process ID, and hangs up the sessions. It does not start again after SIGHUP, as
  OpenSSH does.

## W313. A VM with Linux, and VMs for DragonFly BSD and OmniOS

`hail-linux` runs Ubuntu 24.04, as CI does. It runs the tests that need real root, such as
those of the loop devices. `hail-vm.sh test linux` runs them ([VMS.md](VMS.md)).

The maintainer decided on 2026-12-27 to try VMs for DragonFly BSD and OmniOS:

- DragonFly BSD 6.4.2 has no driver for the network card of the cluster. The project allows
  another card through `raw.qemu.conf`, which is not tried yet. hail does not build there:
  `proc` misses `Getpgrp`, and the module of DNS misses `SO_REUSEPORT`.
- On 2026-12-27, no server of OmniOS answered again, so there is no image to install. hail does
  not build for illumos: the port of tmux misses the calls for the terminal.
- The project of the VMs has a limit of 32 CPUs, and the VMs use all of them. A VM can give one
  up while it is stopped.

## W314. The applets read the terminals of FreeBSD and NetBSD: Done

FreeBSD 14.5 and NetBSD 11.1 have no folder of compiled entries (W279). So the
applets that read terminfo knew no terminal there, and since W325 only the 39 of
`internal/terminals`.

`applets/internal/tinfo` now reads the text file of the system: `/etc/termcap`
and `/usr/share/misc/termcap` on FreeBSD, and `/usr/share/misc/terminfo` on
NetBSD. It opens the file through the invocation (D23), and `DecodeSource` of
`xo/terminfo` v1.5.0 finds the entry in it. The compiled entries of the system
come first, then this file, and then the list in hail. Only a terminal without a
compiled entry reads the file, and a file over 4 MiB is not read.

On FreeBSD and OpenBSD, the applets also search the folders of the packages
under `/usr/local/share`, as ncurses of these systems does.

These parts stay out: `termcap.db` and `terminfo.cdb`, which hold the same
entries as the text, `~/.termcap`, `~/.terminfo.cdb`, and the variables `TERMCAP`
and `TERMPATH`.

On 2026-12-29 terminfo v1.5.0 brought `DecodeSource(buf []byte, name string)`.

## W315. os.utime of Python changes nothing: Done

`os.utime(path, (5, 5))` in `python3` of hail returned without an error and left the times of
the file as they were. go-python asks its file system for `Chtimes`, and the one of
`guests/python` did not have it. Since 2026-12-30 it has. `shutil.copy2` keeps the time of a
file too, and a file of another user gives an error.

The module does not tell `Chtimes` if it follows a symbolic link. It calls `Stat` or `Lstat`
for the name just before, and `guests/python` reads the answer from that. `os.stat` of
go-python 0.4.0 shows the time of the last change as the time of the last access too. The
file has the right one.

## W316. Small differences from bash, found with 5.3.20

Both 5.3.0 and 5.3.20 give these answers, and hail gives others. Found on 2026-12-27:

- `x=$(kill -INT $BASHPID); echo after` ends the shell in bash, because the substitution died of
  SIGINT. hail goes on, with the status 130.
- A SIGINT to a subshell that waits for a pipeline or for another subshell ends it in hail, also
  when that one goes on. In bash it ends only when that one dies of SIGINT.
- `trap 'echo t' QUIT; ( trap - QUIT; kill -QUIT $BASHPID; echo x )`: bash goes on, and hail ends
  with 131.
- In a subshell, `trap - INT; trap -p` prints no trap of the parent in bash. hail prints the
  others.
- With `LC_ALL=C`, `${s@Q}`, `${s@A}` and `declare -p` write bytes past ASCII as `\303\251` in
  bash. hail writes them as they are.
- In POSIX mode, `wait $a` after `wait -n` took the job gives 127 in bash, and the status in hail.
- `${ exec 3>f; }` leaves descriptor 3 closed after a command with a redirection in bash, and open
  in hail.
- `sleep 0.5 & wait` at a prompt prints the notice that the job is done in bash. hail prints none.

## W317. Fit the columns of lsblk to the terminal

On a terminal, `lsblk` of util-linux 2.42.4 makes narrow columns wider, cuts some
columns, and starts a new line after a long name. hail writes each column as wide as
its values, on a terminal too. Its tables come from `applets/internal/smartcols`,
which can make columns wider and cut them for `findmnt`. A long name on two lines
needs new code there.

## W318. Remove the temporary files after a signal: Done

An applet that runs as a process of its own dies of SIGINT, SIGTERM or SIGHUP at once, and
leaves the files that it did not finish. On 2026-12-27 on Linux, SIGTERM left files of `sort`,
`sed -i`, `7z`, `rar`, `zip`, `bzip2`, `xz`, `lzip`, `ar`, `dos2unix` and `compress`. `sort` of a
file of 80 MB with `-S 1M` left more than 100. GNU `sort`, GNU `sed`, `bzip2`, `xz`, `lzip`,
Info-ZIP and `7z` removed theirs. `zstd`, `lz4` and `brotli` leave the file in the reference
too. In the process of the shell, a signal ends the context, and the applet removes its files.

A context is not enough for a process of its own, because an applet that waits for its input
does not see the end of the context. The GNU programs keep a list of their files. On a signal
they remove the files and then die of the signal. A function of `applet.Invocation` can do the
same: an applet gives it each file, and takes the file off the list when the file is complete.
An applet that asks for no signal keeps the default action.

On 2026-12-29, `applet.Invocation.OpenUnfinished` does this. [APPLETS.md](APPLETS.md) has the
rules, under "Files that a signal removes", and the applets that use it. More applets had the
fault: `csplit`, `gzip`, `patch`, `sdiff`, `split -n`, `ssh-keygen`, `zcmp` and its relatives, and
`zstd` after SIGINT. SIGPIPE also left the files of `sort`, as in `sort FILE | head -1`. The
test of 2026-12-27 was wrong for GNU `sed`: 4.10 leaves its file after SIGTERM, and hail removes it.

## W319. SIGINT from outside does not give up the line at the prompt

When an interactive hail waits for a key and another process sends it `SIGINT`, and `INT` has
no trap, hail draws the prompt and the line again, and the line goes on. bash gives up the
line and shows a new prompt, as after Ctrl-C. Found on 2026-12-27.

## W320. SIGSTOP from another process to `$!` does not stop the program: Done

When another process sent `SIGSTOP` to the `$!` of a job of one command, only the keeper
stopped. `jobs` showed the job as stopped, but its program ran on. In bash, `$!` is the
program, and it stops. Since 2026-12-30 the shell stops the program with its keeper, and
`SIGCONT` to `$!` makes both go on. `TestOutsideStop` in `app` does this 200 times, with
hail and with bash. `SIGTSTP` to `$!` still stops only the keeper, because a program can catch
that signal and the shell cannot know if the program got it too.

## W321. The next applets, tiers D to I

The maintainer chose these commands on 2026-12-28, after a comparison of hail with the packages
of Arch Linux. The letters go on from W260 and give the order of the work. They are not the tiers
of D47. An applet starts with a row in `applets/manifest.yaml`.

| Tier | Commands | What the work needs |
| --- | --- | --- |
| D: done (W325) | `tput`, `tset`, `tabs`, `toe`, `infocmp`, `tic` | The programs of ncurses 6.6. `tset` is `reset` under another name. `clear`, `reset` and `less` also use the built-in terminals of `internal/terminals` when no database has the terminal. `captoinfo` and `infotocap` stay out. |
| E: done (W326) | `chronic`, `ifne`, `pee`, `errno`, `combine`, `isutf8`, `mispipe`, `vipe`, `vidir`, `zrun` | The programs of moreutils. `sponge` and `ts` are applets already. |
| F: done (W327) | `iconv`, `getconf`, `locale`, `gettext`, `ngettext`, `diff3`, `pv`, `whereis`, `ranlib`, `zipgrep` | Commands that scripts use often. `iconv` needs the tables of the character sets, and their size decides which ones hail holds. |
| G: done (W332, W333) | `namei`, `mcookie`, `hardlink`, `prlimit`, `choom`, `waitpid`, `pidwait`, `lslocks`, `lsipc`, `ipcmk`, `utmpdump`, `ul`, `col`, `tracepath` | Small tools of util-linux, procps-ng and iputils. `pidwait` belongs to `pgrep`. |
| H: done (W334, W335) | `rsync`, `parallel` | Two large programs. See below. |
| I: done (W336, W337) | `getfacl`, `setfacl`, `getcap`, `setcap`, `slabtop`, `lsfd`, `entr`, `inotifywait`, `nm`, `size`, `readelf` | Rights of files, mostly on Linux, and tools that need more work. The last five are done (W337). |

D90 says how far the work for the other systems goes. `lsipc`, `ipcmk`, `lslocks`, `choom`,
`slabtop`, `lsfd`, `getcap` and `setcap` read parts of Linux that other systems do not have.

`rsync` is done (W334). The maintainer chose code of hail on 2026-12-29, and not the module
`github.com/gokrazy/rsync`, whose README names protocol 27.

`parallel` is the program of GNU, which is in Perl and under the GPLv3. moreutils has another
program of that name, which stays out. The applet follows the documentation and the answers of GNU
parallel: the sources of arguments (`:::`, `::::` and the standard input), the replacement strings,
`-j`, `-k`, `--tag`, `--joblog`, `--resume`, `--halt`, `--retries` and `--pipe`. The jobs on other
hosts (`-S`) come last, through the applet `ssh`.

The items that the maintainer took out in W260 stay out. `ed`, `dc`, `man`, `telnet` and
`traceroute` keep the tier Out of the manifest.

## W322. A keeper built by TinyGo can answer a flush too early: Done

On 2026-12-28 `TestKeeperFlush` failed once in CI, in a build by TinyGo: the keeper of a job
answered 1 of 1000 flushes before it sent the signal that it got before. A thread of the keeper can
take a signal and run its handler later. The keeper sends itself two signals with a pause of 50
microseconds between them, and a busy system can run that thread after both. hail then does not see
that a signal reached the group of the job, and a function in the job can go on. A build by Go can
do the same in principle, and no test showed it there.

On 2026-12-29 a build by Go did it too, in 3 of 32 processes that ran the test under load. The keeper now
calls `proc.SettleSignals` (W323) before it answers. On Linux, 64 runs of 1000 flushes then had no late
signal.

`SettleSignals` waits on Linux only. On FreeBSD, `TestKeeperFlush` had 1 late signal in 1000 flushes in one
run on 2026-12-30, so the gap is still open on the other systems.

## W323. hail can see a signal of a child too late: Done

A program can send hail a signal and then end, as `sh -c 'kill -USR1 $PPID'` does. bash runs the
trap before its next command. hail waits for the signal after the program ends, but it did not see a
signal that a thread of hail took and whose handler did not run yet. The next command then ran
first, or a copy of hail that must end went on. On 2026-12-28 this failed `TestChildOfSubshellTrap`
once in CI, and in about 1 of 650 tries on a host under a heavy load.

On 2026-12-29 `proc.SettleSignals` fixed it on Linux. It reads `/proc/self/status` for a signal that the
kernel holds, and `/proc/self/task/*/stat` for a thread that runs a handler, and waits for both. One look
at the main thread is not enough, because the end of the program also causes SIGCHLD, and a second
thread can then take the first signal. The files of the threads stay open, because opening them takes
four times as long as reading them. The wait adds about 0.1 ms to each program that a script starts,
where such a program takes about 1.6 ms. The test tries only once again. Under load, 2 of 48 processes
that ran it 12 times failed before, and none of 48 after.

The other systems show no such state at a low cost, so the race stays there. No test failed for it on
them.

## W324. Three libraries make every start of hail slower: Done

On 2026-12-28, v0.4.0 took 8.7 ms at best to run `true` with every applet, and v0.3.1 took 7.8 ms on
the same host. `GODEBUG=inittrace=1` shows the packages that work at the start of every hail:

| Package | Time | What needs it |
| --- | --- | --- |
| `mattn/go-runewidth` | 0.5 to 3 ms | `rline`, and the applets `btop` and `nano`. It was there before v0.4.0. |
| `encoding/gob` | 0.5 to 1 ms | `go-git/gcfg`, which reads the configuration for go-git. It copies one value with gob. |
| `ProtonMail/go-crypto/openpgp` | 0.2 to 0.4 ms | go-git, for `Verify` of a commit and a tag. `git` of hail does not call it. |

The time of the first one is one page fault. Its init writes to a table of 2.2 MB, and with transparent
huge pages Linux then clears 2 MB. On 2026-12-29 the init took 0.5 ms on Linux, and 0.08 ms in a process
that turned huge pages off. `rline` keeps the package, because its widths must stay the same as those of
`tblfmt`. So a change of `btop` and `nano` alone gives nothing. A change of `go-runewidth` that fills the
table at the first use can remove the time. The maintainer decided on 2026-12-30 to keep that change
local, so hail accepts the time for now.

The other two come with go-git (D124), and hail cannot leave them out while it
imports go-git as it is. The maintainer accepted this cost on 2026-12-29.

## W325. The commands of ncurses: Done

Tier D of W321. The applets `tput`, `tset`, `tabs`, `toe`, `infocmp` and `tic` follow ncurses 6.6, and `reset`
is now `tset` under its other name. "The programs of ncurses" in [APPLETS.md](APPLETS.md) lists what
each one does, what is left out and what differs.

`internal/terminals` holds the entries of 39 common terminals. The applets and the port of tmux read it
after the database of the system. So `clear`, `reset`, `less`, `more`, `nano`, `pstree` and `tput` know
these terminals on FreeBSD, on NetBSD, on Windows and in a container without a database. Before, tmux
had a list of its own, and the applets had none.

Two faults of the old `reset` are gone. It wrote the strings of the terminal to the standard output, and
ncurses writes them to the standard error. It changed the modes of the terminal on Linux only.

`infocmp -C`, `-F`, `-K` and `-Q`, `toe -u` and `-U`, and `tput Co` use the names of termcap, the reader of
every entry of a source file and the writer of compiled entries of `github.com/xo/terminfo`.

`tic` came last, with `Source.Lookup` and `Source.DecodeEntry` of `github.com/xo/terminfo` v1.7.0. The checks
that `tic -v` adds in ncurses are not in hail. They are about 2,000 lines of C.

`stty` still works on Linux only. It does not use `applet/termmodes_bsd.go` yet, which translates the
settings of a terminal on macOS and the BSD systems to the bits of Linux and back.

## W326. The programs of moreutils, tier E: Done

On 2026-12-29 hail got `chronic`, `combine`, `errno`, `ifne`, `isutf8`, `mispipe`, `pee`, `vidir`,
`vipe` and `zrun` (W321). They follow moreutils 0.70. "The programs of moreutils" in
[APPLETS.md](APPLETS.md) gives the design and what differs.

- `applets/internal/moreutils` holds what they share: the shell of a command line, the editor, the
  terminal, the temporary files, and the options in the style of Perl.
- `applets/internal/mempipe` holds the pipe in memory that `applets/zwrap` had.
- `vipe` and `vidir` start the nano of hail where the system has no `vi`.
- `appletvet` lets an applet call `ErrnoName` of `golang.org/x/sys/unix`, which reads a table.
- A test of `vidir` gives it 4000 lists of random names, with links and directories, and checks that
  no file whose line stays loses its data. It found two ways to lose a file: a new directory that
  makes `new/../a` a name that exists, and a name that leads to another file after a rename.

A signal removes the temporary files of these programs too (D133). After the editor of `vipe` or
`vidir` started, the file stays, because it can hold what the user wrote. `zrun` of the reference
leaves its file. `chronic` removes the name of its file when it makes it, except on Windows.

## W327. The commands that scripts use often: Done

These ten applets are tier F of W321: `diff3`, `getconf`, `iconv`, `ranlib`, `zipgrep`, `whereis`, `locale`,
`pv`, `gettext` and `ngettext`. [APPLETS.md](APPLETS.md) says what each one does, and what differs from its
reference.

- `diff3` runs the applet `diff`, which has the argument `---no-directory` of GNU diff now.
- `applet.Host` has the new part `Limits`, which `getconf` reads. In the shell, it gives the limits of
  `ulimit`.
- `iconv` and `gettext` share the character sets of `applets/iconv`.
- `zipgrep` runs the applet `grep`, and `ranlib` the code of `ar`.
- The module `golang.org/x/text` was an indirect dependency, and is a direct one now.

The maintainer decided on 2026-12-29:

- `iconv` converts Japanese, Korean and Chinese text in the forms of Unicode only. The old sets, such
  as EUC-JP, Shift_JIS, EUC-KR, GBK and Big5, stay out.
- `getconf GNU_LIBC_VERSION` is an error on a system without the GNU C library.

Left for later:

- The values of `getconf` for the BSD systems come from their headers and their manuals. Where hail does not
  know a value, the applet says so.
- The formats of `pv` (`-F`), and the flags that watch another process (`-d`).

## W328. Numbers in the locale of the user, and two links of one name in tar: Done

bash and many programs write a number in the locale of `LC_NUMERIC`, and hail wrote a point
in every locale. The maintainer decided on 2026-12-30 that hail follows the locale. The
shell and 34 applets now do. D132 holds the rule, the list, and what keeps the point.

- `internal/numeric` finds the locale and reads its signs from the files of the system.
  `internal/cmd/numericgen` writes a table from `golang.org/x/text`, which serves Windows.
  `applet.Invocation.Numbers` gives the answer to an applet.
- hail gave the output of bash in every locale of glibc 2.44 and of macOS 15. Each applet
  gave that of its reference in `de_DE` and `en_US`, in what concerns the signs. 15 of them
  were also compared in 10 locales with rarer signs. The cases in `testdata/applets` bring
  a small file `LC_NUMERIC` of their own, so they do not depend on the locales of the host.
- One difference from bash stays. bash warns when a script names a locale that the system
  lacks, and hail does not (D41).
- Three faults of other kinds came out. `find -mmin -1` did not find a file of the last
  minute, and each `-mmin -N` was one minute short. `find` refused a fraction, such as
  `-mmin 1.5`. `fallocate` refused one in a size.

The second part is `tar`. The maintainer decided on the same day that hail follows GNU tar
1.35. When the target of a symbolic link is absolute or holds `..`, GNU tar makes the link at
the end of its run, and until then an empty file stands in its place. Of two such links with
one name, it keeps the first. A hard link to such a file becomes that link too. For every
other pair of members, the last one wins. hail does the same now, with the options
`--keep-old-files`, `--skip-old-files`, `--overwrite` and `--unlink-first`, which are new.

hail is stricter in one point. It makes every symbolic link at the end, also one that stays
inside the folder and also with `-P`. So no member of an archive goes through a link of the
same archive. The files are the same in every case that was compared but one, and some
messages differ. In that case, `-U` removes a waiting link that also has a hard link. GNU
tar then leaves an empty file, and hail makes the link. `tar` has no `--keep-newer-files`,
`--recursive-unlink` or `--no-overwrite-dir`.

## W329. The name /dev/tty on Windows: Done

On Windows, a program that asked the user through `/dev/tty` failed with `No such file or directory`,
because the name was a file under `C:\hail`. The maintainer decided on 2026-12-30 that hail gives the
name before the next release. The os backend of `vfs` now opens the console for it, as it opens NUL
for `/dev/null` (W245), so the shell, the applets and the guests all get it. The section on Windows
in [DESIGN.md](DESIGN.md) says what each open gives, and when it fails.

| Caller | Before | Now |
| --- | --- | --- |
| `read x </dev/tty`, `echo x >/dev/tty`, `tee`, `cat` | The error | The console |
| `xargs -o` | The input stayed empty | The keys |
| `xargs -p`, `cpio --rename`, `tar -w` with an archive from a pipe | The error | The keys |
| `ssh`, `ssh-keygen` | No prompt, or the standard input | A prompt with no echo |
| `nano` with a standard input that is not a console | The error | The keys |
| `less` | It opened `CONIN$` itself | The shared way |
| `more` with a text from a pipe | It read its keys from the screen, which gives none | The keys |

The session of an applet (W128) had three faults on Windows that no caller reached before, and
they are corrected with this:

- A session that reads whole lines gave each key alone, with CR for Enter and with no echo. `ssh`
  waits for a newline, so its prompt did not end. The session now edits the line itself
  (`applet/lineinput.go`).
- A session took the handle of the keys for the screen. The bit that turns on the escape sequences
  of the screen turns on the echo of the keys. `rar` and `7z` turn the echo off this way, and
  showed the password.
- A session on the standard error reads the keys on Unix. The screen of a console gives no keys, so the
  session now opens them.

A `read` from a standard input that is a console kept the CR of each line. It now drops it, as Git Bash
does. An applet that runs as a whole process still gets CR LF from such an input.

On 2026-12-30 the tests ran in the VM hail-win11, and showed two differences from Git Bash that are
corrected now. An argument `/dev/tty` of a program of Windows stays as it is, and became
`C:/hail/dev/tty` before. The shell gives `ComSpec`, `CommonProgramFiles`, `ProgramFiles`,
`SystemDrive`, `SystemRoot` and `windir` of Windows their names in upper case. Before, `$SYSTEMROOT`
was empty in hail.

The tests also showed that `C:/WINDOWS/System32/cmd.exe //c dir` failed in hail, because `cmd.exe`
takes a `/` in its own name for an option. A program of Windows now gets its whole path with `\` as its
name, as Git Bash gives it. A name that `exec -a` gives stays.

These parts stay as they are:

- `python3` and `perl` open `/dev/tty` to read or to write, and not for both, because their modules take
  one file. A line then ends with CR LF.
- hail does not see a terminal of mintty when both outputs go to other files. The open then gives the
  hidden console, and a read waits.
- `git` asks for a password only through `GIT_ASKPASS` on every system.

`TestDevTTY` runs hail in a terminal on Unix and in a pseudo console on Windows, through the package
`guests/tmux/ptytest`. `TestDevTTYNoTerminal` and `TestTTYNoConsole` run it without a user.
`TestSessionTerminal` tests the session, and `TestTTYRedirection` the shell with files in place of a
console.

## W330. sshd reads its configuration again on SIGHUP

OpenSSH reads its configuration and its host keys again on SIGHUP, and keeps the connections that
are open. The applet `sshd` reads both once, at the start. The maintainer chose on 2026-12-30 to add
this later. Until then, a restart does it and ends the open connections. A configuration with a
fault must leave the running server as it is, with a message.

## W331. A job of & starts slowly on macOS

On 2026-12-30 a measurement in the VM of macOS 15 (amd64, 8 processors) gave these times until a job
of `&` was ready:

| Command | One run at a time | 8 at once |
| --- | --- | --- |
| `/bin/sleep 5 & kill -9 $!; wait $!` | 279 to 418 ms | 490 to 618 ms |
| The same after `set -m`, with `%1` | 3 to 45 ms | 11 to 41 ms |

Without `set -m`, the job ignores SIGINT and SIGQUIT, so hail starts it through a copy of itself (D6).
The start of that copy is probably the slow part. Find out what takes the time: the size of the
binary, the init of its packages, or the check of the binary by macOS. The answers of hail are right,
and only late.

## W332. The first half of tier G: Done

`namei`, `mcookie`, `hardlink`, `prlimit`, `choom`, `waitpid`, `ul` and `col` of util-linux 2.42.4,
and `pidwait` of procps-ng 4.0.8, are applets since 2026-12-30 (W321). [APPLETS.md](APPLETS.md) says
under "The small tools of util-linux" what differs from the references, and what each system has.

New parts of the base:

- `Host.Exits` waits for the end of a process that is no child: with a descriptor of the process on
  Linux, kqueue on macOS and the BSD systems, and a handle on Windows.
- `Host.ProcLimits` reads the limits of a process, and sets them on Linux. `ProcAttr.Limits` gives
  a program limits. An applet in the shell sees the limits of `ulimit`.
- `Host.OOMScores` and the setting `OOMScore` of `proc` are for `choom`.
- `Invocation.LinkUnfinishedIn` makes a second name that a signal removes.
- `vfs.Dedupe` and `vfs.SharesBlocks` share the blocks of two files on Linux.
- `applettest.SelfRun` runs an applet as a process of its own in a test, and `applettest.Sleeper`
  is a process to wait for.

`pgrep` and `pkill` now read the standard input for `-F -`. They looked for a file `-` before.

Left out:

- `prlimit --pid` on macOS and the BSD systems, for another process. FreeBSD and NetBSD give
  the limits of a process through sysctl (`kern.proc.rlimit` and `proc.PID.rlimit`), and hail does
  not read them yet.
- `namei -Z`, which needs SELinux.
- `hardlink --reflink` outside Linux.

## W333. lslocks, lsipc, ipcmk, utmpdump and tracepath: Done

On 2026-12-30 hail got these five applets, the second half of tier G of W321. The first four follow
util-linux 2.42.4, and `tracepath` follows iputils 20250605. [APPLETS.md](APPLETS.md) says what each one does on
each system, and what differs from its reference.

- The part `IPC` of the host works on macOS, FreeBSD, NetBSD and OpenBSD now, so `ipcs` and `ipcrm` work there
  too. It also makes objects, and has the POSIX objects of Linux.
- `applet.FileLocker` reads the locks of files on FreeBSD.
- `applet.PathPinger` sends packets of UDP and reads the queue of errors of the socket on Linux.
- `applets/internal/utmp` has a reader that goes forward through a file and gives each record in its order.
- `applets/internal/scenetest` runs an applet and its reference on the same canned system.
- `applets/internal/iputils` holds the reader of numbers of `ping` and `tracepath`.

Left out:

- The locks of files on the systems other than Linux and FreeBSD, which give no list of them.
- The objects of POSIX IPC outside Linux, which have no list there.
- `tracepath` for IPv4 on NetBSD and OpenBSD, which cannot set the flag "don't fragment".

## W334. The applet rsync: Done

`rsync` is an applet of hail since 2026-12-30 (W321). "rsync" in [APPLETS.md](APPLETS.md) lists what is
in, what is out and what differs.

- The package `applets/rsync` holds the protocol, the list of files, the search for blocks, the filters
  and both sides of a transfer. `applets/internal/xxh` holds xxHash.
- `vfs.TreeDir` is new. It is an open directory, and each of its methods takes one name in it and never
  follows a link. The receiver works only through it.
- `contrib/build-references.sh` builds the reference, rsync 3.5.3.
- hail also speaks protocol 29, for openrsync of macOS. A run on macOS 15 on 2026-12-30 copied trees
  between hail and `/usr/bin/rsync` with each of them as the client, in both directions.
- The tests copy random trees with hail and the reference on each side. A hostile sender and a hostile
  receiver try to leave the target. Each decoder of the connection has a fuzz target.

These parts are left:

- The daemon (`--daemon`), and the options that APPLETS.md names as out.
- One goroutine reads the source, searches for blocks and computes the checksums. A second one can make
  a large file faster.

## W335. GNU parallel: Done

On 2026-12-30 hail got `parallel` and `sem` (W321). They follow GNU parallel 20261122. "parallel and
sem" in [APPLETS.md](APPLETS.md) gives the design, the options that are in and out, and what differs.

- The shell runs both as a process of their own, as it runs `git`, because `parallel` catches signals and
  starts groups of processes.
- The runner of the applets has the new attribute `Leave`. With it, the runner does not wait for a child
  that a program left behind and that still holds a pipe.
- An applet that starts through a link to hail finds the program of hail behind the link now. macOS gives
  the link, so the jobs of `parallel` ran `parallel` again there.
- hail runs the simple Perl of `{= =}` itself, and gives other Perl to the perl of hail or to `perl`.
- `FuzzQuotes` compares the arguments of a job with those that went in, for the shell of hail and the POSIX
  shells of the host. `FuzzExpr` runs any expression.
- `internal/cmd/appletgolden` records the answers of the pinned release to 181 cases.

Left for later:

- Jobs on other computers (`-S`), through the applet `ssh`.
- `--round-robin`, `--tee`, `--shard`, `--bin` and `--group-by`.
- `sem` on Windows. It needs locks of files there, which `applet/locks_other.go` does not have.

## W336. The rights of files, slabtop and lsfd: Done

Done on 2026-12-30, as the first half of tier I of W321. `entr`, `inotifywait`, `nm`, `size` and
`readelf` are the other half.

- `getfacl` and `setfacl` follow acl 2.4.0. They work on Linux, FreeBSD and NetBSD, through the new
  interface `ACLs` of `vfs`.
- `getcap` and `setcap` follow libcap 2.78, on Linux.
- `slabtop` follows procps-ng 4.0.8, on Linux.
- `lsfd` follows util-linux 2.42.4, on Linux. Its tests play tapes of a real system, as those of `lsof`
  do. The host got the part `FileProbe` for it.

"getfacl and setfacl", "getcap and setcap", "slabtop" and "lsfd" in [APPLETS.md](APPLETS.md) say what
each system has and what differs from the references.

The change of a mode in a tree also got safer: `Chmod` of a directory of `vfs` no longer follows
a symbolic link that another user puts in the place of a file.

## W337. The applets that watch files and read object files: Done

`entr`, `inotifywait`, `nm`, `size` and `readelf` are the second half of tier I of W321.
[APPLETS.md](APPLETS.md) says what each one does, what each system tells, and what differs from the reference.

- `applet.Host` has the new part `Watcher` (D134). It uses inotify, kqueue and `ReadDirectoryChangesW`
  through `golang.org/x/sys`, and hail has no new module.
- `applets/internal/objfile` reads ELF, Mach-O and PE with bounds, and `applets/internal/arfile` reads an
  archive for `nm`, `size`, `readelf`, `ar` and `ranlib`.
- The applet `awk` has `-S` (`--sandbox`) of GNU awk, which `entr -x` uses.
- `applettest.Watches` gives a test its own events, and `applettest.Output` lets a test wait for output.

The tests wait for events with a bound, and never sleep for a fixed time. `entr` passes 52 of the 54 tests of
entr 5.9. The other two compare the text of its usage. `inotifywait` passes the tests of inotify-tools
for it, but for the last line of one test, which starts the program `fsnotifywait`. hail does not have that program,
because it uses fanotify.

Left for later:

- The dump of DWARF (`readelf -w`).
- `-C` of `nm` and `readelf`. No module of hail demangles a name.
- `-F`, `-S` and `-M` of `inotifywait`, which need fanotify, and root for most of their work.

## W338. os.chmod and the mode of a file in Python

In `python3` of hail, `os.chmod` returns without an error and changes nothing, and `os.stat`
shows the mode of each file without its permissions. The module `os` has no `chown`. go-python
0.4.0 does not pass these calls to the host: its base has the functions `path_chmod` and
`path_filestat_mode`, and the interpreter does not call them. Found on 2026-12-30 with W315. A
new release of go-python can bring them, or the code that `guests/python` runs at the start of
the interpreter can replace the functions of `os`.

## W339. A program that waits in the open of a named pipe on OpenBSD

On OpenBSD, `parallel --pipe --fifo` sometimes lost a whole block, or never ended. It opened
the named pipe to write and waited in that call for the job to open it. Since 2026-12-30 it
opens the pipe with `O_NONBLOCK` and tries again until the job reads. 48 of 48 runs then
passed on OpenBSD 8.0, where 2 of 5 failed before. A small program that opens a pipe in the
same way as before lost nothing in 1600 runs, so the cause in the system is not known. The
shell itself also waits in the open for `>pipe` and `<pipe`. No test showed a fault there yet.

## W340. rsync and SSH between pairs of systems: Done

On 2026-12-30 `rsync`, `ssh`, `scp`, `sftp` and `sshd` of hail ran between Linux, macOS, Windows,
FreeBSD, NetBSD and OpenBSD, in each pair and in both directions. On each side ran either hail or the
native program. The native programs of rsync were the releases 3.2.8 to 3.5.3. `sshd` of hail runs on
Windows since then (W343). The runs found these faults, which are repaired:

- On Windows, `mkdir -p /c/x` failed at the root of the drive.
- On macOS and the BSD systems, `rsync -p` did not set the mode of a symbolic link.
- `rsync -n --delete` to a directory that is not there ended with status 23.
- A server of `rsync` that ended with an error sometimes lost its message.
- On Windows, an applet gave a native program its own path in the form of the shell. `ssh.exe -J`
  starts itself again by that path, and failed.
- On Windows, `x=$(ssh.exe HOST COMMAND)` never ended, and neither did `rsync`, `scp` and `sftp` through
  `ssh.exe`. `ssh.exe` needs pipes for overlapped input and output. `proc.Pipe` now gives each child
  such an output, as Git Bash does, and the applets give `ssh.exe` such an input too.
- On Windows, no applet found a socket of Unix by a path of the shell, such as `/tmp/s`. This held for
  `nc -U`, `ssh`, `ssh-add` and `curl --unix-socket`.

These faults are in the native programs, and hail cannot repair them:

- `ssh.exe` 9.5 of Windows never ends when its input is another kind of pipe, or a file of 200 KB.
  `echo hi | ssh.exe HOST cat` hangs in hail as it does in Git Bash.
- `sshd.exe` of Windows gives no output of a program for `ssh -tt`. Through PowerShell, its default
  shell, each error of a command gives the status 1.
- rsync 3.5.3 of MSYS2 sometimes ends with "safe_write failed" as the server behind `sshd.exe`, also
  with a native client.
- rsync 3.5.2 of pkgsrc on NetBSD cannot copy extended attributes. With `-X` it does not find the attributes that
  it lists, also on one computer.

## W341. /dev/tcp and /dev/udp in a redirection

bash opens a connection for `/dev/tcp/HOST/PORT` and `/dev/udp/HOST/PORT` in a redirection. hail looks
for a file of that name and fails. Found on 2026-12-30 with W340.

## W342. /dev/urandom on Windows

On Windows, hail has no `/dev/urandom`, `/dev/random`, `/dev/zero` and `/dev/full`. Git Bash has them, and scripts
read from them, as in `head -c 16 /dev/urandom`. Found on 2026-12-30 with W340.

## W343. sshd on Windows: Done

The maintainer chose on 2026-12-30 that `sshd` runs on Windows too. It serves the user that runs it, as on
the other systems. "sshd" in [APPLETS.md](APPLETS.md) says what differs there. The tests of `applets/sshd`
run on Windows with the shell of Git for Windows.

- A client of `scp -O` starts `scp` on the server. hail then runs its own `scp`, because `scp.exe` ends with
  an error there.
- `StrictModes` can check the rights of `authorized_keys` when `vfs` reads the lists of access of
  Windows. This is left for later.

## W344. ssh-agent in the background on Windows

On Windows, `ssh-agent` without `-D` ends with "starting a session: unsupported operation". It starts itself
again in a new session of Unix, which Windows does not have. `ssh-agent -k` also needs a way to end a
process in order there. Found on 2026-12-30 with W343.

## W345. rsync with the protocols 27 and 28: Done

Since 2026-12-30, `rsync` of hail also speaks 27 and 28, and so works with openrsync of OpenBSD 8.0, which
knows only 27. "rsync" in [APPLETS.md](APPLETS.md) lists what these versions cannot carry.

- A run on OpenBSD 8.0 and on macOS 15 copied trees between hail and the openrsync of the system, with each
  of them as the client, in both directions. The pairs of W340 ran again over SSH, and hail passed as each side.
- The native rsync 3.2.8 to 3.5.3 waits without an end when it receives from openrsync of OpenBSD. hail
  does not.
- `TestTrees` and `TestOptions` have twins for 27 and 28, which compare hail with rsync 3.5.3. `TestOpenrsync`
  runs on a host that has openrsync.

The work found four faults of hail with older versions, and repaired them:

- hail closed the input of the other side as soon as it had the last data. openrsync of macOS takes that for a
  lost connection, and ends with the status 14 and without a message. hail now reads until the other side ends
  its output.
- With 29, a list with a pipe, a device or a hard link was damaged when the user or the group of that file was not
  that of the file before it. Both sides then waited without an end.
- With 29, hail as the receiver waited without an end for a file that the sender could not read.
- hail said nothing when the other side ended with an error of its own after a whole transfer. It now prints
  that status.

## W346. Small differences from bash that the security tests found

None of them changes the rights of a user. `knownText` of `internal/cmd/privtest` hides them.

- When bash runs one program as the last command of `-c`, it replaces itself with the
  program and lowers `SHLVL` for it. hail gives the program its own `SHLVL`.
- An error of a function that came from the environment says `environment: line 0: ` in
  hail. bash leaves `line 0: ` out, but for the errors of builtins.
- In a file of `BASH_ENV`, `set -x` of bash writes one `+`, and hail two. In a script without
  a line `#!`, bash writes one more `+` than hail.
- bash keeps the value of an exported `BASHOPTS` from its start when the POSIX mode goes on.
  hail exports the options that are on. A hail under its own name exports `applet_fallback`
  too.
