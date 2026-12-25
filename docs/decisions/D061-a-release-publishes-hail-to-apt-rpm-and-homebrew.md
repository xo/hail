# D61. A release publishes hail to apt, rpm and Homebrew

Status: Decided. Amended by D85 for the draft release.

The maintainer decided on 2026-12-19 that hail has workflows that publish
each release to the apt and rpm repositories of xo and to the Homebrew tap
xo/homebrew-xo, as usql does. The workflows of hail copy those of xo/zuzu,
which made the design for repositories that the programs of xo share
(zuzu's D65).

## The rules

1. The workflow `Release` runs on a pushed tag `vX.Y.Z`. It builds
   `hail-VERSION-OS-ARCH.tar.bz2`, or `.zip` for windows, with the binary
   and `LICENSE`, and makes a draft release with the archives. A maintainer
   publishes it. Since 2026-12-26 the workflow publishes it (D85). The other workflows read only a published release, and
   find its archives by these names. Since 2026-12-20 the release also
   holds `hail-VERSION-darwin-universal.tar.bz2`, one binary for amd64 and
   arm64 (W161).
2. The workflows `APT`, `RPM` and `Homebrew` run every 12 hours, at the
   minutes 19, 29 and 9. Each one does nothing when its repository or the
   formula is at the version of the latest published release. A maintainer
   can also run each one by hand.
3. The apt repository is at `https://apt.xoxo.sh`, and the rpm repository
   is at `https://rpm.xoxo.sh/`. Each one is a bucket of Cloudflare R2 that
   the programs of xo other than usql share. A run writes and deletes only
   the packages of hail: the folder `pool/main/h/hail` of apt, and the rpm
   files whose names start with `hail-` and a digit. It never deletes a
   file of the index. It writes the index of every package in the bucket.
   The packages hold the releases on amd64 and arm64, and the last 3
   releases.
4. The packages and the index are signed with the key of the secret
   `APT_GPG_PRIVATE_KEY`, whose fingerprint is
   `676217B50889051349CA59A528421EF60123BBBF`. The workflow `APT` writes
   the public key as `hail.gpg`, and the workflow `RPM` writes it as
   `hail.asc`, with the file `hail.repo`.
5. A workflow checks that the binary of a package reports the version of
   the release in the first line of `hail --version`.
6. The formula `Formula/hail.rb` in the tap clones the tag, because Go
   writes the version into the binary from the tag of the checkout. The
   workflow `Homebrew` rewrites its lines `tag` and `revision` with the
   secret `HOMEBREW_TOKEN`.

A maintainer adds these secrets to the repository: `R2_ACCOUNT_ID`,
`R2_ACCESS_KEY_ID`, `R2_SECRET_ACCESS_KEY` and `R2_BUCKET` for apt,
`R2_RPM_ACCESS_KEY_ID`, `R2_RPM_SECRET_ACCESS_KEY` and `R2_RPM_BUCKET` for
rpm, `APT_GPG_PRIVATE_KEY` and `APT_GPG_PASSPHRASE`, and
`HOMEBREW_TOKEN`.

## Why

A user of Debian, Ubuntu, Fedora or macOS installs and updates hail with
the package manager of the system, and does not need Go. The workflows run
on a schedule, and not on the release event, because a release event that
does not arrive leaves a repository behind until the next release.

The workflows of usql assume that one program owns a bucket. A run there
deletes the packages of every other program, so hail copies the workflows
of zuzu, which own only their own files.

## What is left open

- A release builds hail without the applets. Whether the packages hold a
  build with `-tags applets` is open (D50).
- The package does not add `/usr/bin/hail` to `/etc/shells`, so `chsh`
  refuses it until a user adds it.
