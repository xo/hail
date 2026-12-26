# D90. An applet runs on every system where the work is straightforward

Status: Decided. Amends D47 for the systems other than Linux.

The maintainer decided on 2026-12-26 how far the work for an applet goes on
macOS, Windows, FreeBSD, NetBSD and OpenBSD.

## The rules

- Most applets work on every system that hail supports. The work on an applet
  includes a real attempt at each of these systems.
- If an applet is not simple, and a system needs work that is not
  straightforward, hail leaves the applet out on that system. It can also
  leave out only the part that needs the work, such as one flag.
- An applet or a part that is left out fails with a message that says so. It
  never prints an empty or a wrong answer.
- [APPLETS.md](../APPLETS.md) says what each system lacks, and why.
- An applet counts as working on a system when a test ran there. A build for
  the system is not enough.

## Why

A script that a person writes on one system is more useful when it runs on the
others. But some commands read what only one kernel gives, such as the files of
`/sys`. A port of such a command to another system can cost more than the
command itself, and few people use the result.
