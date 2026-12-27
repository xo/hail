# D47. The applets of hail are the simple commands whose answers can match GNU

Status: Decided. Amended by D84 for the scope of patch and by D90 for the systems other than Linux.

The maintainer asked on 2026-12-06 for a build of hail for small images of
embedded Linux, in which one binary runs the standard commands in its own
process. An applet is such a command. [APPLETS.md](../APPLETS.md) holds the
plan. This decision holds the rules that choose the applets. The maintainer
accepted it on 2026-12-27.

## The rules

- Every command of GNU coreutils and every applet of BusyBox is a
  candidate. Other common commands, such as `ip`, are candidates too.
- A command becomes an applet when its output, its status and its side
  effects can be the same as the GNU command for the uses that scripts make
  of it, with the same flags.
- A command that interprets a language stays out: awk, sed, ed, vi, dc,
  perl, python and the like. Its real binary goes into the image. `find`,
  `test` and `expr` read small, fixed expressions, and are candidates.
- The pagers `more` and `less` stay out. The maintainer decided this on
  2026-12-06.
- `patch` is an applet with the scope of the `patch` of toybox and of
  BusyBox: unified diffs only, and the flags of those two. Inside that
  scope it gives what GNU patch gives. The maintainer decided this on
  2026-12-06, and APPLETS.md lists what is in and what is out.
- A command that needs cgo, a plugin of the C library such as NSS, or a
  preload library such as `libstdbuf.so` stays out (rule 2 of AGENTS.md).
- `sudo`, `doas`, `su` and every other program that changes the user stay
  out. hail is never installed setuid or setgid (D48).
- Daemons, login programs, supervisors of services and tools that write
  disks stay out. They run once and for long, so the shell saves nothing,
  and a fault in them costs much.
- A builtin of bash with the name of a command stays the builtin in the
  shell. Its applet follows GNU, and runs for a link that another program
  runs.
- The row of each applet in the manifest of D50 lists the flags of its
  reference that it does not take, so that each applet has a written
  profile of what it covers. The review of 2026-12-06 asked for it, for
  `patch` and for the applets that ox parses.
- Each candidate has a tier: Builtin, 1, 2, 3, Wrapper, Later or Out.
  APPLETS.md gives the tier and the reason of each command. W80 keeps the
  list complete for the pinned releases of coreutils and BusyBox.

## Why

GNU commands carry a long tail of behavior: locales, races in the file
system, metadata, signals and messages. A command that differs in a rare
case breaks a script on the image and not on the host, which is worse than a
real binary in the image. GPT-6 Astra and Gemini 3.1 Pro both said on
2026-12-06 that the hard part of a command is rarely its main algorithm.
