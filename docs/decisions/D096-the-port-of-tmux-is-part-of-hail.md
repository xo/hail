# D96. The port of tmux is part of hail

Status: Decided. Supersedes D94. Amends D105, D106, D109 and D113.

The maintainer decided on 2026-12-26 that hail holds the port of tmux, and that
the repository `xo/tmux` ends. The port needed less code of its own than
expected, and a change of the port and of hail is now one commit.

## The rules

- `tmux` is a guest (D52). The client is a copy of hail with the name `tmux`. It
  starts the server, which is one more copy of hail in a session of its own, and
  the server goes on when the shell ends.
- The port is the package `guests/tmux`, and its parts are under
  `guests/tmux/internal`. It has no module of its own.
- The guest is in every build with Go for a system. A build by TinyGo and the
  browser build list the name, and the name fails there (D76, D111).
- A program `tmux` on `PATH` wins over the guest, as for each applet (D76).
- On Windows, the guest gives `SHELL` the path of hail when `SHELL` holds no path
  of Windows. So a new pane opens hail, and hail runs the shell commands of tmux.
  On the other systems, the shell of the user opens, as in tmux.
- `cmd/tmux` is the standalone binary (D95).
- The dependencies of hail hold for the port. The rule of D109 to keep to those
  of tmux still says what the port itself may add.

## The exception for processes and files

The maintainer accepted on 2026-12-26 that `guests/tmux` does not follow these
rules of AGENTS.md:

- Rule 14: the port starts its server and the programs in its panes with the
  package `os`, and not through `proc`. A pane needs a session, a
  pseudo-terminal and a process group of its own.
- Rule 12: the port opens files with the package `os`. The paths belong to the
  server, which is not the shell.
- Rule 4: the server changes its umask for the moment in which it makes its
  socket.

The exception holds because the copy of hail that runs the guest holds only the
guest. No other package gets it.

## The history

The seven commits of `xo/tmux` are in the history of hail, with the date of their
author. Their decisions D3 to D21 are D97 to D115 here, and their items W1 to W15
are W269 to W283. D1 and D2 were the same in both. The repository `xo/tmux` stays
and gets no change, because commits of hail before this one need its tag v0.1.0.

## The tests

The tests of the port run with those of hail. The workflow `tmux.yml` runs the 416
scripts of tmux against hail under the name `tmux` (D104), and the race detector.
It starts only when code that can change their result changes.

## The license

The translation of tmux keeps the ISC license of tmux (D107). Each package that
holds a translation has it in a file `LICENSE`, and a release takes these files
(W267).
