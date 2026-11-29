# D18. Started as sh, hail acts as bash does under that name

Status: Decided. Amends D3. Superseded by D19.

The maintainer decided on 2026-11-28 that when hail is started under the name
`sh`, such as through a link named `sh`, it acts as bash does under that name.
It turns on POSIX mode. As a login shell, it reads `/etc/profile` and
`~/.profile`. As an interactive shell, it reads the file that `$ENV` names. It
does not read `config.yaml`.

This is the second exception to D3, beside D13 for the name `bash`. Under any
other name, D3 holds.
