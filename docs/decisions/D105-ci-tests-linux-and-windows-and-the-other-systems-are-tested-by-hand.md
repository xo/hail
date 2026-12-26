# D105. CI tests Linux and Windows, and the other systems are tested by hand

Status: Decided. Amended by D96.

The maintainer asked on 2026-12-26 that tmux is tested as hail is. This
follows D17 and D75:

- `test.yml` runs the tests on Linux on amd64 and arm64, and on Windows. It
  builds and vets the code for macOS, the BSDs and the other targets on Linux.
  That proves only that the code compiles there. It also runs the regression
  scripts on Linux on amd64 (D104).
- `macos.yml` tests macOS on amd64. A maintainer starts it by hand, because
  GitHub often has no free runner of macOS. No test runs on Apple silicon.
- The BSDs and Windows are also tested in virtual machines, as `docs/VMS.md`
  of hail describes. The maintainer
  decided on 2026-12-26 that tmux shares the machines of hail. Agree each use
  with the hail session first (W275 in `docs/BACKLOG.md`).
- Every build has `CGO_ENABLED=0`. Only the race detector uses cgo.
