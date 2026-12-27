# Following upstream

This document holds the rules for porting tmux, and for porting each change
that tmux makes after the base commit. D99, D100 and D101 give the reasons.

## The upstream

The upstream is the branch `master` of <https://github.com/tmux/tmux>. It is
the portable version of tmux, and it merges the history of the tmux of OpenBSD.
A release branch, such as the one of 3.8a, is not an upstream. Its fixes are on
`master` too, often in another form.

| File | What it holds |
| --- | --- |
| `guests/tmux/docs/upstream/upstreams.tsv` | the repository, its checkout, the base, and `matched`, the last commit that the port matches |
| `guests/tmux/docs/upstream/paths.tsv` | the rule for each path of upstream. The first pattern that matches wins |
| `guests/tmux/docs/upstream/tmux.tsv` | the ledger, with one line for each commit after the base |
| `guests/tmux/docs/upstream/files.tsv` | the Go files that have the behavior of each C file |
| `guests/tmux/docs/upstream/parts.tsv` | each function, table, type and macro of the C code, with a hash of its code |

## The checkout

The checkout is a reference. git ignores it. Do not edit a file in it. To make
it, run these commands in the root of the repository:

```bash
git clone https://github.com/tmux/tmux.git guests/tmux/upstream/tmux
git -C guests/tmux/upstream/tmux switch --detach 0731f0dc0d71e412716c5e01c919610456bbb5b5
```

The checkout stays at the commit that the port follows, so that a person reads
the code that the port copies. After `matched` moves, switch the checkout to
that commit. This command must print nothing:

```bash
git -C guests/tmux/upstream/tmux status --short
```

## The reference

Build C tmux at `matched`, or at the base while `matched` is empty:

```bash
guests/tmux/test/oracle/build.sh
```

`ORACLE_COMMIT=<hash>` builds another commit. Each build stays in
`guests/tmux/test/.oracle/`.

## The rules for a path

| Rule | What it means |
| --- | --- |
| `port` | the change belongs in the port |
| `review` | a person or an agent reads the change and decides |
| `not-applicable` | the port has nothing of this path |

A commit takes the strongest rule of its paths, in the order of the table.

## The ledger

| Column | What it holds |
| --- | --- |
| `upstream` | the full hash of the commit |
| `date` | its date, as `git log --format=%cs` prints it |
| `status` | `pending`, `ported` or `not-applicable` |
| `tmux` | the short hash of the commit of this repository that ports it, or empty |
| `note` | its subject, and what it changes |

To add the commits that arrived since the last time:

```bash
git -C guests/tmux/upstream/tmux fetch
go run ./guests/tmux/internal/cmd/ledger
go test -run TestTheLedgerIsComplete ./guests/tmux
```

The tool adds lines and changes none. If upstream rewrites its history, stop
and ask a maintainer.

## The map of the C code

The port has a structure of its own (D100), so a diff of upstream does not show
where the Go code changes. This command lists the parts of the C code that
differ from the table, with the Go files to look at:

```bash
go run ./guests/tmux/internal/cmd/cmap -to <hash>
```

A change of a comment or a space is no difference. The list shows what nobody
looked at. An empty list does not show that the port is right. `-write` makes
the table new for `matched`, and a test fails when the two disagree. A `-` in
`files.tsv` means that the port needs nothing of the C file, because Go has it.

## Moving the base to 3.9

The base moves once, when tmux 3.9 exists. D99 has the steps.

## Porting a commit

1. Read the change: `git -C guests/tmux/upstream/tmux show <hash>`. For a merge, add
   `--remerge-diff`, which shows only what the merge itself changes. The map
   names the Go files.
2. Look for later commits in the ledger that fix or revert it. Port them
   together.
3. Decide how the behavior of tmux changed, and change the Go code to match
   (D100). Look at the callers in C when a declaration in a header changed.
4. Build the reference at the last commit of the group, and run its scripts
   against the port, as `CONTRIBUTING.md` describes. Give each new script a row
   in `guests/tmux/test/regress/expected.tsv`.
5. Set the status to `ported`, or to `not-applicable` with the reason in the
   note. A commit cannot hold its own hash, so the column `tmux` follows in
   the next commit.
6. Move `matched` when no earlier commit is `pending`, and run
   `go run ./guests/tmux/internal/cmd/cmap -write`. Make the manual again, as
   `CONTRIBUTING.md` describes. A test fails until both are done.

The commit message names each upstream commit, with its short hash and its
subject.
