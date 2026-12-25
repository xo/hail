# D113. tmux imports the regular expressions of hail

Status: Decided. Amends D106.

The maintainer decided on 2026-12-26 that tmux uses the package
`github.com/xo/hail/regex`. It is the one part of hail that tmux imports. D106
still holds for everything else.

C tmux takes regular expressions from the C library. The package `regexp` of Go
reads another language, and `regex` follows glibc. `docs/TMUX-PLAN.md` has the
comparison.

hail must do three things first. Until then, no code here imports it, and
nobody copies it:

1. Make `regex` a module of its own with a tag, as `pattern` is (D40).
   Otherwise the import brings all of hail.
2. Add a way to say that the text does not start a line, as REG_NOTBOL does.
   tmux goes on with a search inside a line.
3. Add a limit for an expression with a backward reference, because a person
   can type a slow one. `(x+x+)+\1y` on 40 letters did not end in 5 seconds.

tmux needs the package in phase 4. The hail session has this list since
2026-12-26.
