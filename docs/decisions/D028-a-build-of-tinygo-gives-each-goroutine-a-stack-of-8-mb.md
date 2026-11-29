# D28. A build of TinyGo gives each goroutine a stack of 8 MB

Status: Decided.

The maintainer decided on 2026-11-28 that every build of hail by TinyGo gives
each goroutine a larger stack, through the flag `-stack-size` of TinyGo. The
size comes from tests. W30 measured it on 2026-11-28 as 8 MB:

```bash
tinygo build -stack-size=8MB .
tinygo test -stack-size=8MB ./...
```

The maintainer chose this over a lower limit of depth under TinyGo. A build
of TinyGo reaches the same depths as a build of Go, up to the limits of bash
and of hail.

## Why a goroutine needs it

hail runs a pipeline stage, a job, a process substitution and a coprocess on
a goroutine of its own (D6, W9). A command substitution runs on the goroutine
of its caller. So a deep recursion in any of them runs on the stack of a
goroutine.

Under Go, the stack of a goroutine grows as it needs, to 1 GB. TinyGo 0.44.0
on Linux uses its scheduler `threads`. Each goroutine is a thread of the
system, and its stack has a fixed size, which the compiler takes from
`-stack-size`. Without the flag, the size is 64 KB. The main goroutine runs
on the main thread, whose stack is 8 MB, the default of `ulimit -s`.

With 64 KB, a pipeline stage crashed on each of these, where the main
goroutine printed the error of bash:

- Arithmetic that recurses 1,024 levels, the limit of bash, such as
  `a=b; b=a; echo $((a)) | cat`.
- Command substitution and subshells nested to 256 levels, the limit of hail.
- A function that calls itself 10 levels deep in a job.

## What each level costs

W30 counted the levels that a pipeline stage reached before it crashed, with
a build at each size. The stack that one level takes:

| Recursion | Stack for each level | Stack for the limit |
| --- | --- | --- |
| Arithmetic | 0.5 to 1 KB | 1,024 levels fit in 1 MB, and not in 512 KB |
| A function that calls itself in `$( )` | 9.9 KB | 2.5 MB for 256 levels |
| A function that calls itself in `( )` | 6.8 KB | 1.7 MB for 256 levels |
| A function that calls itself | 4.8 KB | No limit, unless FUNCNEST sets one |

The cases of `TestGoroutineStack` passed in every kind of goroutine at these
sizes:

| Size | What passed |
| --- | --- |
| 64 KB, 256 KB, 512 KB | Nothing |
| 1 MB | Arithmetic |
| 2 MB | Arithmetic and subshells |
| 4 MB | All but a function 1,000 levels deep, which stopped at 880 |
| 8 MB | All |

At 8 MB, a function that calls itself reached 1,763 levels in a pipeline
stage and 1,761 levels on the main goroutine. So a goroutine goes as deep as
the main goroutine. bash 5.3 reached 5,391 levels in both, and then crashed.
A build of Go has no limit there but its memory. To reach the depth of bash,
a build of TinyGo would need about 26 MB for the main thread and for each
goroutine. The main thread gets its size from `ulimit -s`, and not from the
flag.

## What it costs in memory

A thread of the system reserves its whole stack as address space, and the
system gives it memory only for the pages that it uses. So a goroutine costs
what its recursion uses, and not 8 MB. W30 started 4,000 jobs, each blocked in
`read`, and measured hail:

| Each job | Memory with 64 KB | Memory with 8 MB |
| --- | --- | --- |
| Calls no function | 447 MB | 515 MB |
| Calls functions 3 levels deep | 655 MB | 805 MB |
| Calls functions 10 levels deep | Crashed | 1.46 GB |

With no function, the address space of hail was 0.7 GB with 64 KB and 33 GB
with 8 MB.

At 4,096 subshells at once, the limit of hail, the stacks reserve 32 GB of
address space. Linux allows this with its default overcommit. A script whose
4,096 goroutines each recurse to the end of their stacks would use 32 GB, as
4,096 processes of bash would. The limit of memory of the system or of
`contrib/contain.sh` stops it.

## How every build gets it

TinyGo 0.44.0 takes the size only from the flag, or from a target file that
the flag `-target` names. A package, a build tag or a variable of the linker
cannot set it, and TinyGo reads no environment variable for it. So every
command that builds or tests hail with TinyGo names the flag:
[CONTRIBUTING.md](../../CONTRIBUTING.md), [README.md](../../README.md),
[VMS.md](../VMS.md) and `contrib/vm/hail-vm.sh`.

`TestGoroutineStack` in `stack_test.go` runs the deep recursions in each kind
of goroutine. A build without the flag crashes there, and the test names this
decision. A build with 4 MB fails it too.

The builds for WebAssembly use the scheduler `asyncify` of TinyGo. It takes
the whole stack of a goroutine from the heap when the goroutine starts. W13
and W19 test the size for those builds.
