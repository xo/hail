# D38. The texts of the help of GNU bash are only in a build with the tag gnubash

Status: Decided.

The maintainer decided on 2026-11-30 that hail gives the texts of the help
of GNU bash only in a build with the build tag `gnubash`, and only under
the names `bash` and `sh`. Any other build, and any other name, gives the
help of hail.

## Why

hail is under the MIT license. The texts of `help` and of `--help` in bash
are under the GPL, version 3 or later. A binary that holds them carries the
terms of the GPL. The YAML cases and the tests of bash compare these texts,
so a build that runs them needs the texts.

## The rules

- git never holds the texts. `internal/cmd/gnutexts` asks a built bash 5.3
  for them, and writes `gnu_texts.go` and `interp/gnu_texts.go`, which git
  ignores. D8 keeps the tests of bash out of git for the same reason.
- Each of the two files has the line `//go:build gnubash`. A build without
  the tag holds no text of bash. The builds of a release have no tag.
- A build with the tag and without the two files fails, and the error
  names `gnuTextsGenerated`.
- Under the names `bash` and `sh`, a build with the tag gives the texts of
  bash for `--help`, for the usage after an option that the shell does not
  take, for `help`, and for `--help` of a builtin.
- Any other build, or the name `hail`, gives the help that ox makes from
  the options for `--help` and after a wrong option. `help` and `--help` of
  a builtin give the short texts of hail, one line for each builtin.
- The code that lays out the texts, a port of `help.def` of bash, is in
  every build. Its tests use texts of their own, so they run without the
  tag.

CONTRIBUTING.md says how to write the texts and build with the tag. CI
builds the pinned bash 5.3 to write them, in the job `gnubash`.
