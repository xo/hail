# D133. A signal removes the files that an applet did not finish

Status: Decided.

W318 asked for this on 2026-12-27, and the maintainer decided on points 3 and 4 on 2026-12-29. An
applet that is a process of its own opens its unfinished files with `Invocation.OpenUnfinished`. [APPLETS.md](../APPLETS.md) has the rules for the writer
of an applet, under "Files that a signal removes". This file holds the choices.

## The choices

1. The package `applet` catches the signals, and not the applet. D49 forbids `signal.Notify` in
   an applet, and `appletvet` has an exception for the one file `applet/unfinished.go`. The
   process of the shell never uses it.
2. hail catches the signals when the applet opens the first such file, and not before. An applet
   without one keeps the default action of each signal and starts no goroutine.
3. The process ends by the signal that it got, as GNU `sort`, `gzip` and `xz` do. `bzip2`,
   `lzip`, `compress`, `zip`, `7z`, `rar` and `zstd` exit with a status of their own in the
   reference. A shell that runs a script stops at Ctrl-C only when it sees that the program
   died of SIGINT, so one rule for all applets is the better one.
4. SIGHUP, SIGINT and SIGTERM all remove the files. `zip`, `7z` and `rar` leave them after SIGHUP
   in the reference. GNU `sed` 4.10 and GNU `ar` leave them after each signal. A part of a file
   has no use there.
5. An applet leaves its output where the reference leaves it on purpose or by its design: `zstd`
   after SIGTERM and SIGHUP, and `lz4`, `brotli`, `lzop`, `tar`, `cp`, `curl` and others after
   each signal. A partial output of these can be useful, as `curl -C -` shows.
6. A file that can be the only whole copy of the data is not on the list. So `ar` takes its
   temporary file off the list before it writes over the old archive. `vipe` and `vidir` do so
   before the editor starts, because the file can then hold what the user wrote.
