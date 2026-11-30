# D44. Tests that need a subshell to be a process are skipped

Status: Decided.

The maintainer decided on 2026-11-30 that a subshell of hail stays a
goroutine on a copy of the shell state, as D6 says, and does not become a
process of its own for now. W76 keeps the question open, in case a later
need makes the maintainer change this.

So a test of bash that passes only when each subshell, command
substitution, stage of a pipeline or job of `&` is a process of its own is
skipped, and hail does not try to pass it. Such a test needs one of these:

- A signal that another process sends to the process of a subshell, or to
  `$PPID` from inside a subshell, as the signal tests of yash send.
- `$BASHPID` that names a real process, or `ps` and `/proc` that show the
  subshell as a process.
- `exec` in the shell that replaces its process, so that `$$` stays the
  same in the program that it runs.
- A job of `&` whose `$!` is the program itself, or that outlives the
  script that started it.
- The descriptors of the process, as `/proc/$$/fd` lists them, being only
  those of the script.

Each harness keeps such tests in a list of its own, with the reason, and
reports them as skipped, apart from the cases of D37. A test that fails for
another reason as well is not skipped. The lists are in
`internal/compat/processonly.go`, and the reports count them in a last
column, `D44`. For yash, a rule skips every case of the files `sig*-p.tst`
whose target is a shell inside a subshell, a command substitution or a
job of `&`, whether it passes or not, because a pass there is luck.
