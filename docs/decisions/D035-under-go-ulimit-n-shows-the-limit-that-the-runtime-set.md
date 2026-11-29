# D35. Under Go, ulimit -n shows the limit that the runtime set

Status: Decided.

The maintainer decided on 2026-11-29 that `ulimit -n` shows the soft limit
of open files that the process has, after the runtime raised it. hail does
not try to show the limit that it started with. This answers W37.

Before `main` runs, the `syscall` package of Go raises the soft limit of open
files to one less than the hard limit. macOS caps it at 10240. Go keeps the
old soft limit in a private variable, and gives it to each child that it
starts. So `ulimit -n` in hail can show a larger number than in bash:

- 10240 where bash shows 256, in `hail-macos`.
- 3403 where bash shows 1024, in `hail-netbsd`.
- Any host whose soft limit is below its hard limit, Linux too.

A program that hail starts still gets the old limit, so `sh -c 'ulimit -n'`
in hail shows what bash shows. After `ulimit -n N`, hail and each child have
the limit N, because `syscall.Setrlimit` clears the old limit that Go kept.
TinyGo 0.44 raises the limit too, to one less than the hard limit, so the
same holds for a build of TinyGo. This was found on 2026-11-29: under
`prlimit --nofile=1024:4096`, `hail -c 'ulimit -n'` printed 4095 with both
builds, where bash printed 1024.

The other choice was to read the limit before the runtime raises it. Only a
package that Go starts before `syscall` can do that. That package would need
a `//go:linkname` to `syscall.RawSyscall6` and a number of the system call
for each system and each architecture. That code can break with each release
of Go, for one number in one place.

On such a host, a YAML case or a test of bash that prints the limit of open
files in the shell itself gives a different answer under hail.
