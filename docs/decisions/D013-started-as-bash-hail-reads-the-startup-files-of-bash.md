# D13. Started as bash, hail reads the startup files of bash

Status: Decided. Amends D3. Superseded by D19.

The maintainer decided on 2026-11-28 that when hail is started under the name
`bash`, such as through a link named `bash`, it reads the startup files that
bash reads, by the rules of bash: `/etc/profile`, `~/.bash_profile`,
`~/.bash_login` and `~/.profile` for a login shell, and `~/.bashrc` for an
interactive shell that is not a login shell. `--norc` and `--noprofile` work
as they do in bash.

Under that name, hail does not read `config.yaml`. Under any other name, D3
holds, and hail never reads a startup file of bash.

Gemini proposed this. D18 gives the same rule for the name `sh`.
