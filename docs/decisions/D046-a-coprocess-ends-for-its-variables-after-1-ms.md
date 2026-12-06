# D46. A coprocess ends for its variables after 1 ms

Status: Decided.

The maintainer decided on 2026-12-06 that hail unsets the variables of a
coprocess that ended at the points where bash 5.3 unsets them, and that a
coprocess counts as ended there only after it ran for 1 ms.

bash unsets the array and `NAME_PID` of a coprocess in `coproc_reap`. It
does not call it when the coprocess ends, but at these points:

- After it starts a job of `&`, a program, a subshell or a pipeline. The
  child still sees the variables.
- Before it starts a command substitution or a process substitution. The
  child does not see them.
- When a program, a subshell or a pipeline of the foreground ends. The end
  of a command substitution is not such a point.
- After each pass of `for`, `select`, `while` and `until`, and before each
  pass of the arithmetic `for`, in a shell that is not interactive or has no
  job control.
- When it reads a line of a script, of `-c`, of `eval`, of `.` or of a trap.
- After the trap `DEBUG`, and in `jobs` and `wait`.

A pipeline of `lastpipe` is not a point, because bash freezes its table of
jobs until the pipeline ends.

In bash a coprocess is a process. bash reads the next line before that
process can fork, run and exit. A coprocess that ends at once therefore
keeps its variables until the line after it has expanded its words. In 200
runs of the lines below, bash never lost the variables. Once the shell
waited 0.5 ms first, it lost them in 100 of 100 runs.

```bash
coproc C { echo named; }
read r <&${C[0]}; echo $r
```

In hail a coprocess of shell code runs on a goroutine, and it can end within
a few microseconds. With the points of bash and no wait, hail lost the
variables on the second line in 15 to 21 of 100 runs, and in every run
under the tests of `interp`. So a coprocess counts as ended for these points
only 1 ms after it started, and its start is after its keeper started. With
that, hail kept the variables in 200 of 200 runs. hail keeps them for up to
1 ms where bash drops them after 0.5 ms. `wait` for the coprocess still
unsets them as soon as it ends.
