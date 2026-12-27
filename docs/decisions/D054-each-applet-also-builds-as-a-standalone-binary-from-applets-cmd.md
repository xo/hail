# D54. Each applet also builds as a standalone binary from applets/cmd

Status: Decided. Amended by D95 for the folder and for the guests.

The maintainer asked on 2026-12-06 that each applet has its own equivalent
of `main.go`, which builds a standalone binary, at the path
`applets/cmd/<name>`. This decision holds the rules for those binaries.
The maintainer accepted it on 2026-12-27.

## The rules

- Each `applets/cmd/<name>/main.go` is a few lines. It calls one shared
  entry point of the package `applet`, such as `applet.Main(cp.Command)`.
  The same function runs an applet when another program runs a link to
  hail, before the start-up of the shell (D48). So a standalone binary and
  a link to hail give the same answers.
- `internal/cmd/appletgen` writes these files from the manifest of D50. No
  one writes them by hand, and a test fails when a file differs from what
  the generator writes.
- There is one directory for each name, not for each family:
  `applets/cmd/ls`, `applets/cmd/dir` and `applets/cmd/vdir` each call the
  family `ls` under their own name. Only an applet of tier 1, 2, 3 or
  Wrapper whose milestone finished has a directory.
- `[` cannot be a directory of a Go import path. The binary `test` answers
  as `[` when its `argv[0]` is `[`, and a link named `[` to it gives that
  command. GNU builds two binaries for the same reason.
- The entry point stays in the package `applet`. `cmd` joins `all` and
  `internal` as the folders under `applets/` that are not applets (D50).
  A test or a generator that takes each folder under `applets/` as an
  applet skips those three, and no applet is named `cmd`, `all` or
  `internal`.
- A standalone binary imports its applet package directly, and needs no
  build tag. The tags of D50 stay for the binary of hail.
- A standalone binary is part of hail. Rules 1, 2, 4, 12 and 14 of
  AGENTS.md apply to it. It builds and is tested with Go and with TinyGo,
  and every run of it in a test goes through `contrib/contain.sh` (rule
  15).
- It holds no shell and no starter. It reads no option of hail, such as
  `--hail-starter` (D48). A wrapper in it sets the attribute on its own
  process and then executes its program (D57).
- It does not change D48. A standalone `cp` on `PATH` is not hail, so hail
  starts it as an external program.

## Why

A standalone binary lets an image hold only the commands that it needs,
and gives the size of each applet alone for W88. One entry point for the
binary and for a link keeps a single path from `argv` to the applet, so the
two cannot drift. A generated `main.go` keeps the list of binaries the same
as the manifest.
