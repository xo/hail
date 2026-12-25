# D104. The regression scripts of tmux are the gate of the port

Status: Decided.

The maintainer accepted this on 2026-12-26.

1. `guests/tmux/test/oracle/build.sh` builds C tmux at the commit that the port follows,
   with images and with utf8proc. This build is the reference.
2. `guests/tmux/internal/cmd/regress` runs the scripts in `regress/` of that commit,
   without a change, against the reference or the port. The scripts take the
   program from `TEST_TMUX`.
3. `guests/tmux/test/regress/expected.tsv` has a row for each script: `pass`, `todo` or
   `never`. A script marked `pass` that fails is a fault, even when more
   scripts pass than before. A script marked `todo` that passes is a fault of
   the table. A row with `never` names the decision that allows it.
4. A script that upstream adds or removes is a problem until the table has it.
5. The scripts are fetched with the checkout and not committed.

Each script runs with its own `/tmp` and its own process IDs, where Linux
gives a user such namespaces. The tool sets no `TMUX_TMPDIR`, because scripts
that start a client with `env -i` lose it. On 2026-12-26 this made 3 scripts
fail that pass without it.

The scripts are not the whole specification. The port also compares its
answers with the reference for the same bytes and commands, and lists every
command, option, format and key of tmux (W272 and W273 in `docs/BACKLOG.md`).
