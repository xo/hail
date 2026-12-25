# D99. The port starts from master and moves to 3.9

Status: Decided.

The maintainer decided on 2026-12-26 that the port starts from commit
`0731f0dc0d71e412716c5e01c919610456bbb5b5` of the branch `master` of
tmux/tmux, of 2026-12-24, and that the base moves once, to tmux 3.9, when that
release exists. The base does not move at any other time.

## Why not the release 3.8a

These numbers are from 2026-12-26:

| | 3.8a | The base |
| --- | ---: | ---: |
| Lines of C, headers and grammar | 109,288 | 122,329 |
| Regression scripts | 182 | 416 |

A release branch of tmux leaves `master` and gets copies of later commits. So
3.8a is not an ancestor of `master`. They part at commit `5aeacf1c` of
2026-09-09. After that commit, `master` has 530 commits that change C code and
are not merges. They add 23,234 lines and remove 8,188. To port 3.8a means to
port 109,288 lines and then to change much of that work again, across two
histories that do not meet.

## The move to 3.9

1. List the commits from the base to 3.9 in the ledger, with the tool of D101.
2. Port each commit that changes a behavior that the port already has. A
   commit that changes only what the port does not have yet is part of the new
   base, and its note says so.
3. Build the reference at 3.9. Every script that was `pass` must pass again,
   or have a reason that upstream gives.
4. Change the base in `guests/tmux/docs/upstream/upstreams.tsv` in the same commit, and
   start the ledger again from 3.9.

3.9 can be on a side branch too, as 3.8a is. The commits of `master` after 3.9
then hold some fixes that 3.9 already has as copies. The ledger marks such a
commit `not-applicable`, and its note names the copy.

## The reviews

GPT-6 Astra and Gemini 3.1 Pro first chose 3.8a and the commit `5aeacf1c`.
Both changed to `master` after they saw the numbers. Astra advised to freeze
the base until the port is done. Gemini advised the move to 3.9, which the
maintainer chose.
