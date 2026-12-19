# D63. A compression applet matches the interface and the round trip, not the bytes

Status: Decided. Amends rule 1 of D47 for the applets that compress.

The maintainer decided on 2026-12-19 that an applet that compresses or
archives, such as `gzip`, `bzip2`, `xz`, `lzma` or `zip`, need not write
the same bytes as its reference program. It must give the same command
line interface, and the round trip must work in both directions.

## The rules

- The flags, the names of the files that the applet writes, the messages
  and the exit statuses follow the reference program, as for any applet.
- The bytes that the applet writes can differ from the bytes of the
  reference. The golden answers of a case do not compare those bytes.
- The reference must read what the applet writes, and give back the
  original data. The applet must read what the reference writes, and give
  back the original data. The tests check both directions.
- The output of decompression is the original data, so it is the same as
  the output of the reference.

## Why

Go and its pure Go modules compress with other choices than the C programs,
so the bytes differ for the same level. A script that needs a compressed
file needs a file that every tool can read, and it seldom compares the
bytes. This rule lets `gzip` leave tier 3, and lets `bzip2`, `xz`, `lzma`
and `zip` compress.
