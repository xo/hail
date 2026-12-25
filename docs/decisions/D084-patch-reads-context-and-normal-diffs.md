# D84. patch reads context and normal diffs

Status: Decided. Amends D47 for the scope of patch.

D47 gave `patch` the scope of toybox and BusyBox: unified diffs only, and the
flags of those two. The tests of turtle then showed 18 cases that GNU patch
runs and hail refused. The maintainer decided on 2026-12-25 to extend it.

## The rules

- `patch` reads unified, context and normal diffs, and gives what GNU patch
  2.8.1 gives for them.
- It has the flags of GNU patch for the format of the diff, for backups, for
  the output and for the rejects.
- It never runs an ed script. GNU patch starts the program `ed` for one, and
  the script comes from the diff, which another person can have written.
- A name in a diff never leads out of the working directory, and neither does
  a link in the place of a directory. Backups and rejects follow the same rule.

"patch" in [APPLETS.md](../APPLETS.md) lists each flag and each limit, and W244
in [BACKLOG.md](../BACKLOG.md) holds what `patch` still does not read.
