# D49. An applet takes its whole world from its invocation

Status: Decided.

An applet runs on a goroutine in the process of the shell, as a subshell of
D6 runs. This decision holds what it can see, what it never touches, and
how it ends. [APPLETS.md](../APPLETS.md) has a sketch of the interface. The
maintainer accepted it on 2026-12-27.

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
  root, the limits or the priority of the process. An analyzer of
  `go/analysis` finds these calls in the packages of the applets and in
  what they import. It also refuses `unsafe`, `go:linkname`, mutable state
  of a package, an `init` with side effects, and an import that is not on
  the allowed list (D56).
- An applet starts a goroutine only through `applet.Go`, which recovers a
  panic in that goroutine and waits for it. Every goroutine ends before
  the applet returns. A panic in a bare goroutine ends the whole process,
  so the analyzer refuses a `go` statement in an applet.
- Each run gets its own copy of the environment and of the table of
  descriptors. An applet closes only the files that it opened.
- A panic in an applet ends the applet with status 134. hail prints one
  line that names the applet and the panic. The stack goes to the standard
  error only in a build with the tag `appletdebug` (D56). A fault of the
  runtime, such as an end of memory, still ends hail.
- `EPIPE` on a write ends the applet as SIGPIPE ends a program, with status
  141, unless the shell ignores SIGPIPE.
- A signal to the job of an applet cancels its context with the signal as
  the cause. The status is 128 plus the number of the signal.
- An applet that goes on in the background, such as `ssh-agent` or `sshd`,
  runs there as a whole process. It can start itself again through
  `Invocation.Self`, take signals through `WatchSignals`, and limit its
  memory through `GuardMemory`. The maintainer accepted this exception on
  2026-12-27.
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
holds it. In the review of the same day, both said that a scan of the
source misses what an imported package does, and proposed an analyzer and
a list of allowed imports. Gemini added that a panic in a goroutine that
the applet started ends the process, which `recover` in the goroutine of
the applet does not catch. A goroutine cannot be stopped or killed from outside. Every read,
write and sleep of an applet passes through hail, so hail can hold or end
the applet there.
