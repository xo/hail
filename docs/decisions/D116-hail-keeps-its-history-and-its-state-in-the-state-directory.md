# D116. hail keeps its history and its state in the state directory

Status: Decided.

On 2026-12-27 the maintainer decided that hail keeps what it writes from one run to
the next where usql keeps it, and not in the home directory. The directory is
`hail` in the state directory of the user:

| System | Directory |
| --- | --- |
| Linux and the other Unix systems | `$XDG_STATE_HOME/hail`, which is `~/.local/state/hail` when `XDG_STATE_HOME` is not set |
| macOS | `~/Library/Application Support/hail` |
| Windows | `%LOCALAPPDATA%\hail` |

`XDG_STATE_HOME` works on every system, as in usql. hail ignores a relative path in
it. hail makes the directory with the mode 0700 before it writes a file.

- The history is in the file `history`. It is the value of `HISTFILE` in a shell
  that starts without one. `history.file` of `config.yaml` and `HISTFILE` name
  another file, as before.
- The data file of the builtin `z` is `z`. `_Z_DATA` names another file, as in z.sh.

Under any name but `bash`, `sh` and `rbash`, hail does not read or write
`~/.bash_history`. Under those three names, the history stays in
`~/.bash_history`, as in bash. `z` has the same file under every name.

hail does not read an old `~/.bash_history` or `~/.z` for the new files. A user who
wants to keep them copies them, or names them in `history.file` and `_Z_DATA`.

An applet that follows another program keeps the files of that program, such as
`~/.config/procps/toprc` of `top`.
