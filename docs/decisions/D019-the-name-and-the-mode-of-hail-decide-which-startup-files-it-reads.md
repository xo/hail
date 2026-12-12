# D19. The name and the mode of hail decide which startup files it reads

Status: Decided. Supersedes D3, D10, D13 and D18. Amended by D59.

This decision holds in one place the rules of D3, D10, D13 and D18, which the
maintainer decided on 2026-11-28. It changes none of them. Read this one, and
read the four only for their history.

## The rules

The name that hail is started under, and whether it is interactive, decide
what it reads at start-up:

| Name | Interactive | Reads |
| --- | --- | --- |
| Any name but `bash` and `sh` | Yes | `config.yaml`, unless `--norc` is given |
| Any name but `bash` and `sh` | No | No file. `BASH_ENV` works as in bash |
| `bash` | Either | The startup files of bash, by the rules of bash |
| `sh` | Either | The startup files that bash reads under the name `sh`, in POSIX mode |

Under any name but `bash` and `sh`, hail never reads `~/.bashrc`,
`~/.bash_profile`, `~/.bash_login`, `~/.profile` or `~/.bash_logout`.

Under the name `bash`, hail reads `/etc/profile`, then the first of
`~/.bash_profile`, `~/.bash_login` and `~/.profile` for a login shell, and
`~/.bashrc` for an interactive shell that is not a login shell. `--norc` and
`--noprofile` work as they do in bash.

Under the name `sh`, hail turns on POSIX mode. As a login shell it reads
`/etc/profile` and `~/.profile`. As an interactive shell it reads the file
that `$ENV` names.

Under the names `bash` and `sh`, hail does not read `config.yaml`.

## What the maintainer added on 2026-11-30

Under the names `bash` and `sh`, a login shell runs `~/.bash_logout` as it
ends, as bash does under both names. bash runs the file in `bash_logout` of
`builtins/exit.def`, and hail follows it:

- `exit`, `logout` and the end of the input at a prompt run the file.
- The file runs once, before the trap `EXIT`.
- A subshell runs no file, and neither does a script that reaches its end.
- `--noprofile` does not stop the file.
- The shell ends with the status from before the file, unless the file runs
  `exit`.

bash also runs the file when `TMOUT` ends an interactive shell. hail has no
`TMOUT` yet.

On the same day, the maintainer added the name `rbash` (D39). Under it, hail
reads what it reads under the name `bash`, and starts restricted.

## config.yaml

The directory comes from `os.UserConfigDir`, as in usql. On Linux and the
other Unix systems that is `$XDG_CONFIG_HOME/hail`, which is `~/.config/hail`
when `XDG_CONFIG_HOME` is not set. On macOS it is `~/Library/Application
Support/hail`, and on Windows it is `%AppData%\hail`.

The file holds settings and not code. A function goes in a bash script that
the file names, and hail sources that script.

A script never reads `config.yaml`, so a script behaves the same on every
machine. A script that starts with a `#!` line for bash runs under hail as it
does under bash.

## Where the rules came from

- D3 set `config.yaml` in place of a bashrc.
- D10 limited `config.yaml` to an interactive shell. DeepSeek and Astra
  proposed it.
- D13 added the name `bash`. Gemini proposed it.
- D18 added the name `sh`.
