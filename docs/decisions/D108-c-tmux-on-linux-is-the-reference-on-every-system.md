# D108. C tmux on Linux is the reference on every system

Status: Decided.

The maintainer accepted this on 2026-12-26.

D43 makes one program on one system the reference, and this decision does
the same. The reference is C tmux at the commit that the port follows, built
by `guests/tmux/test/oracle/build.sh` on Linux on amd64.

C tmux takes some answers from the C library: regular expressions, the match
of a file name pattern, the text of a date and the width of a character. These
differ between systems. The port has one implementation of each, in Go, with
the answers of the reference. So a configuration gives the same result on
every system.

What a kernel gives stays as the kernel gives it, such as the name of a
terminal.

The package `regexp` of Go is not enough for this, so tmux uses the package
`regex` of hail (D113).
