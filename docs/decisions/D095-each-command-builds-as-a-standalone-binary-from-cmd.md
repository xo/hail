# D95. Each command builds as a standalone binary from cmd

Status: Decided. Amends D50. Amends D52. Amends D54.

The maintainer decided on 2026-12-26 that the standalone binaries of the applets
move from `applets/cmd/<name>` to `cmd/<name>`, and that the guests `python3`,
`python`, `perl` and `tmux` get one too. W268 holds the work.

## The rules

- `cmd/<name>/main.go` is the standalone binary of an applet or a guest, such as
  `github.com/xo/hail/cmd/date` and `github.com/xo/hail/cmd/perl`.
- `internal/cmd/appletgen` writes each file, as D54 says. The file of a guest has
  the build lines of the guest, so TinyGo and the browser build do not hold it.
- A standalone guest holds no hail. A guest that needs hail takes it from
  `Invocation.Hail`, and works without it as far as it can.
- `applets/cmd` is gone, and no file stays there for the old path.

## Why

A user of hail sees no difference between an applet and a guest, because both are
commands. One folder at the root gives each command a short path, which is the
usual place in a Go module.
