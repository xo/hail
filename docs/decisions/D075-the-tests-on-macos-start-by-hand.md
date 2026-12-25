# D75. The tests on macOS start by hand

Status: Decided. Amends D17 and D30.

The maintainer decided on 2026-12-25 that macOS must not be able to fail the
CI of a project.

## The rules

- `.github/workflows/macos.yml` tests hail with Go on macOS. It runs only when
  a maintainer starts it.
- `test.yml` has no job on macOS. Its job `cross` builds and vets hail for
  macOS on amd64 and arm64, on Linux.
- Start `macos.yml` before a release.
- `release.yml` still joins the two builds for macOS on a runner for macOS.
- Both workflows use the runner `macos-15-intel`. The maintainer decided this
  on 2026-12-26, because GitHub is always short of runners for macOS on arm64.
  So no workflow runs the code for arm64. The job `cross` of `test.yml` builds
  and vets it on Linux.

## Why

GitHub often has no free runner for macOS. The job then ends without a start,
and the whole run fails. On 2026-12-25 the release of v0.2.1 failed this way,
because no runner joined the two builds for macOS. `continue-on-error` does not
help, because it does not cover a job that never starts.
