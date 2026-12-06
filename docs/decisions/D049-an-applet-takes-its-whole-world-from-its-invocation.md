# D49. An applet takes its whole world from its invocation

Status: Proposed.

An applet runs on a goroutine in the process of the shell, as a subshell of
D6 runs. This decision holds what it can see, what it never touches, and
how it ends. [APPLETS.md](../APPLETS.md) has a sketch of the interface. A
maintainer accepts or changes it.

## The rules

- The package `applet` gives each run an invocation: the arguments, the
  descriptors of the shell as files, the namespace of files (D23), the
  directory, the exported variables, the umask, the parts of the system,
  and a runner for wrappers. The context is the first argument of `Run`.
- Each part of the system is a small interface: the clock, the users and
  groups, the system, the processes and the network. A test replaces one
  part with a part in memory. A part that a platform lacks returns an error
  that wraps `errors.ErrUnsupported`.
- `vfs` grows by small interfaces that a file system gives or does not
  give, as D23 started: change of mode, owner and times, hard links,
  `mknod`, truncation, sync, extended attributes and the statistics of a
  file system.
- An applet never calls `os.Exit`, `log.Fatal`, the standard files of the
  package `os`, `os.Getenv`, `os.Getwd`, `os.Chdir`, `os.Setenv`, `flag`,
  `signal.Notify`, `syscall.Umask`, or a call that changes the identity, the
  root, the limits or the priority of the process. A test finds these
  calls in the packages of the applets.
- A goroutine that an applet starts ends before the applet returns.
- A panic in an applet ends the applet with status 134, and hail prints the
  panic and its stack. A fault of the runtime still ends hail.
- `EPIPE` on a write ends the applet as SIGPIPE ends a program, with status
  141, unless the shell ignores SIGPIPE.
- A signal to the job of an applet cancels its context with the signal as
  the cause. The status is 128 plus the number of the signal.
- SIGTSTP and SIGSTOP stop an applet at its next read, write or sleep,
  until SIGCONT. A job of an applet gets a keeper where a job of a program
  gets one (D29).
- An applet in a construct that needs a real process, by D6, runs as a copy
  of hail named for the applet.

## Why

D7 already keeps the directory, the environment, the umask and the
descriptors out of the process, so that two subshells on two goroutines
can each have their own. An applet is the same case. Both models said on
2026-12-06 that this is a rule of the code and not a sandbox, so a test
holds it. A goroutine cannot be stopped or killed from outside. Every read,
write and sleep of an applet passes through hail, so hail can hold or end
the applet there.
