# D113. tmux imports the regular expressions of hail

Status: Decided. Amends D106. Amended by D96.

The maintainer decided on 2026-12-26 that tmux uses the package
`github.com/xo/hail/regex`. It is the one part of hail that tmux imports. D106
still holds for everything else.

C tmux takes regular expressions from the C library. The package `regexp` of Go
reads another language, and `regex` follows glibc. `docs/TMUX.md` has the
comparison.

hail did three things for this on 2026-12-26, and tmux imports `regex/v0.1.0`:

1. `regex` is a module of its own with a tag, as `pattern` is (D86).
   Otherwise the import brings all of hail.
2. `NotBOL` says that the text does not start a line, as REG_NOTBOL does. tmux
   goes on with a search inside a line.
3. `MaxSteps` is a limit for an expression with a backward reference, because a
   person can type a slow one. Past the limit the error is `ErrLimit`.

The module has a version below 1, so its functions can still change.
