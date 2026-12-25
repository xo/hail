# D107. The port keeps the notices of tmux

Status: Decided.

The maintainer accepted this on 2026-12-26.

tmux is under the ISC license, and most of its files name the holder of the
copyright. A translation keeps the license of its source, as magic D29 says.

1. `LICENSE` holds the MIT license, for the code that is not a translation.
2. `LICENSE.tmux` holds `COPYING` of tmux.
3. The port has a structure of its own (D100). A Go file that still translates
   code of a C file, or takes a table from it, opens with the notice of that
   file, and then names the file. When it is not clear whether a file
   translates C code, it keeps the notice.
4. A package that holds a translation has a copy of `LICENSE.tmux` as its
   `LICENSE`.

The names in these notices stay, because the license asks for them.
