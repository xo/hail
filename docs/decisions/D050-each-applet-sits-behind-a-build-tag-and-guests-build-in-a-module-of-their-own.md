# D50. Each applet sits behind a build tag, and guests build in a module of their own

Status: Decided. Amended by D76 for the tags and the module of the guests. Amended by D78 for a build by TinyGo, and by D80 for the browser build. Amended by D95 for the folder of the standalone binaries.

The maintainer asked on 2026-12-06 that each applet sits behind a build
tag, that one build holds them all, and that a build can also link in Go
programs such as `usql`. This decision holds the layout. The maintainer
accepted it on 2026-12-27.

## The rules

- The package `applet` holds the interface and the registry. Each applet,
  or each family of applets that shares code, is a package under
  `applets/`. Code that applets share, and that is not an applet, is under
  `applets/internal/`.
- `applets/cmd/<name>` holds the `main.go` of the standalone binary of
  each applet (D54).
- The folders `cmd`, `all` and `internal` under `applets/` are not
  applets. A test or a generator that takes each folder under `applets/`
  as an applet skips those three. No applet and no family of applets has
  one of those names.
- `applets/manifest.yaml` lists each applet with its tier, its tag, its
  reference, its notes on licenses and its size.
- `internal/cmd/appletgen` writes `applets/all` from the manifest: one file
  for each applet, with one blank import behind the line
  `//go:build applet_<name> || applets`. It also writes the list of every
  known name. Go has no tag that implies another, so the generator writes
  the `||`.
- `-tags applets` builds every applet whose milestone finished. An applet
  of tier Later or Out has no tag.
- A guest has the tag `guest_<name>`, and `-tags guests` builds them all.
- The guests build in the module `github.com/xo/hail/full`, with a
  `go.mod` of its own, so that the modules of a guest never enter the
  `go.mod` of hail. `go mod tidy` reads every tag, so a tag alone does not
  keep them out.
- The main function of hail moves into a package that `full` imports.
  `main.go` at the root calls it.

## Why

Gemini 3.1 Pro proposed the `||` of each tag with one tag for all. GPT-6
Astra proposed that a generated manifest, not hand-written files, holds the
list. The module of its own follows D40, which made `pattern` a module.
