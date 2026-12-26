# D86. The package regex is a module of its own

Status: Decided. Amended by D120.

The maintainer decided on 2026-12-26 that `github.com/xo/hail/regex` is a Go
module of its own, as `pattern` is (D40). xo/tmux, a port of tmux in pure Go,
needs the regular expressions of POSIX, and it must not need the whole module
of hail for them. tmux can also become an applet of hail, and then the two
modules would require each other.

## The rules

- `regex/` holds a `go.mod` of its own, and the package needs only the
  standard library.
- hail builds `regex` from its tag, so a change in `regex/` reaches hail only
  through a new tag of the module and a move of the `go.mod` of hail to it. The
  first tag is `regex/v0.1.0`.
- `go test ./...` at the root does not enter `regex/`. CI vets and tests it
  with Go and TinyGo in a step of its own.
- The package follows glibc, so that hail gives the answers of GNU programs.
  Another program that uses it gets those answers too.

## What the module adds for other programs

`Regexp.Search` takes `Options`:

- `NotBOL` and `NotEOL` say that the text starts or ends inside a line, as
  `REG_NOTBOL` and `REG_NOTEOL` of regexec do.
- `MaxSteps` is a limit for the matcher of back references. Search gives
  `ErrLimit` when it passes the limit, so that the caller does not take the
  end of the work for the answer "no match".

The older functions, such as `Find`, kept their answers. They stopped at a limit
for each start of a match, and gave no error. D120 changes this: each function
gives the error now.
