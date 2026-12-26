# D94. tmux is a guest on the port in pure Go

Status: Decided. Superseded by D96.

The maintainer decided on 2026-12-26 that hail has `tmux`, from
`github.com/xo/tmux`. That module is a port of tmux to pure Go. W266 holds the
work.

## The rules

- `tmux` is a guest (D52). The client is a copy of hail with the name `tmux`. It
  starts the server, which is one more copy of hail in a session of its own, and
  the server goes on when the shell ends.
- hail holds a thin adapter in `guests/tmux`. It fills a `tmux.Program` and calls
  `Run`. The module imports nothing of hail but the module `regex` (D86).
- The guest is in every build with Go for a system. A build by TinyGo and the
  browser build list the name, and the name fails there (D76).
- A program `tmux` on `PATH` wins over the guest, as for each applet (D76).
- On Windows, the guest gives `SHELL` the path of hail when `SHELL` holds no path
  of Windows. So a new pane opens hail, and hail runs the shell commands of tmux.
  On the other systems, the shell of the user opens, as in tmux.
- A fault in tmux itself goes to the repository `xo/tmux` (rule 7 of AGENTS.md).

## The license

The code of `xo/tmux` is under the MIT license. The part that is a translation of
tmux keeps the ISC license of tmux, in the file `LICENSE.tmux` of the module.

## The audit of init

The module does no work in `init`, and no variable of a package reads the
environment or a file. A test on 2026-12-26 found no change in the time that hail
needs to run an applet: a median of 7 ms with and without the guest. The binary
grew by 4.9 MB.

The module starts its server and the programs in its panes with the package `os`,
and not through `proc` (rule 14 of AGENTS.md). This is the case of `kubectl` in
D52, because the copy of hail holds only the guest.

## Why

tmux keeps a session on a remote host when the connection ends. A host with only
hail has none, and Windows has no tmux at all.
