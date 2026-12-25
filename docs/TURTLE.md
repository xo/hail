# hail and turtle

charmbracelet/turtle is a set of Unix programs in Go, for Linux, macOS, Windows,
Android and the BSD systems. hail is a shell that also holds such programs, its
applets. This document compares the two. The maintainer asked for it on
2026-12-25.

The comparison uses turtle at commit `7b136b37`, which is the release v0.4.0 of
its module `coreutils`, and hail at commit `dcbe7c9`. "Before" in a table is
hail at that commit, and "after" is hail with the fixes that came out of the
comparison. GNU is the reference of each applet (D51), at the releases that
`applets/manifest.yaml` pins. All measurements ran on 2026-12-25 on Linux on
amd64, with Go 1.27.5. The computer has 16 CPUs.

## What each project is

| | hail | turtle |
| --- | --- | --- |
| Kind | A shell that replaces bash, with more than 260 applets | 106 programs and a Go library, without a shell |
| License | The MIT License | Apache-2.0 |
| Aim | An applet gives the answers of GNU, or of the reference that D51 names | Vast coverage of the POSIX and GNU specifications. `coreutils/DEVIATIONS.md` of turtle lists where it differs |
| One binary | `hail` | `turtlebox` |
| Use in a Go program | The packages `interp`, `applet`, `applets/...` and `vfs` | The modules `coreutils`, `fsx` and `shcoreutils` |
| WebAssembly | Releases for WASI and for a browser | `turtlebox` compiles for `wasip1` and `js`. There is no release |
| TinyGo | Linux and WebAssembly. Outside a browser, a build by TinyGo has no `curl` and no `wget`, because it has no HTTPS (D78, D80) | Not a goal of turtle, and not measured |

hail has every program of turtle. At commit `dcbe7c9` it lacked `bc`, `gzcat`
and `shasum`, and it got them on the same day. hail also has more than 150
programs that turtle lacks. Some of them are `awk`, `ssh`, `curl`, `jq`,
`less`, `ps`, `python3` and `perl`.

## The tests of turtle under hail

`internal/turtle` runs the cases of the tests of turtle under the applets of
hail. "Running the tests of turtle" in [CONTRIBUTING.md](../CONTRIBUTING.md)
says how to repeat it. The tests of turtle ran in a container, and a recorder
wrote the input and the answer of each run of a program. 14,967 runs gave 12,193
different cases. The column Before is commit `dcbe7c9`, which lacked `bc`,
`gzcat` and `shasum`. The column After has their 445 cases too.
Its references are GNU coreutils 9.13, and those of the column Before 9.12.

| | Before | After |
| --- | --- | --- |
| hail gives the answer that the test of turtle expects | 7,058 of 9,684 | 7,552 of 10,120 |
| hail gives the answer of GNU | 8,882 of 9,748 | 9,643 of 10,159 |
| turtle gives the answer of GNU | 7,028 of 9,748 | 7,379 of 10,159 |
| hail agrees with both | 6,776 | 7,351 |
| hail agrees with neither | 654 | 433 |

Read the numbers with these limits:

- An answer agrees when the standard output, the error output, the status and
  the files all agree. In about half of the cases where turtle differs from GNU,
  only the text of an error, the number of the status or the text of the help
  differs. turtle chooses its own texts there, so such a case is not a fault of
  turtle.
- The tests of turtle hold the cases that its authors thought of. They do not
  show how often a script meets a difference.
- Where turtle and GNU differ, GNU decides for hail (D51).

A recorder sees every run of a program, so the cases also come from the tests of
turtle that do not use its table of cases, `testutil.Case`. 1,743 cases do not
run under hail, because their input is Go code and not data. 351 of them are a
reader of the tests of `grep` that stops, and 314 are one that fails. 143 hold a
file that is not regular, and 60 wait for a clock of the test. The others are a
context that ends, a writer that fails, or a file system of the test. The tests
of the packages of turtle that run no program, such as `fsx`, are not in the
count.

The cases and the comparison of the options led to changes in 45 applets. Each
change has a case of its own in `testdata/applets`, with the answer of the
reference, or a unit test. The largest groups were the messages of `cmp`, the
formats of `stat`, the binary files of `grep`, the folders of `diff` and the
options of `unzip` and `zip`. One fault was a risk for the user. `chown -R`,
`chgrp -R` and `chmod -R` with `--preserve-root` refused `/`, but followed a
symbolic link to `/`.

### What is left

hail differs from the reference in 520 cases.
`internal/turtle/testdata/known.yaml` names each one. The table of the programs
uses the word in the first column.

| Word | Cases | Reason |
| --- | --- | --- |
| help | 234 | hail writes its own texts for `--help` and `--version` |
| bytes | 87 | The compressed bytes differ, and D63 allows it |
| machine | 46 | The answer holds the name, the clock, the devices or the terminal of the machine |
| order | 40 | GNU lists a folder in the order of the file system, and hail in the order of the names |
| usage | 28 | After a wrong option, the reference writes its whole help |
| scope | 18 | `patch` reads unified diffs only, as "patch" in [APPLETS.md](APPLETS.md) says |
| slips | 15 | The reference reads past an error, or prints a number that the input does not hold |
| rights | 11 | The reference ran as a user without rights in the container |
| archives | 7 | The texts for a damaged archive, and options of split archives |
| matching | 6 | `grep -i` with the Kelvin sign, and `\b` beside bytes that are not text |
| which | 6 | GNU `which` goes on after an option that it does not know |
| memory | 5 | `uudecode` writes memory that it did not set |
| words | 4 | The same error in other words |
| random | 4 | The answer is random |
| limits | 3 | `shuf` of GNU asks for more memory than there is |
| names | 3 | A file system in memory has no limit for a name |
| errno | 2 | The reference adds the text of an earlier error |
| shell | 1 | The run in memory has no shell |

### Each program

The two numbers of a cell are before and after the fixes. A program that hail
lacked before has a `-`. The host that recorded the answers had no `gzcat`.

| Program | Cases | Not run | hail as turtle, before and after | hail as GNU, before and after | turtle as GNU | What is left |
| --- | --- | --- | --- | --- | --- | --- |
| `b2sum` | 123 | 6 | 88, 89 of 117 | 114, 115 of 117 | 89 of 117 | help 2 |
| `base32` | 90 | 6 | 63, 63 of 84 | 82, 82 of 84 | 63 of 84 | help 2 |
| `base64` | 87 | 6 | 63, 63 of 81 | 79, 79 of 81 | 63 of 81 | help 2 |
| `basename` | 71 | 1 | 56, 56 of 70 | 68, 68 of 70 | 56 of 70 | help 2 |
| `bc` | 397 | 9 | -, 313 of 388 | -, 367 of 374 | 305 of 374 | slips 3, help 2, usage 2 |
| `cat` | 75 | 9 | 56, 56 of 66 | 64, 64 of 66 | 56 of 66 | help 2 |
| `chgrp` | 85 | 2 | 27, 27 of 83 | 78, 79 of 83 | 26 of 83 | help 2, rights 2 |
| `chmod` | 110 | 0 | 84, 88 of 110 | 95, 100 of 103 | 87 of 103 | help 2, rights 1 |
| `chown` | 129 | 5 | 48, 48 of 124 | 109, 117 of 121 | 46 of 121 | help 2, rights 2 |
| `cksum` | 76 | 8 | 64, 64 of 68 | 66, 66 of 68 | 64 of 68 | help 2 |
| `cmp` | 152 | 5 | 99, 136 of 147 | 105, 142 of 147 | 136 of 147 | help 4, slips 1 |
| `comm` | 53 | 4 | 38, 38 of 49 | 47, 47 of 49 | 38 of 49 | help 2 |
| `compress` | 25 | 2 | 2, 2 of 23 | 5, 5 of 23 | 2 of 23 | usage 16, help 2 |
| `cp` | 179 | 9 | 78, 85 of 170 | 163, 165 of 168 | 85 of 168 | help 2, machine 1 |
| `csplit` | 58 | 3 | 45, 45 of 55 | 52, 52 of 55 | 45 of 55 | help 2, words 1 |
| `cut` | 126 | 4 | 95, 94 of 122 | 119, 120 of 122 | 94 of 122 | help 2 |
| `date` | 111 | 2 | 98, 98 of 109 | 60, 60 of 62 | 57 of 62 | help 2 |
| `dd` | 109 | 22 | 75, 77 of 87 | 16, 20 of 23 | 20 of 23 | help 3 |
| `diff` | 181 | 3 | 154, 150 of 178 | 148, 174 of 177 | 150 of 177 | help 3 |
| `dirname` | 46 | 2 | 35, 35 of 44 | 42, 42 of 44 | 35 of 44 | help 2 |
| `du` | 88 | 17 | 21, 22 of 71 | 65, 69 of 71 | 22 of 71 | help 2 |
| `echo` | 51 | 1 | 50, 50 of 50 | 50, 50 of 50 | 50 of 50 | - |
| `env` | 70 | 3 | 9, 9 of 29 | 55, 64 of 66 | 9 of 66 | help 2 |
| `expand` | 70 | 4 | 51, 50 of 66 | 63, 64 of 66 | 50 of 66 | help 2 |
| `expr` | 169 | 2 | 155, 155 of 167 | 165, 165 of 167 | 155 of 167 | help 2 |
| `false` | 6 | 0 | 4, 4 of 6 | 4, 4 of 6 | 4 of 6 | help 2 |
| `find` | 276 | 25 | 170, 178 of 238 | 169, 192 of 235 | 147 of 235 | order 34, rights 3, slips 3, help 2, machine 1 |
| `fmt` | 149 | 6 | 134, 134 of 143 | 141, 141 of 143 | 134 of 143 | help 2 |
| `fold` | 57 | 4 | 43, 43 of 53 | 51, 51 of 53 | 43 of 53 | help 2 |
| `grep` | 2276 | 1031 | 1054, 1081 of 1245 | 1162, 1231 of 1245 | 1070 of 1245 | matching 6, order 5, help 3 |
| `gunzip` | 29 | 0 | 19, 19 of 29 | 23, 23 of 29 | 19 of 29 | help 5, words 1 |
| `gzcat` | 7 | 0 | -, 2 of 7 | - | - | - |
| `gzip` | 69 | 2 | 14, 14 of 67 | 19, 19 of 67 | 14 of 67 | bytes 41, help 4, words 1, slips 1, names 1 |
| `head` | 142 | 10 | 114, 114 of 132 | 130, 130 of 132 | 114 of 132 | help 2 |
| `id` | 38 | 2 | 15, 15 of 36 | 33, 33 of 36 | 15 of 36 | help 2, errno 1 |
| `install` | 102 | 3 | 68, 69 of 99 | 88, 96 of 98 | 69 of 98 | help 2 |
| `join` | 68 | 5 | 59, 59 of 63 | 59, 60 of 63 | 59 of 63 | help 2, errno 1 |
| `link` | 18 | 0 | 9, 9 of 18 | 16, 16 of 18 | 9 of 18 | help 2 |
| `ln` | 94 | 1 | 56, 56 of 93 | 88, 91 of 93 | 56 of 93 | help 2 |
| `logname` | 10 | 2 | 5, 5 of 8 | 6, 6 of 8 | 5 of 8 | help 2 |
| `look` | 995 | 5 | 846, 846 of 990 | 988, 988 of 990 | 846 of 990 | help 2 |
| `ls` | 308 | 24 | 160, 159 of 284 | 262, 263 of 278 | 159 of 278 | machine 13, help 2 |
| `md5sum` | 8 | 0 | 6, 6 of 8 | 6, 6 of 8 | 6 of 8 | help 2 |
| `mkdir` | 53 | 1 | 43, 43 of 52 | 50, 50 of 52 | 43 of 52 | help 2 |
| `mktemp` | 52 | 1 | 15, 15 of 51 | 19, 19 of 21 | 14 of 21 | help 2 |
| `mv` | 110 | 11 | 51, 57 of 99 | 93, 97 of 99 | 57 of 99 | help 2 |
| `nice` | 43 | 2 | 0, 0 of 3 | 35, 35 of 41 | 0 of 41 | help 3, rights 3 |
| `nl` | 78 | 4 | 54, 54 of 74 | 72, 72 of 74 | 54 of 74 | help 2 |
| `nohup` | 26 | 3 | 0, 0 of 2 | 11, 17 of 20 | 0 of 20 | help 3 |
| `nproc` | 28 | 2 | 5, 5 of 26 | 24, 24 of 26 | 5 of 26 | help 2 |
| `numfmt` | 320 | 2 | 300, 306 of 318 | 300, 311 of 313 | 306 of 313 | help 2 |
| `od` | 135 | 4 | 96, 100 of 131 | 114, 123 of 131 | 98 of 131 | slips 6, help 2 |
| `paste` | 77 | 6 | 64, 64 of 71 | 69, 69 of 71 | 64 of 71 | help 2 |
| `patch` | 66 | 2 | 6, 6 of 64 | 44, 44 of 64 | 4 of 64 | scope 18, help 2 |
| `pr` | 170 | 4 | 154, 155 of 166 | 161, 164 of 166 | 155 of 166 | help 2 |
| `printenv` | 36 | 5 | 17, 18 of 31 | 28, 29 of 31 | 18 of 31 | help 2 |
| `printf` | 110 | 1 | 94, 95 of 109 | 106, 108 of 108 | 94 of 108 | - |
| `pwd` | 30 | 18 | 0, 0 of 12 | 9, 9 of 11 | 0 of 11 | help 2 |
| `readlink` | 47 | 1 | 30, 32 of 46 | 42, 44 of 46 | 32 of 46 | help 2 |
| `realpath` | 95 | 0 | 35, 36 of 95 | 86, 93 of 95 | 36 of 95 | help 2 |
| `rm` | 72 | 1 | 59, 60 of 71 | 62, 69 of 71 | 60 of 71 | help 2 |
| `rmdir` | 33 | 1 | 26, 26 of 32 | 30, 30 of 32 | 26 of 32 | help 2 |
| `sed` | 449 | 7 | 335, 334 of 442 | 429, 432 of 442 | 334 of 442 | usage 7, help 2, shell 1 |
| `seq` | 81 | 3 | 67, 68 of 78 | 71, 74 of 77 | 68 of 77 | help 3 |
| `sha1sum` | 8 | 0 | 6, 6 of 8 | 6, 6 of 8 | 6 of 8 | help 2 |
| `sha224sum` | 8 | 0 | 6, 6 of 8 | 6, 6 of 8 | 6 of 8 | help 2 |
| `sha256sum` | 8 | 0 | 6, 6 of 8 | 6, 6 of 8 | 6 of 8 | help 2 |
| `sha384sum` | 8 | 0 | 6, 6 of 8 | 6, 6 of 8 | 6 of 8 | help 2 |
| `sha512sum` | 8 | 0 | 6, 6 of 8 | 6, 6 of 8 | 6 of 8 | help 2 |
| `shasum` | 41 | 0 | -, 34 of 41 | -, 37 of 41 | 34 of 41 | help 4 |
| `shuf` | 102 | 5 | 41, 43 of 97 | 69, 69 of 74 | 44 of 74 | limits 3, help 2, random 2 |
| `sleep` | 35 | 5 | 20, 20 of 30 | 14, 14 of 16 | 6 of 16 | help 2 |
| `sort` | 166 | 7 | 143, 146 of 159 | 147, 150 of 152 | 144 of 152 | help 2, random 2 |
| `split` | 202 | 4 | 171, 171 of 198 | 194, 195 of 198 | 172 of 198 | help 2, names 1 |
| `stat` | 145 | 1 | 73, 102 of 144 | 89, 123 of 133 | 100 of 133 | machine 7, help 3 |
| `strings` | 21 | 2 | 8, 8 of 19 | 16, 16 of 19 | 8 of 19 | help 2, usage 1 |
| `sum` | 60 | 9 | 47, 47 of 51 | 49, 49 of 51 | 47 of 51 | help 2 |
| `sync` | 24 | 2 | 16, 16 of 22 | 20, 20 of 22 | 16 of 22 | help 2 |
| `tac` | 83 | 5 | 56, 56 of 78 | 76, 76 of 78 | 56 of 78 | help 2 |
| `tail` | 198 | 45 | 106, 106 of 153 | 150, 150 of 152 | 106 of 152 | help 2 |
| `tar` | 102 | 6 | 33, 33 of 96 | 69, 81 of 95 | 33 of 95 | machine 6, archives 3, help 2, bytes 2, order 1 |
| `tee` | 66 | 19 | 34, 37 of 47 | 42, 45 of 47 | 37 of 47 | help 2 |
| `test` | 140 | 137 | 2, 2 of 3 | 3, 3 of 3 | 2 of 3 | - |
| `time` | 90 | 2 | 0, 0 of 3 | 43, 55 of 64 | 0 of 64 | machine 6, help 3 |
| `timeout` | 46 | 31 | 0, 0 of 15 | 13, 13 of 15 | 0 of 15 | help 2 |
| `touch` | 82 | 1 | 67, 67 of 81 | 79, 79 of 81 | 67 of 81 | help 2 |
| `tr` | 77 | 3 | 61, 61 of 74 | 71, 72 of 74 | 61 of 74 | help 2 |
| `true` | 6 | 0 | 4, 4 of 6 | 4, 4 of 6 | 4 of 6 | help 2 |
| `truncate` | 80 | 16 | 48, 48 of 64 | 61, 62 of 64 | 48 of 64 | help 2 |
| `tsort` | 60 | 10 | 41, 41 of 50 | 48, 48 of 50 | 41 of 50 | help 2 |
| `tty` | 18 | 5 | 10, 10 of 13 | 11, 11 of 13 | 10 of 13 | help 2 |
| `uname` | 42 | 2 | 9, 9 of 40 | 28, 28 of 40 | 9 of 40 | machine 9, help 3 |
| `uncompress` | 12 | 0 | 3, 3 of 12 | 7, 7 of 12 | 3 of 12 | help 4, usage 1 |
| `unexpand` | 72 | 4 | 55, 56 of 68 | 65, 66 of 68 | 56 of 68 | help 2 |
| `uniq` | 108 | 6 | 82, 83 of 102 | 99, 100 of 102 | 83 of 102 | help 2 |
| `unlink` | 18 | 0 | 11, 11 of 18 | 16, 16 of 18 | 11 of 18 | help 2 |
| `unzip` | 54 | 1 | 7, 8 of 53 | 32, 46 of 53 | 8 of 53 | help 4, archives 2, names 1 |
| `uudecode` | 48 | 4 | 18, 18 of 44 | 37, 37 of 44 | 18 of 44 | memory 5, help 2 |
| `uuencode` | 34 | 5 | 18, 18 of 29 | 27, 27 of 29 | 18 of 29 | help 2 |
| `wc` | 95 | 6 | 35, 35 of 89 | 86, 87 of 89 | 35 of 89 | help 2 |
| `which` | 64 | 24 | 11, 11 of 40 | 29, 29 of 40 | 14 of 40 | which 6, help 4, usage 1 |
| `whoami` | 12 | 2 | 4, 4 of 10 | 8, 8 of 10 | 4 of 10 | help 2 |
| `xargs` | 156 | 18 | 0, 0 of 3 | 123, 132 of 138 | 0 of 138 | machine 3, help 2, slips 1 |
| `yes` | 18 | 16 | 0, 0 of 2 | 0, 0 of 2 | 0 of 2 | help 2 |
| `zcat` | 13 | 0 | 8, 8 of 13 | 7, 7 of 13 | 8 of 13 | help 5, words 1 |
| `zip` | 69 | 6 | 5, 6 of 63 | 10, 12 of 63 | 6 of 63 | bytes 44, help 5, archives 2 |
| All | 12193 | 1743 | 7058, 7552 of 10120 | 8882, 9643 of 10159 | 7379 of 10159 | 520 |

## The cases of hail under turtle

The other direction ran once, at commit `dcbe7c9`. The cases of hail under
`testdata/applets` for the shared programs hold answers of GNU. hail passed
6,163 of them and failed 2. `turtlebox` passed 2,891 and failed 3,274:

- 1,567 differ only in the text of an error or in the status.
- 504 use an option that turtle does not have.
- 1,161 give another output or other files.
- 37 end with an error where GNU succeeds, for another reason.
- 5 are the texts of `--help` and `--version`.

These cases favor hail, because hail was written against them.

## Options

A comparison of the help of each shared program and of the option tables gave
the options that turtle has and hail lacked. hail now has these:

- `diff -D` and `--ifdef`.
- `unzip -c`, `-z`, `-f`, `-u` and `-C`, and the answer that gives a member a
  new name.
- `zip -i`, `-z`, `-v`, `-X`, `-g` and `-n`, and `-u` and `-f` without names.
- `tar -w`, `-n` and `-o`.
- `gzip -V`, and numbers in octal and hexadecimal in `cmp`.

hail has no context diffs and no `-b`, `-c`, `-o` and `-r` in `patch`, because
the maintainer chose the scope of toybox. It also lacks
`timeout -f` and `-p` as turtle reads them, `tail -r`, `tr -u` and
`sed --extended-regexp`. The GNU programs refuse these or read them in another
way.

turtle lacks, for example, the format of `compress` itself (LZW), `cksum -c`,
`grep -P` and back references in `grep`, numbers of more than 64 bits in `expr`,
`ls --color`, and the options for a backup in `cp`. In turtle, `nice` and
`nohup` do not change the process that they start.

## Links

Both make links to their binary, one for each program:

| | hail | turtlebox |
| --- | --- | --- |
| List the programs | `hail --list-applets` | `turtlebox --list` |
| Make the links | `hail --install-links=DIR` | `turtlebox --install [DIR]` |
| Remove them | `hail --remove-links=DIR` | `turtlebox --uninstall [DIR]` |
| Replace a file that is there | Never | With `-f` |
| Default folder | None | The folder of `turtlebox` |

`xargs`, `env` and `find -exec` of `turtlebox` run the programs of turtle first,
and need no link. hail runs the file that it finds on `PATH`. Under the name
`hail`, it runs an applet when `PATH` has no program of the name (D48, D76).

## Use in a Go program

Both can run a program inside a Go process with its own files, streams, folder,
environment and umask, and both have a file system in memory. Neither changes
the state of the process.

| | hail | turtle |
| --- | --- | --- |
| Run one program | `Command.Run` with an `applet.Invocation` | `coreutils.Runtime` |
| File system | `vfs.Namespace`, with `vfs.Mem` in memory | `fsx.FS`, with files of the system, below one folder, in memory, and to read only |
| Clock and users | `applet.Host` | `Runtime.Clock`. The users come from the host |
| Children | `applet.Runner` | `Runtime.Exec` |
| A shell | `interp`, a bash with functions, arrays and jobs | None. `shcoreutils` adds the programs to the interpreter of `mvdan/sh` |
| Modules that it needs | One module holds everything, with 25 direct requirements | `coreutils` needs only `fsx` |
| `sort` in memory, binary | 6,258,848 bytes from 198 packages | 1,949,856 bytes from 82 packages |

The last row is a program that sorts two lines in a file system in memory,
built with `-trimpath -ldflags="-s -w"`. turtle is the smaller choice for a Go
program that needs only the common programs. Its modules are small and carry
versions of their own. The packages of hail exist to build hail, and hail makes
no promise about their API.

## Systems

| System | hail, release | turtle, release |
| --- | --- | --- |
| Linux | amd64, arm64 | 386, amd64, arm64 |
| macOS | amd64, arm64 | amd64, arm64 |
| Windows | amd64, arm64 | 386, amd64, arm64 |
| FreeBSD | amd64 | 386, amd64, arm64 |
| NetBSD | amd64 | 386, amd64, arm64 |
| OpenBSD | None | 386, amd64, arm64 |
| Android | None | arm64 |
| WebAssembly | WASI 0.1, WASI 0.2, browser | None |

hail also compiles for the other pairs of this table, with no cgo. Before the
comparison, Windows on 386 did not compile. hail also compiles for Linux on arm
and riscv64, FreeBSD and NetBSD on arm, and DragonFly BSD on amd64. It does not
compile for illumos, Solaris, AIX and Plan 9. On illumos and Solaris, the
package `proc` uses calls that the system does not have. No test runs hail on a
pair without a release, except OpenBSD on amd64, which a VM tests
([VMS.md](VMS.md)). CI builds and vets five of these pairs: Linux and Windows on
386, FreeBSD and Android on arm64, and OpenBSD on amd64.

On Windows, both run without a layer such as Cygwin. The tests of hail run on
Windows in CI. This comparison ran nothing on Windows.

## Size

Each binary is for Linux on amd64, built with `CGO_ENABLED=0 go build -trimpath
-ldflags="-s -w"`:

| Binary | MB |
| --- | --- |
| hail with every applet | 90.2 |
| hail without Python and Perl | 34.3 |
| hail with only the programs that turtle has | 17.3 |
| hail without applets, the shell alone | 12.3 |
| `turtlebox`, with no shell | 6.7 |

The rows of hail are the state of 2026-12-25, with the fixes and the new
programs. The programs of turtle add 5.0 MB to the shell.

## Speed

`contrib/bench-turtle.sh` makes the inputs and runs each command in a container.
The table gives the shortest of 5 runs, in milliseconds. The start-up is the
shortest of 20 runs. The measurement ran three times, and the numbers of one
program differed by up to a third between the runs. So a small difference says
nothing. hail is here the build with the fixes, before it got `bc`, `gzcat` and
`shasum`.

| Command | GNU | hail | turtlebox |
| --- | --- | --- | --- |
| start-up: `true` | 1 | 6 | 3 |
| `cat`, 100 MB | 99 | 110 | 98 |
| `wc`, 100 MB | 426 | 513 | 161 other |
| `wc -l`, 100 MB | 36 | 43 | 38 |
| `sort`, 20 MB | 172 | 205 | 588 |
| `sort -n`, 2 million numbers | 835 | 1085 | 6369 |
| `uniq -c`, 20 MB | 113 | 229 | 200 |
| `grep` for a word, 100 MB | 172 | 265 | 133 |
| `grep -E '^[a-f]+.*xyz$'`, 100 MB | 173 | 1281 | 112 |
| `sed s/ab/X/g`, 20 MB | 143 | 383 | 249 |
| `cut -d, -f2`, 1.5 million lines | 149 | 220 | 783 |
| `tr a-z A-Z`, 100 MB | 177 | 390 | 4653 |
| `sha256sum`, 100 MB | 417 | 481 | 438 |
| `md5sum`, 100 MB | 219 | 218 | 238 |
| `base64`, 100 MB | 272 | 387 | 351 |
| `gzip`, 20 MB | 1147 | 785 other | 875 other |
| `gunzip`, 20 MB | 219 | 455 | 372 |
| `tail -n 1000000`, 100 MB | 99 | 118 | 119 |
| `od`, 20 MB | 2768 | 2008 | 1200 |
| `seq 10000000` | 101 | 539 | 1516 |
| `find -name '1*'`, 20,000 files | 13 | 32 | 33 |
| `du -s`, 20,000 files | 32 | 64 | 73 other |
| `tar -c`, 20,000 files | 157 | 442 other | 386 other |
| `diff`, 20 MB, one line differs | 44 | 259 | 416 |

"other" marks an output that differs from that of GNU. The compressed bytes of
`gzip` differ, and both read back to the same file. `tar` stores a folder in the
order of the names in hail. `wc` of turtle writes its numbers without padding.
The outputs of `du` and `tar` of turtle were not examined.

hail is slowest against the other two in `grep -E`, and `docs/BACKLOG.md` holds
work for it (W240).

A script in hail does not pay the time of a start for an applet, because the
shell runs the applet in its own process (D48).

To repeat the measurement, build both binaries and run the script. Compiling
turtle runs none of its code:

```bash
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /var/tmp/hail-bench/hail .
```

```bash
(cd /var/tmp/hail-suites/turtle/coreutils && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /var/tmp/hail-bench/turtlebox ./cmd/turtlebox)
```

```bash
contrib/bench-turtle.sh /var/tmp/hail-bench/hail /var/tmp/hail-bench/turtlebox
```
