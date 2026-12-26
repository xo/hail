# D120. A search that passes its limit is an error

Status: Decided. Amends D86.

A regular expression with a back reference can take time that doubles with each
character. The problem is NP-complete, so no known matcher is fast for all of
them. The package `regex` stopped after 50 million steps at each start of a match, and then went on
as if there was no match. So `grep` said that a line does not match when it did
not know. `find ! -regex ... -delete` can delete a file for that reason.

The new matcher of W253 is fast for most of these expressions. A few stay slow,
such as `^(.*)(.*)(.*)(.*)(.*)(.*)\6\5\4\3\2\1$` on a line of 120 letters. GNU
grep and GNU sed have no limit. They run on, and glibc takes more memory with
each step. On a line of 100,000 letters `x`, GNU grep took 6.2 GB for `(.*)\1`
in 40 seconds, and gave no answer.

## The options

1. **An error.** A search has a limit. Past it, the program says that it does
   not know, and ends as it does for any other failure.
2. **No limit.** This is what GNU does. A script then waits without end, and
   Ctrl-C ends it. A server such as tmux, or an editor, hangs.
3. **The answer "no match".** This is what hail did. It is wrong without a word.
4. **A limit of time.** The same script then works on one computer and fails on
   another, and fails on a busy one.

The maintainer accepted option 1 on 2026-12-27.

## The limit

The limit is 1,000,000,000 steps for one search in one text, which is one line
for `grep` and `sed`. A step is one instruction at one place. A comparison of a
long text, the table of W253 and a new memory cost steps too, by their size. So
the limit follows the work, and not the speed of the computer.

- On a computer of 2026 with 16 threads under load, a step takes from 3 to 25
  nanoseconds, so the limit ends a search after 3 to 25 seconds.
- `(.*)(.*)(.*)(.*)\4\3\2\1$` on a line of 100 letters `a` and one `b` takes
  less than the limit, and hail gives the answer after 6 seconds. GNU grep takes
  58 seconds for it.
- The memory has limits of its own: 32 MB for the failed states, 32 MB for each
  of two tables, and 128 MB for the stack. A search that needs a larger stack
  gives the same error. A search without room for a table or a state goes on
  without it. The most that a run of `grep` took was 558 MB, for `((a)(b))*\1`
  on one line of 6 MB. The matcher before took 3.1 GB there and gave the answer.
- Two of the searches in the comparison gave an answer before and give an error
  now. One is that search. The other is
  `(.*)(.*)(.*)(.*)(.*)\4\3\2\1\5$` on the 100 letters `a` and one `b`, for
  which the matcher before took 26 seconds.

An expression without a back reference has no limit, and needs none. Its time
follows the length of the text.

## What each program does past the limit

The message is "the regular expression takes too many steps". GNU has no message
for this, because it has no limit.

| Program | What it does |
| --- | --- |
| `[[ =~ ]]` | A message and the status 2, as for an expression that is not valid |
| `grep` | A message with the name of the file, and the status 2. It stops, and the lines before stay |
| `sed` | A message and the status 4. With `-i`, the file stays as it is |
| `expr` | A message and the status 2 |
| `find -regex` | A message with the name of the file. No later action runs on that file, the walk goes on, and the status is 1 |
| `csplit`, `nl`, `tac`, `ptx` | A message and the status 1 |
| `diff -I`, `-F` | A message and the status 2 |
| `pgrep`, `pkill`, `killall` | A message and the status of a failure. They send no later signal |
| `getfattr -m`, `lsof -c`, `sysctl -r`, `whois` | A message and the status of a failure |
| `less`, `more`, `nano` | The message in place of "not found" |
| The builtin `z` | A message of `awk` or `sed`, as for an expression that is not valid |
| tmux | A search in copy mode ends as one that took too long. A format gives 0, or leaves its text as it is, and the log has a line |

tmux has a limit of 50,000,000 steps, about a third of a second, because its
server does nothing else during a search.

## What the package gives

`Match`, `MatchBytes`, `Find`, `FindAll`, `FindIn` and `MatchAt` return an error
now, as `Search` does. So the compiler finds each caller that does not look at
it. The next tag of the module is `regex/v0.2.0`, because the functions changed.
