# D106. tmux gives hail an entry point and does not import hail

Status: Decided. Amended by D96 and D113.

The maintainer accepted this on 2026-12-26.

The maintainer asked on 2026-12-26 that tmux works as a guest of hail. A guest
is a program that hail holds and runs as a copy of itself (D52).

1. The root package `github.com/xo/hail/guests/tmux` exports one entry point, which
   returns the exit status. It takes the arguments, the three standard files,
   the directory, the environment, and the command that starts this program
   again.
2. tmux imports nothing of hail. hail holds a thin adapter.
3. `cmd/tmux` is the program on its own, and calls the same entry point.
4. No package of tmux does work in `init`, because hail runs every `init` at
   each start, even when it runs as `cp`. A variable of a package reads
   neither the environment nor a file.
5. The entry point never calls `os.Exit`.

The hail session confirmed this form on 2026-12-26. It gave
`applets/sshagent` as the example for a server that lives longer than the
shell, and asked for tests of three cases: `exit` of the shell, a closed
terminal, and Ctrl-C and Ctrl-Z in the client just after the start.

To add the guest is a decision of hail, and it needs a maintainer there.
