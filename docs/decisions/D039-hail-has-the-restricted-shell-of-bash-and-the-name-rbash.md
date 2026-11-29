# D39. hail has the restricted shell of bash, and the name rbash

Status: Decided.

The maintainer decided on 2026-11-30 that hail gives the restricted shell
of bash: the option `-r`, `set -r`, and the name `rbash`. hail refused
`-r` before, because a restricted shell without its restrictions is worse
than none. Now that each restriction is in place, the refusal has no
reason. hail follows bash where bash and brush differ (D34).

## The rules

hail follows `shell.c`, `flags.c`, `redir.c` and the builtins of bash.

- `-r` on the command line and the name `rbash` start a restricted shell.
  The restrictions start after the startup files. `set -r` turns them on
  at once, and `set +r` fails while they are on.
- Under the name `rbash`, hail reads the startup files that bash reads
  under the name `bash` (D19).
- A shell that starts restricted takes no function from the environment.
  `shopt restricted_shell` tells whether it started restricted, and
  `shopt` cannot change it.
- The restrictions are those of bash:
  - `cd`, and `pushd` and `popd` when they change the directory, fail.
  - `PATH`, `SHELL`, `ENV`, `BASH_ENV` and `HISTFILE` become readonly.
  - A command whose name holds a `/` does not run.
  - `.` and `source` refuse a file name with a `/`, and `-p`.
  - `history` refuses a file name with a `/`.
  - `hash -p` and an element of `BASH_CMDS` refuse a path with a `/`, and
    a program that a search of `PATH` does not find.
  - The redirections `>`, `>>`, `>|`, `<>`, `&>`, `&>>` and `>&` to a file
    fail, as does any redirection to `/dev/tcp` or `/dev/udp`.
  - `exec` with a command fails.
  - `enable -f` and `enable -d` fail, and `enable` does not turn on a
    builtin that is off.
  - `command -p` fails.
- A subshell stays restricted. A script that runs with no `#!` line runs in
  a new shell without the restrictions, as in bash.
- `$-` holds `r` while the restrictions are on.

## What it is not

A restricted shell is not a sandbox, in bash or in hail. Any program that
it may run, and that can start a shell, gives a way out of the
restrictions. The manual of bash says the same. Use the isolation of the
system, such as a container, to contain a user.
