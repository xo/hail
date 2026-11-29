# D25. The answers of bash to the YAML cases are golden files

Status: Decided. Amends D8.

The maintainer decided on 2026-11-28 that the harness of the YAML cases of
brush compares hail with golden files, and does not run bash. A golden file
holds what the pinned bash answered to one case: its output, its errors, its
exit status, and the files that it left in its directory.

W3 found that 3,662 of the 3,865 cases record no output. brush runs bash
beside each of them, as an oracle. With golden files, every machine runs every
case, with no bash and no C compiler: Windows, the builds of TinyGo, and CI.

## How the files are made

A tool of hail runs each case under the release of bash that
[PORT.md](../PORT.md) pins, and writes the golden files. A person runs the tool
on Linux, with a bash built from the pinned archive, and commits the files.
Each golden file names the release of bash that wrote it. A test fails when a
golden file names another release than the pin, so a change of the pin records
every file again.

The tool runs each case as the harness of brush runs it: with no startup
files, in a new temporary directory, with the input and the arguments of the
case. It clears the environment and sets what the harness of brush sets, so
that a second run writes the same files.

W23 built the tool on 2026-11-28, as `internal/cmd/golden`. These details
were settled then:

- A golden file holds the answers to the cases of one YAML file, in the
  order of the file, so there are 122 files and not one file for each case.
- bash gets `bash` as `$0`, as the harness of brush starts it, so that an
  error says "bash: line 1:" and not the path of the build.
- A part that a case tells the harness to ignore, such as the errors, is not
  recorded, and the file names it as ignored. Such parts often change from
  run to run, such as the output of `time`.
- The target of a symbolic link is not recorded. The harness of brush
  compares only that the link is there.
- The tool runs each case twice. A part that differs between the two runs is
  marked as unstable, and a harness does not compare it.

## The license

D8 keeps every file of GNU bash out of the repository, because those files
are under the GPLv3. A golden file is output of bash, and not one of its files.
The maintainer decided that D8 does not forbid it. A golden file holds no
script of the tests of bash, so the scripts of `tests/*.tests` and their
`*.right` files are still fetched and never committed.

The maintainer chose this over two other answers: running a bash 5.3 that is
on the machine, and building bash 5.3 from the pinned archive for each run.
