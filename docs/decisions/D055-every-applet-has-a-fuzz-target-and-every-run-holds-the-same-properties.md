# D55. Every applet has a fuzz target, and every run holds the same properties

Status: Decided.

The maintainer asked on 2026-12-06 for a plan to fuzz the applets, so that
bad options, bad arguments and bad behavior cannot easily be used to abuse
an applet. An applet runs in the process of the shell, and a link to hail
can run under `sudo`, so an applet takes arguments from a user with fewer
rights. This decision holds the rules. [APPLETS.md](../APPLETS.md) holds
the plan. The maintainer accepted it on 2026-12-27.

## The rules

- Each applet has a fuzz target of native Go fuzzing in its package. A
  shared harness turns the bytes of the fuzzer into the arguments, the
  standard input, the environment and a tree of files in memory.
- The arguments come from a dictionary of the flags of the applet, which
  the harness reads from its ox command, and from words that are not
  flags: unknown options, abbreviations, `=` forms, `--`, empty strings,
  huge and negative numbers, invalid UTF-8, names with a newline or a
  leading `-`, and the options of hail.
- Every run holds these properties, and the harness fails the run when one
  breaks:
  1. The applet does not panic.
  2. It ends within a time limit, and allocates within a limit of memory.
     Both limits come from the cost model of the applet, which its fuzz
     target states, such as n log n for `sort`.
  3. Its status is one that the reference can give, as the manifest of D50
     lists it.
  4. It leaves no goroutine when it returns.
  5. Every operation on a file stays inside the root of the tree, unless
     an operand names a path outside it. The backend in memory records
     each operation, and the harness gives the applet no other backend.
  6. A usage error changes nothing. A usage error is one that the applet
     finds while it reads its options and operands, before it acts. The
     tree after the run is the tree before it, and the standard output is
     empty. GNU reads every option before it acts, so `rm -rf dir --bad`
     changes nothing.
  7. `--help` and `--version` read no file and change no file.
  8. A recursive applet follows a symbolic link out of the tree only where
     GNU follows it, and keeps `--preserve-root` where GNU keeps it.
  9. No applet takes an option of hail, such as `--hail-starter` or
     `--applet`. It answers as the reference answers an unknown option.
- A number that overflows gives the error of the reference, never a value
  that wraps, and never an allocation of that size before the input
  arrives.
- A name in an archive or in a patch that is absolute, or that holds `..`,
  is refused where the reference refuses it.
- Each input runs with a deadline, in the worker processes of `go test
  -fuzz`, under `contrib/contain.sh`, because a hang in the process of the
  fuzzer defeats a gate that waits for a read.
- The harness also builds arguments that do not come from the ox command
  of the applet.
- Fuzzing against the reference runs on Linux, in a container or through
  `contrib/contain.sh`, and not in each run of CI. It runs on ext4, tmpfs,
  btrfs and xfs as well as on the backend in memory.
- Each input that broke a property is kept as a seed in the `testdata` of
  its package, so that it runs as a normal test under Go and under TinyGo.

## Why

GPT-6 Astra and Gemini 3.1 Pro reviewed these rules on 2026-12-06. Astra
showed that a linear limit does not fit `sort`, that a usage error needs a
definition, and that an operand can name a path outside the tree. Gemini
showed that the backend in memory hides the behavior of real file systems.

A fault in an applet is a fault in the shell. W83 catches a panic, but no
code can stop a goroutine that loops or allocates without end, so the time
and memory properties find those inputs before a user does. Properties 5
to 9 are the ways that a bad argument turns a safe command into an unsafe
one: a write outside the tree, a change after a usage error, a symbolic
link that leads out, and an option that reaches hail instead of the
applet. The comparison with GNU finds the answers that differ, which the
properties alone do not see.
