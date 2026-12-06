# D53. An applet gives its help and its version as hail gives them

Status: Decided.

The maintainer decided on 2026-12-06 that an applet follows the pattern of
hail for its help and for `--version`. Before this decision, PLAN.md asked
about both.

## The rules

- A build without a tag gives the help that ox makes for an applet, with
  texts that hail writes in its own words. The options are the options of
  the reference, in the same order.
- The help texts of the reference programs are under the GPL. git never
  holds them, as D38 holds for the texts of bash. A tool beside
  `internal/cmd/gnutexts` asks each reference program for its texts, and
  writes them into files that git ignores. Those files have the line
  `//go:build gnuapplets`. Only a build with that tag gives them, and only
  under the name of the applet. The builds of a release have no tag.
- Started under the name of an applet, `--version` gives the version of the
  program that the applet is compatible with. Its first line is the first
  line of the reference, such as `cp (GNU coreutils) 9.12`, because scripts
  read that line to choose their flags. The lines after it name hail and its
  version, and not the copyright of the reference.
- Started in any other way, such as `hail --applet=cp --version`, it gives
  the version of hail and the release of the program that the applet is
  compatible with, as `hail --version` gives the release of bash.

## Why

D9 has `$BASH_VERSION` report the release of bash that hail follows, so
that a script that tests it gets those features. A script that tests
`cp --version` for "GNU" gets the flags of GNU in the same way. D38 keeps
the texts of GPL programs out of a release build, and the same reason holds
for coreutils, util-linux and iproute2. The tag `gnuapplets` is separate
from `gnubash`, so that a build can run the tests of one without the texts
of the other.

The first line has a known cost. GPT-6 Astra said in the review of
2026-12-06 that inventory tools and scanners of vulnerabilities read it.
They then report GNU coreutils 9.12, with the holes of GNU and without the
holes of hail. The maintainer kept the line on 2026-12-06.
