# Plan

hail is a shell in pure Go that runs bash scripts and replaces bash at the
terminal. It ports much of [brush](https://github.com/reubeno/brush), and it
is the full example of the `xo` packages ox, rline and transit.

This file holds the direction of the project and the questions that are open
for the maintainers. The design is in [DESIGN.md](DESIGN.md). The work items
are in [BACKLOG.md](BACKLOG.md), each with a `W` number. The decisions are in
[decisions/](decisions/README.md), each with a `D` number.

## Where hail stands

On 2026-11-30, hail runs scripts and gives an interactive shell with job
control on Unix. It follows GNU bash where bash and brush differ (D34).

| Measure | hail | brush 0.5.0 |
| --- | --- | --- |
| Test files of GNU bash 5.3 that give the answers of bash | 84 of 86 | 12 of 86 |
| YAML cases of brush that give the answers of bash 5.3 | 3,730 of 3,740 | 2,862 of 3,740 |

hail was built with Go after W71, with the tag `gnubash` for the tests of
bash. bash itself matches its own expected output on 81 of the 86 files on
this host. The YAML count leaves out the 125 cases of features that only
brush has (D37). A build of TinyGo passes 3,731 cases. The cases and the
tests that hail still fails are in W72 of BACKLOG.md: the bash tests
comsub2 and history, and 10 YAML cases.

The suites of other projects (D42) compare hail with the same bash. A
test that passes only when a subshell is a process of its own is skipped
(D44):

| Suite | Cases that give the answers of bash | Skipped by D44 |
| --- | --- | --- |
| Oils spec tests 0.38.0 | 2,727 of 2,735 | 1 |
| yash 2.61, POSIX tests | 7,686 of 9,067 | 1,873 |
| smoosh | 175 of 183 | 3 |
| modernish 0.16.5 | 528 of 528 | 4 |
| bats-core 1.14.0 | 476 of 479 | 1 |
| git 2.56.1 | 33,184 of 33,185 | 8 |
| bash-completion 2.18.0 | 1,652 of 1,745 | 0 |

Most of the cases of yash that differ are signals. W79 sorts them by
cause, and a build of TinyGo passes 9,003. The count of bash-completion
is from 2026-12-03, after hail moved to rline v0.18.0, which edits on a
terminal with `TERM=dumb`, and followed bash in the quotes of a word to
complete. W78 holds what is left of it.

The design is in [DESIGN.md](DESIGN.md). CONTRIBUTING.md says how to run
each measure, and BACKLOG.md holds what is left.

## Direction

- hail follows GNU bash 5.3, and follows bash where bash and brush differ
  (D34, which amends D11).
- The parser that runs a script is a port of brush-parser. transit colors
  text and finds the context for completion, and runs nothing (D5).
- A subshell runs in a goroutine on a copy of the shell state. hail starts a
  copy of itself only where a construct needs a real process (D6).
- hail changes no state of the whole process after it starts: not the
  directory, not the environment, not the umask, and not a file descriptor
  (D7).
- An interactive hail reads `config.yaml`, and never a bashrc. Started under
  the name `bash` or `sh`, it reads the startup files that bash reads under
  that name (D19).
- `$BASH_VERSION` reports the release of bash that hail follows, and
  `$HAIL_VERSION` reports hail (D9).
- Key bindings come from the inputrc file of the user, then from
  `config.yaml` (D14). rline measures a prompt without the bytes between `\[`
  and `\]` (D15).
- On Windows, `<(...)` uses a temporary file (D12).
- hail builds with TinyGo on Linux and WebAssembly (D4, D30). CI pins TinyGo
  0.45.0 and tests Go on Linux, macOS and Windows (D45, D17).
- Under TinyGo, hail starts a child with a spawner of its own. Under Go, it
  uses `os/exec` (D24).
- hail has a build that runs in a web browser, so that a person can try it
  (D20). Go and TinyGo both build it, and the page ships the build of TinyGo
  (D22). Its plumbing lives in a new `xo` repository that usql shares (D21).
- hail reaches files through an interface of its own, built on `io/fs` and
  compatible with it (D23).
- The tests of GNU bash are fetched when the tests run, and never committed
  (D8). The answers of bash 5.3 to the YAML cases of brush are golden files
  in the repository, so every machine runs every case (D25).
- A build for embedded Linux runs simple standard commands, such as `cp`
  and `ls`, as applets in the process of the shell, behind build tags.
  [APPLETS.md](APPLETS.md) holds the plan, which proposes D47 to D52. The
  maintainer decided on 2026-12-06 how an applet gives its help and its
  version (D53), and the parts of D47, D48, D51 and D52 that carry that
  date. `patch` is an applet with the scope of toybox and BusyBox, and
  `more` and `less` stay out (D47).
- Performance, the size of the binary and the use of memory come after the
  behavior is right. They are measured from the start, so that a change that
  costs much is seen when it lands.

## The order of the work

The order puts the largest risk first, and gives a program that runs scripts
early:

1. W2 proves TinyGo for a process, a pipe, a signal and the terminal.
2. W3 fetches brush and bash at pinned releases, and lists what each holds.
3. W4 ports the parser, with its tests and a fuzz test.
4. W23 records the answers of bash 5.3 to the YAML cases, and W5 builds the
   harness that compares hail with them. Both are done.
5. W21 gives the file interface of hail and W22 the spawner for TinyGo on
   Linux. W6 gives `hail -c` and `hail script.sh` on them: simple commands,
   pipelines, redirections, variables and functions. All three are done.
6. W7 to W9 add expansion, the builtins and subshells, each measured by the
   harness. All three are done.
7. W10 gives the REPL through rline and transit, with W18 in rline. Both are
   done.
8. W11 to W14 add job control, Windows, WebAssembly with WASI and the tests of
   bash.
9. W19 gives the browser build, with W20 in rline.

## Open questions

1. D11: what level of compatibility with brush is high enough to start to
   follow GNU bash directly? Answered on 2026-11-29 by D34: hail follows
   GNU bash where it differs from brush, from now on.
2. What is the name of the shared repository for the plumbing of a browser
   build (D21)?
3. Is usql a command inside the browser build of hail, or a separate module
   that the host page loads? Astra proposed one binary. Gemini and DeepSeek
   proposed separate modules, because hail builds with TinyGo and usql with
   standard Go. The maintainer chose on 2026-11-28 to leave this open until
   both browser builds exist and their sizes can be measured.
4. Where is the install root of hail on Windows? D36 maps a path with no
   drive, such as `/tmp/x`, under that root, as Git Bash maps it under the
   folder of its own install.
5. Does a build of hail with Go catch a SIGPIPE that another process
   sends? Then the shell ends as bash does, and about 50 more cases of
   yash pass. But a build with Go cannot see that hail started with
   SIGPIPE ignored, and about 35 cases then fail. W79 holds the counts.
6. Which guests go in: `usql`, `iv`, `kubectl`, `podman-remote`, others?
   D52 runs each guest as a copy of hail. Is a guest in the process of the
   shell wanted at all, after an audit? The maintainer said on 2026-12-06
   that `iv` is the sister project `github.com/kenshaw/iv`, a command line
   image viewer with terminal graphics, which its own repository
   maintains.
7. Which compiler builds the release for embedded use? W88 measures the
   size of each build for Go and for TinyGo. The maintainer decided on
   2026-12-06 that no build has a limit of size for now.
