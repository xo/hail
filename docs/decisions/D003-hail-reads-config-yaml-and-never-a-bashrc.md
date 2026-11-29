# D3. hail reads config.yaml and never a bashrc

Status: Decided. Amended by D10, D13 and D18. Superseded by D19.

The maintainer decided on 2026-11-28 that hail does not read `~/.bashrc`,
`~/.bash_profile`, `~/.bash_login` or `~/.profile`. It reads `config.yaml` in
its configuration directory, as usql does.

The directory comes from `os.UserConfigDir`. On Linux and the other Unix
systems that is `$XDG_CONFIG_HOME/hail`, which is `~/.config/hail` when
`XDG_CONFIG_HOME` is not set. On macOS it is `~/Library/Application
Support/hail`, and on Windows it is `%AppData%\hail`. usql uses the same rule,
in its package `env`.

The file holds settings and not code. A function goes in a bash script that
the file names, and hail sources that script.

A script that starts with a `#!` line for bash runs under hail as it does
under bash. D10 limits the file to an interactive shell. D13 and D18 make two
exceptions: started under the name `bash` or `sh`, hail reads the startup
files that bash reads under that name, and not this file.
