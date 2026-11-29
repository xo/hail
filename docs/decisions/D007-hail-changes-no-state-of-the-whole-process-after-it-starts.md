# D7. hail changes no state of the whole process after it starts

Status: Decided.

The directory, the environment, the umask, the resource limits and the file
descriptors belong to the whole process. Two subshells in two goroutines
cannot each have their own. So no code in hail changes them after start-up:

- No call to `os.Chdir`. The directory is a field of the shell state, and a
  child gets it as `Cmd.Dir`.
- No call to `os.Setenv` or `os.Unsetenv`. A child gets the exported variables
  as `Cmd.Env`.
- No call to `syscall.Umask` after start-up. hail applies the umask of the
  shell state to each file that it creates. A child that needs another umask
  starts through a copy of hail (D6).
- No call to `dup2` on the descriptors of hail. A redirection changes a table
  of virtual descriptors, and hail makes real ones only for a child.

`ulimit` takes effect in a copy of hail and not in the process (D6).

A later change adds a test that finds each of these calls in the source.

The maintainer confirmed this decision on 2026-11-28.
