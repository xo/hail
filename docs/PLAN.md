# Plan

hail is a bash compatible shell in pure Go that replaces bash at the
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
comsub2 and history, and 10 YAML cases. From 2026-12-25 to 2026-12-27, the
bash test quotearray also differed, because hail gave the answer of bash with
its patch 3 there. The pin now has that patch ([PORT.md](PORT.md)), and
quotearray is the same again.

The suites of other projects (D42) compare hail with the same bash. A
test that passes only when a subshell is a process of its own is skipped
(D44):

| Suite | Cases that give the answers of bash | Skipped by D44 |
| --- | --- | --- |
| Oils spec tests 0.38.0 | 2,727 of 2,735 | 1 |
| yash 2.62, POSIX tests | 7,684 of 9,070 | 1,873 |
| smoosh | 176 of 183 | 3 |
| modernish, the commit 4888713 | 549 of 549 | 4 |
| bats-core 1.14.0 | 476 of 479 | 1 |
| git 2.98.0 | 32,691 of 32,692 | 8 |
| bash-completion 2.19.0 | 1,765 of 1,773 | 0 |

Most of the cases of yash that differ are signals. W79 sorts them by
cause, and a build of TinyGo passes 9,003 cases of yash 2.61. The counts
of yash, smoosh, git and bash-completion are from 2026-12-25, and those of
modernish from 2026-12-27. W78 holds what is left of bash-completion.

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
- hail runs standard commands, such as `cp` and `ls`, as applets. A script
  runs them in the process of the shell. Every build holds them, and a build
  tag leaves them out (D76).
  [APPLETS.md](APPLETS.md) holds the plan, which proposes D47 to D52. The
  maintainer decided on 2026-12-06 how an applet gives its help and its
  version (D53), and the parts of D47, D48, D51 and D52 that carry that
  date. On that day the maintainer also decided that an applet such as
  `usql` always runs as a copy of hail (D52), that an interactive shell, a shell of root and
  a confined shell run each applet as a copy of hail (D48), that
  `--version` keeps the first line of its reference (D53), and that hail
  as root removes the variables of the Go runtime (D56). TinyGo builds the
  release for embedded use, and hail and every applet still build with Go
  (rule 1 of AGENTS.md). `patch` is an
  applet, which since 2026-12-25 also reads context and normal diffs, and
  `more` and `less` stay out (D47). D54 proposes a standalone binary for
  each applet, D55 the fuzzing of the applets, and D56 the rules of
  security that keep an applet from giving a user more than GNU and bash
  give.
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
   build (D21)? Closed on 2026-12-30: the plumbing stays in hail. The question
   opens again when a second project needs it.
3. How does the section `nano` of `config.yaml` reach hail nano (D58, W129)?
   Answered on 2026-12-10: the applet reads `config.yaml` itself when the
   file is there, at the path where hail finds it. No variable of the
   environment and no other setting carries the section. hail nano is a
   simple editor, and not a full replacement of GNU nano.

The work of 2026-12-25 (W200 to W224) asks these questions. Each names what
hail does now, and what the agent that wrote it recommends. The maintainer
answered most of them on 2026-12-27. The number 4 belongs to an old question that D36 answered.

5. When does a release hold the fix of security of `tar` and `unzip` (W200)?
   Answered on 2026-12-25: v0.2.1 holds that fix alone, before the rest of
   this work.
6. Can `github.com/klauspost/compress` and `github.com/andybalholm/brotli` be
   direct modules of hail (W203, W204)? They are in `go.mod` now.
   Recommended: yes.
   Answered on 2026-12-27: yes.
7. Is an applet right to be safer than its reference, where the reference
   can write outside its folder or lose a file? hail does so in `cpio`,
   `scp`, `uncompress -f`, `7z` and `unrar`, as [APPLETS.md](APPLETS.md) lists.
   Recommended: yes.
   Answered on 2026-12-27: yes.
8. Must `gzip` end at the first damaged file, as GNU gzip does? The applet
   goes on with the next file. Recommended: follow GNU gzip.
   Answered on 2026-12-27: follow GNU gzip (W312).
9. Can `zgrep` take flags after the pattern, where the script stops there
   when `sh` is bash? The applet takes them. Recommended: keep it.
   Answered on 2026-12-27: keep it.
10. D47 keeps daemons out. Can it have an exception for `sshd` (W209)?
    Recommended: yes, for one user and with keys only, as it is now.
    Answered on 2026-12-27: yes.
11. Can `Invocation.Self`, `WatchSignals` and `GuardMemory` be parts of the
    package `applet`, as an exception to D49 for an applet that goes on in
    the background? `ssh-agent` uses them. `sshd` ends at once on SIGTERM
    and leaves the file of its process ID. Recommended: yes, and use
    `WatchSignals` in `sshd` too.
    Answered on 2026-12-27: yes, and `sshd` uses
    `WatchSignals` too (W312).
12. Can the terminal of `sshd` wait for W214? Recommended: yes.
    Answered on 2026-12-27: yes.
13. On Windows, is the priority class of real time right for `nice -n -20`?
    A program with it can stop the rest of the machine. Recommended: the
    class high.
    Answered on 2026-12-27: the class high (W312).
14. On Windows, must `ps` show the name of the account in place of `?`? And
    is `.exe` right in the names that `ps` and `top` show? With it,
    `pgrep -x ping` does not find `PING.EXE`, and `pidof ping` does.
    Recommended: yes to both, and `pgrep` and `pkill` compare a name without
    `.exe` and without its case, as `killall` does.
    Answered on 2026-12-27: yes to all of it (W312).
15. Must `uptime`, `w` and `top` read the logged-in users of the BSD systems
    and of macOS? They count none now. This changes the rule of
    `applets/internal/utmp`.
    Answered on 2026-12-27: yes (W311).
16. Is the first part of `MachineGuid` right for `hostid` on Windows, which
    has no such number?
    Answered on 2026-12-27: yes.
17. Are the limits of memory right? `brotli` refuses a window above 28 bits.
    `lzip` has no limit below the 512 MiB that its format allows.
    Answered on 2026-12-27: yes.
18. `scp` and `sftp` follow a symbolic link that the local target already
    holds, as OpenSSH does. Must they refuse it? Recommended: keep it.
    Answered on 2026-12-27: keep it.
19. The generator names the Go variables `SshKeygen`, `SshAgent` and `Sshd`.
    Go style asks for `SSHKeygen`. Does the generator need a field for the
    name?
    Answered on 2026-12-27: yes. The field `ident` holds it, and the names are
    `SSHKeygen`, `SSHAgent`, `SSHAdd`, `SSH` and `SSHD`.
20. Are VMs for DragonFly BSD and OmniOS wanted? [VMS.md](VMS.md) says why
    there are none.
    Answered on 2026-12-27: yes, try both (W313).
21. Are the numbers from D73 and W200 right? D66 to D72 and W162 to W199
    are not in use.
   Answered on 2026-12-30: yes. The gap stays, and no new item takes these
   numbers.
22. Must `type` and `command -v` find an applet that has no file on `PATH`,
    in a shell with the name `hail` (W226)? Recommended: yes, with an answer
    such as `cat is an applet of hail`, and the name alone for `command -v`,
    as for a builtin.
    Answered on 2026-12-27: yes.
