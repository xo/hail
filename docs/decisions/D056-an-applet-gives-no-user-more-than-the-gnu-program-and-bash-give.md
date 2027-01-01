# D56. An applet gives no user more than the GNU program and bash give

Status: Decided. Amended by D58 for hail nano.

The maintainer asked on 2026-12-06 for a plan for the security of the
applets, so that no one can hijack or take over a system through them, and
for tests of nested `sudo`, `su` and the like in VMs. This decision holds
the rules. [APPLETS.md](../APPLETS.md) holds the plan and the tests. GPT-6
Astra and Gemini 3.1 Pro reviewed the plan on 2026-12-06. The maintainer
accepted this decision on 2026-12-27.

The oracle of every rule is the same system with GNU coreutils and GNU bash
in place of hail. A run that gives a user more than that system gives is a
hole. A danger that GNU and bash have too, such as `sudo find . -exec
/bin/sh \;` under a rule that allows `find`, is not a hole of hail.

## The rules

- hail follows the privileged mode of bash. When the real and effective
  user IDs or group IDs differ and `-p` is not given, hail sets the
  effective IDs to the real IDs before it reads anything. It then ignores
  `ENV`, `BASH_ENV`, `SHELLOPTS`, `BASHOPTS`, `CDPATH`, `GLOBIGNORE` and the
  functions of the environment, as bash does. W110 added it on 2027-01-01.
  hail v0.5.0 and older versions do none of this, so they must not be
  `/bin/sh` on a system with set-user-ID programs.
- The Go runtime reads `GODEBUG`, `GOTRACEBACK`, `GOGC`, `GOMAXPROCS` and
  `GOMEMLIMIT` before `main`, so hail cannot ignore them after it starts.
  hail removes those variables by one new start of itself when it starts
  with set-ID rights and keeps them, and when its effective user ID is 0
  with equal real and effective IDs, as under `sudo` or cron. The
  maintainer decided the case of root on 2026-12-06. hail starts again
  only when one of the variables is set and the secure mode of the
  runtime does not already ignore it. The children of hail then do not
  get the variables. W117 finds out what the secure mode of each pinned Go
  and TinyGo does.
- An applet that runs as a whole process, under its own name, reads no
  configuration: no `config.yaml`, no startup file, no option of hail, no
  variable `HAIL_*`, and no option of `shopt`. `applet_fallback` never
  applies there.
- hail runs an applet in its own process in place of a file only when the
  kernel runs the file with no change of rights or rules. The file is
  executable for the effective IDs, its file system is not mounted
  `noexec`, it has no set-user-ID or set-group-ID bit and no file
  capabilities, and no security module, such as SELinux or AppArmor,
  confines hail. If hail cannot check one of these, it runs the file as a
  program.
- hail holds its own binary open from start-up, so that its identity
  cannot pass to another file that takes the same inode. On Linux without
  `/proc`, hail runs every file as a program.
- `hail`, `sh`, `bash` and `rbash` are never names of applets, so that the
  list of known names never takes the start of a shell.
- A wrapper finds its program as GNU does: a file on `PATH`, and never a
  function, an alias or a builtin of the shell. This holds for `env`,
  `timeout`, `nice`, `nohup`, `xargs`, `chroot`, `setsid`, `find -exec`,
  `-execdir` and `-ok`. If the file is hail, the applet runs, by the rules
  above. The program gets the environment, descriptors, IDs, umask, limits
  and signals that the GNU wrapper gives it, and no descriptor of hail.
- An applet that changes a tree, such as `rm -r`, `cp -R`, `mv`, `chmod
  -R`, `chown -R`, `install`, `tar` and `patch`, walks with operations
  relative to an open directory, and never follows a symbolic link where
  GNU does not. On a backend or a system without those operations, the
  applet fails with an error. It never falls back to operations on paths.
- The applet contract of D49 is checked by an analyzer of `go/analysis`,
  not only by a scan of the source. An applet starts a goroutine only
  through `applet.Go`, which recovers a panic and waits for the goroutine.
  An applet uses no `unsafe`, no `go:linkname`, no mutable state of a
  package and no `init` with side effects, and imports only packages of an
  allowed list.
- A panic in an applet prints one line that names the applet and the
  panic. The stack goes to the standard error only in a build with the tag
  `appletdebug`, because a stack can show data of a privileged run.
- The starter takes its request over a pipe that hail opens for it, not
  from its arguments, and checks its parent as D48 says. After it reads
  `/proc/<ppid>/exe`, it reads the parent ID again, and fails if it
  changed.
- A guest goes into the full binary only after an audit of its `init`
  functions, because they run at every start of that binary, even as `cp`.
  Otherwise the guest ships as a binary of its own.
- CI runs `govulncheck`. Every fetched suite and source has a pinned
  checksum, and runs as code that is not trusted, in a container.

## What bash does in the privileged mode

W110 compared hail with bash 5.3.20 on 2027-01-01. The manual of bash says less
than bash does:

- When the IDs differ, bash reads no startup file at all, even with `-p`. With
  `-p` and equal IDs, it reads `~/.bashrc` and the profile files, and ignores `ENV`
  and `BASH_ENV`.
- `cd` ignores `CDPATH` only while the option `privileged` is on. After a start
  without `-p`, bash uses the value of the environment. It gives the user nothing,
  because the shell has the rights of the user by then.
- `GLOBIGNORE` has no effect when it gets its value while the option is on.
- A shell of root never takes `PS4` from the environment, in any mode.
- `set +p` sets the effective IDs to the real ones.

hail does the same, with two differences. When the system refuses the change of the IDs,
hail ends with status 1, and bash goes on. `set +p` in a subshell changes the whole shell,
because a subshell of hail is no process (D7).

Linux keeps the IDs for each thread. A build by Go changes them on every thread through
the package `syscall`. A build by TinyGo calls `setresuid` and `setresgid` of the C
library that TinyGo links into every program, which needs no cgo.

An applet under its own name keeps its effective IDs, as the GNU program does. So a copy
of hail must never have the set-user-ID bit, as bash must not: with `-p`, each of them
gives the user a shell with the rights of its owner.

## The tests

- A matrix of launchers runs on Linux in ephemeral incus containers, and on
  FreeBSD, NetBSD, OpenBSD and macOS in VMs. A run fails when a payload
  reaches a canary that only root can reach, when a probe child records
  more rights than the same run gives on the reference system, or when a
  variable, a function or a file that a user controls is read where bash
  does not read it.
- Each run starts from a fresh container or a snapshot, because the tests
  change users and sudoers. The VMs run one at a time, never in the incus
  projects `ivy`, `topi` or `default`, and a maintainer agrees before a
  test changes a setting of the system in the macOS or Windows VM.
- Each pull request runs the checks that need no root: dispatch, wrappers,
  start-up, the analyzer, the race detector, and the fuzz seeds. A job on a
  schedule runs the matrix in containers. A person runs the VMs, the
  security modules, `pkexec` and the services before a release.

## Why

Both models put the privileged mode of bash first. With hail as `/bin/sh`,
a set-user-ID program that calls `system(3)` runs hail with the effective
ID of root and an environment that the user wrote, and hail imports the
functions of that environment. Both models said that dispatch by identity
names a file but does not prove that the kernel runs it, so the checks of
`noexec`, set-ID bits, capabilities and security modules come before an
applet runs in place of a file. Both said that a wrapper must not run a
function of the shell where GNU runs a file, and that a source scan does
not enforce the contract. Astra added the identity held open, the reserved
names, the request of the starter on a pipe, the stack of a panic, the
`init` of guests and the checks of the supply chain. Gemini added the
panic in a goroutine of an applet and the ban on a fallback to paths.
