# D6. A subshell runs in a goroutine on a copy of the shell state

Status: Decided. Amended by D29.

Go cannot fork a process that runs Go code. A subshell, a command
substitution, a stage of a pipeline that is a builtin or a function, a
background function, a process substitution and a coprocess each run in a
goroutine, on a copy of the shell state. `exit` there ends the goroutine and
not the process.

hail starts a copy of itself only where a construct needs a real process: a
process ID that another process sees, a signal sent to the subshell, a process
group for job control, `ulimit`, a umask for an external command that differs
from the umask of hail, and `exec`. hail decides this before the subshell
starts.

The umask joined the list on 2026-11-28, when a review of the documents found
that `syscall.SysProcAttr` has no field for a umask. A child can get a umask
of its own only from a process that sets it before the child starts.

Gemini, DeepSeek and Astra each proposed this model on 2026-11-28.
[DESIGN.md](../DESIGN.md) holds where it breaks, such as `$BASHPID`.

The maintainer confirmed this decision on 2026-11-28.
