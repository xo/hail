# D112. The first server supports systemd and utempter

Status: Decided.

C tmux can be built with systemd and with utempter. The maintainer decided on
2026-12-26 that the port has both from its first server, which is phase 2 of
`docs/TMUX-PLAN.md`.

- With systemd, the server takes a socket that systemd opened, and each pane
  gets a scope of its own.
- With utempter, each pane is in the list of the users who are logged in.

C tmux chooses both when it is built. The port is one program for every
system, so it chooses when it runs. A system without them works as a C tmux
that was built without them.

The port uses no C library for this (D97). How it does so is not designed yet.
A module for D-Bus needs the approval of a maintainer (D109).
