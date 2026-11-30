# D37. The YAML cases of features that only brush has are skipped

Status: Decided.

The maintainer decided on 2026-11-29 that the harness skips the YAML cases
of brush that test a feature that bash does not have. hail does not add
these features.

hail follows GNU bash where bash and brush differ (D34). For these cases,
hail already gives the answer of bash, and the pinned bash fails the same
cases. They failed only because brush expects its own answer. The cases
test these features:

- The builtin `brushctl` and its events: all 8 cases of brushctl.yaml.
- The hooks `precmd` and `preexec` of zsh: all 36 cases of
  zsh_hooks.yaml. One of them passed before, because hail gave the same
  answer by chance.
- The colors of `help`: 4 cases of help.yaml.
- The option `--xtrace-file`: 1 case of tracing.yaml.
- The option `--inherit-fd`: 1 case of external_commands.yaml.

`internal/compat/brushonly.go` names the files and the cases, and a test
fails when one of them no longer exists. On 2026-11-29 the change took the
count of the cases that pass from 3,628 to 3,627 with Go, the count of
failures from 195 to 146, and the count of skipped cases from 42 to 92.

## What the maintainer added on 2026-11-30

The maintainer asked that the harness skip 33 more cases of the same kind:

- 32 cases of cli.yaml, which test the command line of brush: the text of
  `--version`, the completion callback of brush, its configuration file,
  and the options `--input-backend`, `--debug`, `--log-enable`,
  `--disable-event`, `--log-disable`, `--noenv`, `--sh` and
  `--inherit-fd`. The other 13 cases of cli.yaml test options that bash
  has, and still run.
- 1 case of external_commands.yaml, "_ is the path the command was run
  by". bash 5.3 sets `$_` in a new shell to the full path of the program,
  as hail does, and fails the case as hail does.
