# D132. hail writes numbers as the locale of the user does

Status: Decided. Amends D41.

bash and the programs of GNU, util-linux and procps write a number in the locale of
`LC_NUMERIC`. In German, `printf '%.1f' 1,5` then writes `1,5`, and `1.5` is an error.
hail wrote and read a point in every locale.

The maintainer decided two things on 2026-12-30 (W328). hail follows the locale here, as bash
does. It reads the signs from the locales of the system, so that hail and bash agree on each
system. A table from `golang.org/x/text` serves Windows, which has no such files.

## The rule

`internal/numeric` holds the one rule, and the shell and each applet ask it.

1. The name of the locale comes from `LC_ALL`, then `LC_NUMERIC`, then `LANG`. An empty
   variable counts as unset.
2. The locale counts only when the system has it. When the system lacks it, an applet uses
   the locale C and gives no message. The same holds when another category, such as
   `LC_TIME`, names a locale that the system lacks. `setlocale(LC_ALL, "")` of C does the
   same.
3. The shell does what bash 5.3 does at each change of these three variables. When a script
   names a locale that the system lacks, the shell keeps the locale that it has. bash also
   prints a warning, and hail prints none (D41).
4. hail opens files only when a command needs the signs. In the locales C, POSIX and
   C.UTF-8 it opens none.
5. A file that is broken gives the locale C, and so does a sign that holds a digit or a
   control character. hail checks each offset and each length, and a fuzz test covers the
   readers.

Where hail looks:

| System | Where |
| --- | --- |
| Linux with glibc | The file `/usr/lib/locale/locale-archive`, then the folders in `/usr/lib/locale`. When `LOCPATH` is set, its folders come first, and hail does not read the archive. The names in `/usr/share/locale/locale.alias`, such as `german`, and other forms of a name, such as `de_DE.utf8`, work too. |
| Linux with musl | musl writes a point in every locale, and its systems have no such files. So hail uses C. |
| macOS, FreeBSD, DragonFly BSD | `/usr/share/locale/NAME/LC_NUMERIC`, a text file |
| NetBSD | The same path. NetBSD 11.1 keeps a small database in this file, and hail reads both forms. |
| Windows, and a system that is not in this table | The table of hail. hail does not look whether the system has the locale. |
| OpenBSD, WebAssembly | The C library of OpenBSD writes a point in every locale, and WebAssembly has no locales. So hail uses C. |

A sign is in the character set of the locale. So the narrow space of `fr_FR.UTF-8` has three
bytes, and that of an ISO 8859-1 locale has one. The width of `%f` counts characters on Linux
and bytes on macOS and BSD, as in their C libraries.

## What follows the locale

- In the shell: the builtin `printf`, its flag `'`, `$EPOCHREALTIME`, and the reports of
  `time` and `times`.
- In the applets: `printf`, `seq`, `sort` (`-n`, `-h`, `-g`), `numfmt`, `dd`, `od`, `stat`,
  `sleep`, `timeout`, `tail`, `uptime`, `df`, `du`, `ls`, `find`, `hexdump`, `gzip -l`,
  `xz -l`, `free`, `watch`, `top`, `flock -w`, `fallocate`, `losetup`, `blkid`, `ipcs`,
  `findmnt`, `lsblk`, `lsmem`, `lscpu`, `iostat`, `mpstat`, `wget`, and the flag `'` of
  `printf` in `awk`. The applets of tiers G and I add `hardlink`, `ipcmk`, `lsipc`,
  `lslocks`, `mcookie`, `slabtop` and `waitpid`, and those of tier H add `rsync`.

Each one reads and writes what its reference does in a German locale. So `sleep` and
`printf` of GNU also take a point there, and the builtin `printf` does not.

`rsync` takes only the decimal sign from the locale. Between the thousands it writes a point when
the decimal sign is another one, and else a comma, so also in the locale C. In a locale with
another decimal sign, a size such as that of `--max-size` can have this sign, a comma or a point.
The two sides send each other whole numbers, which do not follow the locale.

## What keeps the point

- In the shell: arithmetic, `read -t`, `ulimit` and `$SECONDS`, as in bash.
- The JSON of each applet. util-linux writes a comma in some strings of its JSON, such as a
  size of `lsblk -J`. hail keeps the point there, because a program reads this output.
- Output that a program reads again: `xz --robot` and the `toprc` of `top`. `uptime -r`
  follows the locale, as that of procps does.
- `awk`, except for the flag `'` of its `printf`. gawk does the same without
  `--use-lc-numeric`, which the applet does not have.
- `-T` and `--limit-rate` of `wget`, the time of a process in `top`, and the time that
  `flock --verbose` shows, as in the references.
- `bzip2`, `lzop`, `lz4`, `zstd` and `brotli`, whose references do not read the locale.
- The duration that `hardlink` shows, as in util-linux.
- An applet whose reference does not follow `LC_NUMERIC`, such as `jq`, `bc`, `curl`,
  `parallel` and `tracepath`.

Nothing else in hail follows the language of the user. Dates, messages and the order of
names stay those of C.

## The table

`internal/cmd/numericgen` asks `golang.org/x/text` for the signs of each language and
country, and writes the ones that differ from C to `internal/numeric/table.go`. Two programs
that write one number, by Go for Linux on amd64 without symbols, showed why:

| | Size | Work at the start |
| --- | --- | --- |
| Without a locale | 1,536,160 bytes | None |
| With the packages `message` and `number` | 1,941,664 bytes | About 0.1 ms |
| With the table | About 2 kB more than without | None |

The table has the data of the CLDR of Unicode, which differs from that of glibc. For the 347
locales of glibc 2.44, the decimal sign differs in 49, and the sign of the thousands in 111.
That is why the table does not serve a system that has data of its own.

## The comparison

On 2026-12-30, hail and the bash of the system wrote the same numbers with `%.1f` and `%'d`:

| System | bash | Locales | Differences |
| --- | --- | --- | --- |
| Linux, glibc 2.44, an archive | 5.3 | 888 names, each in 5 forms | 0 |
| Linux, glibc 2.44, folders | 5.3 | 547 names, each in 5 forms | 0 |
| macOS 15 | 3.2 | 291 names | 0 |

The locales of Linux were all those that glibc 2.44 supports. hail also read each
`LC_NUMERIC` of FreeBSD 14.5 and NetBSD 11.1, 193 and 151 files, but did not run on these
systems.

With an archive of 886 names, the first number of a program in another locale than C costs
less than 0.4 ms. With folders, it costs about 0.02 ms.
