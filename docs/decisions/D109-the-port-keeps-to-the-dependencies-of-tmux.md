# D109. The port keeps to the dependencies of tmux

Status: Decided. Amended by D96.

The maintainer decided on 2026-12-26:

1. A module of `golang.org/x` is always allowed.
2. Any other module needs the approval of a maintainer first, and it must be
   necessary. This holds for a module of `xo` too.
   `github.com/xo/terminfo`, `github.com/xo/ox` (D114) and
   `github.com/xo/hail/regex` (D113) are approved.
3. The port tries to keep to the same set of dependencies that tmux has.

These are the libraries that `configure.ac` of tmux names at the base:

| Library | What tmux does with it | In the port |
| --- | --- | --- |
| libevent | the event loop | Go itself (D102) |
| getopt of the C library | the flags of the program | `github.com/xo/ox` (D114) |
| ncurses or tinfo | the database of terminals | `github.com/xo/terminfo` |
| utf8proc, optional | the width of characters | tables in the port (D108) |
| zlib and libpng, optional | images | `compress/zlib` and `image/png` of Go |
| systemd, optional | socket activation and a scope for each pane | code of our own (D112) |
| utempter, optional | the records of who is logged in | code of our own (D112) |
| jemalloc, optional | memory | nothing. Go has its own |

A module that only a test uses follows the same rules.
