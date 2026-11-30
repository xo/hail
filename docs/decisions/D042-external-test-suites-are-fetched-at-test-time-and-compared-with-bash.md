# D42. External test suites are fetched at test time, and compared with bash

Status: Decided.

The maintainer decided on 2026-11-30 that hail is also measured with the
test suites of other projects: the spec tests of Oils, the POSIX suites of
yash, smoosh and modernish, and the test suites of three real programs,
bats-core, bash-completion and git. The maintainer asked that no file of
them enter the repository, so that the license of hail stays clean, as
D8 keeps the tests of GNU bash out.

## The rules

- Scripts fetch each suite at a pinned release or commit into a folder
  outside the repository, `/var/tmp/hail-suites` by default:
  `contrib/fetch-oils.sh`, `contrib/fetch-posix-suites.sh` and
  `contrib/fetch-programs.sh`. The pins are in Go, and a test fails when a
  script and the Go code disagree. `go test ./...` fetches nothing.
- `internal/cmd/compat` runs each suite with a flag of its own:
  `--oils-specs`, `--yash-tests`, `--smoosh-tests`, `--modernish` and
  `--program`. It runs each case under the pinned bash 5.3 and under the
  shell of `--shell`, and compares the two. bash is the reference (D34).
  The expectations of a suite only label its cases.
- The tool replaces the texts that change from run to run, such as the
  paths of temporary folders and process IDs, before it compares. Each
  normalization is in CONTRIBUTING.md.
- Only the cases that apply to bash run. The files of YSH in Oils, the tests
  of yash for its own features, and the files that Oils marks disabled are
  left out, and the tool prints their names.
- The licenses are those of the suites: Oils Apache 2.0, yash GPL-2.0 or
  later, smoosh MIT, modernish ISC, bats-core MIT, bash-completion GPL-2.0
  or later, and git GPL-2.0.

CONTRIBUTING.md says how to fetch and run each suite.
