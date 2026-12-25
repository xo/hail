# D82. A name of a file sends no control character to a terminal

Status: Decided. Amends D51 for the applets ar, cpio and more.

A name of a file can hold an escape sequence. When a program writes that name
to a terminal, the terminal obeys the sequence. It can then hide text, change
the title of the window or put text on the clipboard. The name often comes
from an archive that another person made. CVE-2026-66486 describes this fault
for GNU cpio.

GNU coreutils 9.13 quotes such a name on a terminal, and the applets follow
it. GNU ar, GNU cpio and `more` of util-linux write the name as it is. The
maintainer decided on 2026-12-25 that hail closes this hole in these three
applets too, although their references do not.

## The rules

- When the output is a terminal and a name holds a control character, the
  applet writes that character as an escape, such as `\033` or `\n`.
- The rule holds for lists, for the lines of `-v` and for messages.
- A pipe and a file get each name as it is, so a script reads what the
  reference writes. `cpio -t0` also keeps the names, on a terminal too.
- `more` does not change the text of a file. It changes only the name.
- A golden case that shows the difference stays in the file of its applet,
  with a `skip` that names this decision. A test of the applet checks the
  output of hail.
