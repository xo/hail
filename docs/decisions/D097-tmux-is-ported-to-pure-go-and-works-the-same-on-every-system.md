# D97. tmux is ported to pure Go and works the same on every system

Status: Decided.

The maintainer asked on 2026-12-26 for a port of tmux to pure Go, with these
requirements:

1. The port uses no cgo and no module that needs it.
2. It supports the tests, the keys and the functions of tmux.
3. It works the same way on Windows, macOS, Linux and the BSDs.
4. It works as a guest of hail, which D106 describes.
5. It can port the later changes of tmux, as other `xo` projects follow their
   upstream. D99, D100 and D101 describe how.
6. It is tested as hail is tested. D104 and D105 describe how.

Some behavior of tmux needs a thing that Windows does not have, such as a
stopped job or a terminal that one process passes to another. `docs/TMUX.md`
lists each difference that is known, and each one that stays gets a decision.
