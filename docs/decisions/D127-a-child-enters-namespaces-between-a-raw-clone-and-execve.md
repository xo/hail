# D127. A child enters namespaces between a raw clone and execve

Status: Decided. Amends D24 and D57.

`nsenter` runs a program in the namespaces of another process. Linux has the call
`setns` for this, and refuses it for a user namespace and a time namespace when the
process has more than one thread. The runtime of Go starts threads before `main`, and
rule 2 of AGENTS.md forbids cgo. So D57 put `nsenter` on the list for later. W303 found
a way, and built it.

## The rules

1. The child enters the namespaces. `proc` makes it with the system call `clone`, and
   without the flag for a shared memory. Such a child has one thread. It enters the
   namespaces, takes its root, its directory and its IDs, and calls `execve`.
2. A build by Go and a build by TinyGo share the code of the child, in
   `proc/spawn_linux.go`. It was the spawner of TinyGo before (D24). A build by Go uses
   it only for a child that enters namespaces, and `os/exec` for every other child.
3. The shell never makes this clone under Go. It starts the starter, a new copy of hail,
   and the starter makes the clone. The flag `CLONE_PARENT` makes the program a child of
   hail, so the starter can end at once. hail waits for the program as for any other.
4. One thread can enter every other namespace, after `unshare(CLONE_FS)` for the mount
   namespace. When the program needs no user namespace, no time namespace and no new
   process, the starter enters them in its own thread and becomes the program.
5. A standalone binary has no starter (D54), and holds only the applet. It makes the
   clone itself.
6. The child does not enter the runtime of Go. It makes only raw system calls. Each
   function in it has the mark `//go:nosplit`, so the linker proves that its stack is
   large enough. It stores no pointer in the heap. `TestChildIsNosplit` reads the code
   and fails for a function without the mark, and for a call of any other function.

## Why a raw clone is safe here

A fork copies only the thread that calls it. Another thread can hold a lock of the
runtime at that time, and in the child the lock stays held. So the child hangs if it
allocates, grows its stack, gives way to another goroutine or gets a signal. `os/exec`
has the same limits between its fork and `execve`, and answers them in the same way. The
runtime has hooks for it, which another package can reach only with `linkname`.
hail does without them:

- Every signal is blocked before the clone and in the child, so no handler runs. This
  includes the signal with which the runtime stops a goroutine.
- `runtime.LockOSThread` keeps the goroutine on its thread.
- The hooks also tell the runtime about the fork, for the profiler and for a stack that
  must grow. The profiler uses a signal, which is blocked. The stack does not grow.

The tests of W303 made 896 children while 24 goroutines allocated and the collector ran
without a break, and 308 more with the race detector. None failed. `TestEnterLoad` keeps
a smaller form of that test. The linker accepts the depth of the stack in builds with and
without optimization, with `-race` and with `-cover`.

## The other ways

| Way | Why not |
| --- | --- |
| One locked thread alone | Linux 7.3.9 gave `EINVAL` for a user namespace and `EUSERS` for a time namespace. A user who is not root needs the user namespace first. Rule 4 uses this way where it works. |
| The raw clone in the shell | It is one process less. But a shell runs for days with many threads, and D24 already refused the spawner in a build by Go. In the starter, a fault ends one short process. |
| The hooks of the runtime by `linkname` | They are not part of the API of Go, and a release can change them. The raw clone does not need them. |
| A small static program in a memfd | It needs machine code for each architecture in the repository, which nobody can read. A host can also forbid it with `vm.memfd_noexec`. |
| `ptrace` on a child that waits before `execve` | It needs code for each architecture. Yama and a filter of seccomp can refuse it. |
| Refuse the user and time namespaces | Then `nsenter` works for root only. |

## What each kernel allows

- Linux 3.8 and later have `setns` for user, mount and PID namespaces, 4.6 for cgroup
  and 5.6 for time.
- From 5.8, `setns` takes a descriptor of the process and enters all namespaces in one
  call. The applet uses it from that release on, and the files of `/proc/PID/ns` before.
- `CLONE_PARENT` fails for the first process of a PID namespace. The starter is that
  process only if hail starts it so, and hail never does this for `nsenter`.
- The order of the arguments of `clone` is another one on s390x, and MIPS has another set
  of signals. `proc` refuses the call there with an error that says so.

## What a user can see

The process ID of the program is not the one of `nsenter`, because the applet waits for
the program. "nsenter" in [APPLETS.md](../APPLETS.md) says how it passes signals on. In a
whole process, rule 4 can also work without the starter, and the program then keeps the
process ID. That is not built.

The maintainer accepted this decision on 2026-12-27. It amends D24 for rule 2, and the
last rule of D57 for `nsenter`.
