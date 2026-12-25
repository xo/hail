# D110. Windows runs shell commands with sh and opens PowerShell

Status: Decided.

The maintainer decided both parts on 2026-12-26.

## A shell command

`run-shell`, `if-shell`, `#()` and a pane with a command run `sh -c` on Unix.
On Windows, hail runs them when tmux is a guest of hail. In tmux on its own,
the first `sh` on `PATH` runs them. When there is none, tmux prints an error
that says so. It never gives such a command to PowerShell or `cmd.exe`,
because they read it in another way.

## The shell of a new pane

`default-shell` on Windows starts as the first of these that exists:

1. the program that `SHELL` names, when it is a path of Windows and is not tmux
   itself,
2. `pwsh`,
3. `powershell`,
4. `cmd.exe`.

C tmux takes `SHELL` first too. When `SHELL` names hail, a pane opens hail. A
search of the code of hail on 2026-12-26 found no place that sets `SHELL` to
hail itself. So hail must do that, or give the value to the entry point (D106).
That is a change in hail.

The maintainer asked what other projects do. Their sources and documents said
this on 2026-12-26:

| Project | The default on Windows |
| --- | --- |
| psmux | `SHELL`, `pwsh`, `powershell`, then `cmd.exe` |
| VS Code | the first PowerShell that it finds |
| Alacritty | `powershell` |
| Zellij | `SHELL`, `COMSPEC`, then `cmd.exe` |
| WezTerm | `COMSPEC`, then `cmd.exe` |
| Neovim | `cmd.exe` |
