# D101. The ledger has a line for each upstream commit

Status: Decided.

The maintainer accepted this on 2026-12-26.

This follows magic D26 and okage D12.

1. `guests/tmux/docs/upstream/upstreams.tsv` names the upstream, its checkout, the base
   (D99) and `matched`, the last commit that the port matches. `matched` is
   empty until the base is ported.
2. The checkout is `guests/tmux/upstream/tmux/`. git ignores it, and nobody edits it.
3. `guests/tmux/docs/upstream/tmux.tsv` is the ledger. It has one line for each commit
   after the base, merges included, and a parent comes before its child.
4. A commit is `pending`, `ported` or `not-applicable`.
   `guests/tmux/docs/upstream/paths.tsv` gives each path of upstream a rule, and
   `guests/tmux/internal/cmd/ledger` writes the first status from it.
5. `matched` never moves past a commit that is `pending`.
6. The port follows upstream when a maintainer asks. No scheduled task does
   it.
7. After the first port is complete, new commits are ported all the time in
   small groups, and not once for each release. A group holds commits that
   belong together, such as a change and its fix. The ledger names the commit
   of the port on each line.

## Merges

tmux merges the history of OpenBSD into `master` several times a day, and a
merge can hold a change that none of its parents has. Of the 246 merges after
`5aeacf1c`, 45 do. `git show --remerge-diff` finds them, because it merges the
parents again and compares the result. The combined diff that `git show`
prints by default misses 9 of the 45, such as a merge that drops the change of
one side. So the tool uses `--remerge-diff`. A merge with no change of its own
is `not-applicable`.

GPT-6 Astra proposed the changes of `master` against the first parent as the
unit. Gemini 3.1 Pro proposed every commit and the merges that change
something. This decision takes the second, because a commit with its own
message is easier to port than the sum of a merge.
