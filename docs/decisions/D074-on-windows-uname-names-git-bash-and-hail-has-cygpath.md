# D74. On Windows, uname names Git Bash, and hail has cygpath

Status: Decided.

The maintainer decided on 2026-12-25 what the applet `uname` prints on
Windows, and that hail has a small applet `cygpath` there. Both follow the
bash of Git for Windows, as D36 does for the form of a path.

## The rules

- `uname -s` prints `MINGW64_NT-10.0-` and the number of the build of
  Windows, as in `MINGW64_NT-10.0-22631`.
- `uname -o` prints `Msys`.
- `uname -r` prints the real version of Windows, as in `10.0.22631`. The
  `uname` of Git Bash prints the version of MSYS2 there.
- `cygpath` converts a path with the rules of D36. It has three flags. `-u`
  writes the form of the shell, `-w` the form of Windows, and `-m` the form
  of Windows with slashes.
- A build with every applet has `cygpath` only on Windows.

## Why

Scripts for Git Bash test the name of the kernel, as in `MINGW*`, to find
out that they run on Windows. They call `cygpath` to give a path to a
program of Windows. With both, such a script works in hail. A script also
tests for Git Bash with `command -v cygpath`, so the applet must not exist on
another system.

`$OSTYPE` is `msys` and `$MACHTYPE` ends with `-pc-msys` on Windows, which
hail had before this decision.

`windowsUname` in `applet/uname_text.go` holds the choice for `uname`, and
`applets/cygpath` holds the applet (W211).
