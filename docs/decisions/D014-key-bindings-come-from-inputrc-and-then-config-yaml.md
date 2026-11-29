# D14. Key bindings come from inputrc and then config.yaml

Status: Decided.

The maintainer decided on 2026-11-28 that hail reads the inputrc file of the
user as bash does, and then applies the key bindings of `config.yaml` over
it. A user who comes from bash keeps the keys of their inputrc. rline reads
inputrc through `xo/inputrc` today.
