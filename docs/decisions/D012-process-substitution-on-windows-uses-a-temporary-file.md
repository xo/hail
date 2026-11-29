# D12. Process substitution on Windows uses a temporary file

Status: Decided. Amended by D36.

The maintainer decided on 2026-11-28 that, on Windows, `<(cmd)` runs `cmd` to
its end into a temporary file and passes the Windows path of the file.
`>(cmd)` gives the writer a temporary file, and runs `cmd` on it after the
writer ends. hail removes the file when the command that uses it ends.

Every Windows program can open a temporary file. The result does not stream,
and a command that never ends never gives its file.

No bash on Windows gives a native program a path that it can open, as found on
2026-11-28:

- Cygwin and MSYS2, which Git for Windows uses, pass a path such as
  `/proc/<pid>/fd/63`. A Win32 program, such as `git.exe`, cannot open it.
- WSL passes a `\\wsl$` path to a Linux pipe, which a Windows program cannot
  read.
- busybox-w32 has process substitution. How it works on Windows was not
  found.
- mvdan/sh, a shell in Go, discussed a named pipe and preferred a temporary
  file, because most programs cannot open a `\\.\pipe` path.

On Unix, hail uses a pipe and `/dev/fd/N`, as bash does.
