# D36. On Windows, the shell shows a path as Git Bash does, as in /c/Users

Status: Decided. Amends D12.

The maintainer decided on 2026-11-29 that, on Windows, hail shows a path in
the form that Git Bash uses, as in `/c/Users/me`, and not in the form of
Windows, as in `C:\Users\me`. This answers W46.

Before this decision, `$PWD`, `pwd` and the file of a process substitution
held the form of Windows. `eval`, and `read` without `-r`, remove the
backslashes of that form, so a script that ran in Git Bash broke in hail.
D34 says that hail follows GNU bash, and on Windows that is the bash of Git
for Windows, which runs on MSYS2.

- `$PWD`, `pwd`, `dirs`, `\w` and `\W` of a prompt, and the file of a
  process substitution show the form `/c/...`. `pwd -W` shows the form
  `C:/...`, as Git Bash does.
- hail reads all three forms where it takes a path: `/c/x`, `C:/x` and
  `C:\x`.
- The variables of the environment that Git Bash converts as it starts, such
  as `PATH` and `HOME`, are converted the same way. They are converted back
  for a program of Windows, as Git Bash does.
- The arguments of a program of Windows are converted as the runtime of
  MSYS2 converts them in Git Bash. So `<(cmd)` gives that program the path
  of the file in the form `C:/...`, which most programs can open.
- A path with no drive, such as `/tmp/x`, names a path under the install
  root of hail, as Git Bash maps such a path under the folder of its own
  install. `/` is that root. Where the root is will be decided later. It is
  an open question in [PLAN.md](../PLAN.md).

The work that builds this measures each rule against Git Bash in
`hail-win11` before it copies the rule.

## What the maintainer added on 2026-11-29

The work of chain step 2c found four places where Git Bash depends on its
own install. The maintainer decided these on the same day:

- `/tmp` names the temporary folder of the user, as in Git Bash. A
  variable such as `TMP` that names that folder shows as `/tmp`. hail
  mounts nothing else, because it installs no programs under `/usr/bin` or
  `/bin`.
- A path under the install root keeps its drive, as in `/c/...`, and does
  not show under `/`. This waits for the answer to question 4 of PLAN.md.
- `type -P`, `command -v` and `hash` show the path of a program without
  `.exe`, as Git Bash does.
- A program of Windows gets the file of a process substitution in the form
  `C:/...`, as Git Bash would convert it. `type` of `cmd.exe`, `find`,
  `findstr` and `more` read the `/` as an option and cannot open it. They
  cannot open the file in Git Bash either.

## What the maintainer added on 2026-12-06

The maintainer decided that the install root is `C:\hail`, wherever the
executable of hail is. So `/` is `C:\hail`, and `/x/y` is `C:\hail\x\y`.
This answers question 4 of PLAN.md. A path under that folder still shows
with its drive, as in `/c/hail/x`. `vfs.InstallRoot` gives the root (W118).
