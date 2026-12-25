# D65. Python and Perl are guests of the full build

Status: Decided. Amends rule 2 of D47 for these two guests only. Amended by D76 for the module.

The maintainer decided on 2026-12-19 that Python and Perl come into hail as
guests of the full build (D50, D52). Rule 2 of D47 keeps out a command that
interprets a language. D62 made an exception for `jq`, and this decision
makes one for `python3`, `python` and `perl`. W160 holds the work.

## The modules

- `github.com/goccy/go-python` gives CPython 3.14.6. It is under the MIT
  license, and CPython under the license of the PSF.
- `github.com/goccy/go-perl` gives Perl 5.44.0. It is under the MIT
  license, and Perl under the Artistic license or the GPL.

Both are pure Go. Each one is the interpreter compiled to WebAssembly and
then translated to Go, so neither needs cgo (rule 2 of AGENTS.md).

## The rules

- The guests build only in the module `github.com/xo/hail/full`, with the
  tag `guest_python`, `guest_perl` or `guests` (D50). Neither module enters
  the `go.mod` of hail.
- Each guest runs as a copy of hail with the name of the guest, and never in
  the process of the shell (D52). The copy gets the environment, the
  directory and the descriptors of the shell, and the interpreter reaches
  the files of the host, the network, the resolver and the programs of the
  host, as `python3` and `perl` do.
- The guests build with Go only. Neither module builds with TinyGo, because
  TinyGo lacks `net.Resolver.LookupIP`, `os.Root` and `os.Getgroups`. Each
  file of a guest has a line `//go:build` with `!tinygo` and a comment that
  gives the reason (rule 1 of AGENTS.md).
- The guests stay out of the browser build, where hail cannot start a
  process (`!js && !wasip1`).
- Perl also stays out of the targets whose `int` has 32 bits (`386`, `arm`,
  `mips` and `mipsle`), until go-perl fixes the constant of 8 GB that
  overflows `int` at `internal/instance.go:722` of v0.4.0.
- No file of CPython or of Perl is committed. They come into the build as
  modules. The release of the full build carries the notices of the
  licenses of go-python, CPython, go-perl and Perl.

## What the modules start

Each module starts the children of the interpreter in its own code. Its
hook `Exec` only allows or denies a program, and has no way to start it.
pythonwasm2go starts a child with `os/exec`, and perlwasm2go starts one
with `syscall.StartProcess`. The guest allows every program, as `python3`
and `perl` do. So a child of a guest does not start through the package
`proc` of hail, which rule 14 of AGENTS.md asks of the code of hail. This
is the case of `kubectl` in D52, and the copy of hail holds only the
guest. A hook that starts the child, which hail can give through `proc`,
needs a change in each module.

go-perl runs the program as the process (`HostProcess`). The process
follows the directory and the environment of the program, so go-perl calls
`os.Chdir` and `os.Setenv` in the copy of hail. Rule 4 of AGENTS.md allows
this only because that process holds only the guest. On Windows, the program
is not the process, because Windows does not know the paths of the shell that
go-perl gives to `os.Chdir` (W247).

## The audit of init

D52 and D56 ask for an audit of the `init` functions of a guest, because
they run at each start of the full binary, even as `cp`. On 2026-12-19
the packages that the full build links from both modules held:

- One `init`, in `go-perl/internal`, which stores a constant in an atomic
  counter of process IDs.
- One variable of `go-perl/internal`, `startUmask`, that reads the umask
  at start-up with two calls of `syscall.Umask`. It sets 022 and then puts
  the old umask back before `main` runs.
- Variables of `go-perl/internal` that build maps and masks of signals from
  constants.
- The standard libraries of both interpreters, embedded as zip files of
  2.6 MB and of about 10 MB. Nothing unpacks them before a guest starts.

No `init` starts a goroutine, opens a file, reads the environment or sets
a handler of a signal. The full build starts an applet 0.5 ms slower than
the build with `-tags applets`, and holds 4 MB more memory.

## Why

Scripts call `python3` and `perl` more than any other interpreters outside
the shell. A full build that holds them runs those scripts on a host or an
image without the two interpreters. The modules are pure Go, and each
interpreter starts in about 0.1 s.
