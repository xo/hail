# D77. bc is an applet written for hail

Status: Decided. Amends rule 2 of D47 for this applet only.

The maintainer decided on 2026-12-25 that `bc` is an applet, with the same
exception to rule 2 of D47 that `awk` (D60) and `jq` (D62) have. Rule 2 keeps
out a command that interprets a language. W233 holds the work.

## The rules

- The applet follows GNU bc 1.08.2, the `bc` of Arch Linux (D51): its
  language, its options, its messages and its digits. "bc" in
  [APPLETS.md](../APPLETS.md) lists each answer that differs.
- hail has its own code for `bc`, on `math/big` of Go. GNU bc is under the
  GPL, so the code comes from POSIX, the manual, and runs of the program. No
  code of a bc is in it, and no text of `libmath.b`.
- The applet keeps every rule of an applet (D49, D56). A stop ends a long
  operation, and a limit ends a number that is too large.

## Why

Shell scripts use `bc` for the arithmetic that a shell does not have, such as
decimal fractions. POSIX has `bc`, and small images often lack it. The language
is small, and one answer is right for each program. So the runs of GNU bc can
test the applet.

No module fits. The awk and the jq of hail come from mature modules under a
free license. An implementation for hail costs less than a module that must
learn the digits and the messages of GNU bc.
