# D10. config.yaml applies to an interactive shell only

Status: Decided. Amends D3. Superseded by D19.

The maintainer decided on 2026-11-28 that hail reads `config.yaml` only for an
interactive shell. A script that hail runs does not read it, so a script
behaves the same on every machine. `--norc` turns the file off for an
interactive shell.

`BASH_ENV` and `ENV` work as they do in bash, and they are separate from
`config.yaml`.

DeepSeek and Astra proposed this. Gemini proposed that the file applies to
every run.
