# D51. GNU on Linux amd64 is the reference for every applet, through golden files

Status: Decided. Amended by D58 for hail nano, by D73 for dmesg on two BSD systems, by D81 for wget, by D82 for ar, cpio and more on a terminal, and on 2026-12-11 for commands that GNU does not have.

The maintainer asked on 2026-12-06 that an applet behaves as the command
does on Linux, and that tests run on Linux, FreeBSD, Windows, macOS, NetBSD
and OpenBSD. This decision holds the reference and the tests. The
maintainer accepted it on 2026-12-27.

## The rules

hail does not copy only GNU programs. GNU is the reference where its
program is the one that most people use for a command, as it is for most
of coreutils, findutils and diffutils. The maintainer stated this on
2026-12-11.

- The reference of an applet is the GNU program on Linux on amd64, built
  from source at a pinned release, as CI builds bash 5.3. A patch of a
  distribution is not the reference.
- A command that GNU does not have takes the program that the manifest of
  D50 names: util-linux, procps-ng, psmisc, iproute2, findutils, grep,
  diffutils, tar, gzip, debianutils, dos2unix or vim.
- Where two programs of a command are common, the reference is the program
  that Arch Linux installs for that command. The maintainer decided this
  on 2026-12-06. On that date Arch gave GNU which 2.25 for `which`,
  openbsd-netcat 1.239 for `nc`, GNU inetutils 2.8 for `hostname`, and
  iputils 20250605 for `ping`. Arch has no other package of netcat.
- A command that none of these projects has takes the program that most
  people use for that command, at a pinned release or commit. The
  maintainer decided this on 2026-12-11. `icdiff` follows the Python
  program of jeffkaufman/icdiff, and `z` follows `z.sh` of rupa/z. The
  manifest of D50 names the program and its release or commit.
  `appletgolden` records its answers into golden files, as for a GNU
  program. Its source is fetched outside the repository and never
  committed. The rule below on the code that an applet can read holds for
  it too.
- On every system, an applet gives what the reference gives on Linux, as
  D43 holds for hail. What the kernel gives stays as the kernel gives it.
- The cases are YAML files under `testdata/applets`, written for hail. A
  case gives the arguments, the input, the environment and a tree of files,
  and records the output, the standard error, the status and the tree after
  the run.
- A tool records the answers of the reference on Linux into golden files,
  which git holds, as D25 holds the answers of bash.
- Each case runs on the file system in memory under Go, TinyGo and the
  WebAssembly builds, and on a real directory through a link to hail.
- No applet ports code of a GNU program. The maintainer decided this on
  2026-12-06. Code to read comes from projects under the MIT or a BSD
  license, and the GNU programs only give the answers to compare.
- Each applet has a test suite that covers it well, beyond the cases of
  hail. The suites of GNU coreutils, BusyBox and toybox, and the suite of
  the reference of each other applet, such as util-linux or iproute2, are
  fetched at test time and never committed, as D8 and D42 hold. They run
  with links to hail first on `PATH`. The manifest of D50 names the suite of
  each applet.
- The existing tests of hail also test the applets: the YAML cases, the
  tests of GNU bash and the suites of D42 run with a build that holds every
  applet, with links to it first on `PATH`, so that the commands that their
  scripts call are applets.
- Every run of a binary of hail goes through `contrib/contain.sh`.
- A reference can be pinned at a commit after its release, when a
  maintainer decides so. The maintainer decided on 2026-12-10 that `file`
  follows file at commit 43504829, after 5.48, which magic v0.10.3 follows.
  On 2026-12-15 the maintainer moved it to commit 10b79dc6, which magic
  v0.10.4 follows. On 2026-12-25 it moved to commit 30349adc, which magic
  v0.12.0 follows.
  The manifest gives the commit beside the release, and the version of the
  applet names it. The reference prints the version of its release, so
  `appletgolden` records it only with `-commit`, which names the commit.

## Why

The golden files let every VM run every case without the GNU programs.
GNU tools installed on FreeBSD or macOS run on another C library and
another kernel, so they are not the reference there. GPT-6 Astra and
Gemini 3.1 Pro both proposed the golden files and the fetched suites.
uutils, a port of coreutils in Rust, measures itself with the suite of GNU
in the same way.
