# D24. Under TinyGo, hail starts a child with a spawner of its own

Status: Decided. Amended by D30 and D127.

The maintainer decided on 2026-11-28 that a build of hail by TinyGo starts a
child with a spawner of its own, in the package `proc`. A build by Go starts
a child through `os/exec`.

W2 found on 2026-11-28 that `os/exec` cannot start a child for a shell under
TinyGo 0.44.0. Its `os.StartProcess` works on Linux only, and there it refuses
a directory, any `SysProcAttr` and any file, which `exec.Cmd` always passes.
On every other platform it returns `operation not implemented`.

The spawner does what a shell needs from the start of a child: the
descriptors of the child, its directory, its process group, and the terminal
in the foreground for that group. Both the parent and the child give the
terminal to the group, as bash does. W2 proved this on Linux with raw system
calls, in `internal/cmd/probe/spawn_linux.go`.

Each platform needs its own spawner:

- Linux: raw system calls, as the probe does.
- macOS and the BSDs: calls into the C library of the system, as TinyGo makes
  its own system calls there. Not tried.
- Windows: `CreateProcess`. Not tried.

Where a platform has no spawner yet, a build of TinyGo for it says that it
cannot start a child, as the WebAssembly builds do (D20).

The two paths start a child with the same promise. `exec.Cmd.Start` returns
after the child calls `execve`, or with the error of `execve`. The spawner
gives the same promise, so that the code above `proc` does not depend on the
compiler. Only the files of `proc` that start a child carry a build
constraint on `tinygo`, as D4 asks.

The maintainer chose this over three other answers: the spawner under both
compilers, a fix in TinyGo upstream, and TinyGo for the WebAssembly builds
only.
