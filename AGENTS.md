# Rules for agents working on hail

This file holds rules that an agent can break without noticing. It is not a
design document. The reasoning behind the project lives in the documents listed
below.

## Standing rules

These hold in every `xo` repository, for every coding agent (D1).

1. Stage changes for review. Commit and push only when a maintainer says so.
2. Load the `simple-english` skill before you write any text that a person
   reads: a document, a code comment, an error message or a commit message.
   Follow it for that text.
3. Load the `go-pedantry` skill before you write or review Go code. Follow it
   where it does not conflict with a rule in this file. A rule here wins.
4. Never put a `Claude-Session:` line, or any other claude.ai session link or ID,
   in a commit message, a pull request, an issue, a release note or a comment.

`CLAUDE.md` holds one line that imports this file, so that Claude Code and
every other agent read the same rules. Edit this file, not that one.

## Which document to read

| Task | Document |
| --- | --- |
| How hail is built, and why | [docs/DESIGN.md](docs/DESIGN.md) |
| The pinned releases of brush and bash, where each part of brush goes, and how it is ported | [docs/PORT.md](docs/PORT.md) |
| The plan, and the questions open for the maintainers | [docs/PLAN.md](docs/PLAN.md) |
| Planned work, and how to cite it | [docs/BACKLOG.md](docs/BACKLOG.md) |
| The plan for applets: the commands that hail runs in its own process | [docs/APPLETS.md](docs/APPLETS.md) |
| The design of the port of tmux in `guests/tmux`, and what ran on each system | [docs/TMUX.md](docs/TMUX.md) |
| Running the scripts of tmux, and building C tmux | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Making the manual of tmux that hail shows | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Following a change of tmux in the port | [docs/TMUX-UPSTREAM.md](docs/TMUX-UPSTREAM.md) |
| hail nano, the small editor that replaces GNU nano | [docs/EDITOR.md](docs/EDITOR.md) |
| Why something is the way it is | [docs/decisions/README.md](docs/decisions/README.md) |
| Running the tests | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Checking what the platform gives hail under TinyGo | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Running the YAML cases of brush under hail | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Recording the answers of bash to the YAML cases | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Measuring hail against bash and brush | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Running the tests of GNU bash under hail | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Running the Oils spec tests, the POSIX suites and the suites of real programs | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Checking the list of applets against coreutils and BusyBox | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Writing an applet, and recording the answers of its reference | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Checking the rules of an applet with the analyzer | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Testing the programs of SSH against OpenSSH | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Testing rsync against its reference | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Testing dig, drill and nslookup against BIND and ldns | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Testing ss and netstat against iproute2 and net-tools | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Writing the table of the signs in a number (D132) | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Testing lsof against its reference | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Testing the applet git against Git | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Testing gpgv against GnuPG | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Following GoAWK in the copy that the applet awk runs | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Running the cases of the applets through their binaries, the suites of coreutils, BusyBox and toybox, and the comparison on random runs | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Checking that hail gives no user more rights than bash and GNU give | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Running the tests of turtle under hail | [CONTRIBUTING.md](CONTRIBUTING.md) |
| How the applets compare with charmbracelet/turtle, with measurements | [docs/TURTLE.md](docs/TURTLE.md) |
| Building with the texts of the help of bash, the tag gnubash | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Building and testing the WebAssembly builds | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Making the recordings in docs/demos | [CONTRIBUTING.md](CONTRIBUTING.md) |
| Testing hail in the VMs: Windows, FreeBSD, NetBSD and OpenBSD | [docs/VMS.md](docs/VMS.md) |
| Installing the agent skills | [CONTRIBUTING.md](CONTRIBUTING.md) |
| What hail does, for a user | [README.md](README.md) |

A document that is not in this table does not exist. If you find one, either
add a row for it or delete it.

Do not decide an open question on your own. The open questions are at the end
of `docs/PLAN.md`. Ask the maintainers.

## Hard rules

1. hail builds with Go on every system, and with TinyGo on Linux and on
   WebAssembly (D4, D30). TinyGo on macOS, Windows, FreeBSD and NetBSD is not
   supported. Code for one compiler goes behind `//go:build tinygo` or
   `//go:build !tinygo`, in a file that names the reason. Build with both
   on Linux before you say that a change works. Every build and test of hail
   by TinyGo passes `-stack-size=8MB` (D28) and `-tags noasm` (D76).
2. hail is pure Go. Do not add cgo, and do not add a module that needs it.
   `internal/brushref` is a Rust program that only the tests use, to compare
   the parser with brush-parser. It is not part of hail.
3. hail never reads `~/.bashrc`, `~/.bash_profile`, `~/.bash_login`,
   `~/.profile` or `~/.bash_logout`. It reads `config.yaml`, for an interactive shell only. The
   exceptions are a hail started under the name `bash` or `sh`, which reads
   the startup files that bash reads under that name, and not `config.yaml`.
   The name `rbash` reads what `bash` reads (D39). D19 holds every rule.
   In the same way, only those three names read or write `~/.bash_history`.
   hail keeps its own history and state in the state directory (D116).
4. Do not call `os.Chdir`, `os.Setenv`, `os.Unsetenv`, `syscall.Umask` or
   `dup2` after start-up. The directory, the environment, the umask and the
   file descriptors are fields of the shell state (D7). A child that needs a
   umask of its own starts through a copy of hail (D6). The spawner of `proc`
   calls `dup3` in the child after the fork, on the descriptors of the child,
   which this rule allows. The starter of `proc` is that copy of hail. It sets
   its umask and its limits at its own start-up, and then runs the child.
   A whole process that holds only an applet, a standalone binary or a link
   run before the shell, can change its own directory, umask and
   descriptors in `proc` just before `execve`. It can also set its umask
   while it starts a child (D57). The shell never does this.
5. Do not use transit to run a script. The parser in `syntax` runs scripts,
   and transit only colors text and finds the context for completion (D5).
6. Do not commit a file from GNU bash. Its tests are under the GPLv3, and a
   test fetches them into a directory that git ignores (D8). A golden file of
   what bash answered to a YAML case is not a file of bash, and is committed
   (D25). A YAML case from brush keeps the notice of brush beside it. The
   texts of the help of bash are also under the GPL. `internal/cmd/gnutexts`
   writes them into two files that git ignores, for a build with the tag
   `gnubash` (D38). The same holds for the external suites of D42: the spec
   tests of Oils, the suites of yash, smoosh and modernish, and the programs
   bats-core, bash-completion and git. The scripts under `contrib/` fetch
   them outside the repository, and no file of them is committed. The same
   holds for z.sh of rupa/z, the reference of the builtin `z` (D51).
7. A change that hail needs in ox, rline or transit goes to that repository,
   and not into a copy or a workaround here. Ask a maintainer to start a
   session in that repository.
8. Compilation is not evidence. A feature works when a test runs it, under Go
   and under TinyGo. Where bash is on the path, compare with bash.
9. The repository root holds four documents: `README.md`, `AGENTS.md`,
   `CLAUDE.md` and `CONTRIBUTING.md`. Every other document goes under
   `docs/`. See D1.
10. Backlog identifiers are append only. Never reuse a `W` number and never
    renumber one. See the rules at the top of `docs/BACKLOG.md`.
11. A decision that is superseded stays in `docs/decisions/` for its history.
    Cite the decision that supersedes it. D19 holds the rules of D3, D10, D13
    and D18.
12. hail reaches files through its own interface, built on `io/fs` (D23). Do
    not call `os.Open`, `os.Create` or another file function of the `os`
    package outside the implementation of that interface on `os`. A test can
    read its `testdata` with the `os` package.
13. `internal/cmd/probe` checks what the platform gives hail under Go and
    under TinyGo (W2). Run it with both compilers after a change to the
    version of Go, TinyGo, ox, rline or transit. `internal/cmd/golden`
    records the answers of bash, and with `--z` those of z.sh (D51).
    `internal/cmd/compat` runs the cases under a
    shell, and `internal/compat` reads the cases and the golden files and
    compares the answers (D25). `internal/cmd/bench` measures the time, the
    memory and the size of hail against bash, brush and uutils (W17, W124).
    `web` packs and serves the browser build, and the
    module in `test` drives it in Chrome (D31). `internal/cmd/wasip2tags`
    gives each build line the tag `wasip2` where it needs it (W31). Run it
    after a change to a build line. `internal/cmd/gnutexts` writes the
    texts of the help of bash for the tag `gnubash` (D38).
    `internal/cmd/ianaports` writes the names of ports of `nmap` from the
    registry of IANA (D93). `internal/cmd/deviceids` fetches the lists of the
    names of devices for `lspci` and `lsusb` (D125). `internal/cmd/numericgen`
    writes the signs of the numbers of each locale from `golang.org/x/text`
    (D132). Run it after a change to the version of that module.
    `internal/cmd/appletgen` writes the files of the applets from
    `applets/manifest.yaml` (D50, D54). Run it after a change to the
    manifest. `internal/cmd/appletgolden` records the answers of the
    reference program of an applet (D51). It also runs the cases through
    the builds of the applets, and compares an applet with its reference on
    random runs (W87, W107). With `-turtle`, it takes the cases out of the tests
    of turtle, only in a container. `internal/cmd/appletvet` checks
    the applets for the rules of D49 and D56 (W81). Run it after a change
    under `applet` or `applets`. `internal/cmd/licenses` writes the file
    `LICENSE` of a release (W267). In `guests/tmux/internal/cmd`, `regress` runs
    the scripts of tmux, `ledger` lists the new commits of tmux, `cmap` the
    parts of its C code that changed (D101, D104), and `manual` makes the
    manual that hail shows (D130). `internal/cmd/privtest` checks that hail gives
    no user more rights than bash and GNU give (D56, W111).
    `contrib/privileges.sh` runs it in containers. Run it after a change to the
    start-up of hail. None of these twenty-one is
    part of hail, and rules 4, 12 and 14 do not apply to them.
14. Start a child only through `proc`. Under Go, `proc` uses `os/exec`. Under
    TinyGo, `os/exec` cannot start a child for a shell, and `proc` uses the
    spawner of D24. Code outside `proc` never imports `os/exec`.
    `guests/tmux` is the one exception to this rule and to rule 12. It always
    runs in a process of its own (D96).
15. Run a build of hail only inside limits of processes and memory. A shell
    can start copies of itself without end, through `"$BASH"` in a script,
    and on 2026-11-28 a build of hail did this during a run of the YAML cases
    and took the host down. `internal/cmd/compat`, `internal/cmd/golden`,
    `internal/cmd/bench`, `appletgolden -check`, `appletgolden -fuzz` and
    `contrib/applet-suites.sh` contain themselves. Run every other command
    that starts hail through `contrib/contain.sh`, such as
    `contrib/contain.sh ./hail -c 'echo hi'`. The same holds for a probe, a
    fuzzer or a benchmark that runs an applet or its reference. On
    2026-12-06 a probe held the endless output of `ptx` in a shell variable,
    and on 2026-12-07 a test of `watch` that never stopped grew to 55 GB.
    Each took the host down. So:
    - Run the whole script of a probe inside `contrib/contain.sh`, not only
      the program that it tests, because the limits must cover the shell
      that captures the output.
    - Give each run a time limit, and cap each captured output, as in
      `timeout 10 ptx ... | head -c 1000000`.
    - Give every loop in a test a bound that holds even when the code under
      test is wrong, such as a count of runs or of frames.
    - Run TinyGo tests one package per command, and at most two TinyGo
      builds at once.
    - Put large inputs under `/var/tmp`, not under `/tmp`. `/tmp` can be a
      file system in memory, whose files count against the limit of the
      command that wrote them.

## Writing

Documentation and comments in this project are written in plain English.
Short sentences, active voice, no semicolons, and no em dashes. State the fact
rather than its importance.

Do not name a maintainer in the documentation or in a comment. Write "the
maintainer" for a decision that was made, with its date, and "a maintainer"
for a rule or for something still to decide.

## Sibling repositories

| Repository | What it holds |
| --- | --- |
| `xo/ox` | The command line parser of hail, and the loader of `config.yaml` |
| `xo/rline` | Line editing, history, completion and inputrc |
| `xo/inputrc` | The reader of inputrc files, which rline uses |
| `xo/transit` | The pure Go port of tree-sitter, and its bash grammar |
| `xo/terminfo` | The color depth of the terminal |
| `xo/usql` | The peer whose conventions hail follows, such as `config.yaml` |
| `xo/dbmeta` | The peer whose layout of documents hail follows |
| `kenshaw/iv` | The sister project: a command line image viewer that uses terminal graphics, and planned as an applet. It lives under `kenshaw`, not `xo` |

Each repository records its own decisions as `D1`, `D2` and so on. A reference
to another repository's decision names the repository, as in "usql's D1". A
bare number means a decision of hail.
