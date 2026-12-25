# D85. A pushed tag publishes the release

Status: Decided. Amends D61 for the draft release.

The maintainer decided on 2026-12-26 that the workflow `Release` publishes
the release of a pushed tag. Before, it made a draft, and a maintainer
published the draft on GitHub.

## The rules

1. A push of a tag `vX.Y.Z` publishes the release. So the approval of the
   push is the approval of the release.
2. The workflow publishes only when each build passed and each archive is
   there. If a build fails, there is no release.
3. The message of the tag holds the notes. GitHub adds its list of changes
   after them.
4. A version with a `-`, such as `v0.4.0-rc1`, is a prerelease. `APT`, `RPM`
   and `Homebrew` leave it out.
5. A tag that is on GitHub does not move, because the module proxy of Go can
   hold it. If the workflow of a tag fails and a new run cannot pass, the fix
   goes into the next version. The first such tag is `v0.3.0`, which has no
   release.

## What does not change

`APT`, `RPM` and `Homebrew` run on their schedule, and not on the event of a
release. A release that a workflow publishes with its own token starts no
other workflow, so they do not wait for one.
