# D76. A build holds every applet, and the name hail runs them

Status: Decided. Amends D48, D50, D52 and D65. Amended by D78 for a build by TinyGo, and by D118.

The maintainer decided on 2026-12-25 that a build of hail holds every applet
by default, as a build of usql holds its drivers. On the same day the
maintainer decided that Python and Perl move into the main module, that the
documents have one word for all of these commands, and that all of them work
by default in a shell that starts as `hail`.

## The build

- `go build` gives the shell, every applet, `python3`, `python` and `perl`.
- The tag `no_applets` leaves all of them out.
- The tag `applet_NAME` puts one back, as in
  `-tags no_applets,applet_cp,applet_ls`.
- The tag `no_applet_NAME` leaves one out, as in `-tags no_applet_perl`. It
  wins over `applet_NAME`.
- A `-` or a `.` in a name is a `_` in its tag, as in `applet_run_parts`.
- The tags `applets`, `guests` and `guest_NAME` are gone.
- The module `github.com/xo/hail/full` is gone. Python and Perl are the
  packages `guests/python` and `guests/perl` of the main module, and
  `applets/manifest.yaml` lists them.
- `cygpath` is in a build for Windows only, unless its tag asks for it.
- Python and Perl build with Go only, and not for the browser or for WASI.
  Perl does not build for 32 bits (D65).
- A build with TinyGo passes the tag `noasm`, because the applets `file` and
  `zstd` need it (W121).
- A build with TinyGo for WASI passes `no_applets`. With every applet,
  `wasm-opt` needs more than 12 GB of memory (W228).

## The word

The documents call each of these commands an applet. An applet such as `perl`
always runs in a process of its own, as a copy of hail (D52). The code calls
such an applet a guest. The decisions before this one keep that word.

## The shell

- Under the name `hail`, the option `applet_fallback` of `shopt` is on. When
  `PATH` has no program of a name, the applet of that name runs.
- A program on `PATH` still wins over the applet. This part of D48 stays.
- Under the names `bash`, `sh` and `rbash`, the option is off, so a script
  finds the programs that it finds under bash.
- A restricted shell never runs an applet that `PATH` does not find, whatever
  the option says. `PATH` is the list of the programs that such a shell can
  run (D39).
- `shopt` lists the options that only hail has under the name `hail` only.
  Under `bash`, `sh` and `rbash` it lists what bash lists. Each name still
  takes the options by name.
- `type` and `command -v` find no applet that has no file, as D48 says.

## What it costs

These are builds of Go for Linux on amd64 on 2026-12-25, without symbols. The
time and the memory are those of `hail -c :`.

| Build | Size | Start | Memory |
| --- | ---: | ---: | ---: |
| Default | 88.0 MB | 10.3 ms | 24 MB |
| Without Python and Perl | 32.1 MB | 9.7 ms | 22 MB |
| `-tags no_applets` | 12.3 MB | 7.1 ms | 16 MB |

The first build compiles Python and Perl. On 4 processors it needs about 3
minutes and 5 GB of memory, and 1 minute and 1 GB without the two. A later
build takes seconds.

## Why

A user who installs hail gets every command that hail has, and does not have
to know a tag. One module and one build are simpler to test and to release
than two.
