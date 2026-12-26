# D122. Perl starts programs on Windows through hail

Status: Decided. The maintainer accepted this on 2026-12-27.

go-perl v0.4.0 starts a program with the path and the directory that Perl gives.
On Windows these are paths of the shell (D36), such as `/c/x`, and Windows does
not know them. `Config` has no hook that changes them.

hail installs replacements of `system`, `exec`, `qx`, `open`, `kill` and
`getppid` in `CORE::GLOBAL` before the program runs, on Windows only. A
replacement starts `hail -c` with a script that changes the directory and
executes the program. `python3` starts its programs in the same way, with the
same script. The file system that hail gives go-perl names the volume of
`hail.exe` as its root, so that go-perl finds that file. Perl is in the directory
`/` while a program starts, because the directory must also exist there.

`HostProcess` of go-perl stays off on Windows. go-perl would change the directory
of the process to a path of the shell, and fail. So hail sets `$$` itself.

The limits are in "Python and Perl" of [APPLETS.md](../APPLETS.md). A hook in
go-perl for the command and for the directory removes the need for replacements.
hail holds no copy of go-perl, so that change waits for the project.
