# D118. The option hailapplets runs an applet before a program on PATH

Status: Decided. Amends D48 and D76.

A program on `PATH` wins over the applet of its name (D48). On 2026-12-27 the
maintainer asked for an option of `shopt` that turns this around, with a name that
starts with `hail`. It is `hailapplets`, and it is off by default.

## The rules

- With the option on, a command name without a `/` runs the applet of this build, and
  hail does not search `PATH`. A function and a builtin still come first, as in bash.
  `command`, `command -p` and `exec` follow the option too.
- A path, such as `/usr/bin/ls`, runs its file.
- A name without an applet runs the program on `PATH`. So does a name that the build
  lists and cannot run, such as `curl` in a build by TinyGo.
- A wrapper that runs in the process of the shell, such as `env` or `xargs` in a script,
  finds its program in the same way.
- `type` says `ls is an applet of hail`, `type -t` prints `applet`, and `command -v`
  prints the name. `type -P` still names the file on `PATH`, and `type -a` lists both.
- A restricted shell ignores the option, because `PATH` is the list of the programs
  that it can run (D39).
- The option exists where `applet_fallback` exists: in a build that holds an applet.
  `shopt` lists it under the name `hail` only.

## What the option does not reach

A process of its own finds its programs on `PATH`. That is true of a script that
starts with `#!/bin/bash`, of `make`, and of a wrapper that runs as a copy of hail, as
every applet does in an interactive shell with `applet_process` on, and in a shell of
root. An applet that runs as a whole process reads no option of the shell (D56). To give
the applets to those processes too, put a folder of `hail --install-links` first in
`PATH` (D79).
