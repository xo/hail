# D57. A wrapper that runs as a whole process sets the attribute on itself and then executes its program

Status: Decided. Amended by D127.

The maintainer decided on 2026-12-06 how a wrapper works when the process
holds only that wrapper. Such a process is a standalone binary of D54, or a
link to hail that another program runs, before the start-up of the shell
(D48). A wrapper is an applet such as `nice`, `nohup`, `chroot`, `setsid`,
`chrt`, `taskset`, `ionice`, `setarch`, `nsenter`, `unshare` or `setpriv`.
It runs another program with an attribute of a process. D54 gives a
standalone binary no starter, so under Go it had no way to give that
attribute to its program.

## The rules

- In a whole process, a wrapper does what the GNU program does. It sets the
  attribute on its own process, such as the priority, the root directory,
  a new session or an ignored SIGHUP. Then it replaces its own process
  with the program through `execve`. The program keeps the process ID of
  the wrapper, and no other process starts.
- The applet does not make these calls itself, so D49 holds. It asks the
  `Runner` of its invocation to run the program with the attribute, as it
  does in the shell. The `Runner` of a whole process sets the attribute
  and then executes the program. The code that does this lives in `proc`,
  beside the starter, so that rule 14 of AGENTS.md holds.
- In the shell, nothing changes. The program runs through the starter, a
  copy of hail, with the attribute (D6, D49).
- A system without `execve`, such as Windows, starts the program through
  `proc`, waits for it and exits with its status. An attribute that the
  system lacks fails with the message and the status of the reference.
- This holds under Go and under TinyGo.
- Later on 2026-12-06 the maintainer extended this rule. In a whole
  process, `proc` can change the directory, the umask and the file
  descriptors of its own process just before `execve`, and puts them back
  if `execve` fails. A whole process can also set its own umask while it
  starts a child, so that `run-parts` gives its child a umask with no
  starter. Rule 4 of AGENTS.md names this exception. The shell never does
  either.
- Linux refuses `unshare(CLONE_NEWUSER)` and `setns` in a process with more
  than one thread, and a Go process always has more than one. So `unshare`
  does not work in place. It starts its program as a child with the clone
  flags, which the child sets between the fork and `execve`. Then it waits
  and exits with the status of the program. Go has no `setns` at that
  step, so `nsenter` moves to the list for later. The maintainer decided
  both on 2026-12-06. D127 gave `nsenter` a way on 2026-12-27.

## Why

GNU `nice`, `nohup`, `chroot` and `setsid` set the attribute on their own
process and then execute the program. A process that holds only the
wrapper owns nothing else that the attribute could change, so the reason
for the starter does not apply to it. This way needs no extra process and
no larger binary, and works under both compilers. A starter in each
standalone binary would add the code of the starter and one more process
to each run. A wrapper that failed under Go would leave the standalone
binaries of the Go builds without these commands.
