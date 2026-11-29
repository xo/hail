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
  MSYS2 converts them in Git Bash. So `<(cmd)` gives that program a path
  that it can open, which D12 needs.
- A path with no drive, such as `/tmp/x`, names a path under the install
  root of hail, as Git Bash maps such a path under the folder of its own
  install. `/` is that root. Where the root is will be decided later. It is
  an open question in [PLAN.md](../PLAN.md).

The work that builds this measures each rule against Git Bash in
`hail-win11` before it copies the rule.
