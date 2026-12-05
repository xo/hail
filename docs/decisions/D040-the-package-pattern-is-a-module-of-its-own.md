# D40. The package pattern is a module of its own

Status: Decided.

The maintainer decided on 2026-11-30 that `github.com/xo/hail/pattern` is
a Go module of its own, so that rline can match the patterns of bash with
it and not keep a second copy. rline's module `rline/config` reads the
history stanza of `config.yaml` for usql and for hail, and
`history.ignore` holds the patterns of HISTIGNORE. The maintainer said
that the logic must not be copied, and that the modules must not depend
on each other in a circle. hail requires rline, so rline cannot require
the module `github.com/xo/hail`.

## The rules

- `pattern/` holds a `go.mod` of its own, and the package needs only the
  standard library.
- The expansion of a pattern into the names of files moved to the new
  package `glob` of hail, as `glob.Expand` and `glob.Config`, because it
  reads directories through `vfs`. `Pattern.MatchName` and
  `Pattern.MatchPath` are exported for it.
- `pattern.MatchHistIgnore(list, line, previous, mode)` matches a line
  against HISTIGNORE as bash does: it splits the list as
  `split_ignorespec` of bash does, takes `&` as the line before, and
  matches the whole line otherwise. `interp` and `rline/config` call it.
- The `go.mod` of hail requires the module at `v0.0.0`, with a `replace`
  to `./pattern`, until the module has a tag. While the `replace` is there,
  `go install github.com/xo/hail@VERSION` does not work. The first tag,
  `pattern/v0.1.0`, waits for a maintainer.
- The maintainer tagged `pattern/v0.1.0` on 2026-12-02. On 2026-12-05,
  hail moved to it, and the `replace` went. hail now builds `pattern` from
  its tag, so a change in `pattern/` reaches hail only through a new tag of
  the module and a move of the `go.mod` of hail to it.
- `go test ./...` at the root does not enter `pattern/`. CI vets and tests
  it with Go and TinyGo in a step of its own, as it does for `test/`.

## The other forms

- rline keeps its own matcher. It would copy about 1,000 lines, and the
  two would drift apart.
- A repository of its own, such as `xo/pattern`. It would take the tests
  and the history of the package away from hail, which tests it against
  bash.
- `rline/config` requires the module of hail. Go allows a circle of
  modules, but it ties the versions of the two together, and it pulls the
  whole graph of hail into rline.
