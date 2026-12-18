# D60. hail keeps a copy of GoAWK and follows its commits

Status: Decided. Amends the decision of 2026-12-12 on awk in docs/APPLETS.md (W137).

The maintainer decided on 2026-12-18 that hail keeps a copy of the code of
GoAWK in the repository, in place of the module, and that the copy follows
the new commits of GoAWK. The copy holds the change that hail offered to
GoAWK in benhoyt/goawk#329, the hook `Config.Exec`. W146 holds the work.

## The rules

- The copy is in `applets/awk/internal/goawk`. It holds the packages
  `interp`, `parser` and `lexer` of GoAWK, the packages under `internal`
  that they import, their tests, and `LICENSE.txt`. GoAWK is under the MIT
  license, and that file keeps its notice. The copy does not hold the
  command `goawk`, its tests or the folder `testdata` of GoAWK.
- The copy imports its packages under the path of hail. hail does not
  import the module `github.com/benhoyt/goawk`.
- `upstream.txt` in the copy names the commit of GoAWK that the copy
  follows. `contrib/goawk.sh check` lists the later commits of GoAWK that
  change the copy, and `contrib/goawk.sh update` applies them. CONTRIBUTING
  says when to run it.
- The copy keeps every rule of an applet (D49) and rules 12 and 14 of
  AGENTS.md. It has no `os/exec`, opens no file of the operating system,
  and reads no descriptor, variable or clock of the process. A part that a
  `Config` leaves out is empty. The tests of the copy give it the parts of
  the operating system, so that the tests of GoAWK run with few changes.
- Each change of hail in the copy has a comment that starts with
  `hail:`, so that a merge of a new commit of GoAWK finds it.
- `appletvet` checks the copy as part of the applet awk. Its exceptions
  allow `reflect` for the Go functions of a `Config`, a `*rand.Rand` of
  each run, and the goroutine of a command of a pipe.

## Why

The applet awk needs a hook to run the commands of `system()` and of a pipe
through the runner of the invocation, because an applet does not start a
process (rule 14 of AGENTS.md). GoAWK took pull requests only from its
collaborators from 2026-12-16, so the hook could not reach the module. A
copy lets hail hold the hook, keep the rules of an applet in the whole
interpreter, and still take the fixes of GoAWK. hail keeps a copy of Go.Sed
in the same way (W138), but Go.Sed is not maintained and its copy follows
nothing.
