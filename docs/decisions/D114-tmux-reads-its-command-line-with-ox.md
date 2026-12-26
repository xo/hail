# D114. tmux reads its command line with ox

Status: Decided.

The maintainer decided on 2026-12-26 that tmux uses `github.com/xo/ox` to read
its command line, as hail and other projects of `xo` do.

This holds for the flags of the program, such as `-L` and `-f`. `program.go`
defines them. The flags must act as in C tmux, so ox reads them with the rules
of getopt and stops at the first argument. The errors and the usage keep the
text of tmux.

The commands of tmux, such as `split-window -h`, are not a command line of the
program. They are a language with quotes, blocks, conditions and formats, and
they also come from a file or a key. `guests/tmux/internal/cmdlang` reads them.

On 2026-12-26, 40 command lines gave the same output and exit status as C tmux
on Linux, but for one: after a flag with a letter that is not ASCII, C tmux
prints the first byte of the letter, and the port prints the letter.
