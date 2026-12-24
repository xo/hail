# D73. dmesg on FreeBSD and DragonFly BSD hides the messages of programs

Status: Decided. Amends D51 for dmesg on these two systems only.

The maintainer decided on 2026-12-25 that the applet `dmesg` on FreeBSD and
DragonFly BSD shows only the messages of the kernel, and that `-a` shows the
rest too.

## The rules

- On FreeBSD and DragonFly BSD, `dmesg` leaves out each line that a program
  wrote to the console or to syslog. The flag `-a`, or `--all`, shows them.
- On every other system, `dmesg` shows the whole buffer, and refuses `-a`.
  Linux follows util-linux (D51). NetBSD has the same behavior.
- The other flags and the form of the output stay those of util-linux on
  every system.

## Why

The buffer of these two systems holds what the kernel writes, and also what
programs write to the console and to syslog. The `dmesg` of FreeBSD hides
those lines unless `-a` is given, so a user of FreeBSD does not expect them.

`hidesPrograms` in `applets/dmesg/dmesg.go` holds the choice (W211).
