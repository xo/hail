# D29. A job that another process can signal runs under a keeper

Status: Decided. Amends D6.

W11 proposed on 2026-11-28 that a job of `&` and a coprocess run under a
keeper. A keeper is a copy of hail that `proc` starts through the starter of
W9. It runs no shell code. It holds a real process ID and a process group for
a job that hail runs on a goroutine (D6). The maintainer accepted this on
2026-12-27.

## What a keeper does

- Its process ID is the `$!` and the `$BASHPID` of the job, so another
  process can see the job and send it a signal.
- It sends each signal that it gets to hail, which delivers it to the job.
- With job control, its process group is the group of the job, and each
  program of the job joins that group.
- With `set -m`, a pipeline or a subshell in the foreground also gets a
  keeper, which leads its group and holds the terminal.

## Why

D6 runs a subshell and a job on a goroutine, with a process ID that hail
makes (W9). No other process can see or signal such an ID. A goroutine
cannot join a process group either. An interactive shell usually leads its
session, so its own group is orphaned, and the kernel drops SIGTSTP for an
orphaned group. Without a keeper, Ctrl-Z did nothing to a pipeline in the
foreground.

## The cost

A keeper starts in about 1.5 ms. A keeper of a Go build uses about 6 threads
and 14 MB of memory, and a keeper of a TinyGo build about 2 MB. At most 64
keepers run at once. Past that limit, a job keeps a process ID that hail
makes. A process substitution, a subshell and a stage of a pipeline keep
such IDs, as in W9.
