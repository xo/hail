# D43. bash on Linux amd64 is the reference on every Unix system

Status: Decided. Amends D34.

The maintainer decided on 2026-11-30 that bash 5.3 on Linux on amd64 is
the one reference for hail. On macOS, FreeBSD, NetBSD, OpenBSD and the
other Unix systems, hail gives what bash gives on Linux. hail does not copy
the differences that bash shows on those systems because it uses another C
library. Go is the same on every system, and so is hail.

## The rules

- Where bash takes a text or a value from the C library, hail gives the one
  of glibc on every Unix system:
  - The text of a signal, as strsignal gives it, such as "Aborted" and
    "Stopped (signal)". macOS no longer adds the number of the signal.
  - The text of an error number, as strerror gives it, such as "Invalid
    cross-device link".
  - The PATH of `command -p`, which bash takes from confstr(_CS_PATH):
    `/bin:/usr/bin`.
- What the kernel gives stays as the kernel gives it, because hail cannot
  give a thing that the system lacks: the numbers of the signals and the
  list of `kill -l`, the resources of `ulimit`, the calls of the terminal,
  and the names that a file system takes.
- `$OSTYPE`, `$MACHTYPE` and `$HOSTTYPE` still name the system, because a
  script reads them to know where it runs.
- Windows keeps its own rules (D12, D36).

This reverses W34, which gave the texts of the C library of macOS, FreeBSD
and NetBSD.
