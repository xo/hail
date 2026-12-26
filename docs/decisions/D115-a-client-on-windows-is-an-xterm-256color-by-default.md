# D115. A client on Windows is an xterm-256color by default

Status: Decided.

The maintainer decided this on 2026-12-26.

Windows does not set `TERM`. When the variable is not set or is empty, a client
on Windows acts as if it were `xterm-256color`. Windows Terminal and the console
of Windows 11 read the sequences of that terminal. Without a default, a person
had to set `TERM` before the first start.

A value of `TERM` always wins. On every other system a client without `TERM`
fails, as in C tmux. The capabilities come from the program, because Windows has
no database of terminals.
