# D102. One goroutine owns the state of a server

Status: Decided.

The maintainer accepted this on 2026-12-26.

C tmux has one thread and an event loop. The port keeps that order:

1. One goroutine owns the state of the server and runs every change to it. The
   state has no locks.
2. Another goroutine only moves bytes or waits. It reads a terminal, a socket
   or a pipe, or waits for one child, and sends an event to the loop. It
   parses nothing.
3. A write that cannot finish waits in a buffer with a limit, so that a slow
   client does not stop the server.
4. The state is in a struct and not in variables of the package, so that a
   test can run several servers in one process. Only tables that never change
   are variables of the package.
5. The server is a copy of the same program. C tmux makes it with `fork`,
   which Go does not have. The client starts it with the command that its
   caller gave (D106) and a private first argument, and waits until the server
   says that it is ready.

GPT-6 Astra and Gemini 3.1 Pro agreed with all five. Astra added the limit of
the buffers, and warned that a program that waits for every child takes the
children of the package `os/exec`.
