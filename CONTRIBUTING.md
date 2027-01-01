# Contributing to hail

Report a bug, ask a question, or propose a feature in
[Discussions](https://github.com/xo/hail/discussions).

Read three things before you change anything:

- [AGENTS.md](AGENTS.md) holds the rules. It is written for a coding agent,
  and every rule in it applies to a person.
- [docs/DESIGN.md](docs/DESIGN.md) holds the design.
- [docs/decisions/](docs/decisions/README.md) holds each decision, with its
  status.

Do not decide an open question on your own. The open questions are at the end
of [docs/PLAN.md](docs/PLAN.md). Ask the maintainers.

## Running the tests

Run the tests with Go, with cgo turned off, as CI does. hail is pure Go,
and ox, inputrc and rline import `os/user`, which links the C library when
cgo is on:

```bash
CGO_ENABLED=0 go test ./...
```

On Linux, run the tests with TinyGo too. TinyGo on other systems is not
supported (D30). The tools under `internal` are not part of hail, and run
under Go only, so leave them out:

```bash
tinygo test -tags noasm -stack-size=8MB $(go list ./... | grep -v -e /internal/ -e /guests/ -e /cmd/)
```

The packages `pattern` (D40) and `regex` (D86) are Go modules of their own,
and `./...` at the root does not enter them. Run the tests of each one in its
folder, with each compiler:

```bash
(cd pattern && go test ./... && tinygo test -stack-size=8MB ./...)
```

```bash
(cd regex && go test ./... && tinygo test -stack-size=8MB ./...)
```

hail builds both from their tags. To try a change of one in hail, run
`go work init . ./pattern ./regex` at the root, and do not commit `go.work`.

Every build of hail by TinyGo, and every test, needs `-stack-size=8MB`. Under
TinyGo each goroutine has a stack of fixed size, 64 KB without the flag, and
a deep recursion in a pipeline stage crashes hail. `TestGoroutineStack` fails
without the flag. D28 holds the measurements. A build of hail also needs the
tag `noasm`, because the applets `file` and `zstd` need it (W121):

```bash
tinygo build -tags noasm -stack-size=8MB -o hail .
```

Run the tests that start hail through `contrib/contain.sh`, as the section
on running a build of hail safely says:

```bash
go build ./... && go vet ./...
contrib/contain.sh go test -vet=off ./...
```

`contrib/contain.sh` allows 4 GB of memory, and ends a run that needs more
with no message but `Terminated`. The compiler and `go vet` need more than
that for Python and Perl, so the first line runs both outside the limit.
`go test` runs a `go vet` of its own, and `-vet=off` leaves it out.

Under TinyGo each goroutine is a thread, and the tests of `interp` start
more than the 1024 tasks that `contrib/contain.sh` allows by default. Give
the TinyGo tests a higher limit:

```bash
HAIL_TASKS=8192 HAIL_MEMORY=8G contrib/contain.sh tinygo test -tags noasm -stack-size=8MB $(go list ./... | grep -v -e /internal/ -e /guests/ -e /cmd/)
```

On Linux, the tests of the interactive shell run hail on a pseudo-terminal,
send keys, and compare the screen after each key with a golden transcript in
`app/testdata/pty`. Each session runs in a new home directory, so no file of
yours reaches hail. After a change that alters what the screen shows, write
the transcripts again and read the diff before you keep it:

```bash
contrib/contain.sh go test -run TestInteractive -update ./app
```

A test that needs bash skips when bash is not on the path. The tests of GNU
bash are read from a build of bash outside the repository, and never
committed (D8). The section on running the tests of bash says how.

The tests of Windows itself are in the files that end with
`_windows_test.go`. The tests of the rules of Windows in `interp`, in
`interp/windows_test.go`, of the paths in the form of Git Bash (D36), in
`interp/msys_test.go` and `vfs/msys_test.go`, and of the command lines in
`proc`, run on every system. Run the tests of Windows in the Windows VM, as
[docs/VMS.md](docs/VMS.md) says:

```bash
contrib/vm/hail-vm.sh test win ./proc
```

```bash
RUN='Win|Windows|Shebang|CRReader|MSYS' contrib/vm/hail-vm.sh test win ./interp
```

## CI

CI is three workflows of GitHub Actions, in `.github/workflows`. Every build
and test by Go in them sets `CGO_ENABLED=0`.

`test.yml` runs for each push and each pull request. It has five jobs:

- `test` runs on Linux on amd64 and arm64, and on Windows. It
  makes sure that gofmt finds nothing to change, builds hail, and makes
  sure that no build links `runtime/cgo`. It runs `go vet` in the root
  module and in the module in `test/`, and then `go test`. On Linux, the
  tests run through `contrib/contain.sh`, and the job also checks the rules
  of the applets with `internal/cmd/appletvet` (W81).
- `tinygo` builds and tests hail with TinyGo 0.45.0 on Linux, with
  `-stack-size=8MB` (D45, D28, D30). It leaves out the tools under
  `internal`.
- `wasm` builds the WASI build and the browser build with each compiler,
  and the WASI build for `wasip2` with TinyGo (W31). It sets
  `HAIL_WASM_TEST=1` and runs `TestWASI`, `TestBrowser` and the test in
  `test/` that drives the page in Chrome. It installs wazero, wasmtime and
  wasm-tools, and uses the Google Chrome and the node of the runner.
- `cross` builds and vets hail with Go for each target that no runner tests:
  macOS, Windows on arm64 and 386, FreeBSD on amd64 and arm64, NetBSD,
  OpenBSD, Android on arm64 and Linux on 386.
- `compat` runs the YAML cases under a build of Go and a build of TinyGo,
  and prints the report. It fails when the count of the cases that pass
  falls below the floor of the build. The floors are in the matrix of the
  job.

`macos.yml` tests hail with Go on macOS. It runs only when a maintainer
starts it on the Actions page, because GitHub often has no free runner for
macOS (D75). So a green run of `test.yml` says nothing about the tests on
macOS. Start `macos.yml` before a release. [VMS.md](docs/VMS.md) describes
a VM with macOS on x86_64, which runs the tests without a runner of GitHub.

The count of the YAML cases that pass on the runner can differ from the
count on the host that recorded the golden files. The harness puts the
facts of its own host in the golden answers (W32), but some facts it cannot
learn, such as which shell `/bin/sh` is. When the count on the runner
rises, the job prints a notice. Then raise the floor in `test.yml` to the
new count.

On Linux, each job that starts hail first starts a systemd user manager,
through `.github/actions/user-systemd`. `contrib/contain.sh` and the
harness then run inside a scope with limits. If the manager does not start,
they fall back to `ulimit -u`, and the step prints a warning.

`release.yml` runs when a maintainer pushes a tag that starts with `v`. It
builds hail with Go for Linux, macOS and Windows on amd64 and arm64, and for
FreeBSD, NetBSD and OpenBSD on amd64. main.go has no variable for the
version. Go
takes the version from the tag, and the job makes sure that each binary
holds it. `GO_VERSION` in the workflow names the release of Go. Before a
release, set it to the newest patch release, which can hold security fixes.
The job also builds the WASI builds for `wasip1` and `wasip2`, which hold the
shell alone (D76), and the browser build with TinyGo and `-no-debug`. The archive of the browser build holds the
`wasm_exec.js` of TinyGo. When every archive is there, the job publishes the
release (D85). A tag with a `-` in its version makes a prerelease.

The message of the tag holds the notes of the release. Write the notes to a
file, and make the tag from it. Without `--cleanup=whitespace`, git drops each
line that starts with `#`:

```bash
git tag -a --cleanup=whitespace -F notes.md vX.Y.Z
```

hail holds a list of certificate authorities for a system that has none (D83).
Before a release, take the newest list, and commit `go.mod` and `go.sum`:

```bash
go get golang.org/x/crypto/x509roots/fallback@latest && go mod tidy
```

hail also holds the names of devices for a system without a list of them (D125).
Take the newest lists, and commit the files that change:

```bash
go run ./internal/cmd/deviceids
```

`apt.yml`, `rpm.yml` and `homebrew.yml` publish the latest published
release to `apt.xoxo.sh`, to `rpm.xoxo.sh` and to the formula of hail in
xo/homebrew-xo (D61). They run every 12 hours, and a maintainer can run
each one by hand. They read the secrets that D61 lists. The apt and rpm
repositories hold the programs of xo other than usql, so a change to
`apt.yml` or `rpm.yml` must keep the rules of D61: a run writes and
deletes only the files of hail.

## Checking the platform

`internal/cmd/probe` checks what hail needs from the platform and from ox,
rline and transit, under each compiler. W2 in
[docs/BACKLOG.md](docs/BACKLOG.md) holds what it found. Build it with each
compiler:

```bash
go build -o /tmp/probe-go ./internal/cmd/probe
```

```bash
tinygo build -o /tmp/probe-tinygo ./internal/cmd/probe
```

Run each binary with no arguments. It runs every step but `terminal`, and
prints `ok`, `skipped` or `FAIL` for each step:

```bash
/tmp/probe-tinygo
```

The step `terminal` needs a terminal. Run it in a terminal emulator, type a
line at the prompt `probe-1$`, type a line for the child, and type a line at
the prompt `probe-2$`:

```bash
/tmp/probe-tinygo terminal
```

Under TinyGo 0.44.0 the step `pipe` fails, because `os/exec` cannot start a
child there. That is the finding of W2, and not a fault of the probe. Under
TinyGo 0.45.0 the step passes, because `os/exec` starts a child with its
files there. hail still starts a child with its own spawner (D24).

## Comparing the parser with brush-parser

The package `syntax` is a port of brush-parser. `internal/brushref` is a small
Rust program that prints what brush-parser makes of each input, at the release
that `docs/PORT.md` pins. The tests in `syntax/brush_test.go` give it the
scripts of the YAML cases of brush, and compare its answers with the answers
of the port. They need Rust, and a checkout of brush at the pinned release.

Build the program. Cargo fetches brush-parser and the crates it needs from
crates.io:

```bash
(cd internal/brushref && cargo build --release)
```

Name the program and the folder of the YAML cases, and run the tests:

```bash
HAIL_BRUSHREF=$PWD/internal/brushref/target/release/brushref HAIL_BRUSH_CASES=/path/to/brush/brush-shell/tests/cases go test -run MatchBrush -v ./syntax
```

Without the two variables, the tests skip. Each test prints how many inputs
match, and the first inputs that differ.

## Running a build of hail safely

A shell can start copies of itself without end, through `"$BASH"` in a
script. A fault in hail then fills the process table and the memory of the
host within seconds. On 2026-11-28 a build of hail did this during a run of
the YAML cases, and the host stopped.

`internal/cmd/compat` and `internal/cmd/golden` contain themselves. Each runs
itself again inside a scope of systemd with `TasksMax=4096` and
`MemoryMax=8G`, and says so on its first line. Without systemd, each lowers
the limit of processes of the user instead. Run every other command that
starts hail through `contrib/contain.sh`:

```bash
contrib/contain.sh ./hail -c 'echo hi'
```

`HAIL_TASKS` and `HAIL_MEMORY` change its limits, which are 1024 tasks and
4 GB.

## Running the YAML cases

`internal/cmd/compat` runs the YAML cases of brush under a shell, and
compares each answer with the golden answer of bash, or with the answer that
the case gives. It prints how many cases pass, fail and are skipped, by file.
Build hail with Go, or with TinyGo and `-stack-size=8MB` (D28), then run,
from the root of the repository:

```bash
go run ./internal/cmd/compat --shell /path/to/hail
```

`--run compat/arrays` keeps the cases whose file and name hold that text.
`--verbose` prints what differs in each case that fails. `--strict` exits with
status 1 when a case fails. The harness starts the shell as `bash`, so that
its errors begin with "bash:", as the golden answers do.

On Windows, the harness holds itself and each case in a job object with
the same limits, and the cases run the programs of Unix from Git for
Windows (`compat.TestPath`, or `HAIL_COMPAT_PATH`). The cases that set
`pty` are skipped there. `contrib/vm/hail-vm.sh compat win` runs the cases
in the Windows VM and prints the report.

On Linux, FreeBSD and NetBSD, a case that sets `pty` runs on a
pseudo-terminal, as in the harness of brush. The input of such a case is a script for the terminal:

- A line `#expect:text` waits for the text in the output.
- A line `#send:key` sends a key: `Ctrl+C`, `Ctrl+D`, `Tab` or `Enter`.
- A line `#expect-prompt` waits for the prompt `test$ `.
- Any other line is typed, with no line feed.

Each wait ends after the `timeout_in_seconds` of the case, or after 10
seconds. A wait that fails ends the case with the exit status 1, and its
error takes the place of the errors of the shell. The output of the case is
all that the shell wrote to the terminal, without escape sequences and
carriage returns, as `make_expectrl_output_readable` of brush cleans it. On
another system, the harness skips these cases.

Each case runs in a session of its own. When the case ends, the harness and
the recorder kill every process that is still in that session, such as a job that the case left
running. `internal/cmd/compat` and `internal/cmd/golden` also kill every other
process of their systemd scope when they end, or when Ctrl+C stops them, so
that nothing of a case outlives the run. They do this only in a scope that
they made for themselves, and not in the scope of `contrib/contain.sh`.

Two cases in `prompt.yaml` print the date and the time, and their golden
answers hold the time at which bash ran. brush runs bash and the shell under
test at the same moment, which golden files cannot do, and the clock of bash
cannot be fixed without a library that fakes the clock of every program. So
the recorder marks such a part with `clock`, and the harness compares it by
its form. Each run of digits counts as one digit, each run of blanks as one
blank, and each word counts only by the case of its letters. `clockCases` in
`internal/compat/clock.go` names these cases.

Some cases in `builtins/ulimit.yaml` print the limits of resources of the
host. Linux sets the limit of processes of a user and the limit of pending
signals from the memory of the host, and they can change after a restart.
Each system sets others, such as the limit of locked memory. So when the
harness loads the golden answers, it puts in the limits of its own process,
which the shell under test inherits, and compares the answer exactly. For
the soft limit of open files, it asks a child, because the runtime of Go
raises that limit in its own process (D35). `hostLimitCases` in
`internal/compat/limits.go` names these cases.

Other golden answers hold other facts of the host that recorded them: the
paths of programs that a search of PATH finds, the contents and the help
of a program, the name of the host, the user, its ID, its home directory
and its login shell, and the date in the time zone of the host. The harness
puts in the facts of its own host in the same way (W32). `hostFactCases`
in `internal/compat/hostfacts.go` names these cases. A fact that the
harness cannot learn stays as it is, such as the name of a user that
`/etc/passwd` does not hold.

To check the harness itself, run it under the bash that wrote the golden
files. Every case with a golden answer must pass, the cases that set `pty`
among them:

```bash
HAIL_COMPAT_BASH=/var/tmp/hail-bash/bash-5.3.20/install/bin/bash go test -run Harness -v ./internal/compat
```

A subshell of hail is not a process (D44). So each harness skips the tests
that pass only when a subshell is a process, such as a test that sends a
signal to `$PPID` from a subshell or lists `/proc/$$/fd`.
`internal/compat/processonly.go` holds the list of each harness, with the
reason of each test. Each report counts these tests in the
column `D44`, apart from the other skips, and `--verbose` prints the
reasons. Add a test to a list only when the process model is the only
reason that it fails. `go test ./internal/compat` makes sure that each
test of a list still exists, in the suites that are fetched.

## Recording the answers of bash

The harness compares hail with golden files that hold the answers of bash
5.3.20 to the YAML cases of brush (D25). `internal/cmd/golden` records them. A
person records them on Linux, after a change of the pinned release of bash or
of the copied cases, and commits the files.

Build bash with `contrib/build-bash.sh`. It fetches the archive and the
patches that `docs/PORT.md` pins, refuses a file with another SHA-256, and
builds `/var/tmp/hail-bash/bash-5.3.20`, outside the repository:

```bash
contrib/build-bash.sh
```

Then record, from the root of the repository:

```bash
go run ./internal/cmd/golden --bash /var/tmp/hail-bash/bash-5.3.20/install/bin/bash
```

The tool refuses a bash of another release. It runs each case as the harness
runs it, the cases that set `pty` on a pseudo-terminal among them, and it
marks the parts that hold the time of the recording with `clock`. It prints
how many cases it recorded, skipped and found unstable. Read the diff of the
golden files before you keep it, and run `go test ./internal/compat`.

### Recording the answers of z.sh

The builtin `z` follows z.sh of rupa/z at a pinned commit (D51). Its cases
are in `testdata/z/cases.yaml`, and the answers of z.sh are in
`testdata/z/golden.yaml`. Record them again after you change a case. Fetch
z.sh outside the repository, at the commit that `applets/manifest.yaml` and
`internal/zcase` pin:

```bash
git clone https://github.com/rupa/z /var/tmp/hail-z/src && git -C /var/tmp/hail-z/src checkout d37a763a6a30e1b32766fecc3b8ffd6127f8a0fd
```

Then record with the bash of the pin, which also needs gawk, GNU sed and
GNU coreutils on `PATH`:

```bash
go run ./internal/cmd/golden --bash /var/tmp/hail-bash/bash-5.3.20/install/bin/bash --z /var/tmp/hail-z/src/z.sh
```

The tool refuses a z.sh with another SHA-256 sum. It runs each case in a new
folder, with `date` fixed at 1700000000, and writes the folder as `/w` in
the answers. A case calls `z` as an alias of `_z`, without the `2>&1` of
the alias of z.sh, so that the answers keep the two outputs of `_z` apart. Then compare the builtin with the answers, under Go and under
TinyGo:

```bash
go test -run 'TestZ$' ./interp
```

```bash
tinygo test -stack-size=8MB -run 'TestZ$' ./interp
```

## Running the tests of bash

The tests of GNU bash are the scripts `tests/run-*` in the archive of bash.
Each script runs one or more test scripts, `*.tests`, under the shell that
`$THIS_SH` names, and compares their output with a `*.right` file. These
files are under the GPLv3, so the repository never holds them (D8).
`internal/cmd/compat --bash-tests` runs them from a build of bash outside the
repository (W14).

If `/var/tmp/hail-bash/bash-5.3.20` is not there, run
`contrib/build-bash.sh`. It also builds the helper programs of the tests,
such as `recho`, in the same folder:

```bash
contrib/build-bash.sh
```

Build hail with Go, or with TinyGo and `-stack-size=8MB` (D28). Build it
with the tag `gnubash`, as the next section says, because the test
`builtins` compares the texts of `help`. Then run, from the root of the
repository:

```bash
go run ./internal/cmd/compat --bash-tests /var/tmp/hail-bash/bash-5.3.20/tests --shell ./hail
```

The tool contains itself, as for the YAML cases. It copies the folder of the
tests to a new temporary folder, with the helper programs, and runs each
script there, as `make check` of bash runs it:

- `$THIS_SH` is a link named `bash` to the shell. Some tests print the name
  of the shell, and `make check` runs a shell named `bash`.
- `$BUILD_DIR` is the folder of the build, and PATH starts with the folder of
  the tests.
- `$TMPDIR` is `/tmp`. The test `rsh` gets a folder of its own, because
  `rsh1.sub` and `rsh2.sub` write `sh` and `a` there, and another test that
  runs at the same time can remove them.
- On Linux, the input of the test is a new pseudo-terminal, which is also
  its controlling terminal, as when `make check` runs in a terminal. On
  another system, the tool skips the tests that use `/dev/tty` or start an
  interactive shell.
- Where `sh` is bash, the tool runs each script outside the POSIX mode.
  Otherwise `run-test` stops at its first line, which unsets a variable that
  is read-only in bash, and its test never runs.

Each test runs in a session of its own, with a time limit of 2 minutes, or
the time that `--timeout` gives. When a test ends, the tool kills every
process that is still in its session. The tests write files of fixed names
in `/tmp`, so the tool runs the shells one after the other. `--jobs` sets how
many tests of one shell run at once.

The tool runs every test under the pinned bash first, and then under the
shell of `--shell`. The bash is `bash` in the folder above `--bash-tests`,
or the one that `--bash` names. The tool refuses a bash of another release.
Without `--shell`, it runs only the bash.

A test matches when each output that its script compares is the same as its
`*.right` file, and the script prints nothing more. The lines that begin
with `warning:` do not count, because the scripts print them to warn of a
known difference. A test can also differ, run out of time, or be skipped,
with the reason, such as a missing helper program.

The tool prints a line for each test, with three verdicts: the pinned bash
against the `*.right` files, the shell against the `*.right` files, and the
shell against what the pinned bash printed on this host, in the column
`SAME`. Then it prints the totals. Some `*.right` files depend on the host
on which they were written, such as the numbers of the signals and the
locales that are installed. So compare a shell with the column `SAME`. That
comparison counts the path of the shell and of the temporary folders as the
same.

`--run alias` keeps the tests whose name holds that text. `--verbose` prints
why each test fails under bash, and why each test differs under the shell
from bash, with up to 20 lines of a diff. For a test that ran out of time,
it prints the last lines of its output. `--strict` exits with status 1 when
a test under the shell differs from bash.

## Running the Oils spec tests

The spec tests of Oils are the files `spec/*.test.sh` in the repository
oils-for-unix/oils. Each file holds cases. A line `#### name` starts a case,
the code follows, and lines such as `## stdout:` and `## status:` give what
Oils expects. The repository of hail never holds a file of Oils.
`contrib/fetch-oils.sh` fetches them into a folder outside the repository,
`/var/tmp/hail-suites/oils` by default. It fetches the commit that
`OilsCommit` in `internal/compat/oilsspec.go` pins, the head of the branch
`release/0.38.0`, because Oils marks a release with a branch, not a tag:

```bash
contrib/fetch-oils.sh
```

You need the pinned bash in `/var/tmp/hail-bash/bash-5.3.20`, as the section
on the tests of bash says. Build hail with the tag `gnubash`, because a case
compares the text of `help`. Then run, from the root of the repository:

```bash
go run ./internal/cmd/compat --oils-specs /var/tmp/hail-suites/oils --shell ./hail
```

The tool contains itself, as for the YAML cases. It compares hail with the
pinned bash, and not with what Oils expects (D34). It runs each case twice
under the bash and once under hail, as `test/sh_spec.py` of Oils runs it:

- The shell reads the code of the case from its input, in a new folder that
  is its working folder and `$TMP`.
- `$SH` is the path of the shell, through a link named `bash`.
- PATH starts with `spec/bin` of the copy of Oils, `$REPO_ROOT` is the copy,
  and `LC_ALL` is `C.UTF-8`.
- `$HOME` is a new empty folder, so that a case that starts a shell with
  `-i` reads no file of the user. `sh_spec.py` does not set it.
- The helper programs of Oils, such as `argv.py`, need python2. Where there
  is none, the tool runs them under python3.

The folders of the three runs of a case differ by one letter. The tool
writes `$RUN` in place of the folder in what the shells print, so that
`$SH`, `$TMP` and `$PWD` count as the same. The cases of one file run one
after the other, because some of them write a fixed path in `/tmp`. Each run
has a time limit of 10 seconds, or the time that `--oils-timeout` gives.

A case matches when hail prints the same output and exits with the same
status as the first run of bash. With `--oils-stderr`, the errors must also
be the same. A case that bash answers in two ways in its two runs, such as
one that prints `$RANDOM`, is unstable and does not count.

The tool prints a line for each file and the totals. The column `N-I SAME`
counts the cases that Oils marks N-I for bash, a feature that bash does not
implement, and how many of them hail answers as bash does. The tool runs the
files whose line `compare_shells` names bash. It leaves out the files of
YSH, the new language of Oils (`ysh-*` and `hay*`), and the files that Oils
marks disabled, and prints their names. `--run alias` keeps the cases whose
file and name hold that text. `--verbose` prints why each case differs, and
`--strict` exits with status 1 when a case differs.

To check the harness itself, give the pinned bash as `--shell`. Every case
must match, apart from the unstable ones.

## Running the POSIX test suites

Three other projects test POSIX shells: yash (GPLv2), smoosh (MIT) and
modernish (ISC). The repository never holds a file of them. Fetch each at
its pinned commit into `/var/tmp/hail-suites`:

```bash
contrib/fetch-posix-suites.sh
```

The script refuses an archive whose SHA-256 is not the pinned one. Where
`cc` is on the path, it builds the small helper programs of the tests.

The pinned bash is the reference (D34). The tool uses
`/var/tmp/hail-bash/bash-5.3.20/bash`, from the section on the tests of bash,
or the bash that `--bash` names. It runs a suite under that bash and then
under hail, and compares the two shells case by case. Run one suite at a
time, from the root of the repository:

```bash
go run ./internal/cmd/compat --yash-tests /var/tmp/hail-suites/yash --shell ./hail
go run ./internal/cmd/compat --smoosh-tests /var/tmp/hail-suites/smoosh --shell ./hail
go run ./internal/cmd/compat --modernish /var/tmp/hail-suites/modernish --shell ./hail
```

Each suite runs in a temporary copy. Each file of yash, test of smoosh and
set of modernish runs in a session of its own, with the time limit of
`--timeout`:

- yash: the POSIX tests, `tests/*-p.tst`, through the harness of yash,
  `run-test.sh`, which the pinned bash runs in its POSIX mode. The tests
  start the shell under the name `sh`, so both shells run in the POSIX mode.
  The tests of yash itself, `*-y.tst`, are left out. On Linux, each file
  gets a pseudo-terminal, for the tests of job control.
- smoosh: each script `tests/shell/*.test`, run as `sh NAME.test` in an
  empty folder, as `shell_tests.sh` of smoosh runs it.
- modernish: its regression tests, `modernish --test -t SET` for each set,
  under the name `bash`, and the features, quirks and bugs of the shell that
  `thisshellhas --show` prints.

A case is the same under both shells when each part that the suite checks
is the same: the exit status, the output and the errors. The tool replaces
these texts before it compares, because they differ from run to run:

- The paths of the temporary folders and of the shell.
- The folder `tmp.$$` of `run-test.sh`, and the process in the error of
  `wait` for a process that is not a child of the shell.
- The folder `/tmp/msh-test.XXXXXX` of modernish.
- The process in the warning `cannot set terminal process group`.

The tool prints a line for each file: the count of cases, how many pass
against what the suite expects under bash and under hail, and how many are
the same under both, in the column `SAME`. `--run` keeps the files or the
tests whose name holds a text, `--verbose` prints how each case differs, and
`--strict` exits with status 1 when a case differs.

## Running the test suites of real programs

Some programs written in bash have test suites of their own. hail runs three
of them: bats-core, bash-completion and git. The repository never holds a
file of these programs, so that the license of hail stays clean, as for the
tests of bash (D8). `contrib/fetch-programs.sh` fetches the archive of the
pinned release of each, checks its SHA-256, and unpacks it in
`/var/tmp/hail-suites`. It also builds git there, which needs a C compiler
and the pinned bash:

```bash
contrib/fetch-programs.sh
```

The suite of bash-completion also needs Python 3 with pytest and pexpect.
Then run the suite of one program, from the root of the repository:

```bash
go run ./internal/cmd/compat --program bats --shell ./hail
```

The program is `bats`, `bash-completion` or `git`. The tool contains itself,
and runs each suite under the pinned bash, `/var/tmp/hail-bash/bash-5.3.20/bash`
or the one that `--bash` names, and then under the shell. A suite is a file
of tests: a `.bats` file, a `test_*.py` file or a `t*.sh` script of git.

- A link named `bash` to the shell comes first in PATH. bats starts its
  scripts with `#!/usr/bin/env bash`, and bash-completion starts the shell
  that `$BASH_COMPLETION_TEST_BASH` names, which is that link, on a
  pseudo-terminal.
- The build of git runs the shell of its scripts and of its tests through
  the link `/var/tmp/hail-suites/git/hail-shell`. The tool points that link
  at the shell for the run, and at the pinned bash afterwards.
- Each suite runs in a new temporary folder, with its own home folder and
  `TMPDIR`, in a session of its own, with the time limit of `--timeout`. A
  script of git can take more than the 2 minutes of the default. Use
  `--timeout 15m` for git.

The tool prints a line for each suite: the tests that ran under bash, the
tests that passed under bash, under the shell and under both, the tests that
passed under bash and failed under the shell, and the tests that failed under
bash. Then it prints the totals. The tests that pass under bash and fail
under the shell are the differences of the shell, because bash is the
reference (D34). A test that fails under bash too depends on the host, such
as a program that is not installed. `--run` keeps the suites whose file holds
a text. `--verbose` prints each test that failed, with what the suite printed
about it.

## Checking the list of applets

`applets/manifest.yaml` lists every program of GNU coreutils and every
applet of BusyBox, at the releases that docs/APPLETS.md pins (W80).
`go test ./applets` checks its rows on every machine. To check that it
holds every name of the pinned releases, fetch them outside the
repository, into `/var/tmp/hail-suites` by default:

```bash
contrib/fetch-applet-sources.sh
```

Then run the test with the folders of the sources:

```bash
HAIL_COREUTILS_SRC=/var/tmp/hail-suites/coreutils-9.13 HAIL_BUSYBOX_SRC=/var/tmp/hail-suites/busybox-1.38.0 HAIL_TOYBOX_SRC=/var/tmp/hail-suites/toybox-0.8.15 go test ./applets
```

The test reads the names from the sources as text, and runs no script of
them. It fails on a name with no row, on a row that names a release that
has no such name, and on a row that names the suite of toybox when toybox
has no test of it. A new row takes a tier and a reason from the rules of
D47, and its reference from D51.

## Writing and testing an applet

An applet is a package under `applets/` that exports one `*applet.Command`
for each name, as `applets/cat` exports `Cat` (D49). Its cases are in
`testdata/applets/NAME.yaml`, and the answers of its reference program are
in `testdata/applets/golden/NAME.yaml` (D51). `applet/applettest` runs each
case in a file system in memory, with the working directory `/w`, and
compares the answer with the golden one.

1. Write the cases. `applet/applettest/case.go` describes each field.
2. Record the answers of the reference on Linux. The reference is always the
   release that `applets/manifest.yaml` pins. The maintainer decided this on
   2026-12-25, because a system moves on to later releases. Build the pinned
   programs outside the repository. The script takes some minutes the first
   time, and one name or more after it builds only those programs:

   ```bash
   contrib/build-references.sh
   ```

   Then record with these programs first on `PATH`:

   ```bash
   TMPDIR=/dev/shm PATH=/var/tmp/hail-refs/pinned/bin:$PATH go run ./internal/cmd/appletgolden cat
   ```

   The script builds the programs whose release a system often does not have.
   For another program, use the one of the system when it has the pinned
   release, and build that release when it does not. When you change a pin
   that the script builds, change the script too. A test compares the two.

   The tool runs the reference in a temporary folder and writes the folder
   as `/w` in the answers. It refuses a reference of another release. `chattr`,
   `lsattr`, `nologin` and `xxd` print no release, and neither do `getcap` and
   `setcap`, so make sure that they are of the package that the tool names. The
   temporary folder must be on a tmpfs, because `du`, `ls -U`, `lsattr` and
   `stat` give other answers on other file systems. If `/tmp` is not a tmpfs, set `TMPDIR=/dev/shm`. The
   tool refuses another file system. A case with `root: true` has a file that
   only root can make. The tool records it only as root, and root of a user
   namespace is enough: start the tool with `unshare -r`.

   When the manifest pins a commit after the release, as it does for
   `file`, build the reference at that commit, put it first on `PATH`, and
   give the commit with `-commit`. The tool refuses to record without it,
   because the reference prints only its release:

   ```bash
   git clone https://github.com/file/file /var/tmp/file-30349adc/src
   ```

   ```bash
   cd /var/tmp/file-30349adc/src && git checkout 30349adc && autoreconf -fi && ./configure --prefix=/var/tmp/file-30349adc/inst && make && make install
   ```

   ```bash
   TMPDIR=/dev/shm PATH=/var/tmp/file-30349adc/inst/bin:$PATH go run ./internal/cmd/appletgolden -commit 30349adc file
   ```

   The reference of `icdiff` is the release that
   `contrib/fetch-applet-sources.sh` fetches, run by Python 3.14 (D51, W133).
   Fetch the sources, and put the folder of the release first on `PATH`:

   ```bash
   TMPDIR=/dev/shm PATH=/var/tmp/hail-suites/icdiff-release-2.0.10:$PATH go run ./internal/cmd/appletgolden icdiff
   ```

   The section "References that are not on PATH" below says where the
   programs for `7z`, `rar`, `lzip`, `compress`, `sftp-server`, `gzcat`, `lzopcat`,
   `shasum` and `bzcmp` come from.
3. Write the applet, and add `package: NAME` to its row in the manifest.
   The variable of the applet has its name with a capital letter. For
   another name, such as `SSH`, add the field `ident`.
   If the applet makes a temporary file, or removes its output after an
   error, open that file with `inv.OpenUnfinished` and add a case to
   `applets/unfinished_test.go`. See "Files that a signal removes" in
   [docs/APPLETS.md](docs/APPLETS.md).
4. Write the files that the manifest implies: `cmd/NAME/main.go`,
   `applets/all/NAME.go` and `applet/known.go`:

   ```bash
   go run ./internal/cmd/appletgen
   ```

   `go test ./internal/cmd/appletgen` fails when a file differs from what
   the tool writes.
5. Test with Go and with TinyGo, and build the standalone binary with both:

   ```bash
   go test ./applets/cat && tinygo test -stack-size=8MB ./applets/cat
   ```

   ```bash
   tinygo build -stack-size=8MB -o cat ./cmd/cat
   ```
6. Check the rules of an applet, as "Checking the rules of an applet"
   says.

A build of hail holds every applet. With the tag `no_applets`, it holds only
the applets that other tags name. `no_applet_NAME` leaves one out (D76):

```bash
go build -tags no_applets,applet_cat,applet_ls -o hail .
```

hail runs an applet in three ways (D48, D76). A shell with the name `hail`
runs an applet when `PATH` has no program of its name. A link to hail that has the
name of an applet, such as `cp`, runs that applet with every argument, and
hail reads none of its own options. The first argument `--applet=NAME` runs
the applet `NAME` with the arguments after it:

```bash
ln -s hail cp && ./cp a b
```

```bash
./hail --applet=cp a b
```

A known name that the build lacks, and a name after `--applet=` that is
not an applet, fail as bash fails for a command that it does not find:
`hail: cp: command not found`, with status 127. hail starts no shell
then. The shell does not yet run an applet when it finds a link to hail
on `PATH` (W82).

### References that are not on PATH

These references need a step before `appletgolden` can record or check
their answers, and before the round trips of their packages run. Without the
program, those tests skip.

- `sftp-server` is a part of OpenSSH that no `PATH` names. On Arch Linux it
  is in `/usr/lib/ssh`:

  ```bash
  TMPDIR=/dev/shm PATH=/usr/lib/ssh:$PATH go run ./internal/cmd/appletgolden sftp-server
  ```

- GNU parallel is a Perl script and needs the `perl` of the host. Its cases start jobs, and the recorder
  does not limit itself. Build the recorder first, and record inside `contrib/contain.sh`:

  ```bash
  go build -o /var/tmp/appletgolden ./internal/cmd/appletgolden
  TMPDIR=/dev/shm HOME=/var/tmp PATH=/var/tmp/hail-refs/pinned/bin:$PATH \
    contrib/contain.sh timeout 300 /var/tmp/appletgolden parallel sem
  ```

  perl 5.44 writes `free(): invalid pointer` in the cases of `--pipe`. `TestGolden` leaves that line out.

- The reference of `7z` is the official build of 7-Zip for Linux. The archive
  has the program under the name `7zz`, so make a link `7z`:

  ```bash
  mkdir -p /var/tmp/hail-refs/7zip/bin /var/tmp/hail-refs/7zip/path && cd /var/tmp/hail-refs/7zip && curl -fLO https://github.com/ip7z/7zip/releases/download/26.06/7z2606-linux-x64.tar.xz
  ```

  ```bash
  cd /var/tmp/hail-refs/7zip && echo "2b539cf067b2ad48e1baa5093dbaa8818b73542d1222a0ffde9dc5f2922ea62e  7z2606-linux-x64.tar.xz" | sha256sum -c && tar -xJf 7z2606-linux-x64.tar.xz -C bin && ln -s ../bin/7zz path/7z
  ```

  Then put `/var/tmp/hail-refs/7zip/path` first on `PATH`.
- The reference of `rar` and `unrar` is RAR 7.30 of RARLAB, which Arch Linux
  has in the package `rar`. It is not free software, so commit no file of it.
- `lzip` 1.26 comes from
  `https://download.savannah.gnu.org/releases/lzip/lzip-1.26.tar.gz`, with
  the SHA-256 sum
  `641cf30961525cbe3b340cc883436c8854e9f5032f459f444de4782b621e6572`. Build it
  with `./configure` and `make`.
- `contrib/build-references.sh` builds `compress` and `uncompress` of
  ncompress 5.0.
- GNU gzip has no `gzcat`. Its reference is `gzip -cd` under that name. Put
  a file `gzcat` with these two lines in a folder that is on `PATH`, and make
  it executable:

  ```bash
  #!/bin/bash
  exec -a gzcat gzip -cd "$@"
  ```

- lzop 1.04 does not know the name `lzopcat`. Its reference is `lzop -dc` under
  that name, in a file `lzopcat` as for `gzcat`. `unlzop` is a link to `lzop`,
  which knows that name. Make both in a folder that is on `PATH`:

  ```bash
  #!/bin/bash
  exec -a lzopcat lzop -dc "$@"
  ```

- The reference of `shasum` is the program of Perl. On Arch Linux it is in
  `/usr/bin/core_perl`.
- `bzcmp` and `bzless` are links to `bzdiff` and `bzmore` that a package of
  bzip2 can leave out. Make the two links in a folder that is on `PATH`.

- `contrib/build-references.sh` builds `iostat` and `mpstat` of sysstat 12.8.0.
  Their answers change with the host, so they are not in `testdata/applets`. A
  script runs them on the files of `samples.tree`, through a library that it
  builds from C:

  ```bash
  PATH=/var/tmp/hail-refs/pinned/bin:$PATH sh applets/internal/sysstat/testdata/record.sh
  ```

- `lscpu` has cases in `testdata/applets`, and cases for whole machines in
  `applets/lscpu/testdata`. Record the second kind with `lscpu` 2.42.4:

  ```bash
  sh applets/lscpu/testdata/record.sh
  ```

- The namespaces of a host change, so the cases of `lsns` are in
  `applets/lsns/testdata/cases.yaml`, and `scene_test.go` holds their systems.
  The recorder mounts the files of a system over `/proc`, and loads the library
  `shim.c` into `lsns` 2.42.4 in place of the kernel. It needs a C compiler and a
  user who can make namespaces:

  ```bash
  contrib/contain.sh timeout 100 go test ./applets/lsns -run TestRecord -record
  ```

- `lslocks` and `lsipc` work in the same way, with the package
  `applets/internal/scenetest` (W333). A file `.tree` in `testdata` holds the files of
  a system, and `cases.yaml` or `lsipc.yaml` the command lines. The recorder needs
  util-linux 2.42.4:

  ```bash
  contrib/contain.sh timeout 100 go test ./applets/lslocks -record
  contrib/contain.sh timeout 100 go test ./applets/ipc -record
  ```

- `tracepath` has the rules of its networks in `applets/tracepath/testdata/cases.yaml`
  (W333). The recorder needs `tracepath` of iputils 20250605, `ip`, `/dev/net/tun` and
  a user who can make namespaces:

  ```bash
  contrib/contain.sh timeout 100 go test ./applets/tracepath -run TestRecord -record
  ```

- The filters of `lsblk`, `lsns` and `findmnt` (W309) have answers of the library
  libsmartcols in `applets/internal/smartcols/testdata/filter.txt`. The recorder
  compiles `filter.c` beside it, so it needs a C compiler and the library. The lines
  of `applets/lsblk/testdata/filters.txt` are runs of `lsblk` 2.42.4:

  ```bash
  contrib/contain.sh timeout 100 go test ./applets/internal/smartcols -run TestRecord -record
  contrib/contain.sh timeout 100 go test ./applets/lsblk -run TestRecordFilters -record
  ```

- `contrib/build-references.sh` builds pv 1.12.7 for `pv`. The cases of `pv` show no time and no rate,
  because these depend on the host. Its tests check them with a clock of their own.
- `zipgrep` of UnZip starts `egrep`, which some systems no longer have. To record its cases, put a script
  `egrep` first in `PATH` that runs `exec grep -E "$@"`.
- The cases of `gettext` and `ngettext` need the locale `en_US.UTF-8` of glibc on the recording host.
- `getconf` has only the cases whose answer is the same on every host. `TestSystem` of `applets/getconf`
  compares every variable with the `getconf` on `PATH`, on Linux and on macOS.
- `contrib/build-references.sh` builds `nm`, `size` and `readelf` of binutils 2.47, `entr` 5.9 and `inotifywait`
  4.26.318. The last one needs `cargo`. The comments at the top of the cases of `readelf` hold the sources of the
  object files, which `zig cc` compiled.
- The cases of `entr` and `inotifywait` hold only errors, because nothing watches the files in memory. The tests of
  the two programs also run with the applets. Fetch the source of each release outside the repository. For
  entr, copy a standalone binary of the applet to `entr` beside `system_test.sh`, and leave the first two tests
  out. They compare the text of the usage. `system_test.sh` needs `tmux`, `vim` and `git`:

  ```bash
  contrib/contain.sh timeout 300 script -qec 'bash system_test.sh' /dev/null
  ```

  For inotify-tools, put a link `src/inotifywait` to a build of hail, and run each file `t/inotifywait-*.t`
  in the folder `t`. A standalone binary fails the tests of `-d`, because `-d` starts hail again.
- `lspci`, `lsusb` and `lsscsi` have trees of whole systems in
  `applets/NAME/testdata`. The script mounts each tree at `/sys` in a namespace
  of its own, so it needs user namespaces. `contrib/build-references.sh` builds
  usbutils and lsscsi:

  ```bash
  PATH=/var/tmp/hail-refs/pinned/bin:$PATH \
    sh applets/internal/sysdev/sysdevtest/record.sh lsusb
  ```

  hail carries a copy of `pci.ids` and `usb.ids` (D125). To take newer lists, run
  the command below, and then `go test ./applets/internal/sysdev/...`. It fetches
  both lists, checks them, and prints their versions. With `--from FOLDER`, it reads
  the two files from a folder:

  ```bash
  go run ./internal/cmd/deviceids
  ```

`appletgolden` reads the release of the programs of OpenSSH from `ssh -V`.
`funzip`, `zipgrep` and the scripts of bzip2 print no release, so the tool trusts the
ones on `PATH`. Make sure that they are bzip2 1.0.8 and UnZip 6.00.

### Testing the programs of SSH

The tests of `applets/ssh`, `applets/sshd`, `applets/scp`, `applets/sftp`,
`applets/sftpserver`, `applets/sshkeygen`, `applets/sshagent` and
`applets/sshadd` run each applet against OpenSSH, and skip those parts where
OpenSSH is not installed. They use free ports of 127.0.0.1 and a home folder
of their own, and never `~/.ssh`.

- A probe by hand must give `-F` with a configuration of its own, because
  `ssh` takes the home folder from the database of users and not from
  `$HOME`.
- `sshd` refuses an `authorized_keys` below a folder that others can write,
  such as `/var/tmp`. Use a private folder.
- Under TinyGo, add `-no-debug` for `applets/ssh` and `applets/sshd`, and give
  the build of one package ten minutes (W223).

### Testing rsync

The tests of `applets/rsync` build the applet as a program, and copy trees with it on both sides. When
`PATH` has an rsync of version 3, the tests also put it on each side, and compare the trees and the
output. `contrib/build-references.sh rsync` builds the release that the manifest names:

```bash
PATH=/var/tmp/hail-refs/pinned/bin:$PATH contrib/contain.sh timeout 300 go test ./applets/rsync
```

- `TestTrees` makes random trees. `-trees 60` makes more of them for each pair of programs, and a
  failure names the seed.
- `TestOldTrees` and `TestOldOptions` do the same as `TestTrees` and `TestOptions` with the protocols 27 and 28.
- `TestOpenrsync` needs an openrsync on the host. OpenBSD and macOS have one, and the test skips itself on other
  systems. To run it there, build the test with `GOOS=openbsd go test -c ./applets/rsync` and copy the program.
- `TestOwners` needs a user namespace with more than one ID:
  `unshare -U --map-root-user --map-auto go test ./applets/rsync -run 'TestOwners|TestTrees|TestOldTrees'`.
- `TestDaemonReference` starts the daemon of the reference on a free port of 127.0.0.1.
- The fuzz targets are `FuzzConn`, `FuzzList`, `FuzzTokens`, `FuzzFilter` and `FuzzACL`.

### Testing dig, drill and nslookup

Most cases of these three applets need a server of DNS. So they are not in
`testdata/applets`. Each applet has them in `testdata/cases.yaml` of its package,
with the answers of its reference in `testdata/golden.yaml`. The test starts the
server of `applets/internal/dnsclient/dnstest` on free ports of 127.0.0.1 and ::1
and runs the applet. No test reaches the internet.

- In the field `run`, `@S` is the server on 127.0.0.1 and `PORT` is its port.
- The harness masks the ID, the times and the ports.
- `differs` gives the reason for a difference from the reference. `want` holds
  the output of the applet, or `old` and `new` hold the changed text.
- `files` holds the files of a case, such as a list of servers.

To record the answers after a change to the cases or to the server, install
BIND 9.20.32 and ldns 1.9.2, and run this for one package at a time on Linux:

```bash
contrib/contain.sh timeout 500 go test ./applets/dig -run TestGolden -record
```

nslookup of BIND loses lines of its input on a busy host. The recorder runs such a
case ten times and keeps the longest answer.

A build by TinyGo does not hold these packages (D89), so their tests run under Go
only.

### Testing git

The tests in `applets/git` make their own repositories, and serve them over http,
https, ssh and the protocol of git on 127.0.0.1. They do not use the internet, and
they do not read the configuration of the user:

```bash
contrib/contain.sh timeout 300 go test ./applets/git
```

When `PATH` has a real git, the tests compare the files, the output and the
repository with it. The last comparison was with Git 2.98.0. `TestAttack` holds the
repositories that try to write outside of the work tree. Run all of them after an
update of go-git (D124).

`TestDescribeRandom` compares `git describe` on random histories. The variable
`HAIL_DESCRIBE_RUNS` sets how many, such as 1000 after a change to `describe.go`.

### Testing nmap

The tests of `nmap` never scan another host. They are in `applets/nmap`, and
`testdata/applets` has no case for `nmap`, because a file of answers would hold
messages of Nmap (D93).

- Most tests run the engine on a network and a clock in memory. The files of
  `applets/nmap/testdata` hold each form of the output of hail. After a change to
  a form, write them again and read the difference:

  ```bash
  go test ./applets/nmap -run TestReports -update
  ```

- `TestListeners` scans listeners of its own on 127.0.0.1 and ::1.
- `TestReference` compares the applet with nmap 7.993, when that is on `PATH`. It
  runs itself again through `unshare -rn`, in a network namespace that has only
  the interface `lo`, so it needs a Linux that gives a user a namespace. The
  arguments hold `-n`, because nmap 7.993 aborts when no server of DNS answers.

The names of ports in `applets/internal/services/iana` come from the registry of
IANA, which is under CC0. To take a newer registry, install the package
`iana-etc` of Arch Linux, or fetch the registry in XML, and run:

```bash
go run ./internal/cmd/ianaports /usr/share/iana-etc/port-numbers.iana
```

Do not open the data files or the source of Nmap for this work, and do not make
the list in `applets/nmap/common.go` from the output of Nmap (D93).

### The signs in a number

hail writes a number with the signs of the locale of the user (D132). It reads them
from the system, and on Windows from a table. After a change to the version of
`golang.org/x/text` in `go.mod`, write the table again:

```bash
go run ./internal/cmd/numericgen
```

A test of the command fails when the table is old. After a change to the readers of
the files, run their fuzz test:

```bash
contrib/contain.sh go test -run '^$' -fuzz FuzzArchive -fuzztime 60s ./internal/numeric
```

### Testing ss and netstat

The sockets of a host change all the time. So the cases of these two applets are
not in `testdata/applets`. Each applet has its command lines in
`testdata/cases.yaml` of its package, and the answers of its reference in
`testdata/golden.yaml`. The sockets of the cases never change:

- For `ss`, `dump_test.go` builds the messages that the kernel sends through
  netlink. The recorder gives them to the reference through a small library in C,
  `testdata/shim.c`, which takes the place of the socket of netlink.
- For `netstat`, `netstat_test.go` holds the files of `/proc/net`. The recorder
  mounts them over `/proc` in a namespace of its own.

To record the answers after a change to the cases, you need Linux, a C compiler,
net-tools 2.10, and `ss` of iproute2 7.4.0, which `contrib/build-references.sh`
builds. Put that `ss` first on `PATH`, and run this for one package at a time:

```bash
contrib/contain.sh timeout 100 go test ./applets/ss -run TestRecord -record
```

`TestLive` opens sockets in a network namespace of its own, and compares the applet
with the reference there. `TestReference` of `ss` compares random command lines on
random sockets, with the flags `-random N` and `-seed S`. Both skip when the program
on `PATH` is not the pinned release.

### Testing lsof

The open files of a host change all the time. So the tests of `lsof` never compare
the whole host. The tests in `applets/lsof` start a scene of their own: two processes
in namespaces of their own, which open each kind of file at a fixed descriptor.

- `testdata/cases.yaml` holds the command lines, with `MAIN` and `CHILD` for the
  numbers of the two processes. A line that starts with `closed` runs without the
  right to read the processes, and one with `C` runs in the C locale.
- `testdata/golden.yaml` holds the answers of the reference, and the files
  `testdata/*.tape` hold what the applet read from the system at that time.
  `TestGolden` plays the tapes on every system.
- `TestLive` runs each line with the applet and with the reference in the scene.
- `TestReference` does the same with random options.
- `TestSystem` finds a file and a socket of the test itself on the system that runs
  it.

`TestLive`, `TestReference` and `TestRecord` need Linux, a user who can make
namespaces, and lsof 4.99.7 on `PATH`. They skip otherwise. After a change to the
cases or to what the applet reads, record the answers and the tapes again:

```bash
contrib/contain.sh timeout 100 go test ./applets/lsof -run TestRecord -record -count=1
```

To compare 1000 random command lines, which takes about a minute and a half:

```bash
contrib/contain.sh timeout 300 go test ./applets/lsof -run TestReference -random 1000 -seed 1
```

### Testing lsfd

The tests of `lsfd` are built as those of `lsof`, and share the package
`applets/internal/openfiles/tapes` with them. The scene in `applets/lsfd/world_test.go` also has queues of
messages, terminals, TUN devices and a thread that waits for files. The cases write `$MAIN` and
`$CHILD` for the processes, and single quotes keep the blanks of a word. `TestLive`,
`TestReference` and `TestRecord` need `lsfd` 2.42.4 of util-linux on `PATH`:

```bash
contrib/contain.sh timeout 100 go test ./applets/lsfd -run TestRecord -record -count=1
contrib/contain.sh timeout 300 go test ./applets/lsfd -run TestReference -random 1000 -seed 1
```

### Testing mount and umount

No test can change the mounts of the host. `TestNamespace` starts the binary of the
tests again in a new user, mount and PID namespace, makes real mounts there, and
compares the applets with `mount`, `umount` and `mountpoint` of util-linux 2.42.4.
It is a part of each run on Linux. It skips where the host gives no namespaces to a
user, and it skips the comparison where the programs on `PATH` are others.

```sh
contrib/contain.sh go test -v -run TestNamespace ./applets/mount
```

Two tests need root, and run only with `HAIL_TEST_MOUNT=1`. Use them in a VM only. The
job for Linux in `.github/workflows/test.yml` runs the first one.
On Linux, `TestLoopDevice` mounts a file through a loop device, and needs
`mkfs.ext4`. On macOS and the BSD systems, `TestRealMount` mounts a file system in
memory on the system itself, and takes it away:

```sh
GOOS=freebsd go test -c -o /var/tmp/mount.test ./applets/mount
# in the VM, as root
HAIL_TEST_MOUNT=1 ./mount.test -test.v -test.run TestReal
```

Record the golden files in namespaces too, so that a wrong case cannot reach the
mounts of the host:

```sh
unshare --map-root-user --mount go run ./internal/cmd/appletgolden mount umount
```

### Testing blkid and losetup

The samples in `applets/internal/superblock/samples` are images of file systems, packed
with gzip. `TestSamples` compares the answers for them with `testdata/blkid.txt`, and
`TestReference` with `blkid` of util-linux 2.42.4 when it is on `PATH`. After a change to the samples,
record the answers again:

```sh
contrib/contain.sh go test ./applets/internal/superblock -run TestReference -record
```

To compare 100 random changes of each sample, which takes about 20 seconds:

```sh
HAIL_TEST_DAMAGE=100 contrib/contain.sh go test -v -run Damage ./applets/internal/superblock
```

Some answers differ for damaged data. The test fails when the type differs in more than one
of ten changes.

`TestRealDevice` in `applets/losetup` sets up a loop device of the kernel. It needs root,
and runs only with `HAIL_TEST_LOOP=1`. Use it in a VM only. The job for Linux in
`.github/workflows/test.yml` runs it. Record the golden file of `losetup` in namespaces, so
that a wrong case cannot reach a loop device of the host:

```sh
contrib/contain.sh unshare --map-root-user --mount \
	go run ./internal/cmd/appletgolden losetup
```

### Testing gpgv against GnuPG

The applet `gpgv` decides what a script trusts. So its tests in `applets/gpgv` compare
it with gpgv of GnuPG 2.4.9 on many broken and hostile files. The package
`applets/internal/pgp/pgptest` makes the keys and the signatures. The files in
`applets/gpgv/testdata` come from gpg of the same release, and those in
`testdata/debian` from Debian. No test needs the network.

`TestReference` compares the answers on each file of `pgptest`. A case where hail is
stricter is in the table `differs`, with its reason. Three more tests change good files,
and fail when hail trusts something that the reference does not. `TestRandom` makes
random changes, `TestSubpackets` adds each type of subpacket, and `TestFlippedBit`
changes each bit of some files. The last one only runs when `HAIL_GPGV_RUNS` is set.
Run them for longer after a change of the applet or of `applets/internal/pgp`, with a new
seed. `TestRandom` writes each file that fails into `TMPDIR`:

```bash
HAIL_GPGV_RUNS=60000 HAIL_GPGV_SEED=7 contrib/contain.sh timeout 900 \
	go test ./applets/gpgv -run 'TestRandom|TestSubpackets|TestFlippedBit' -v -timeout 890s
```

They skip when the gpgv on `PATH` is not of that release. The readers have the fuzz
targets `FuzzPackets`, `FuzzArmor`, `FuzzRing` and `FuzzKeybox`.

### A case on a terminal

The standard input, output and error of a case are pipes. A case that
needs a terminal, such as `ls --color=auto`, gives the field `terminal`
(W122). The field names the descriptors that are on the terminal and its
size, which is 24 rows of 80 columns by default:

```yaml
  - name: colors on a terminal
    args: [ls, --color=auto]
    env: [TERM=xterm]
    terminal: {stdout: true, rows: 24, cols: 40}
```

The recorder runs the reference with those descriptors on a
pseudo-terminal of that size, with `echo` and `onlcr` off, so that a
newline stays a newline. Every other descriptor is a pipe. The reference
runs in a session of its own with no controlling terminal. Add
`ctty: true` to make the terminal its controlling terminal. A terminal on
the standard input takes no `stdin`. The recorder writes the character of
the end of file to the terminal, so that a read ends. What the reference
writes to the terminal is the standard output of the answer, or its
standard error when only `stderr` is on the terminal. The golden file
keeps the escape sequences as they are. Record such a case as any other:

```bash
go run ./internal/cmd/appletgolden ls
```

The harness gives the applet an `applettest.Terms` that says that the same
descriptors are a terminal of the same size. A unit test can make its own
with `applettest.NewTerms`.

The environment of a case holds `LC_ALL=C` unless the case sets `LC_ALL`.
To test a UTF-8 locale, give `LC_ALL=` and `LANG=C.UTF-8`. hail gives the C
locale and a UTF-8 locale only. The signs in a number are the exception
(D132). To test them, give `LC_NUMERIC=de_DE.UTF-8` and `LOCPATH=loc`, with
the file `loc/de_DE.UTF-8/LC_NUMERIC`, as the last cases of
`testdata/applets/printf.yaml` do. A Go test calls `applettest.CommaLocale`.
A case that prints a time sets `TZ`,
because the recorder runs in the zone of the host and the harness in UTC.
A variable whose value is `/w` or starts with `/w/`, such as
`XDG_CONFIG_HOME=/w/cfg`, names the temporary folder in the recorder.

The file system of a case holds two databases outside `/w`. The time
zones of the host that runs the test, or of Go, are at
`/usr/share/zoneinfo`. A small terminfo database at `/usr/share/terminfo`
holds the names and the number of colors of some common terminals, such as
`xterm`, `xterm-256color`, `vt100` and `dumb`, and nothing else. The
maintainer accepted this database on 2026-12-07, so that a case on a
terminal gives the same answer on every host. A case that needs more, such as
those of `tput`, gives the entry itself, in `TERMINFO=b64:...`. This command
prints it:

```sh
infocmp -0 -Q2 -q -x vt102
```

`internal/terminals/list.gz` holds the entries that hail knows without a
database. The variable `listed` in its test names them. On a host with the
release of ncurses in `applets/manifest.yaml`, these commands write the list
again, and then what tmux reads from it:

```sh
go test ./internal/terminals -run TestList -update
go test ./guests/tmux/internal/termcap -run TestBuiltin -update
```

### Checking the rules of an applet

`internal/cmd/appletvet` checks the packages under `applet/` and
`applets/` for the rules of D49 and D56 (W81). An applet never calls
`os.Exit`, `os.Getenv`, `os.Getwd`, `os.Chdir`, `os.Setenv`, a file
function of `os`, `syscall.Umask` or a call that changes the identity, the
root, the limits or the priority of the process. It uses no `unsafe` and
no `go:linkname`, writes no variable of a package after init, has no
`init` with side effects, starts a goroutine only through `applet.Go`, and
imports only the packages of the allowed list. Run it from the root of the
repository:

```bash
go run ./internal/cmd/appletvet
```

Each message names its rule and the decision that the rule comes from,
such as `os.Exit: an applet never ends the process. It returns a Result
from Run (exit, D49)`. The tool exits with status 1 when it finds a
problem. It checks the files that the `GOOS` and the `GOARCH` of the
environment build, so set them to check the files of another system:

```bash
go build -o /var/tmp/appletvet ./internal/cmd/appletvet
GOOS=windows /var/tmp/appletvet
```

`internal/cmd/appletvet/rules.go` holds the rules, the calls that each
rule refuses, and the allowed imports. `internal/cmd/appletvet/exceptions.go`
holds every use that a rule allows, with its reason. The package `applet`
builds the invocation, and its files of the system are the parts of `Host`.
Those files have exceptions for the calls that they make, and every other
file of `applet` keeps every rule. If an applet needs a call that a rule
refuses, add the call to `applet` behind the invocation or `Host`. Add an
exception for an applet only when that cannot work, and give the reason.
The tool does not check test files,
`applet/applettest`, `applets/internal/sysdev/sysdevtest` or
`applets/internal/wrap/wraptest`. It does not
follow an address of a variable that a package keeps, such as `p := &v`,
so a write through `p` is not found.

### Following GoAWK

The applet awk runs a copy of GoAWK in `applets/awk/internal/goawk` (D60).
`upstream.txt` in that folder names the commit of GoAWK that the copy
follows. Each change of hail in the copy has a comment that starts with
`hail:`. When you update the dependencies, also look for new commits of
GoAWK:

```bash
contrib/goawk.sh check
```

The script keeps a clone of GoAWK in `/var/tmp/hail-goawk`. If it lists
commits, apply them to the copy and pin the newest:

```bash
contrib/goawk.sh update
```

The script rewrites the imports of GoAWK to the path of the copy. A hunk
that does not apply, usually one beside a change of hail, goes to a file
with the suffix `.rej`. Merge each one by hand and delete it. Then delete
`update.patch`, and run the tests of the copy and of the applet under Go
and TinyGo:

```bash
go test ./applets/awk/...
contrib/contain.sh tinygo test -tags noasm -stack-size=8MB ./applets/awk/
go run ./internal/cmd/appletvet ./applets/awk/...
```

The tests of the copy are the tests of GoAWK. Under TinyGo, three cases of
`TestInterp` fail on the sign of NaN, which GoAWK marks as different on
each platform. TinyGo prints `-nan` there, as GNU awk does on amd64. CI
runs the packages under `internal` with Go only.

## Running the applets outside memory

`go test` runs the cases of an applet in a file system in memory. The
runs in this section use real programs on Linux: the standalone binaries
of `cmd`, a link to hail for each applet, and the reference
programs (W87, W107). Each tool runs inside limits of processes and memory
of its own (rule 15 of AGENTS.md). Put the builds and the work under
`/var/tmp`, not under `/tmp`.

### The cases through the binaries and the links

`internal/cmd/appletgolden` builds a folder with a program for each
applet. With `-build go` or `-build tinygo`, the programs are the
standalone binaries, built with Go or with TinyGo, `-stack-size=8MB` and
the tag `noasm`. TinyGo takes about 20 seconds for each binary, and the
tool runs two of its builds at a time. With `-build hail` or
`-build hail-tinygo`, the folder holds hail with every applet, and
a link to it for each applet. `-build links` makes only the links, to a
build of hail that the folder holds already:

```bash
go run ./internal/cmd/appletgolden -build go -dir /var/tmp/hail-applets/go
```

```bash
go run ./internal/cmd/appletgolden -build hail -dir /var/tmp/hail-applets/hail
```

`-check` runs each case in a new temporary folder through the program of
its name in the folder, with the folder first on `PATH`, and compares the
answer with the golden one. The temporary folder must be on a tmpfs, as
for the recording, so set `TMPDIR=/dev/shm` if `/tmp` is not a tmpfs. Give
names to run only the cases of those applets. `-v` prints each difference
in full:

```bash
go run ./internal/cmd/appletgolden -check /var/tmp/hail-applets/go
```

```bash
go run ./internal/cmd/appletgolden -check /var/tmp/hail-applets/hail
```

A case on a terminal runs on a pseudo-terminal, as the recorder runs it.
A case with `skip` does not run, and neither does a case with
`skipreal`, which gives the reason that the case cannot pass on a real
folder yet, or a case whose `skipos` or `skiprealos` names the system.
`skiprealos` is for an answer that the file system of one system
decides, such as the modes of Unix that Windows does not keep. The case
still runs in memory there. `-skipped` also runs the cases with `skip`, to
find the ones that only fail in memory. The cases of `unshare` need user namespaces. When
the `unshare` of the host cannot make one, the tool skips them and says
why. In the same way it skips the cases of `setarch` when the
`setarch linux32` of the host fails, as it does on an arm64 processor
that cannot run 32-bit programs. It skips a case whose files have `xattrs`,
the extended attributes, when the temporary folder cannot hold them. A case
with `notree: true` records no tree of files. CI runs `-check` on Linux through the binaries and the links of Go
and of TinyGo. The runs of TinyGo are in the job "Test the TinyGo
applets", apart from the unit tests of TinyGo.

The cases of `last` and `lastb` hold logs in base64. The records of each log
are in `applets/last/canned_test.go`. After a change there, write the logs into
the cases, and record the answers again:

```bash
go test ./applets/last -run TestCanned -write
TMPDIR=/dev/shm go run ./internal/cmd/appletgolden last lastb
```

### The suites of coreutils, BusyBox and toybox

`contrib/applet-suites.sh` runs the test suites of the releases that
`contrib/fetch-applet-sources.sh` fetches. It takes the folder of links
that `appletgolden -build hail` makes:

```bash
contrib/applet-suites.sh /var/tmp/hail-applets/hail
```

The script copies each suite into `/var/tmp/hail-applet-suites`, so that
the fetched sources stay as they were. It builds coreutils there once,
which needs a C compiler and a few minutes, and makes the default
configuration of BusyBox. Each suite runs twice. The run of hail puts the
links first on `PATH`, so that every command of a test that hail has is an
applet. In coreutils it puts the links in place of the programs in `src`.
The run of the host uses the programs of the host, or the programs that
coreutils built. Many tests of BusyBox and toybox test options that only
those programs have, so the run of the host says which tests can pass.

The suite `icdiff` runs only when `HAIL_SUITES` names it. It runs the
calls of `check_gold` in `test.sh` of icdiff 2.0.10, which compare the
output and the status with the gold files of the release. The run of the
host uses the fetched `icdiff`, so the host needs Python 3.14 (W133):

```bash
HAIL_SUITES=icdiff contrib/applet-suites.sh /var/tmp/hail-applets/hail
```

`HAIL_SUITES` names the suites, such as `HAIL_SUITES=toybox`, and
`HAIL_SUITE_APPLETS` names the applets, such as
`HAIL_SUITE_APPLETS="cut sort"`. The results are in the folder `results`:
a file for each suite and run, with the applet, the test and the result on
each line, and `summary.txt`, which counts the tests that pass under hail
and on the host for each applet, and names each test that passes on the
host and fails under hail. A test that runs longer than 10 minutes is
killed and fails.

### Comparing an applet with its reference on random runs

`-fuzz` runs random arguments and random input under the program of each
name in a folder and under its reference on `PATH`, and compares the
standard output, the standard error, the status and the files after the
run:

```bash
go run ./internal/cmd/appletgolden -fuzz /var/tmp/hail-applets/go -n 1000 -out /var/tmp/hail-applets/fuzz cut sort
```

The arguments come from the flags that the `--help` of the applet lists,
with values for each flag, and from words that are not flags, such as
`--bogus` and `--hail-starter`. The files are `f1`, `f2`, an empty file, a
folder and a file that does not exist. `-n` sets the number of runs of
each applet, and `-seed` sets the seed, so that a run can be made again.
Each run has a limit of 10 seconds and of 1 MB of output. `-out` writes
each run that differs as a case, with the difference above it. Review a
case before you copy it into `testdata/applets`.

The tool knows `bc`, `cat`, `cut`, `head`, `icdiff`, `shasum`, `sort`, `tr`,
`uniq` and `wc`. For `bc`, the input is a random program from `fuzzbc.go`. To
add an applet, add an entry to `fuzzers` in
`internal/cmd/appletgolden/fuzz.go`. The entry gives the values for each name
of a value in the help, such as `LIST`, the flags to leave out with the reason,
such as a flag that gives a random order, and the operands to try. An applet
whose help is not in the form of ox, such as `icdiff`, lists its flags in the
entry. The entry of `icdiff` also gives each run exactly two operands, because
icdiff prints its help for another count. For `icdiff`, put the fetched release
first on `PATH`, as for its golden files. The reference must be the pinned
release. CI does not run this, because the host of CI has other releases (D55).

### The size of the applets

`contrib/applet-sizes.sh` prints the size of each program in a folder, as
built and without its symbols, and the smallest, the median, the largest
and the sum:

```bash
contrib/applet-sizes.sh /var/tmp/hail-applets/go /var/tmp/hail-applets/tinygo
```

W88 holds the sizes of 2026-12-09. "Where the bytes of a build go" in
[docs/DESIGN.md](docs/DESIGN.md) holds the sizes of hail of 2026-12-25, and
tells what makes a build larger.

## Running the scripts of tmux

The regression scripts of C tmux are the gate of the guest `tmux` (D104). They need
Linux or another Unix system, and the programs that the scripts call, such as
Python 3 and Perl. Six of them need a `/bin/sh` with `\e` in its `printf`, such as
bash. The workflow `tmux.yml` runs them in CI. Run these commands in the root of
the repository:

```bash
guests/tmux/test/regress/fetch.sh /var/tmp/tmux-c
mkdir -p build && go build -o build/hail . && ln -f build/hail build/tmux
HAIL_TASKS=4096 HAIL_MEMORY=12G contrib/contain.sh go run ./guests/tmux/internal/cmd/regress \
  -tmux build/tmux -tree /var/tmp/tmux-c -expected guests/tmux/test/regress/expected.tsv \
  -logs /var/tmp/tmux-logs -j 8 -timeout 4m
```

`-run` takes a regular expression and runs only the scripts that match. `-part
2/4` runs the second of four parts. A script takes up to two minutes, with C tmux
too. For a build with `-race`, set `GORACE="atexit_sleep_ms=0"`. Without it, the
race detector waits a second at each end of a process, and scripts run out of time.
When upstream adds a script, add a row to `guests/tmux/test/regress/expected.tsv`.

### Building C tmux

The tests that compare the port with C tmux skip without a build of it. To build it,
you need the checkout that [docs/TMUX-UPSTREAM.md](docs/TMUX-UPSTREAM.md) describes,
git, autoconf, automake, pkg-config, bison, a C compiler, and the headers of
libevent, ncurses, utf8proc and libpng:

```bash
guests/tmux/test/oracle/build.sh
```

To run the scripts against C tmux itself, run this command in `guests/tmux`:

```bash
../../contrib/contain.sh go run ./internal/cmd/regress -reference -j 8
```

### Making the manual of tmux

`hail --manual=tmux` shows a text that is ready in the repository. Make it again
after `matched` moves, and after a change of `intro.mdoc` or `differences.mdoc`
in `guests/tmux/manual`. You need groff and the checkout that
[docs/TMUX-UPSTREAM.md](docs/TMUX-UPSTREAM.md) describes:

```bash
go run ./guests/tmux/internal/cmd/manual
```

Commit the files that change. The text of 2026-12-27 is from groff 1.24.2.

### Comparing with C tmux on random input

`TestSameInput` and `TestSameTerminal` give C tmux and the port the same random
input. `go test` does three short runs of each. `TMUX_LIVE` holds the first seed,
the number of runs and the steps of each run. This does 60 runs of 80 steps, and
takes about a minute:

```bash
TMUX_LIVE='1000 60 80' HAIL_TASKS=4096 HAIL_MEMORY=6G timeout 300 contrib/contain.sh \
  go test ./guests/tmux/internal/server -run TestSameTerminal -parallel 6
```

A fault names its seed. To get the few steps that make it, run the test for that
seed alone, with the same numbers in `TMUX_LIVE`:

```bash
TMUX_LIVE='1000 60 80' TMUX_LIVE_SHORTEN=1 HAIL_TASKS=4096 HAIL_MEMORY=6G timeout 300 \
  contrib/contain.sh go test ./guests/tmux/internal/server -run 'TestSameTerminal/^1042$'
```

A command that ends C tmux ends the run, and is not a fault of the port. With
`TMUX_LIVE_SHORTEN=reference`, the test also shows the steps of such an end.

### A test that deletes files

Run a new test that deletes files in a `/tmp` of its own the first time:

```bash
unshare --map-root-user --mount sh -c 'mount -t tmpfs tmpfs /tmp && go test ./guests/tmux/internal/cmd/regress'
```

On 2026-12-26 a test of tmux deleted the `/tmp` of its user, because a cleanup read
a variable that had changed.

## Checking the rights of a user

hail must give no user more rights than GNU bash and the GNU programs give (D56). Run this
after a change to the start-up of hail, to its environment or to a wrapper such as `env`:

```bash
contrib/privileges.sh
```

The script needs podman and about one minute. It needs no root. The first run also fetches
packages of Ubuntu and builds bash, which takes some minutes. It starts one container with
bash, and one in which hail stands for bash, `sh` and every program that it has as an applet.
In both, a user with a hostile environment runs 162 cases, such as `sudo -E`, `su -c` and a
forced command of sshd.

The last line gives the result. A line `HOLE` names a case in which something of the user ran
as root under hail, and not under bash. A line `DIFF` names a case whose answers differ, with
the lines of bash after `-` and those of hail after `+`. Give the path of another hail for
Linux as the argument to test that one.

Two tests of `go test` belong to this. `TestPrivilegedAsBash` in `app` compares the start-up
with bash in a user namespace, and needs `unshare`, `setpriv` and a range of IDs in
`/etc/subuid`. `TestDropIDs` in `proc` needs root:

```bash
go test -c -o /var/tmp/proc.test ./proc
unshare --user --map-root-user --map-auto -- /var/tmp/proc.test -test.run TestDropIDs -test.v
```

## Running the tests of turtle

charmbracelet/turtle is a set of Unix programs in Go. `internal/turtle` runs
the cases of its tests under the applets of hail, and
[docs/TURTLE.md](docs/TURTLE.md) holds the results. The cases of turtle are not
in the repository. Fetch turtle at the commit that hail pins, and take the
cases out of its tests:

```bash
contrib/fetch-turtle.sh
```

```bash
go run ./internal/cmd/appletgolden -turtle /var/tmp/hail-suites/turtle
```

Never run turtle or its tests on the host. The tests hold commands such as
`rm -r /` and `chmod -R 700 /`, and a program that does not refuse one of them
removes the files of the user. `contrib/contain.sh` does not help, because it
limits processes and memory only. The tool runs the tests of turtle, and then
the reference of each program, in containers of podman. A container has no
network, no folder that it can write to on the host, and no home folder. The
results leave it through the standard output. Without podman, the tool stops.
The references come from the `/usr` of the host, which the container reads.

The tool adds a recorder to a copy of turtle, so that each run of a program in
a test writes its input and its answer. So the cases also come from the tests
that do not use the table of turtle. It writes 12,193 cases to
`/var/tmp/hail-suites/turtle-cases`, one file for each program. `-out` names
another folder. `-again` keeps the cases and runs only the references again. A
case that needs a part of the test, such as a reader that fails or a context
that ends, says so and does not run.

The test then runs each case in memory, and compares hail with the reference
and with turtle:

```bash
HAIL_TURTLE_OUT=/var/tmp/turtle.txt contrib/contain.sh go test -vet=off -v ./internal/turtle
```

Without the cases, the test skips. `HAIL_TURTLE_CASES` names another folder of
the cases. `HAIL_TURTLE_OUT` names a file for the table of TURTLE.md, with a
line for each difference and the answer of hail.

The reference decides, and not turtle (D51). `internal/turtle/testdata/known.yaml`
holds each case where hail differs from the reference, in classes with a
reason. The test fails on a difference that is not in the file, and on a case
in the file that agrees now. When a new difference is a fault of hail, write a
case of your own in `testdata/applets`, record its answer, and fix the applet.
Read the arguments first. The recorder runs the reference on the host, so leave
out a case that reaches outside its folder. If you copy a case of turtle, keep
the notice of its license, Apache-2.0, beside it, as the cases of brush do.

To follow a later commit of turtle, change `Commit` in
`internal/turtle/turtle.go` and the commit and the SHA-256 in
`contrib/fetch-turtle.sh`. A test compares the two. CI does not run these
cases, because it has other releases of the references.

## Building with the texts of the help of bash

A build with the tag `gnubash`, run under the name `bash` or `sh`, gives
the texts of GNU bash for `--help`, `help` and `--help` of a builtin (D38).
The texts are under the GPL, so git does not keep them. Any other build
gives the help of hail. The builds of a release have no tag.

You need the bash 5.3.20 that the section on the tests of bash builds in
`/var/tmp/hail-bash/bash-5.3.20`. Write the texts from the root of the
repository. The tool writes `gnu_texts.go` and `interp/gnu_texts.go`:

```bash
go run ./internal/cmd/gnutexts --bash /var/tmp/hail-bash/bash-5.3.20/install/bin/bash
```

Build with the tag, with Go or with TinyGo:

```bash
go build -tags gnubash -o hail .
```

```bash
tinygo build -tags gnubash,noasm -stack-size=8MB -o hail .
```

A build with the tag fails when the two files are not there. Run the tests
of the help with the tag. TestGNUHelpAsBash compares hail with the bash 5.3
that comes first on the path, and skips when there is none:

```bash
contrib/contain.sh go test -vet=off -tags gnubash -run 'Help|PlusOptions' ./app ./interp
```

## Measuring hail

`internal/cmd/bench` runs a set of scripts under hail, bash and brush, and
prints the time and the memory of each run (W17). It is not part of hail.
Like `internal/cmd/compat`, it runs itself inside a scope of systemd with
limits of processes and memory, and each run of a script has a time limit.

Build hail with Go, and with TinyGo and `-stack-size=8MB` (D28):

```bash
go build -o hail . && tinygo build -tags noasm -stack-size=8MB -o hail-tinygo .
```

To compare with brush, build it from the release that `docs/PORT.md` pins,
in a folder outside the repository. Make sure that the SHA-256 of the
archive is the one in `docs/PORT.md` before you build. Cargo fetches the
crates of brush from crates.io:

```bash
mkdir -p /var/tmp/hail-brush && cd /var/tmp/hail-brush && curl -fLO https://github.com/reubeno/brush/archive/refs/tags/brush-shell-v0.5.0.tar.gz
```

```bash
sha256sum brush-shell-v0.5.0.tar.gz
```

```bash
tar -xzf brush-shell-v0.5.0.tar.gz && cd brush-brush-shell-v0.5.0 && cargo build --release -p brush-shell
```

Then run the tool from the root of the repository. It builds a small
helper with the go command, so it needs the root of the repository as its
working directory:

```bash
go run ./internal/cmd/bench --hail ./hail --tinygo ./hail-tinygo --brush /var/tmp/hail-brush/brush-brush-shell-v0.5.0/target/release/brush
```

The tool compares every shell with the bash on the path, or with the one
that `--bash` names. It also runs the pinned bash 5.3.20, from the folder of
the section on recording the answers of bash, when it is there. `--brush`
can also come from `HAIL_BENCH_BRUSH`. `--shell name=path` adds another
shell, such as a build of hail before a change. The tool skips a shell that
it does not find. `--runs` sets the number of runs that count, 5 by default,
`--run` keeps the scripts whose name holds a text, and `--timeout` sets the
time limit of one run, 2 minutes by default.

The scripts are in `internal/cmd/bench/testdata`, and the tool writes three
large scripts of its own. Each script prints a result. The first run of
each script under each shell does not count. The tool compares its output
and its exit status with those of bash, and marks the shell with `*` when
they differ. For each script and shell, the tool prints the median of the
runs: the wall time, the user and system time, and the peak resident
memory of the largest process, as wait4 reports it. It then prints the
wall time of each shell as a multiple of the time of bash.

On Linux, Go starts a child with vfork. The child counts the memory of its
parent as its own until it runs exec. So a small helper,
`internal/cmd/bench/helper`, starts each shell. The helper holds from 2 to
6 MB. A peak marked with `<=` is not more than the memory of the helper,
and the shell held at most that much.

`--cases` runs the script of each YAML case once under each shell, without
its files, and prints the peak memory of the cases and the time of the
whole run. It leaves out the cases that need a pseudo-terminal.

### Measuring the applets

`--applets` measures the applets instead of the shells (W123). Each case
names an applet, its arguments and its input. The tool runs the case under
the Go build and the TinyGo build of the applet, from `cmd`, and
under the program that the applet follows, such as GNU `sort`. It looks for
that program in `/usr/bin` and the other folders of the system before the
path. Run it from the root of the repository:

```bash
go run ./internal/cmd/bench --applets
```

The cases are in `internal/cmd/bench/appletcases.go`. The inputs are in
`internal/cmd/bench/inputs.go`. The tool makes each input from a fixed seed
the first time that a case needs it, under `/var/tmp/hail-bench`, or the
folder that `--data` names. The inputs include text files of 100 MB, a file
of 100 MB of random bytes and a tree of 100000 files, about 1 GB in all.
Keep that folder outside the repository, and not under `/tmp`, which is
often memory. Remove it when you finish.

The tool builds each applet with Go, and with TinyGo and
`-stack-size=8MB`, two TinyGo builds at a time. A TinyGo build takes about
20 seconds. `--reuse` keeps the TinyGo builds of an earlier run, which is
faster but can measure old code. `--no-tinygo` leaves TinyGo out. `--scale`
multiplies the size of every input, such as `--scale 0.01` for a quick run
that only makes sure that each case works. `--run`, `--runs` and
`--timeout` work as they do for the shells.

Each run of a case starts in a new folder, with `LC_ALL=C` and `TZ=UTC`.
Its standard output goes to a file. The first run of each program does not
count, and gives the answer. The tool compares the standard output and the
exit status of each build with those of the reference. Some cases compare
the files that the run wrote, or the sorted lines of the output, such as
`find`, whose order follows the folder. For a compressor, the tool gives
the size of the output as a share of the size that the reference wrote.
The tables give the median wall time and peak memory of each program, and
the wall time of each build divided by the time of the reference. A note
under the tables gives each answer that differs.

The Go benchmarks measure the tokenizer, the parser, the reader of
commands and the expansion of words. Run them before and after a change,
and compare the two runs:

```bash
go test -run XXX -bench . -count 10 ./syntax ./expand
```

`syntax/reader_time_test.go` fails when the time to read a large function
grows faster than its length. `HAIL_READER_SCRIPTS` names more scripts for
`TestReaderOpenAgreesWithParser` to read, separated as the folders of PATH
are, such as the completions that a host installs.

### brush with uutils, and uutils alone

brush 0.5.0 can hold the tools of uutils coreutils 0.12.0, a port of GNU
coreutils to Rust (W124). The feature `experimental-bundled-coreutils` of
the crate `brush-shell` links 81 tools into the binary of brush. brush
registers each tool as a builtin. The builtin starts a copy of brush as
`brush --invoke-bundled NAME ARGS`, so each tool still runs in a process
of its own. A builtin of brush, such as `echo`, `printf`, `test`, `true`
or `pwd`, wins over a tool of the same name.

Build the two kinds of brush in the folder of the archive of brush, from
the section above. Put the target folder outside the repository:

```bash
export CARGO_TARGET_DIR=/var/tmp/hail-brush/target
```

```bash
cargo build --release -p brush-shell && cp $CARGO_TARGET_DIR/release/brush /var/tmp/hail-brush/brush
```

```bash
cargo build --release -p brush-shell --features experimental-bundled-coreutils && cp $CARGO_TARGET_DIR/release/brush /var/tmp/hail-brush/brush-coreutils
```

Build uutils at the release that brush uses, 0.12.0, from its archive
`https://github.com/uutils/coreutils/archive/refs/tags/0.12.0.tar.gz`,
unpacked in the folder `/var/tmp/hail-uutils`. In the folder of the
archive, the feature `unix` builds one program, `coreutils`, that holds
every tool:

```bash
export CARGO_TARGET_DIR=/var/tmp/hail-uutils/target
```

```bash
cargo build --release --features unix && cp $CARGO_TARGET_DIR/release/coreutils /var/tmp/hail-uutils/coreutils
```

The package of each tool, such as `uu_cat`, also builds a program of its
own. Build every tool that the `coreutils` program lists, and copy each
program to one folder:

```bash
cargo build --release $(/var/tmp/hail-uutils/coreutils --list | grep -v '^\[$' | while read -r n; do printf -- '-p uu_%s ' "$n"; done)
```

```bash
mkdir -p /var/tmp/hail-uutils/tools && for n in $(/var/tmp/hail-uutils/coreutils --list); do [ -f "$CARGO_TARGET_DIR/release/$n" ] && cp "$CARGO_TARGET_DIR/release/$n" /var/tmp/hail-uutils/tools/; done
```

### Measuring the sizes

`--sizes` measures the size of each build of hail beside bash, brush and
uutils, and the time that each program takes to start (W124). Run it from
the root of the repository:

```bash
go run ./internal/cmd/bench --sizes --brush /var/tmp/hail-brush/brush --brush-coreutils /var/tmp/hail-brush/brush-coreutils --uutils /var/tmp/hail-uutils/coreutils --uutils-dir /var/tmp/hail-uutils/tools
```

The tool builds hail four times under `builds` in the folder of `--data`:
with Go and with TinyGo, each with the tag `no_applets` and with every applet.
TinyGo adds the tag `noasm` to a build with applets, and builds one at a
time. Each build gets a copy without symbols, made by `strip` of binutils.
`upx --best` and `upx --lzma` pack that copy. The tool also builds the
standalone applets through `appletgolden -build`, with Go and with TinyGo.
The TinyGo builds of the applets take many minutes. `--reuse` keeps the
builds of an earlier run, and `--no-tinygo` leaves TinyGo out. Build again
without `--reuse` after a change to the code or to `go.mod`.

The table of sizes gives each program, the number of its files, its size,
its size without symbols, and the size of each upx build. bash and the
references of the applets count each file once, by its device and inode.
The tool finds the reference of each applet that the manifest marks as
written, as `--applets` does. It reads the names of the shared libraries
that each program needs from its ELF headers, and finds each library in
the folders where the dynamic linker looks. The libraries count in rows of
their own, and a list of them follows the table.

The tool then runs each build of hail with `-c 'echo ok'`, and each build
with applets with a pipeline of `sort` and `tr` that runs in its process.
It runs `true` as GNU, uutils, brush, the standalone applets and a link to
hail. It prints the median of 21 runs of each, and whether the answer was
right. The last table gives the size of each standalone applet beside the
size of its reference.

### The suite of real scripts

`--suite` runs the scripts of `internal/cmd/bench/testdata/suite` under
bash and under each other shell, and compares the standard output, the
standard error and the exit status of each with those of bash (W124). The
scripts are short and look like real use: a configure script, a summary of
a log, a build that walks a tree, a test library, a completion file. They
run only builtins and programs that hail has as applets. Run it from the
root of the repository:

```bash
go run ./internal/cmd/bench --suite --brush /var/tmp/hail-brush/brush --brush-coreutils /var/tmp/hail-brush/brush-coreutils
```

The tool builds hail as `--sizes` does, or keeps the builds with
`--reuse`. It runs each script under these shells:

- bash, with the programs of the host.
- brush, with the programs of the host, and brush with uutils.
- hail without applets, built with Go and with TinyGo, with the programs
  of the host.
- hail with applets, built with Go and with TinyGo. A folder of links to
  the build comes first on PATH, so the shell runs each applet in its own
  process (D48).
- The builds of hail that upx packed, each as its build before upx.
  `--no-upx` leaves them out.

Each script runs in a new folder, with `LC_ALL=C`. The first run of each
script under each shell checks the answer, and does not count. The tables
give the median wall time of the runs that count, the peak memory, and a
pass or a fail against bash. A note gives the first line that differs.
`--runs`, `--run` and `--timeout` work as they do for the other scripts.
After each run, the tool kills each process that the run left in the
scope of the tool, such as a coprocess in a group of its own. W124 holds
the sizes and the results of 2026-12-09.

### Results of 2026-11-29

The host has an AMD Ryzen 9 9950X with 16 cores and 32 threads, and runs
Linux 6.18. hail was built with Go 1.27.4 and TinyGo 0.44.0. bash is the
bash of the host. brush is `brush-shell-v0.5.0`. The time is the median of
5 runs. The table gives the time of bash in milliseconds, and the time of
each other shell as a multiple of it:

| Script | bash, ms | bash 5.3 | hail (Go) | hail (TinyGo) | brush |
| --- | ---: | ---: | ---: | ---: | ---: |
| startup/empty script | 0.5 | 0.99 | 3.14 | 2.03 | 2.50 |
| startup/-c true | 0.6 | 0.85 | 3.02 | 1.94 | 2.52 |
| startup/source one large case | 5.1 | 1.43 | 4.93 | 8.46 | 3.26 |
| startup/source many functions | 11.8 | 1.24 | 4.37 | 9.36 | 5.05 |
| parse/-n of a large script | 10.0 | 1.18 | 6.76 | 11.96 | 5.47 |
| compute/arithmetic | 209 | 1.39 | 2.03 | 4.25 | 2.07 |
| compute/strings | 173 | 1.34 | 1.81 | 3.92 | 2.25 |
| compute/arrays | 64.1 | 1.31 | 1.51 | 3.06 | 83.21 * |
| compute/functions | 203 | 1.14 | 2.01 | 4.21 | 2.13 * |
| compute/case and [[ ]] | 115 | 1.14 | 1.54 | 3.38 | 2.87 |
| compute/printf and read | 72.1 | 1.17 | 1.30 | 2.97 | 1.74 |
| processes/pipelines | 386 | 1.06 | 0.88 | 1.56 | 1.94 |
| processes/subshells | 252 | 1.10 | 0.16 | 0.42 | 0.12 |
| processes/files | 145 | 1.16 | 1.51 | 3.05 | 2.14 |
| realistic/build | 18.5 | 1.14 | 1.97 | 3.39 | 1.75 |
| realistic/words | 128 | 1.26 | 1.54 | 3.31 | 1.50 * |

\* The answer of brush differs from that of bash. On `compute/functions`,
brush ends with the exit status 134 at a recursion of depth 500.

The peak resident memory of each run, in MB:

| Script | bash | bash 5.3 | hail (Go) | hail (TinyGo) | brush |
| --- | ---: | ---: | ---: | ---: | ---: |
| startup/empty script | <= 5.8 | <= 5.6 | 13.6 | <= 5.8 | 6.5 |
| startup/-c true | <= 5.8 | <= 3.8 | 10.3 | <= 3.8 | 6.7 |
| startup/source one large case | 7.0 | 9.0 | 25.6 | 17.4 | 20.2 |
| startup/source many functions | 9.2 | 12.3 | 36.1 | 26.5 | 58.9 |
| parse/-n of a large script | <= 5.7 | <= 5.8 | 20.4 | <= 5.8 | 60.7 |
| compute/arithmetic | <= 5.8 | <= 5.8 | 17.8 | <= 3.8 | 7.3 |
| compute/strings | <= 3.6 | <= 5.9 | 17.4 | <= 5.8 | 8.9 |
| compute/arrays | 8.6 | 11.2 | 21.9 | 10.3 | 14.3 |
| compute/functions | 6.1 | 6.7 | 21.3 | 26.3 | 19.7 |
| compute/case and [[ ]] | <= 5.6 | <= 3.8 | 17.0 | <= 3.8 | 8.9 |
| compute/printf and read | <= 5.9 | <= 5.9 | 19.9 | <= 5.8 | 7.6 |
| processes/pipelines | <= 5.5 | <= 5.8 | 19.3 | <= 5.9 | 7.4 |
| processes/subshells | <= 5.9 | <= 5.7 | 19.6 | <= 5.9 | 7.8 |
| processes/files | <= 5.8 | <= 5.8 | 20.5 | <= 5.8 | 7.4 |
| realistic/build | <= 5.8 | <= 5.8 | 21.2 | <= 5.8 | 9.7 |
| realistic/words | <= 5.8 | <= 5.9 | 21.0 | <= 5.8 | 8.4 |

The scripts of the 3,793 YAML cases that run without a pseudo-terminal,
with `--cases`, 16 at a time. The time is for the whole run, in seconds.
The peak memory is of each case, in MB:

| Shell | Wall | User | System | Peak, median | Peak, 99th percentile | Peak, largest |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| bash | 1.5 | 5.4 | 0.8 | 3.6 | 5.8 | 20.0 |
| hail (Go) | 2.2 | 9.3 | 8.0 | 10.1 | 14.9 | 21.7 |
| hail (TinyGo) | 2.0 | 8.5 | 4.2 | <= 5.6 | 7.8 | 20.3 |
| brush | 16.6 | 9.3 | 9.2 | 7.2 | 8.9 | 14.1 |

The largest peak of bash and of the TinyGo build is in the case "exec in a
subshell ends the subshell", and that of the Go build is in "Deeply nested
command substitution with redirects stays within the fd limit". brush gave
no answer in 15 seconds to two cases of `history.yaml`.

The size of the binary of hail, built from the same tree:

| Build | Size in bytes |
| --- | ---: |
| `go build` | 15,063,397 |
| `go build -ldflags='-s -w'` | 10,686,727 |
| `CGO_ENABLED=0 go build` | 15,035,898 |
| `CGO_ENABLED=0 go build -ldflags='-s -w'` | 10,666,144 |
| `tinygo build -stack-size=8MB` | 17,725,360 |
| `tinygo build -stack-size=8MB -no-debug` | 8,906,816 |
| `tinygo build -stack-size=8MB -opt=2` | 28,513,960 |

With `CGO_ENABLED=1`, which is the default of Go on Linux, `go build`
links the C library. ox, inputrc and rline import `os/user`, which then
uses cgo. `CGO_ENABLED=0` or `-tags osusergo` gives a static binary.

TinyGo 0.44.0 builds hail with the garbage collector of Boehm and with
`-opt=z`, which favors size. On the scripts that compute, the TinyGo build
spends from 23 to 35 percent of its wall time in system time, except on
`compute/arrays`, and the Go build spends from 3 to 12 percent. In a run of
3 times each, with `-opt=2` the TinyGo build read the large script with
`-n` in 7.4 times the time of bash, where the default build took 11.7
times. It ran most scripts that compute 10 to 35 percent faster, and
`compute/arithmetic` 5 percent slower. The binary is 11 MB larger.
`-gc=conservative`, the collector of TinyGo itself, was slower than the
default or as fast on all but the startup scripts.

## Building for WebAssembly

hail has two builds for WebAssembly: the WASI build, for a runtime such as
wasmtime or wazero (W13), and the browser build, for a web page (W19). CI
builds both and runs their tests, as the section on CI says. Test them by
hand too after a change to them, to `proc`, to `console`, to `web`, to `main.go` or
to a file with a build constraint on `wasip1`, `wasip2` or `js`. Neither build can start a process. An external command
fails with status 126 and the message "cannot execute: this build of hail
cannot start a process".

Build the WASI build with each compiler:

```bash
GOOS=wasip1 GOARCH=wasm go build -o hail.wasm .
tinygo build -tags no_applets -stack-size=8MB -target wasip1 -o hail.wasm .
```

The build of TinyGo for WASI holds the shell alone. TinyGo runs `wasm-opt`,
which needs too much memory for a build with every applet. On 2026-12-25 it
used 31 GB for `wasip1` until Linux ended it, and with `-no-debug` it went
past a limit of 12 GB. The build of Go holds the applets. If you try TinyGo with
applets, run it through `contrib/contain.sh`.

Go 1.27.4 has no port for `wasip2`, so only TinyGo builds it (W31). TinyGo
links the build with `wasm-tools`, which must be on the path. Install
wasm-tools 1.264.0 from its release on GitHub into a folder outside the
repository, and add that folder to the path:

```bash
tinygo build -tags no_applets -stack-size=8MB -target wasip2 -o hail.wasm .
```

TinyGo 0.45.0 builds `wasip2` as Linux on 32-bit ARM with the tag
`wasip2`. So each build line of hail that names `unix`, `linux` or
`wasip1` must also say what `wasip2` does, as in `unix && !wasip2`.
After you add or change a build line, or after a merge, run the tool that
fixes the lines, from the root of the repository:

```bash
go run ./internal/cmd/wasip2tags
```

It prints each file that it changed. A second run changes nothing. With
`--check`, it changes nothing and fails when a file needs a change. Its
test, which `go test ./...` runs, fails in the same case. It cannot fix a
file named for `wasip1` or `wasm`, such as `x_wasip1.go`, because TinyGo
leaves that file out of `wasip2` by its name. Give such a file another
name, and a build line such as `wasip1 || wasip2`.

Build the browser build with each compiler:

```bash
GOOS=js GOARCH=wasm go build -o hail.wasm .
tinygo build -tags noasm -no-debug -stack-size=8MB -target wasm -o hail.wasm .
```

The page ships the build of TinyGo (D22). Build it with `-no-debug`, which
drops the debug information. On 2026-12-25 that build was 22.1 MB, and
5.4 MB with brotli. The build of Go with `-ldflags='-s -w'` was 54.2 MB,
and 9.0 MB with brotli. Of these, `curl` and `wget` are 0.5 MB with TinyGo and
1.5 MB with Go (W242).

### Running the WASI build

A WASI runtime gives hail its files through the directories that it
mounts, and its working directory through `$PWD`. wazero is a runtime in
pure Go. Install it into a folder outside the repository, so that it does
not enter `go.mod`:

```bash
GOBIN=/var/tmp/wazero go install github.com/tetratelabs/wazero/cmd/wazero@v1.12.0
```

Run the build inside limits, with the whole file system mounted:

```bash
contrib/contain.sh /var/tmp/wazero/wazero run -mount /:/ -env PWD="$PWD" \
	-env PATH="$PATH" hail.wasm -c 'echo hi | while read l; do echo "<$l>"; done'
```

wasmtime works too, with `--dir=/` and `--env`. The build for `wasip2`
runs only under wasmtime, because wazero 1.12.0 runs only `wasip1`.
Install wasmtime 52.0.1 from its release on GitHub into a folder outside
the repository:

```bash
contrib/contain.sh wasmtime run --dir=/ --env PWD="$PWD" --env PATH="$PATH" \
	hail.wasm -c 'echo hi | while read l; do echo "<$l>"; done'
```

WASI 0.2.0 gives a program an exit that says only whether it failed, so
wasmtime exits with 0 or 1 for the build for `wasip2`. wasmtime also
exits with 1 when the build for `wasip1` exits with 126 or more. wazero
gives the real status. node 22 runs the build of Go
through `node:wasi`, but the build of TinyGo crashes node 22.23.5 in its
garbage collector, a fault of V8. deno 2.9.8, which has a newer V8, runs
both builds with the same script.

WASI has no signals, no terminal modes and no processes. hail reads its
commands from standard input with no line editor, and `-i` gives an
interactive shell that reads plain lines.

### Running the browser build

`app/testdata/wasm/host.cjs` plays the host page under node, without a browser.
It starts a shell through the API in `main_js.go`, types each argument into
it, and prints the screen and the exit status. Give it the support file of
the compiler that built hail:

```bash
contrib/contain.sh node app/testdata/wasm/host.cjs \
	"$(go env GOROOT)/lib/wasm/wasm_exec.js" hail.wasm 'echo hi\r' 'exit\r'
contrib/contain.sh node app/testdata/wasm/host.cjs \
	"$(tinygo env TINYGOROOT)/targets/wasm_exec.js" hail.wasm 'echo hi\r' 'exit\r'
```

The two characters `\r` in an argument stand for Enter, and `^C` for
Ctrl-C.

### The host page

The folder `web/` holds the host page and a tool that packs it. The page
draws the terminal with ghostty-web, and runs hail in a Web Worker. The
folder moves to the shared repository of D21 when a maintainer names it.

The tool builds hail with TinyGo for `js/wasm`, with `-no-debug` and
`-stack-size=8MB`. It copies `wasm_exec.js` from the same toolchain, and
writes the page beside the build. Run it from the root of the repository:

```bash
go run ./web -o build/web
```

The folder `build/web` then holds `index.html`, `page.js`, `worker.js`,
`session.json`, `theme.json`, `wasm_exec.js` and `main.wasm`. git ignores
`build/`. Add `-go` to build with Go in place of TinyGo. `session.json`
holds the title, the first line that the page shows, the style of the
colors, and the command line, the environment and the files of the shell.
`-session FILE` names another file to use in its place. The tool writes
`theme.json` from the style that the key `style` of `session.json` names,
`onedark` by default: the background, the foreground and the cursor of the
terminal.

A browser runs a worker and a WebAssembly module only from a server, and
not from a file. Add `-serve` with an address to serve the folder after the
build:

```bash
go run ./web -o build/web -serve localhost:8099
```

Then open `http://localhost:8099/` in a browser. The server stops with
Ctrl-C. The page loads ghostty-web from cdn.jsdelivr.net, so the browser
needs the network. Add `-vendor` to download those files at the build,
check each one against the SHA-384 that `index.html` pins, and write them
under `vendor/` beside the page. The page then loads nothing from another
host.

Another module can pack its own build of hail, such as a build with a
command of its own that calls `app.Main` with `app.WithApplets` (W86). Run the tool from
the root of that module, with `-pkg` naming its main package:

```bash
go run github.com/xo/hail/web@latest -go -pkg . -o build/web -vendor
```

### The tests

`TestWASI` and `TestBrowser` in `app/wasm_test.go` build hail with Go and with
TinyGo, and run the builds. They run only when `HAIL_WASM_TEST` is set.
`TestWASI` needs wasmtime or wazero on the path, and `TestBrowser` needs
node. `TestWASI` runs the builds for `wasip1` under wazero when it is on
the path, and under wasmtime otherwise. Its part for `wasip2` needs
wasmtime and wasm-tools. Each part skips when its compiler or its runtime
is not there. A build of TinyGo for WebAssembly takes the whole stack of
each goroutine from its heap, so give the tests more memory. In this
command, `/var/tmp/wasi/bin` is the folder that holds wasmtime and
wasm-tools:

```bash
HAIL_WASM_TEST=1 HAIL_MEMORY=16G PATH=/var/tmp/wazero:/var/tmp/wasi/bin:$PATH \
	contrib/contain.sh go test -run 'TestWASI|TestBrowser' -v .
```

`TestBrowser` also runs `curl` and `wget` with the function `fetch` of node
(D80). The tests take several minutes, most of it in the builds of TinyGo.

`TestPage` drives the host page in a headless Chrome through chromedp. It
lives in the folder `test/`, which is a Go module of its own, so that
chromedp stays out of the `go.mod` of hail. `go test ./...` at the root
does not enter it. The test packs the page with each compiler through
`go run ./web`, serves it, and types into the terminal. It checks `echo`,
a pipeline, `read`, the arrows, history, Tab, a resize, Ctrl-C on a loop
and `exit`. It also runs `curl` and `wget` against servers on 127.0.0.1: one
that allows requests from other sites, one that does not, and one with HTTPS
(D80). It gives Chrome the time zone Asia/Tokyo, and checks that the
shell gets it in `TZ`. It runs only when `HAIL_WASM_TEST` is set. It looks for Chrome
on the path, or at the path in `HAIL_CHROME`, and skips when it finds
none. Run it inside limits, because it starts Chrome:

```bash
cd test
HAIL_WASM_TEST=1 HAIL_MEMORY=8G ../contrib/contain.sh go test -run TestPage -v ./...
```

The part for Go takes about 20 seconds. The part for TinyGo needs several
minutes for its build.

A runner of CI is slower than a desktop. To run the test as on a slow
machine, set `HAIL_CPU_THROTTLE` to the factor by which Chrome slows down
the page, such as 4.

## Making the recordings

The folder `docs/demos` holds recordings of hail. The README shows `demo.gif`,
and the site at `hail.xoxo.sh` has recordings of its own. Each
recording has a tape file, such as `demo.tape`, which
[vhs](https://github.com/charmbracelet/vhs) reads. vhs types the keys of
the tape into a terminal in a headless Chrome, and writes a GIF.
`demo.tape` also writes the screenshot `colors.png`.

vhs needs ttyd, ffmpeg and Chrome. Put none of these tools in the
repository. To install vhs and ttyd in a folder of your own, such as
`/var/tmp/vhs`:

1. Install vhs with Go, at an exact version:

   ```bash
   GOBIN=/var/tmp/vhs go install github.com/charmbracelet/vhs@v0.12.1
   ```

2. Download `ttyd.x86_64` and `SHA256SUMS` from the release 1.7.7 of
   [tsl0922/ttyd](https://github.com/tsl0922/ttyd/releases), and make sure
   that the SHA-256 of the binary matches:

   ```bash
   sha256sum -c --ignore-missing SHA256SUMS
   install -m 755 ttyd.x86_64 /var/tmp/vhs/ttyd
   ```

3. Install ffmpeg and Chrome from the packages of your system.

Then run `docs/demos/record.sh` from the root of the repository, with the
folder of the tools on the path:

```bash
PATH=/var/tmp/vhs:$PATH docs/demos/record.sh            # every tape
PATH=/var/tmp/vhs:$PATH docs/demos/record.sh vi.tape    # one tape
```

The script builds hail, and runs each tape in a new home directory in a
temporary folder. The home directory holds a few small files to show, and
for `config.tape` the `config.yaml` of `docs/demos`. The environment of vhs
holds only that home directory, the path, `TERM=xterm-256color`,
`COLORTERM=truecolor`, a short `PS1` and an empty history file. So no name,
file or history of your own reaches a recording. vhs runs inside
`contrib/contain.sh`, so that hail runs inside limits. The script gives it
4096 tasks and 8 GB, because Chrome runs inside the same limits and needs
more than the 1024 tasks that `contrib/contain.sh` gives by default.

Keep each recording under 20 seconds and under 1 MB. Look at the frames of
a new recording before you keep it, such as the last frame:

```bash
ffmpeg -sseof -0.05 -i docs/demos/demo.gif -frames:v 1 /tmp/last.png
```

## Agent skills

The repository carries two agent skills. A skill is a set of instructions that
a coding agent loads for a task. `simple-english` sets how prose is written,
and `go-pedantry` sets how Go is written. The standing rules in
[AGENTS.md](AGENTS.md) say when to load each.

`skills-lock.json` names the source of each skill. The `skills` command from
npm writes that file, and version 1.7.0 is the one used here. It writes each
skill into two folders. Codex and the other agents read
`.agents/skills/<name>`, and Claude Code reads `.claude/skills/<name>`.

To add a skill or to update one, run this in the repository root:

```bash
npx skills@1.7.0 add AminBlg/SimpleEnglish --skill simple-english --agent codex claude-code --copy -y
```

```bash
npx skills@1.7.0 add oborchers/fractional-cto --skill go-pedantry --agent codex claude-code --copy -y
```

Keep `--copy`. Without it, the command writes `.claude/skills/<name>` as a
symbolic link. A Windows checkout writes a symbolic link as a text file, and
Claude Code then loads no skill and says nothing. `TestSkillsAreCopies` fails
on a link, on a missing copy, and when the two folders differ. See D1.

`.claude/settings.local.json` holds the Claude Code permissions of one person.
The root `.gitignore` ignores it.
