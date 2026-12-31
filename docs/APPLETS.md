# Applets

This document plans the applets of hail. One `hail` binary runs the standard commands, such as `cp`, `ls`
and `cat`, inside the shell, without a process for each. BusyBox does the
same in C. The plan began on 2026-12-06 with the decisions D47 to D52 and
the work items W80 to W105.
[applets/manifest.yaml](../applets/manifest.yaml) says which applets exist
now.

The maintainer decided on 2026-12-06 that TinyGo builds the release for
embedded use. hail and every applet also build with Go, by rule 1 of
AGENTS.md, and every build and test by TinyGo passes `-stack-size=8MB`
(D28).

An applet is a command that hail holds in its own code and runs in the
process of the shell. A large program, such as `python3` or `perl`, is an
applet too, and always runs in a process of its own (D52). A link is a file on the disk, such as `/usr/bin/cp`,
that is a symbolic link or a hard link to the `hail` binary.

## What the maintainer asked for

The maintainer asked on 2026-12-06 for these properties:

1. hail gives the commands of GNU coreutils and of BusyBox that are fairly
   simple, and only where their output and their side effects can be the
   same as GNU for real use. An applet takes the same flags as the GNU
   command, so that a script written on a host works the same.
2. `--help` comes from ox, as for hail itself, with a text close to the text
   of the original command.
3. A command that interprets a language, such as awk, sed, perl or python,
   stays out. Its real binary goes into the image. D65 and
   D76 make python and perl applets of hail, and D77 does so for bc.
4. Other common commands, such as `ip`, can be applets too.
5. The code is pure Go, with no cgo.
6. Each applet sits behind a build tag. One build can hold every applet, and
   it can also link in Go programs such as `iv`, `usql`, `kubectl` and
   `podman`. The size that each one adds is measured and weighed.
7. Each applet works through common interfaces, so that a test can give it a
   file system, a clock or a user database in memory.
8. The goal is that hail starts no process for an applet. Separate binaries
   are possible, and they are not the goal.
9. An applet behaves as the command does on Linux. Tests run in incus
   containers and VMs on Linux, FreeBSD, Windows, macOS, NetBSD and OpenBSD.
10. Each applet is also a link on the disk. Another program that runs
    `/usr/bin/cp` starts hail, which runs `cp`. When hail itself runs `cp`,
    it looks at the file that the search finds. If that file is hail, hail
    runs the applet in its own process. If it is another program, hail runs
    that program.
11. For `kubectl`, `podman` and tools of that kind, hail gives only their
    front end, with ox or with their own parser, and calls their packages.

Three models gave their views on 2026-12-06: GPT-6 Astra, Gemini 3.1 Pro,
and Astra again on the two last points. DeepSeek and Kimi did not answer.
The sections below weigh those views. Where this document differs from a
model, it says why.

## What hail has today

A survey of the code on 2026-12-06 found what an applet can use, and what is
missing.

| Area | What exists | What an applet needs in addition |
| --- | --- | --- |
| Dispatch | `dispatch` in `interp/simple.go` looks for a function, then a builtin, then calls `runExternal` in `interp/command.go`. That searches `PATH` with `lookPathIn` and starts the file with `start`. | A test of the file that the search found: is it hail itself? Then a call into the applet instead of `proc.Start`. |
| Files | `vfs` gives `OpenFile`, `Mkdir`, `Remove`, `Rename`, `Symlink`, `Mkfifo`, `Access`, `Stat`, `Lstat`, `ReadLink` and `ReadDir` (D23). | Change of mode, owner and times, hard links, `mknod`, truncation, the statistics of a file system, sync, extended attributes, `O_NOFOLLOW`, and operations relative to an open directory. |
| Descriptors | The shell keeps a table of virtual descriptors. A child gets real ones. A here-document reaches a child through a pipe. | A file of the table that an applet can read and write, with the identity of the open file, a test for a terminal, `Seek` and `Stat`. |
| Jobs | A job of `&` runs on a goroutine with a made-up process ID, or under a keeper (D29), which holds a real process ID and a process group and passes each signal on to hail. | A way to stop, continue and end an applet when its job gets a signal. |
| Processes | `proc` starts every child. The starter, a copy of hail, sets the umask, the limits and the signal actions of a child (D6, D24). | Attributes for `nice`, `chroot`, `setsid`, the CPU affinity and the personality, so that a wrapper such as `nice` can give them to its program. |
| Help and flags | ox parses the command line of hail, with abbreviations of long flags and optional values. `ox/_tools/oximport` reads the flags of programs such as `cp`, `du`, `tar`, `kubectl` and `podman`, and writes ox programs with the same flags. | The changes to ox in W85, such as flags with a short name only and the old numeric options. |
| Regular expressions | On 2026-12-06, `=~` turned a POSIX ERE into the syntax of the package `regexp` of Go (`interp/regex.go`), with no back references. The package `regex` of W93 now gives POSIX BRE and ERE with back references to `=~` and to the applets. | An engine for POSIX BRE and ERE with back references, for `grep`, `expr`, `csplit`, `nl` and `find -regex` (W93). |
| Text and time | `printf`, `test`, `echo` and `strftime` are in `interp`. The module `pattern` matches globs (D40). Locales C, UTF-8 and Big5 are known (D41). | These pieces as packages that an applet can import, outside `interp`. |
| Main | `main.go` at the root of the module calls `app.Main`. The package `app` reads the name of the binary for `bash`, `sh` and `rbash` (D19), and another module can import it to build hail with commands of its own (W86). | A fast path for the name of an applet. |

### What a process costs

The time to start a process sets what an applet saves. These times were
measured on 2026-12-06 on this host, Linux on amd64, with a build of hail by
Go of 16.6 MB, through `contrib/contain.sh`:

| What runs | Time for each run |
| --- | --- |
| The builtin `echo` in hail | 6 µs |
| `/usr/bin/basename` started by hail | 0.27 ms |
| `/usr/bin/basename` started by bash | 0.35 ms |
| `hail -c :`, a new copy of hail | 1.9 ms |

An applet in the shell is about 45 times faster than a C program. A link
that another program runs starts a copy of hail, which today takes about 7
times as long as a C program. So the fast path of W82 must start an applet
without the start-up of the shell, and W88 measures it.

## Which commands go in

D47 holds the rules. An applet goes in when all of these hold:

1. Its output, its status and its side effects can be the same as the GNU
   command for the uses that scripts make of it.
2. It interprets no language. `find` and `test` read expressions, and they
   are in, because their expressions are small and fixed.
3. It does not need cgo, a plugin of the C library such as NSS, or a
   preload library such as `libstdbuf.so`.
4. It is not a daemon, a login program or a tool that formats disks. Those
   gain nothing from the shell, and a fault in them costs much.

An applet also runs on macOS, Windows and the BSD systems where the work for
that is straightforward. Where it is not, hail leaves the applet or a part of
it out on that system, with a message (D90).

The tiers below set the order of the work:

| Tier | Meaning |
| --- | --- |
| Builtin | bash has a builtin of this name, and the builtin still wins in the shell. The applet runs only for a link that another program runs, and for `env echo` and the like. GNU `true --help` prints help, and the builtin does not. |
| 1 | Bytes in, bytes out, few options, no locale beyond C and UTF-8. The first milestone. |
| 2 | Mechanical, with more options, or it needs the new parts of `vfs`, the user database or `/proc`. |
| 3 | A project of its own. Each gets its own work item and its own tests before it goes in. |
| Wrapper | It runs another program with an attribute of a process, such as a priority. It runs in hail, and the program that it runs is a real process. |
| Later | Possible, and not now. The reason says what blocks it. |
| Out | It stays out. Its real binary goes into the image when the image needs it. |

### The pinned releases

W80 made the list of candidates on 2026-12-06 from these releases.
`contrib/fetch-applet-sources.sh` fetches them outside the repository, and
checks the SHA-256 sum of each archive:

| Release | Names | Use |
| --- | --- | --- |
| GNU coreutils 9.13 | 109 | The programs of `build-aux/gen-lists-of-programs.sh`, without `libstdbuf.so`, and with `install` for `ginstall`. The reference of most applets, and its tests. |
| BusyBox 1.38.0 | 440 | The first argument of each `APPLET` macro in the lines `//applet:` of the sources. Its tests. |
| toybox 0.8.15 | | Its tests, under the 0BSD license, and the code to read for `patch` (W106). |
| Git 2.98.0 | | The reference of `git`. Its tests run the Git of the host when `PATH` has one (D124, W295). |
| icdiff 2.0.10 | | The reference of `icdiff` and `git-icdiff`, run by Python 3.14, and the cases of its `test.sh` (D51, W133). |

The two lists share 93 names, so 456 names are candidates.
[applets/manifest.yaml](../applets/manifest.yaml) gives each one its tier,
its reason, its reference and its suites. On 2026-12-06 it held 43 names of
tier 1, 77 of tier 2, 35 of tier 3, 15 wrappers, 7 builtins, 55 for later,
and 224 out. Later that day the maintainer moved `uuencode`, `uudecode` and
`iptunnel` to later, because few systems use them now. Where two programs of a command are common, the reference is
the program that Arch Linux installs (D51). So three programs of coreutils
follow another reference, because Arch installs another program under
their names: `hostname` follows GNU inetutils, `kill` util-linux, and
`uptime` procps-ng. The maintainer added `file` later that day, in
the list `other` of names that neither release has (W120). On 2026-12-11
the maintainer added `icdiff` and `git-icdiff` to that list (D51, W133).
On 2026-12-19 the maintainer added nine names to that list: `colrm`,
`column`, `look` and `rename` (W151), `envsubst` and `sponge` (W152), `zip`
(D63, W153), `jq` (D62, W158) and `curl` (D64, W159). "curl" below lists
what is in and what is out. The same day the maintainer moved the names of
coreutils and BusyBox that W152 to W157 add, such as `ts`, `who`, `bzip2`
and `wget`, from later to tier 2 or 3.
On 2026-12-25 the manifest had 45 more applets: the archivers and the
compressors of W202 to W206, the programs of SSH (W207 to W209) and
`cygpath` (D74). The same day the maintainer added `shasum` and `gzcat` to
the list `other`, because scripts for macOS use them (W231), and moved `bc`
from out to tier 3 (D77, W233).
On 2026-12-26 the maintainer added `dig` and `drill` to the list `other`, and
moved `nslookup` from later to tier 3 (D89, W258, W259).
The same day the maintainer added `btop`, `nmap`, `ss`, `lscpu`, `lsmem` and
`lsns` to that list, and took 12 names out. W260 gives the order of the names
that stay for later. The first tier of W260 came into hail that day too: `btop`
(D91, W261), `nmap` (D93, W265), `ss` and `netstat` (W262), `lscpu`, `iostat`
and `mpstat` (W263), and `getfattr`, `setfattr`, `last` and `lastb` (W264).
On 2026-12-27 `lsof` (W286), `lsns` and `lsmem` (W287), `lspci`, `lsusb` and
`lsscsi` (W288), `mount` and `umount` (W289), and `findmnt` (W294) followed.
On 2026-12-27 the maintainer added `git` to that list, as a thin command line over
a library (D124, W295).
On 2026-12-27 the list `other` got `gpgv` (W290).
The same day `blkid`, `findfs` and `losetup` moved from later to tier 3 (W302).
On 2026-12-28 the maintainer added ten programs of moreutils to the list `other`:
`chronic`, `combine`, `errno`, `ifne`, `isutf8`, `mispipe`, `pee`, `vidir`, `vipe`
and `zrun` (W321, W326).
On 2026-12-30 `lslocks`, `lsipc`, `ipcmk`, `utmpdump` and `tracepath` followed (W321, W333).

On 2026-12-28 the maintainer chose the commands that scripts use often (W321, tier F):
`iconv`, `getconf`, `locale`, `gettext`, `ngettext`, `diff3`, `pv`, `whereis`, `ranlib` and
`zipgrep` (W327). The same day the maintainer chose tier I of that list. The first half of it is `getfacl` and
`setfacl`, `getcap` and `setcap`, `slabtop`, and `lsfd` (W336). The second half is `entr`,
`inotifywait`, `nm`, `readelf` and `size` (W337).
The program `parallel` of GNU and its second name `sem` followed on 2026-12-30 (W321, W335).

On 2026-12-29 the maintainer added `rsync` to the list `other`, as code of hail (W321, W334).

`applets/manifest_test.go` fails on a name of either release with no row, when
the variables `HAIL_COREUTILS_SRC` and `HAIL_BUSYBOX_SRC` name the fetched
sources.

The tables below group the names. Where a table and the manifest differ,
the manifest holds the current state.

### GNU coreutils

The reference is upstream GNU coreutils, built from source at a pinned
release (D51). A distribution can patch a command, as some patch `uname -p`
and `cut -c`, and the patch is not the reference.

The applets follow release 9.13 since 2026-12-25. `contrib/build-references.sh`
builds the pinned release for `internal/cmd/appletgolden`. These rules of 9.13
reach many programs:

- On a terminal, `basename`, `dirname`, `pwd`, `readlink`, `realpath`,
  `du`, `stat`, `wc`, `env`, `printenv` and the programs of checksums quote
  a name that holds a control character, so that a name cannot send a
  sequence to the terminal. A pipe gets the name as it is.
- A name that ends in a slash is a folder. `mv` and `cp` do not write a
  file to `new/`.
- `cp`, `mv`, `install` and `ln` do not replace a file that the same
  command made, unless they make numbered backups. A numbered backup never
  replaces another backup.
- `cp` and `mv` end with status 0 after a question that the user answers
  with no.
- `shred` opens the folder of the file first. It changes the mode, the name
  and the entry of the file through that folder, so that a link that takes
  the place of the folder leads to no other file.
- The last option `-d` or `-x` of `split` sets the first suffix.
- `env --env0-from=FILE` reads variables that each end with a NUL byte.

| Command | Tier | Reason |
| --- | --- | --- |
| `true`, `false`, `echo`, `printf`, `test`, `[`, `pwd` | Builtin | The builtins of hail stay. The applets follow GNU, which differs: GNU `[ --help` prints help, and GNU `echo` reads `POSIXLY_CORRECT`. |
| `yes`, `basename`, `dirname`, `printenv`, `pathchk`, `link`, `unlink`, `rmdir` | 1 | Few options and no locale. |
| `cat`, `head`, `tee`, `wc`, `cut`, `paste`, `fold`, `expand`, `unexpand`, `uniq`, `tr` | 1 | Byte streams. Upstream `cut`, `tr`, `expand` and `unexpand` count bytes. `wc -m` and `wc -L` count characters in UTF-8 only. `uniq -i` follows the C locale. |
| `tail` without `-f` | 1 | `tail -f` and `-F` are tier 3. |
| `sleep` | 1 | It takes the suffixes `s`, `m`, `h` and `d`, fractions, and the sum of its operands. |
| `base64`, `base32`, `basenc` | 1 | The package `encoding` of Go covers them. Line wrapping and `--ignore-garbage` need tests. |
| `md5sum`, `sha1sum`, `sha224sum`, `sha256sum`, `sha384sum`, `sha512sum`, `b2sum`, `sum` | 1 | The package `crypto` of Go and `golang.org/x/crypto/blake2b`. `--check` and its messages need tests. |
| `cksum` | 2 | The CRC of POSIX is simple. `cksum -a` also takes `sm3`, which Go does not have. |
| `mkdir`, `mkfifo` | 1 | `-m` with special bits needs the change of mode of W84. |
| `readlink`, `realpath` | 2 | `-f`, `-e`, `-m`, `--relative-to` and the rules of `..` after a link. |
| `nproc`, `arch`, `uname`, `tty`, `whoami`, `sync` | 1 | One system call each. `tty` names the terminal of the real descriptor behind the virtual one. |
| `logname`, `hostid` | 2 | They follow `getlogin` and `gethostid` of glibc: `/proc/self/loginuid`, `/etc/hostid` and the address of the host. Outside Linux, `hostid` asks the system. "The system commands outside Linux" below says how. |
| `env`, `timeout` | Wrapper | Without a program, `env` is tier 1. With one, both run the program through the dispatch of D48, so an applet runs in hail. `timeout` ends it with status 124. |
| `nice`, `nohup`, `chroot` | Wrapper | A priority, an ignored SIGHUP and a root directory belong to a process. In the shell, the program runs through the starter with the attribute, even when it is an applet. In a whole process, the wrapper sets the attribute on itself and executes the program (D57). |
| `stdbuf` | Out | It works through `LD_PRELOAD` of `libstdbuf.so` into a C program. A Go program cannot do that, and the real `stdbuf` needs the library from coreutils. |
| `seq` | 2 | GNU computes with `long double`. Go has `float64`, so large values and long fractions need care. |
| `nl`, `tac` | 2 | `nl -b p` and `tac -r` take a regular expression, and wait for W93. |
| `od` | 2 | Many formats. `-t fL` prints a `long double`. |
| `split` | 2 | Suffixes and `-n`. `--filter` runs a command with `sh -c`, through the dispatch of D48. |
| `csplit` | 2 | Patterns are BRE, so it waits for W93. |
| `join`, `comm` | 2 | Fields and `--check-order`. Only the C locale at first, because the order of glibc in other locales is not in Go. |
| `tsort` | 2 | The order of the output follows the algorithm of GNU, which the tests pin. |
| `factor` | 2 | `math/big` of Go. The output does not depend on the algorithm. |
| `numfmt` | 2 | Rounding modes and `long double`. |
| `expr` | 2 | `:` matches a BRE, so it waits for W93. GNU computes with integers of any size. |
| `truncate`, `mknod`, `shred`, `touch`, `chmod`, `chown`, `chgrp` | 2 | Each needs a part of `vfs` from W84. `touch -d` needs the date parser of `date`. `chmod` and `mkdir -m` share the parser of symbolic modes. |
| `rm`, `ln` | 2 | `rm -r` must not follow a link that changes under it. It walks with operations relative to an open directory, as GNU does with `fts`. |
| `id`, `groups` | 2 | Pure Go reads `/etc/passwd` and `/etc/group`. NSS modules, such as LDAP, are not read, and an embedded image rarely has them. "Users outside Linux" tells what macOS and Windows give. |
| `stat`, `du`, `mktemp`, `shuf` | 2 | `stat` needs `statx` for the time of birth, and `stat -f` the statistics of a file system. `du` counts hard links once. `shuf` is random, so tests fix the source. |
| `df` | 3 | The mount table, bind mounts, `--output`, and the rounding of `-h`. |
| `ls`, `dir`, `vdir`, `dircolors` | 3 | Columns, quoting styles, colors, times, and `LS_COLORS`. The database of `dircolors` is under the GNU all-permissive license, and hail keeps its notice in `applets/internal/colordb`. |
| `cp`, `mv`, `install` | 3 | Sparse files, reflinks, hard links, owners, times, extended attributes, `--backup`, the same file twice, and `mv` across file systems. `install -s` runs `strip`. |
| `sort` | 3 | Keys, numeric modes, stability, `-S` and temporary files. Without `-S`, sort holds 512 MiB before it writes temporary files, which the maintainer kept on 2026-12-07. The order of glibc in a locale other than C has no copy in Go. `sort` starts with the C locale only, and says so. |
| `date` | 3 | The grammar of `-d`, the extensions of GNU to `strftime`, and the time zones. Names of months in locales other than C stay out at first. |
| `dd` | 3 | Blocks, short reads, conversions, `seek`, `status=progress`, and SIGUSR1. |
| `tail -f`, `tail -F` | 3 | Rotation, truncation, `--pid`, and inotify with polling as the fallback. |
| `stty` | 3 | The table of settings is long. `stty` changes the terminal, which the shell shares, as it does today. |
| `fmt`, `pr`, `ptx` | 3 | Each has an algorithm of layout that the output depends on. |
| `who`, `users`, `pinky` | 2 | They read the utmp file of the system, as GNU reads it when it is built without systemd, as Arch Linux builds it (W311). A system without a utmp file gives no users. "utmp and the sessions of systemd-logind" below gives the design (W154). |
| `uptime` | 2 | It follows procps-ng, as the manifest says. It reads `/proc/uptime` and `/proc/loadavg`, and counts the users as `w` does (W154). |
| `chcon`, `runcon` | Out | SELinux, through libselinux. |
| `kill`, `hostname` | 2 | Not in coreutils on most systems. `kill` is a builtin. `hostname` follows the GNU inetutils program, which Arch Linux installs (D51). |

### BusyBox

The first table came from the page of BusyBox, which is older than
BusyBox 1.38.0. The second table holds the names that W80 found in the
source of 1.38.0 and that the first table lacked. The commands of the table
of coreutils are not repeated.

| Commands | Tier | Reason |
| --- | --- | --- |
| `sh`, `ash`, `hush` | Out | hail is the shell. A link named `sh` starts hail as `sh` (D19). `ash` and `hush` are other shells. |
| `ed`, `vi`, `dc`, `man` | Out | Interpreters and editors, by rule 3 of the request. |
| `awk` | 3 | The maintainer decided on 2026-12-12 that `awk` is an applet that runs GoAWK. "awk" below says what is off (W137). |
| `sed` | 3 | The maintainer decided on 2026-12-12 that `sed` is an applet on a copy of Go.Sed that hail keeps, which need not match GNU sed in every case. "sed" below gives the design (W138). |
| `less`, `more` | 3 | Pagers. The maintainer decided on 2026-12-06 that they stay out, and on 2026-12-09 that they are applets. `more` follows util-linux (W126), and `less` follows less 710 (W127). |
| `patch` | 3 | The maintainer decided on 2026-12-06 that `patch` is an applet, and on 2026-12-25 that it reads context and normal diffs too, and has the flags for backups, for the output and for the rejects. "patch" below lists what is in and what is out (W106). |
| `cmp`, `rev` | 1 | Byte streams. `rev` follows util-linux. |
| `grep`, `egrep`, `fgrep` | 3 | Needs the engine of W93, `-r`, context, binary files and the exit statuses. |
| `diff` | 3 | The same edits are not the same output. The choice among equal edits follows GNU diffutils. |
| `find`, `xargs` | 3 | `find` walks and evaluates a fixed expression. `-exec` and `xargs` run programs through the dispatch of D48. |
| `parallel`, `sem` | 3 | They follow GNU parallel 20261122, for jobs on this computer. "parallel and sem" below gives the design and the options that are out (W335). |
| `strings`, `hexdump`, `hd`, `xxd`, `dos2unix`, `unix2dos`, `tree`, `getopt`, `which`, `run-parts`, `mountpoint`, `flock`, `logger`, `mesg`, `cal` | 2 | Small programs with one reference each: binutils, util-linux, vim, dos2unix, tree, debianutils or GNU which. `which` follows GNU which, which Arch Linux installs. D51 names the reference of each. |
| `gunzip`, `zcat`, `bunzip2`, `bzcat` | 2 | Go decompresses both formats, and the output is the same bytes. |
| `gzip`, `bzip2` | 2 | The compressed bytes differ from those of GNU gzip and bzip2 1.0.8, which D63 allows. Each program reads what the other writes, and the flags, names, messages and statuses are those of the reference. "Compressors" below says what differs (W156). |
| `xz`, `unxz`, `lzma`, `unlzma`, `lzcat` | 2 | One applet on `github.com/ulikunitz/xz` reads and writes the `.xz`, `.lzma` and raw formats, and reads `.lz`. The compressed bytes differ from those of XZ Utils 5.8.5, which D63 allows. "Compressors" below says what differs (W121, W156). |
| `tar` | 3 | GNU tar formats, `--transform`, sparse files, and the safety of extraction. |
| `unzip` | 3 | archive/zip of Go reads the format. The applet follows Info-ZIP UnZip 6.00, and extracts as safely as `tar`. "unzip and zip" below gives the design (W153). |
| `ar`, `cpio` | 3 | Each format is small, and the applet reads and writes it itself. "ar, ranlib and cpio" below says what differs (W202). |
| `uncompress` | 2 | It is `compress -d` of ncompress 5.0. The `uncompress` that Arch Linux installs is a script of GNU gzip. "Compressors" below says what differs (W204). |
| `lzop` | 3 | A package of hail holds the format and LZO1X, with no code of LZO. The compressed bytes differ from those of lzop 1.04, which D63 allows. "lzop" below says what differs (W304). |
| `rpm`, `rpm2cpio`, `dpkg`, `dpkg-deb`, `makemime`, `reformime` | Out | Package managers and mail tools. |
| `ps`, `top`, `vmstat`, `watch` | 3 | `ps` has three syntaxes of options and many formats. `top` and `watch` draw the screen. |
| `pgrep`, `pkill`, `pidof`, `killall`, `free`, `fuser`, `sysctl`, `dmesg`, `lsmod`, `chattr`, `lsattr`, `ipcs`, `ipcrm`, `renice`, `clear`, `reset`, `time` | 2 | Each reads `/proc`, `/sys` or one system call, and has one format. Outside Linux, the host gives what `/proc` gives there (W210, W211). `clear` and `reset` read terminfo. `time` is GNU time, which needs the use of resources of its program. |
| `setsid`, `chrt`, `taskset`, `ionice`, `setarch`, `linux32`, `linux64` | Wrapper | Each sets an attribute of a process for the program that it runs. |
| `ip`, `ipaddr`, `iplink`, `iproute`, `iprule` | 3 | Netlink in pure Go, and the output and `-json` of iproute2. It starts with `ip addr`, `ip link`, `ip route` and `ip neigh`. On macOS and the BSD systems it reads the routing socket, and shows these four without changes (W148). |
| `wget`, `nc` | 3 | Each reaches the network through the parts `Resolver` and `Sockets` of the host (D49). `wget` follows GNU Wget, and `nc` follows openbsd-netcat, which Arch Linux installs (D51). "wget" and "nc" below list what each does (W157). |
| `ping`, `ping6` | 3 | Each reaches the network through the part `Pinger` of the host, which needs no root on Linux, macOS and Windows. They follow iputils (D51). "ping" below lists what is off (W256). |
| `nslookup` | 3 | It follows nslookup of BIND, on the engine of `dig` and `drill`. "dig, drill and nslookup" below lists what each does (D89, W259). |
| `netstat` | 3 | The program of net-tools, on every system. It shares the reader of sockets with `ss`. "ss and netstat" below lists what each system has (W262). |
| `ifconfig`, `route`, `arp`, `nameif`, `iptunnel` | Out | The older tools of net-tools, which iproute2 replaced. hail has `ip`. The maintainer took them out on 2026-12-26. |
| `uuencode`, `uudecode` | 2 | The maintainer moved them to later on 2026-12-06, and asked for them on 2026-12-19 (W152). They follow GNU sharutils 4.15.2: the forms of uuencode and of base64, the mode in the header, and the messages of AutoOpts. "uuencode and uudecode" below lists what differs. |
| `mount`, `umount` | 3 | They follow util-linux 2.42.4: the options, `fstab`, the helpers of a type, loop devices and the messages. "mount and umount" below says what each system has and what is off (W289). |
| `blkid`, `findfs`, `losetup` | 3 | They follow util-linux 2.42.4. `blkid` reads the superblocks of 31 types and the tables dos and gpt, also of a file in the browser. `losetup` needs Linux. "blkid, findfs and losetup" below says what is off (W302). |
| `lsblk` | 3 | It reads `/sys` and `/proc/self/mountinfo`, and has many columns and the formats of libsmartcols. "pstree and lsblk" below says what is off (W155). Outside Linux it is partial (W211). |
| `init`, `linuxrc`, `runlevel`, `getty`, `login`, `su`, `sulogin`, `passwd`, `chpasswd`, `cryptpw`, `mkpasswd`, `adduser`, `addgroup`, `deluser`, `delgroup` | Out | Login, users and the first process. A fault there locks a system. |
| `crond`, `crontab`, `syslogd`, `klogd`, `logread`, `httpd`, `ftpd`, `telnetd`, `tftpd`, `dnsd`, `inetd`, `tcpsvd`, `udpsvd`, `udhcpc`, `udhcpd`, `dhcprelay`, `dumpleases`, `zcip`, `fakeidentd`, `lpd`, `acpid`, `inotifyd`, `watchdog`, `ifplugd` | Out | Daemons. They run once, for a long time, so the shell saves nothing. |
| `runsv`, `runsvdir`, `sv`, `svlogd`, `chpst`, `envdir`, `envuidgid`, `setuidgid`, `softlimit`, `start-stop-daemon` | Out | Supervisors of services. |
| `ifup`, `ifdown`, `ifenslave`, `brctl`, `vconfig`, `slattach`, `arping`, `traceroute`, `telnet`, `tftp`, `ftpget`, `ftpput`, `rdate`, `sendmail`, `popmaildir`, `lpq`, `lpr`, `microcom`, `chat`, `rx`, `pscan`, `ipcalc` | Out | Network clients and setup tools that are obsolete, rare, or differ between distributions. |
| `fdisk`, `mkfs.minix`, `mkfs.vfat`, `mkdosfs`, `mkswap`, `fsck`, `fsck.minix`, `swapon`, `swapoff`, `hdparm`, `pivot_root`, `switch_root`, `freeramdisk`, `fdflush`, `fdformat`, `raidautorun`, `rdev`, `volname`, `eject`, `mt`, `flash_lock`, `flash_unlock` | Out | They write disks or change the root of the system. |
| `insmod`, `rmmod`, `modprobe`, `depmod`, `mdev`, `devmem`, `hwclock`, `adjtimex`, `rtcwake`, `readprofile` | Out | Kernel modules, devices and clocks, as root. |
| `chvt`, `deallocvt`, `openvt`, `kbd_mode`, `loadfont`, `setfont`, `loadkmap`, `dumpkmap`, `setkeycodes`, `showkey`, `setconsole`, `setlogcons`, `fbset`, `fbsplash`, `beep`, `resize` | Out | The hardware of the console. |
| `last` | 2 | It reads the log of logins of each system from its end. Windows has no such log. "last and lastb" below says what differs (W264). |
| `script`, `scriptreplay` | Out | They record and replay a terminal. The maintainer took them out on 2026-12-26. |
| `nmeter`, `killall5` | Out | `nmeter` is a command of BusyBox only. `killall5` is a program of sysvinit, which Arch Linux does not install. |
| `usleep`, `fsync`, `pipe_progress`, `ttysize` | Out | Commands of BusyBox only. A script for a host does not use them. |

The names that BusyBox 1.38.0 has and the first table lacked:

| Commands | Tier | Reason |
| --- | --- | --- |
| `nologin` | 1 | It prints one line and ends with status 1, as util-linux does. |
| `dnsdomainname` | 2 | Part of the family of `hostname`, which follows GNU inetutils (D51). |
| `fallocate` | 2 | One system call, with the options and messages of util-linux. |
| `pmap`, `pwdx` | 2 | Each reads `/proc` and has one format of procps-ng. |
| `uuidgen` | 2 | Random UUIDs with the options and the format of util-linux. |
| `ipneigh` | 3 | Part of the family of `ip`. |
| `unshare`, `setpriv` | Wrapper | Each sets namespaces or privileges of a process for the program that it runs. `unshare` starts its program as a child with the clone flags (D57). |
| `nsenter` | Wrapper | It runs its program in the namespaces of another process. The program enters them between a clone and `execve` (D127, W303). "nsenter" below says what differs. |
| `add-shell`, `remove-shell` | Out | They edit `/etc/shells`, a file of the system. The maintainer took them out on 2026-12-26. |
| `getfattr`, `setfattr` | 2 | Extended attributes through vfs, with the format of the attr package. OpenBSD and Windows have none that hail can reach. "getfattr and setfattr" below says what differs (W264). |
| `iostat`, `mpstat` | 3 | The text and the JSON of sysstat, with intervals. "iostat and mpstat" below says what is off (W263). |
| `lsof` | 3 | The open files of the processes, with the format of lsof. It reads them with the reader that `fuser` has, and the sockets through the part `SocketTable` of the host. "lsof" below lists what each system has (W286). |
| `lspci`, `lsscsi`, `lsusb` | 3 | They read `/sys` and binary data of the devices. Names come from the lists `pci.ids` and `usb.ids` of the system, or from the copies that hail carries (D125). "lspci, lsusb and lsscsi" below says what is off (W288). |
| `lzopcat`, `unlzop` | 3 | They are `lzop -dc` and `lzop -d` (W304). |
| `xzcat` | 2 | `xz -dc` of the applet `xz` (W121, W156). |
| `pstree` | 2 | The tree of processes, drawn with the characters of the terminal, as psmisc does (W155). |
| `mtr` | 3 | It shows the routers on the way to a host, with the part `Pinger` of the host. The maintainer asked for it on 2026-12-26 (D88). "mtr" below lists what is off (W257). |
| `nmap` | 3 | The small scanner of hail, which is not Nmap and takes nothing from it (D93). "nmap" below lists what is in (W265). |
| `netcat` | 3 | The same program as `nc`, which follows openbsd-netcat (D51, W157). |
| `rfkill` | Out | Radio devices. The maintainer took it out on 2026-12-26. |
| `tc` | Out | Traffic control of iproute2, a large language of options. The maintainer took it out on 2026-12-26. |
| `ts` | 2 | The `ts` of moreutils 0.70, with formats of time. It reads the clock of the invocation. "ts" below gives the design of `-r` (W152). |
| `w` | 2 | The sessions of systemd-logind, or utmp when there are none, and `/proc`, with the format of procps-ng (W154). |
| `wall` | Out | It writes to the terminals of other users. The maintainer took it out on 2026-12-26. |
| `whois` | 3 | It follows the client of the whois package, and asks `whois.iana.org` which server knows an object, because the table of the reference is under the GPL (D87). "whois" below lists what differs (W255). |
| `[[` | Out | A keyword of bash, which the parser of hail reads. It is not a command. |
| `ascii`, `crc32`, `fatattr`, `makedevs`, `minips`, `smemcap`, `ssl_client`, `ssl_server`, `unit`, `nuke`, `mim` | Out | Commands of BusyBox only, or its helpers. A script for a host does not use them. |
| `bash` | Out | hail is the shell. A link named `bash` starts hail as `bash` (D19). |
| `bc` | 3 | The maintainer decided on 2026-12-25 that `bc` is an applet, with code written for hail (D77). "bc" below says what is off (W233). |
| `blkdiscard`, `blockdev`, `fsfreeze`, `fstrim`, `partprobe`, `mke2fs`, `mkfs.ext2`, `mkfs.reiser`, `tune2fs`, `flash_eraseall`, `flashcp`, `nanddump`, `nandwrite`, `ubiattach`, `ubidetach`, `ubimkvol`, `ubirename`, `ubirmvol`, `ubirsvol`, `ubiupdatevol` | Out | They write disks or change devices of storage. |
| `bootchartd`, `halt`, `poweroff`, `reboot`, `run-init`, `resume`, `seedrng`, `uevent`, `cttyhack`, `devfsd` | Out | The start and the end of the system, and its first process. |
| `busybox`, `bbconfig` | Out | The multi-call binary of BusyBox and its configuration. hail is the multi-call binary. |
| `conspy`, `fgconsole`, `vlock`, `setserial` | Out | The hardware of the console and of serial lines. |
| `coreutils` | Out | The multi-call binary of coreutils. hail is the multi-call binary. |
| `ether-wake`, `traceroute6`, `tunctl`, `nbd-client`, `udhcpc6`, `ntpd` | Out | Network clients, daemons and setup tools that are rare or run for long. |
| `getenforce`, `getsebool`, `load_policy`, `matchpathcon`, `restorecon`, `selinuxenabled`, `sestatus`, `setenforce`, `setfiles`, `setsebool` | Out | SELinux, which needs libselinux and a policy. `chcon` and `runcon` have their own row. |
| `hexedit` | Out | An interactive editor. |
| `i2cdetect`, `i2cdump`, `i2cget`, `i2cset`, `i2ctransfer` | Out | Devices of the I2C bus, as root. |
| `modinfo` | Out | Kernel modules, as for `insmod`. |
| `powertop` | Out | An interactive program of the hardware. |
| `readahead` | Out | A tool of the start of the system. |
| `sha3sum` | Out | A command of BusyBox only. GNU gives SHA-3 through `cksum -a sha3`. |
| `svc`, `svok` | Out | Supervisors of services. |

The names that neither release has, in the list `other` of the manifest,
that W203 to W211, W231, W260, W262 to W264, W290, W294, W295, W325 to W327, W332, W333, W336 and W337 add:

| Commands | Tier | Reason |
| --- | --- | --- |
| `zstd`, `unzstd`, `zstdcat`, `lz4`, `unlz4`, `lz4cat` | 2 | The compressed bytes differ from those of the references, which D63 allows (W203). |
| `compress` | 2 | The bytes are those of ncompress 5.0, except with `-b 9` (W204). |
| `brotli`, `lzip` | 3 | The compressed bytes can differ, which D63 allows (W204). |
| `zgrep`, `zegrep`, `zfgrep`, `zcmp`, `zdiff`, `zless`, `zmore`, `zforce`, `znew` | 3 | The scripts of GNU gzip, as applets that run other applets in the same process (W205). |
| `bzgrep`, `bzcmp`, `bzdiff`, `bzless`, `bzmore` | 3 | The scripts of bzip2, in the same way (W205). |
| `xzgrep`, `xzegrep`, `xzfgrep`, `xzcmp`, `xzdiff`, `xzless`, `xzmore` | 3 | The scripts of XZ Utils, in the same way (W205). |
| `zipinfo`, `funzip` | 3 | The other programs of Info-ZIP UnZip 6.00 (W205). |
| `7z` | 3 | 7-Zip 26.06, with a reader and a writer of `.7z` of its own (W206). |
| `rar`, `unrar` | 3 | RAR 7.30 of RARLAB, on `github.com/xo/magic/compress/rar` (W213). |
| `ssh`, `sshd`, `scp`, `sftp`, `sftp-server`, `ssh-keygen`, `ssh-agent`, `ssh-add` | 3 | OpenSSH 10.6p2, on `golang.org/x/crypto/ssh`. "The programs of SSH" below says what is in and what is out (W207 to W209). |
| `rsync` | 3 | rsync 3.5.3, as code of hail, for the protocols 27 to 32. "rsync" below says what is in and what is out (W334). |
| `cygpath` | 2 | On Windows only, for the scripts of Git Bash (D74, W211). |
| `gzcat` | 2 | The name of `zcat` on macOS and the BSD systems. "Compressors" below says what differs there (W231). |
| `shasum` | 1 | The program of the Perl module Digest::SHA, on the digests and the check of `sha256sum`. "shasum" below says what differs (W231). |
| `lastb` | 2 | `last` on the logins that failed, in `/var/log/btmp` of Linux (W264). |
| `btop` | 3 | It draws the state of the system on the whole terminal. The maintainer asked for it on 2026-12-26. "btop" below says what is in (W261, D91). |
| `findmnt` | 3 | It reads `/proc/self/mountinfo` or an fstab, and has the formats of libsmartcols. "findmnt" below says what is off (W294). |
| `lscpu` | 3 | It reads `/proc/cpuinfo` and `/sys`, and has the formats of libsmartcols. "lscpu" below says what is off (W263). |
| `ss` | 3 | The sockets of the system, with the format of iproute2. "ss and netstat" below lists what each system has (W262). |
| `gpgv` | 3 | It checks OpenPGP signatures against a keyring, for `debootstrap` and for scripts that check a download. "gpgv" below lists what differs (W290, D117). |
| `git` | 3 | The part of Git that fetches a project and checks it out, on the library go-git. "git" below lists what is in (W295, D124). |
| `lsmem` | 3 | The blocks of memory of Linux, in the formats of libsmartcols. "lsns and lsmem" below says what differs (W287). |
| `lsns` | 3 | The namespaces of Linux, as a list, a tree or JSON. "lsns and lsmem" below says what differs (W287). |
| `chronic`, `ifne`, `pee`, `mispipe`, `zrun` | Wrapper | The programs of moreutils 0.70 that run a program. "The programs of moreutils" below says what differs (W326). |
| `combine`, `errno`, `isutf8` | 1 | Three more programs of moreutils (W326). |
| `vipe`, `vidir` | 3 | The programs of moreutils that start an editor (W326). |
| `diff3` | 3 | It runs the engine of `diff`. "diff3" below lists what differs (W327). |
| `getfacl`, `setfacl` | 2 | The ACLs of POSIX, on Linux, FreeBSD and NetBSD. "getfacl and setfacl" below says what differs (W336). |
| `getcap`, `setcap` | 2 | The capabilities of the files of Linux. "getcap and setcap" below says what differs (W336). |
| `slabtop` | 2 | The caches of the kernel of Linux, which only root can read. "slabtop" below says what differs (W336). |
| `lsfd` | 2 | The open files of the processes of Linux, in the formats of libsmartcols. "lsfd" below says what differs (W336). |
| `getconf` | 2 | The variables of glibc. "getconf" below lists where each value comes from (W327). |
| `gettext`, `ngettext` | 2 | The messages of a catalog `.mo`. "gettext and ngettext" below lists what differs (W327). |
| `iconv` | 2 | The forms of Unicode and the character sets of one byte, without those of East Asia (W327). |
| `locale` | 2 | The two locales that hail has (W327). |
| `pv` | 2 | A pipe with a line of progress. "pv" below lists the flags (W327). |
| `ranlib` | 3 | The symbol table of an archive, with the code of `ar` (W327). |
| `whereis` | 3 | The folders of each system. "whereis" below lists them (W327). |
| `zipgrep` | 3 | `grep` on the members of a zip archive. "zipinfo, funzip and zipgrep" below lists what differs (W327). |
| `lslocks` | 3 | The locks of files on Linux and FreeBSD. "lslocks, lsipc and ipcmk" below says what differs (W333). |
| `lsipc`, `ipcmk` | 3 | The objects of System V IPC on Linux, macOS and the BSD systems, and those of POSIX IPC on Linux (W333). |
| `utmpdump` | 3 | The records of logins as text, and back. "utmpdump" below says what differs (W333). |
| `tracepath` | 3 | The routers and the MTU of the path to a host. "tracepath" below lists what each system has (W333). |
| `entr` | 3 | It runs a command when a file changes. "entr and inotifywait" below says what each system tells (W337). |
| `inotifywait` | 3 | It tells the events of files, without fanotify. "entr and inotifywait" below says what each system tells (W337). |
| `nm`, `size`, `readelf` | 3 | They read object files and programs, with readers of hail that have bounds. "nm, size and readelf" below lists what differs (W337). |
| `infocmp`, `tabs`, `tic`, `toe`, `tput`, `tset` | 2 | The commands of ncurses 6.6 for the terminal and its database. "The programs of ncurses" below says what is in (W325). |
| `col`, `ul`, `mcookie` | 1 | Small programs of util-linux. "The small tools of util-linux" below says what differs (W332). |
| `namei`, `hardlink`, `waitpid` | 2 | The parts of a path, equal files, and the end of a process, in the same section (W332). |
| `pidwait` | 2 | `pgrep` that waits for the processes that it finds (W332). |
| `prlimit`, `choom` | Wrapper | The limits and the OOM score of a process or of a program, in the same section (W332). |

### patch

The maintainer decided on 2026-12-06 that `patch` is an applet, with a
scope similar to the `patch` of toybox and of BusyBox. On that date, both
read only unified diffs. The `patch` of BusyBox is a port of the `patch` of
toybox. On 2026-12-25 the maintainer decided to add context diffs, backups,
and the flags `-o` and `-r`. Inside this scope, the applet gives what GNU
patch 2.8 gives, as D51 holds for every applet: its messages, its files and
its statuses.

The input that is in:

- A unified diff, as `diff -u` and `git diff` write it, with any text before
  and between the files, such as the header of a mail.
- A context diff, as `diff -c` writes it, also in the old style, where the
  lines with the numbers have no stars and dashes at the end.
- A normal diff, as `diff` writes it without a flag. It names no file, so an
  operand or a line `Index:` must give the name.
- A file that the diff compares with `/dev/null`, which the applet creates
  or removes. Both toybox and BusyBox do this.
- Lines that end in CR and LF.

The input that is out: ed scripts, the extended headers of git for a rename,
a copy, a mode or a binary file, and `-D` with `#ifdef`. The applet names
what it does not read, and ends with status 2, as GNU patch ends for trouble.

GNU patch gives an ed script to the program `ed`. An ed script can hold a
command for the shell, and CVE-2018-20969, CVE-2018-1000156 and
CVE-2019-13638 are faults of this step. The applet never starts a program. For
an ed script it writes `this patch does not run ed scripts` and ends with
status 2.

The flags have the meaning that GNU gives them. The first table holds the
flags of toybox and of BusyBox:

| Flag | Toybox | BusyBox | What GNU patch does |
| --- | --- | --- | --- |
| `-p N`, `--strip` | yes | yes | Removes N leading parts from each name. |
| `-i FILE`, `--input` | yes | yes | Reads the diff from FILE. |
| `-R`, `--reverse` | yes | yes | Applies the diff in reverse. |
| `-N`, `--forward` | no | yes | Skips a hunk that seems reversed or applied. |
| `-E`, `--remove-empty-files` | no | yes | Removes a file that becomes empty. |
| `-d DIR`, `--directory` | yes | no | Works in DIR. |
| `-F N`, `--fuzz` | yes | no | Allows N lines of context that do not match. |
| `-l`, `--ignore-whitespace` | yes | no | Matches the context with any amount of white space. |
| `-s`, `--silent`, `--quiet` | yes | no | Prints only the errors. |
| `-u`, `--unified` | yes | yes | Reads the diff as unified, which it is. |
| `--dry-run` | yes | yes | Prints what happens and changes no file. |
| `-f`, `--force` | ignored | ignored | Asks no question. |
| `-g N`, `--get` | ignored | ignored | Gets a file from RCS or SCCS. The applet takes the flag and does nothing. |
| `--no-backup-if-mismatch`, `--backup-if-mismatch` | ignored | ignored | Writes or does not write `FILE.orig` when a hunk needed an offset or fuzz. |

The second table holds the flags that toybox and BusyBox did not have on
2026-12-06:

| Flag | What GNU patch does |
| --- | --- |
| `-c`, `--context` | Reads the diff as a context diff. |
| `-n`, `--normal` | Reads the diff as a normal diff. |
| `-b`, `--backup` | Keeps a backup of each file that changes. |
| `-V METHOD`, `--version-control` | Names the backups as `simple`, `numbered` or `existing`. `PATCH_VERSION_CONTROL` and then `VERSION_CONTROL` give the default. |
| `-z SUFFIX`, `--suffix` | Ends the name of a simple backup in SUFFIX, not in `.orig`. `SIMPLE_BACKUP_SUFFIX` gives the default. |
| `-B PREFIX`, `--prefix` | Puts PREFIX before the name of a simple backup. |
| `-Y PREFIX`, `--basename-prefix` | Puts PREFIX before the last part of the name of a simple backup. |
| `-o FILE`, `--output` | Writes the result to FILE and changes no other file. `-` is the standard output, and the messages then go to the standard error. |
| `-r FILE`, `--reject-file` | Writes the hunks that fail to FILE. `-` drops them. |
| `--reject-format FORMAT` | Writes the hunks that fail as `context` or `unified`. Without the flag, they keep the format of the diff. |

With `-z`, `-B` or `-Y`, each backup is a simple one, also with `-V numbered`.

`-v` is the version of GNU patch, not the verbose flag of toybox. The
answers follow GNU in these cases:

- The messages, such as `patching file x`, `Hunk #1 succeeded at 4 (offset
  2 lines).`, `Hunk #2 FAILED at 12.` and `1 out of 2 hunks FAILED --
  saving rejects to file x.rej`. Toybox and BusyBox print other texts.
- A hunk that fails. GNU patch applies the other hunks, writes the failed
  hunks to `FILE.rej` and writes `FILE.orig`. Toybox and BusyBox change no
  file and print the hunk on the standard error. The applet follows GNU,
  because a script sees the files.
- A reversed patch. On a terminal GNU patch asks `Assume -R? [n]`. The
  applet answers as GNU patch answers when it has no terminal to ask.
- The status: 0 when every hunk applies, 1 when a hunk fails, and 2 for
  trouble.
- A name that leads out of the working directory, also through a symbolic
  link. The applet refuses it, as GNU patch does. The same rule holds for a
  backup, for the file of `-r` and for the file of `-o`. The applet replaces a
  link in the place of a backup or of `FILE.rej`, and does not write through
  it. It refuses a link that `-r` names.
- A file that the diff removes. GNU patch removes the files at the end of the
  run, so a fatal error before the end keeps them.

These flags of GNU patch are out: `-t`, `-T`, `-Z`, `-D`, `-e`, `--merge`,
`--posix`, `--verbose`, `--binary`, `--follow-symlinks`, `--quoting-style` and
`--read-only`. The applet names the flag and ends with status 2. W244 holds
them.

The applet differs from GNU patch 2.8 in these cases:

- A file of rejects keeps the line `\ No newline at end of file`. GNU leaves
  it out, and joins the line before it with the next line, so that the file is
  not a diff any more.
- The applet does not read a diff that is indented, or that a mailer changed
  as RFC 934 says. GNU removes the added characters.
- The applet ignores a line `Prereq:`. GNU looks for the version in the file,
  and stops or asks when it is not there.
- GNU writes a temporary file before the first message. So in a directory
  where the user cannot write, the applet writes `patching file` first, and its
  error names the file and not the temporary file.
- For a diff that is damaged, the text of the error can differ, and one of the
  two programs can apply what the other refuses.

### file

The maintainer decided on 2026-12-06 that `file` is an applet, built on
`github.com/xo/magic`. That module is a pure Go port of libmagic 5.48, the
library of `file`, with the rules of `file` compiled in. Its own repository
and the peer session `magic` maintain it. A change that the applet needs in
it goes to that repository, by rule 7 of AGENTS.md. The reference is file
5.48, under the BSD license, and the applet gives its messages, flags and
statuses (W120). On 2026-12-10 the maintainer moved the reference to file
at commit 43504829, after 5.48, which magic v0.10.3 follows (D51). On
2026-12-15 it moved to commit 10b79dc6, which magic v0.10.4 follows, and on
2026-12-25 to commit 30349adc, which magic v0.12.0 follows.

On the same day the maintainer chose how the work splits:

- The command line of file(1) is in the applet, with ox, as for every
  applet. That covers the flags, `-f`, `-F`, `-0`, `-N`, `-n`, the padding
  of the names, the messages and the statuses. magic does not port the
  command line, and its root module keeps no dependency.
- magic proposes to its maintainer a small interface for the kind of a
  file: `Lstat`, `Stat`, `Access`, `ReadLink` and `Open`, with the mode,
  the device numbers and the inode. The applet gives it the files of vfs
  (D49). magic also gives, as the
  result, the text that file(1) prints for a file that it cannot open.
- magic fixes its build for wasip2 and a fault of its package `cfb` under
  TinyGo, gives options for `-Z` and `-E`, and runs TinyGo in its CI.

magic v0.10.0 gives that interface as `magic.FS` and `magic.DetectFS`,
and v0.10.1 fixes what the applet found missing.
On 2026-12-09 the applet moved to it. The applet gives DetectFS the files
of the invocation through vfs, with the text of glibc for each error, as
the other applets print it. `-E`, `-Z` and `-P bytes=0` use the options
of magic. W120 lists what the applet still does itself.

magic adds about 1 MB to a stripped binary of Go, and its rules take about
10 MB of memory after the first use, as the magic session measured on
2026-12-06. The rules cannot be cut down.

The maintainer also said that the formats of compression that Go lacks can
have applets: `unxz`, `xzcat`, `unlzma`, `lzcat` and `unzstd`, and others
that a maintainer chooses. The packages of magic only decode for its
detection, so the applets use the pure Go modules that magic uses,
`github.com/ulikunitz/xz` and `github.com/klauspost/compress/zstd`, which
read a stream in bounded memory (W121). Since D63, `xz` and `lzma` also
compress, with the same module. "Compressors" below gives the details
(W156).

### Compressors

D63 lets an applet that compresses write other bytes than its reference.
The applets `gzip`, `bzip2`, `xz` and `lzma` use this rule (W156):

- `gzip` compresses with `compress/flate`. `bzip2` compresses with a copy
  of the writer of `github.com/dsnet/compress/bzip2`, under the BSD
  license, in `applets/bzip2/internal/bzip2w`. The module is not
  maintained, and the maintainer decided on 2026-12-19 that hail keeps
  only the writer and does not follow the module. The copy keeps the
  license of dsnet, and the package comment names the commit. `bzip2`
  decompresses with `compress/bzip2`.
- `xz` and `lzma` code the LZMA and LZMA2 data with
  `github.com/ulikunitz/xz`, under the BSD license. The applet writes the
  container of `.xz` itself, as xz does with one thread: one block, or a
  block for each `--block-size` bytes, and no block for no data.
- Each module and the copy build and run under TinyGo.

The flags, the names of the files, the messages and the statuses follow
the reference. These differ:

- The compressed bytes. So do the numbers that depend on them: the
  compressed size and the ratio in the line of `-v`, and the sizes and the
  ratios that `xz -l` and `gzip -l` show for a file that the applet wrote.
  The golden answers hold none of these numbers. The cases that list or
  test a file hold bytes that the reference or the applet wrote, and both
  programs read the same bytes.
- For no data, the bytes are the same as those of the reference, in each
  format. The cases that compress use no data.
- A level of `xz` from `-0` to `-9` sets only the size of the dictionary
  of its preset. `-e`, the chains of filters such as `--lzma2=` and `--x86`,
  `--block-list`, `-M` and the other limits of memory are taken and change
  nothing. `-T` is taken, and the applet uses one thread.
- `xz --format=raw` writes and reads LZMA2 with the dictionary of the
  preset. With a chain of filters, the applet refuses the raw format.
- `xz -lvv` reads the header of each block, and the applet refuses it.
- `bzip2 -dcf` on data that is not bzip2 copies the rest of the standard
  input, and does not read it again from its start, as bzip2 does with a
  file that it can rewind.
- `bzip2 -V` writes the version and ends. bzip2 writes its license and
  then compresses the standard input.

The tests check the round trip both ways, as D63 asks. `TestRoundTrip` in
each package runs the reference when it is on the path. The reference
decompresses what the applet wrote, and the applet decompresses what the
reference wrote, and both give back the data.

The applets of W203 and W204 follow the same rules:

- `zstd`, `unzstd` and `zstdcat` follow Zstandard 1.6.0. They read and
  write the blocks with `github.com/klauspost/compress/zstd`, under the BSD
  license. The applet reads the header of each frame first, so the limit
  of `--memory`, 128 MiB by default as in zstd, holds before it takes any
  memory. When it writes, it replaces the header of the module, so that the
  size, the window and the ID of the dictionary follow the flags.
  `--format=` with `gzip`, `xz`, `lzma` or `lz4` writes that format, and
  the applet reads all of them.
- `lz4`, `unlz4` and `lz4cat` follow LZ4 1.12.0. The package
  `applets/internal/lz4` holds the block format, the frame format, the
  legacy format and the checksum XXH32. It is written from the documents of
  the format.
- `brotli` follows brotli 1.2.1, on `github.com/andybalholm/brotli`, under
  the MIT license. That module has no comment, so the applet writes and
  checks the block of `-C` itself.
- `lzip` follows lzip 1.26. It compresses with
  `github.com/ulikunitz/xz/lzma`, and decodes the format itself. The table
  of the decoder starts at 64 KiB and grows with the data. A header that
  declares a dictionary of 512 MiB for a short file costs nothing.
- `compress` and `uncompress` follow ncompress 5.0. The applet holds a coder
  of its own, because `compress/lzw` of Go stops at 12 bits and does not
  write the groups of `.Z`.
- `gzip`, `gunzip`, `zcat` and `gzcat` read `.Z` files too, as GNU gzip
  does.

`gzcat` is `zcat` of GNU gzip under another name, and names itself `gzcat`
in its messages (W231). GNU gzip has no such name. The `gzcat` of macOS
and of the BSD systems is another program, and hail does not follow it:

- It also reads the files of bzip2, lzip and xz. The applet refuses them.
- Its messages have other words. An error of an operand gives the status 1,
  and an error that ends the program gives 2. In GNU gzip an error gives 1
  and a warning gives 2.
- It reads every flag of the variable `GZIP`. GNU gzip reads only the
  levels.
- On macOS, `zcat x` reads `x.Z` in the mode of Unix 2003, and `gzcat x`
  does not. That is why scripts for macOS use `gzcat`. In hail the two names
  do the same.

`zstd` differs from its reference in these ways:

- `--patch-from` finds less, because the module does not look for matches
  at a long distance. The patch of a large file can be much larger than
  the patch of zstd. The applet uses level 12 for every patch. `--long`
  gives a larger window, up to 2^29, and nothing more.
- The applet uses one thread. `-T`, `-B`, `--adapt`, `--rsyncable`,
  `--sparse` and `--asyncio` are checked, and change nothing.
- `-b`, `--train`, `--trace` and `--show-default-cparams` end with a
  message and the status 1 (W217).
- `zstd -dc` of a frame with a cut checksum writes only the message. zstd
  writes the last block first.
- There is no line of progress, and `-vv` shows no load of the processor.
- `-r` works in the order of the names. zstd uses the order of the folder.
- A damaged dictionary leaves no output file. zstd leaves an empty one.

`lz4` differs in the bytes, in the order of `-r` and in the texts that
name threads, as `zstd` does. `-b` ends with a message.
As lz4 1.12.0 does, it reads a symbolic link only with `-f`, or when the
output is the standard output or `/dev/null`. `-r` skips the links in a
folder. An output that exists is removed and made again, so the target of a
link and the other names of the file keep their data.

`brotli` differs in these ways:

- `-D` ends with a message, because the module has no dictionaries (W218).
- `--large_window` above 24 writes a window of 24 bits. The applet reads
  windows of up to 28 bits and refuses 29 and 30, to bound the memory.
- `-C` with `-d` compares only a comment at the start of the stream.
- The time that `-v` shows is that of the clock, not of the processor.

`lzip` checks `-m` and does not use it. A level sets only the size of the
dictionary. There is no line of progress on a terminal, and no message
after an interrupt, which removes the output as lzip does.

`compress` writes the bytes of ncompress at each width but 9. For `-b 9`,
ncompress writes a file that no program reads, and the applet writes a
good one. `uncompress -f` of a file that is empty or not in the format
`.Z` keeps the input and ends with status 2. ncompress deletes the input
and leaves an empty file. A new file of `compress` or `lzip` keeps the
fraction of a second of its time.

The package `applets/zwrap` holds the applets for the scripts of gzip,
bzip2 and XZ Utils. A decompressor writes to a pipe of 64 KiB in memory,
and `grep`, `cmp`, `diff`, `less` or `more` reads it in the same process.
The variables `GREP`, `CMP`, `DIFF` and `PAGER` name another program, which
`sh -c` runs, as in the scripts. They differ from the scripts in these
ways:

- `zgrep` and `xzgrep` take flags after the pattern and the files. The
  scripts stop at the pattern when bash runs them as `sh`, as on Arch
  Linux, and do not stop there under dash.
- With two compressed files, the messages name `/dev/fd/5`. `bzdiff` names
  a temporary file. The applets take names with spaces, which `bzcmp`
  and `bzdiff` split.
- `xzgrep` and `xzdiff` start `lzop`, `zstd` and `lz4` from `PATH` for the
  files of those programs.
- `gzexe`, `bzegrep` and `bzfgrep` are not applets.

`gzip` ends at the first damaged file, as GNU gzip does (W312). The files
after it stay as they are, and the status is 1. A file is damaged when it
ends too early, or when its data does not follow the format. A wrong checksum
or length also ends `gzip -d`, but `-t` and `-l` go on. After a header that
`gzip` does not know, such as that of a file that is not compressed, it goes
on with the next file. Bytes after the end of the data give a warning and
the status 2. `gunzip` and `zcat` do the same. `zgrep` starts one `gzip` for
each file, so it goes on.

`gzip` differs from GNU gzip in these ways:

- It does not read the formats of pack, lzh and zip.
- `-l` writes one line of totals, at the end. GNU gzip writes another one
  for each file that it leaves out.
- It keeps the input and the old output when the data is damaged. GNU gzip
  removes one of them in some of these cases.
- `-dc` can write a part of the damaged block before it ends.

### lzop

`lzop`, `unlzop` and `lzopcat` follow lzop 1.04 (W304). lzop and its library LZO
are under the GPL, and hail is not, so the package `applets/internal/lzo` holds
no code of them and no port of them. Its sources are:

- the description of the stream LZO1X in the documentation of the Linux kernel,
  `Documentation/staging/lzo.rst`
- the reader of libarchive for the format of the file, under the BSD license
- the answers of lzop to files that were made for this

The compressor is of hail, and so are its levels:

| Level | What it does |
| --- | --- |
| `-1` | One table of 8192 positions. |
| `-2` to `-6` | One table of 32768 positions. All of them write the same bytes, as in lzop. |
| `-7` to `-9` | Chains of positions, and a search for the shortest block. A higher level looks at more positions. |

On 9.5 MB of source code and on 3 MB of programs, on a host with other work, the
applet and lzop gave these sizes and speeds, with the start of the process:

| Run | Source, applet | Source, lzop | Programs, applet | Programs, lzop |
| --- | --- | --- | --- | --- |
| `-1` | 42.7%, 83 MB/s | 46.6%, 148 MB/s | 24.7%, 92 MB/s | 23.4%, 187 MB/s |
| `-3` | 42.2%, 83 MB/s | 46.2%, 148 MB/s | 22.4%, 93 MB/s | 23.3%, 190 MB/s |
| `-7` | 32.2%, 4 MB/s | 33.1%, 8 MB/s | 18.7%, 10 MB/s | 18.2%, 18 MB/s |
| `-9` | 31.7%, 2 MB/s | 32.7%, 5 MB/s | 17.9%, 2 MB/s | 18.1%, 5 MB/s |

The applet differs from lzop in these ways:

- The compressed bytes, and the sizes and ratios that depend on them.
- `--filter` with `-CC` writes only the checksum of the data. lzop writes the
  checksum of the compressed data too, and then it cannot read its own file when
  a block did not get smaller. The applet reads such a file.
- It reads blocks of up to 64 MiB, which is the limit of the format. lzop reads
  no block above 256 KiB. Both write blocks of 256 KiB. The memory for a block
  grows with the data that is there, and not with the size that a header names.
- It does not take the bits for setuid, setgid and the sticky bit from a file.
- `-I` ends with a message. `-T` is checked, and the applet uses one thread.
- `-N`, `-P` and `-x` refuse a stored name that is empty or has a part `.` or
  `..`, as lzop does. On Windows they also refuse a name with a backslash or a
  colon.
- An output that is a link to the input is refused. lzop empties the input, or
  reads its own output without end.
- A file with a filter that does not exist fails alone, and the next file
  follows. lzop ends there.
- `-t` counts only the files that passed.
- A standard input that ends too soon gives "unexpected end of file". lzop writes
  the text of an error from before.
- A file that is not a regular file, such as `/dev/null`, gets no time and no
  mode, and there is no warning.
- A partial output that stays after an error has the mode of the header.
- A stored time after the year 9999 shows no date, and is not set.
- Some headers end lzop with a signal. The applet writes a message, or reads
  the file.

`tar` has `--lzop`, and `-a` uses it for a name that ends in `.lzo`. As in GNU
tar, `-a` does not know `.tzo`. tar finds the format by its first bytes when it
reads an archive, so it reads every name, and it needs `--lzop` only for an
archive that comes through a pipe. It does not start the program `lzop`.

### pstree and lsblk

`pstree` follows psmisc 23.7, and `lsblk` follows util-linux 2.42 (W155).
Both read the files of the invocation through vfs. `pstree` reads `/proc`
with the reader of `ps`. `lsblk` reads `/sys/block`, `/sys/dev/block`,
`/proc/self/mountinfo` and `/proc/swaps`. Outside Linux, the host gives
the processes and the devices instead. "The process commands outside
Linux" and "The system commands outside Linux" below say where. The tests
give each applet a `/proc` or a `/sys` in memory. The answers came
from psmisc and util-linux with the same files, and `lsblk --sysroot`
read them for util-linux.

`pstree` takes the name of the user from the user ID in
`/proc/PID/status`. It does not support `-C`, `-N`, `-S` and `-Z`, which
need SELinux and the namespaces of a process.

`lsblk` differs from util-linux in these ways:

- The labels, the UUIDs and the types of file systems come from the database
  of udev in `/run/udev/data`, or from the files in `dev` under `--sysroot`,
  as util-linux reads them there. Without udev, `lsblk` reads the superblocks
  with the package of `blkid`, for a user who can read the device (W302).
- It does not fit the columns to the width of the terminal.
- It does not support `-A`, `-E`, `-M`, `-s`, `-T`, `-w`, `-x`,
  `--hyperlink` and `--properties-by`. Each gives an error with status 1.
- util-linux applies `-I` and `-e` to the entries of `/sys/block` in the
  order that the directory gives them. When it drops a holder, such as a
  RAID, it drops it from the parents that it read before, but a parent
  that it reads later still shows it. The applet hides such a holder
  under every parent.
- Without `--sysroot`, a system with no `/sys/block` is an error with
  status 32. util-linux shows nothing there.

`-Q`, `--highlight`, `--ct-filter` and `--ct` work as in util-linux 2.42.4
(W309). "The filters of lsblk, lsns and findmnt" below describes the language.
With `-Q`, the table and the JSON are lists, as with `-l`. A counter sees each
device once, and the counters come after the output, also after JSON.
`--highlight` colors a line only on a terminal with colors.

### The filters of lsblk, lsns and findmnt

`-Q EXPR` shows only the rows for which `EXPR` is true (W309). `lslocks` has it too (W333). The manual page
scols-filter(5) of util-linux describes the language. The package
`applets/internal/smartcols` has it, and util-linux 2.42.4 is the reference. The
library libsmartcols is under the LGPL, so the code comes from the manual and from
runs of the programs, and not from the source of the library.

The real programs differ from the manual here, and hail does what they do:

- `&&` and `||` have the same rank, and the left one comes first. Write
  parentheses in an expression with both.
- A name of an operator, such as `and` or `GE`, has only small or only capital
  letters.
- A string has no escapes. A string and the value of a column lose the blanks at
  their ends.
- A size in `lsblk` is a number of bytes. A size in `findmnt` is a text such as
  `1.5G`, and a number only with `-b`.
- A column of `lsblk` with more than one line, such as `MOUNTPOINTS`, gives only
  its first line.
- An expression that compares a text such as `ext4` with a number ends the program
  with status 1 and no rows.

These parts differ from the reference:

- A character that the language does not know is a syntax error. The reference writes
  that character to the standard output and goes on.
- The right side of `=~` and `!~` must be a string in quotes, and anything else is a
  syntax error. The reference crashes on a number there, and takes the name of a
  column as the text `(null)`.
- `lsns -Q EXPR NAMESPACE` filters the processes of the namespace. The reference
  ends with an error for every filter that names a column.
- `findmnt -f -Q EXPR` with an operand ends when no mount fits. The reference
  never ends there.
- When a filter cannot compare a value, the message says `Invalid argument`. The
  reference can name the last error of another call, or `Success`.

### findmnt

`findmnt` follows util-linux 2.42.4 (W294). It lists the mounts from
`/proc/self/mountinfo`, those of another process with `-N`, the entries of an
fstab with `-s`, and those of a file with `-F`. It writes a tree, a list, raw
lines, pairs and JSON, and `--verify` checks an fstab. `genfstab` of
arch-install-scripts needs it.

macOS, the BSD systems and Windows give their mounts by a call, which knows no
number of a mount. There `findmnt` makes the tree from the paths. The columns
`ID`, `PARENT`, `MAJ:MIN`, `PROPAGATION`, `OPT-FIELDS` and `TID` are empty, and
`-N` is an error.

These parts differ from util-linux:

- It does not support `--poll`, `--hyperlink`, `--uniq-id` and
  `--kernel=listmount`. Each gives an error with status 1.
- It reads no device. The UUIDs, the labels and the types come from the links
  in `/dev/disk` and from `/run/udev/data`. The column `SOURCES` holds one
  device, also when more devices have the same tag.
- With `-l`, `-r` and `-P`, util-linux does not apply `--real`, `--pseudo`,
  `--shadowed` and a lone `-i`. The applet applies them.
- With `-f`, a source and a mount point together, util-linux does not look at
  the mount point. The applet does.
- `-P --tree` writes no lines of the tree.
- In a terminal that is too narrow, util-linux starts a new line after a wide
  value. The applet cuts only the columns of options.
- util-linux replaces the source `/dev/root` with the real device. The applet
  shows it as the table gives it.
- The texts of `--help` and `--list-columns` are those of hail.

### unshare

`unshare` follows util-linux 2.42.4. A user who is not root can map one ID
alone. For more, `--map-auto`, `--map-subids`, `--map-users` and
`--map-groups` run the programs `newuidmap` and `newgidmap` of the host, which
have the right to write a range from `/etc/subuid` and `/etc/subgid` (W293).
Root writes the maps itself.

These parts differ from util-linux:

- It does not support `--owner`, `--load-interp` and a file that keeps a
  namespace.
- The standalone binary that Go builds has no starter. It refuses the maps of
  ranges for a user who is not root, `--mount-proc`, `--monotonic` and
  `--boottime`. The binary that TinyGo builds has them all, and so does a link
  to hail.
- When the program does not exist and a map fails too, the applet names the
  program.
- When `newgidmap` does not exist, the applet says so before it runs
  `newuidmap`.
- A line of `/etc/subuid` with letters after a number is no entry.

### nsenter

`nsenter` follows util-linux 2.42.4 (W303). It works on Linux only. It has every option
of util-linux but `--follow-context`, which needs SELinux. A user who is not root can
enter a user namespace that they own, and then the other namespaces that it owns. D127
says how a program of Go enters them.

These parts differ from util-linux:

- The applet starts the program as a new process and waits for it. `nsenter` of
  util-linux becomes the program when it does not enter a PID namespace. So the process
  ID of the program is another one.
- As a process of its own, the applet passes SIGHUP, SIGTERM, SIGUSR1 and SIGUSR2 on to
  the program. It drops SIGINT and SIGQUIT, because the terminal sends them to the
  program too. With a PID namespace it passes nothing on, as util-linux does.
- With a PID namespace, util-linux waits in the process between the shell and the
  program. The applet needs no such process, so the shell sees the program itself stop
  and go on.
- With `--all --user=FILE`, the applet enters the user namespace of the file first. It
  then has the right to enter the others. util-linux fails there.
- With `--user-parent` and no `--user`, the applet enters the parent before the
  namespaces of the target. util-linux tries those first, so its message for a failure
  can be another one.
- `--all` leaves out a namespace that the kernel does not have.
- The shell that runs without a program is `$SHELL`, or the one in the database of
  users outside the namespaces. util-linux reads the database inside them.
- When the kernel refuses to run `$SHELL` because it has no `#!`, `/bin/sh` runs it.
- `--join-cgroup` says when the host does not have version 2 of cgroups.
- The number of the descriptor in a message of `--net-socket` can be another one.
- The option `:NSID` needs a kernel with handles of namespaces. A kernel without them
  gives an error.

### lscpu

`lscpu` follows util-linux 2.42.4 (W263). It has the summary, `-e`, `-p`,
`-C`, `-J`, `-r`, `-B`, `-x`, `-y`, `-a`, `-b`, `-c`, `-s`, `--hierarchic` and
`--output-all`. It shares the tables and the JSON with `lsblk`, in
`applets/internal/smartcols`. The tests hold small trees of `/proc` and `/sys`
that hail wrote for six machines. util-linux read the same trees with
`--sysroot`.

These parts differ from the reference:

- The names of the companies and the cores of ARM come from a small table in
  `applets/lscpu/arm.go`. It holds what the public documents of Arm and LLVM
  name, so a spelling can differ. A part that the table lacks shows no name.
- The texts of `--help`, `--list-columns` and `--annotate` are those of hail
  (D53).
- With `-J -y`, a processor that has no core, socket or book gives a value that
  is not valid JSON in the reference. The applet writes a string there.
- The name of the hypervisor of a virtual machine comes from the instruction
  CPUID. Only a build by Go for amd64 has it.
- On a live system of arm64, there is no line `CPU op-mode(s)`. The lines about
  clusters of ARM are not there.
- A damaged file of `/proc` or `/sys` can give another answer. For example, the
  reference can show `-1.0000` for a speed that it cannot read.

Outside Linux, `lscpu` without `--sysroot` asks the part `CPUs` of the host. No
system gives the line `Flags`.

| System | What it shows |
| --- | --- |
| macOS | The model, the counts of cores and sockets, the caches and the speeds. `-e`, `-p` and `-C` show the counts, and not which processors share a core or a cache. |
| FreeBSD, NetBSD, OpenBSD | The same, from sysctl and CPUID. A processor of Intel with two kinds of cores shows no counts of cores and no caches. |
| Windows | The model, and the core, the socket, the node and the caches of each processor. |

### lsns and lsmem

Both follow util-linux 2.42.4 (W287), and share the tables and the JSON with
`lscpu`. They have all the columns and the options of the reference. "The filters of
lsblk, lsns and findmnt" above describes `lsns -Q`.

`lsns` reads `/proc`. The part `Namespaces` of the host gives the owner and the
parent of a namespace, its number for `NETNSID`, and the namespaces that only a
socket keeps. The namespaces that only a mount keeps come from
`/proc/self/mountinfo`. A normal user sees the processes that `/proc` shows to
that user, as with the reference.

`lsmem` reads `/sys/devices/system/memory`, and `/sys/firmware/memory` on a
machine that can add memory.

These parts differ from the reference:

- `lsns -J` writes every mount of a namespace in `nsfs`, with a comma between
  them. The reference writes the first one and an empty line.
- When a mount hides the file of a namespace, `lsns` leaves that namespace out.
  The reference warns, or shows it with the type of another file.
- `lsmem -o CONFIGURED,NODE` works on a machine that cannot add memory. The
  reference drops the first column and then stops with an error.
- `lsmem` says that a folder has no blocks. The reference shows the text of an
  error that has nothing to do with it.
- The texts of `--help` and of `lsns -H` are those of hail (D53).

Neither has an answer outside Linux, so each fails there with a message and status
1 (D90):

- The other systems have no namespaces. A jail of FreeBSD is a different thing, and
  `lsns` has no column for it.
- The other systems do not divide the memory into blocks that can go on and off.
  Of the three totals of `lsmem`, only the online memory has something close to it
  there, and `free` shows that number. A summary with one line of three could pass
  for a full answer. `lsmem --sysroot` reads a copy of the files of Linux on
  every system.

### lslocks, lsipc and ipcmk

These follow util-linux 2.42.4 (W333). `lslocks` and `lsipc` have the columns, the options and
the forms of the output of the reference: the table, `-r`, `-J`, `-n` and the others. "The filters
of lsblk, lsns and findmnt" above describes `lslocks -Q`. `lsipc` and `ipcmk` are in the package of
`ipcs`, and use the part `IPC` of the host.

| System | `lslocks` | System V IPC | POSIX IPC |
| --- | --- | --- | --- |
| Linux | `/proc/locks` | yes | `lsipc` and `ipcmk` |
| macOS | a message | yes | a message |
| FreeBSD | 13.2 and later, from the parameter `kern.lockf` | yes | a message |
| NetBSD, OpenBSD | a message | yes | a message |
| Windows, DragonFly BSD, WebAssembly | a message | a message | a message |

A message ends the applet with status 1 (D90). On macOS and the BSD systems, `ipcs` and `ipcrm`
work too. Before, they were for Linux only. A system that does not count the
resident pages of shared memory gets no such line in `ipcs -m -u`.

On FreeBSD, a lock of `flock` and a lock of another host name no process, so `lslocks` shows them
without one.

`lslocks` differs from the reference in these points:

- `-J` with the column `HOLDERS` gives valid JSON. The reference leaves out a colon.
- A lock belongs to an open file when the device and the inode are the same. The reference compares
  only the inode for some files, and can show the size or the mode of another file.

`lsipc` differs in these points:

- The group of the creator of shared memory is in `CGID`. The reference shows the user there.
- `-P` shows the permissions of a message queue as a number too. The reference shows nothing.
- `-J` names its list when it has no rows. The reference writes an empty name.
- `-S -N NAME` says that it did not find a semaphore. The reference says "message queue".
- A column that does not go with the kind of object is an error. The reference shows blanks, and refuses
  `USEDBYTES` and `MSGS` for a POSIX queue, which has them.
- Two kinds of object in one command line are an error. The reference mixes the tables.
- On a narrow terminal, only `COMMAND` gets shorter.
- A control character in a command line shows as an escape, also in the list of one object (D82).
- An object that is not there gives a message and status 0, as with the reference.

`ipcmk` makes shared memory (`-M`), a semaphore set (`-S`), a message queue (`-Q`), and on Linux their
POSIX forms (`-m`, `-s`, `-q` with `-n NAME`). A bad mode gives `failed to parse mode: 'x'`, where the
reference adds `Success`.

The tests give the applets canned objects, and compare with the answers that the test recorded from
util-linux with `-record`. For this, `applets/internal/scenetest` runs the reference in a namespace on
the same files, with a library in place of the calls of the kernel. Other tests make real objects and
locks on each system, find them, and remove them also when the test fails.

### lspci, lsusb and lsscsi

`lspci` follows pciutils 3.15.0, `lsusb` follows usbutils 020, and `lsscsi`
follows lsscsi 0.32 (W288). They share `applets/internal/sysdev`, which reads
the files of `/sys` and the lists of names. `lspci` reads `pci.ids`, and `lsusb`
reads `usb.ids`. They look for the list of the system in `/usr/share/hwdata`,
`/usr/share/misc` and the folders of the packages of the BSD systems and macOS. A
list can be packed with gzip. When the system has no list, they use the copy that
hail carries (D125, W301). The list of the system always comes first, because it
can be newer. `lspci -n` without `-v` reads no list, and `lspci -i FILE`
reads only that file.

All three read data that a device chooses. Each offset has a bound, and a chain
of capabilities or of bridges that goes around ends. On a terminal, a control
character of a device shows as `?` (D82).

`lspci` has `-m`, `-mm`, `-vm`, `-vmm`, `-t`, `-v` to `-vvv`, `-k`, `-x` to
`-xxxx`, `-b`, `-D`, `-P`, `-PP`, `-n`, `-nn`, `-s`, `-d`, `-i`, `-F`, `-A` and
`-O`. These parts differ from pciutils:

- `-q` and `-Q` ask a server of DNS for names. `-M`, `-H` and `-p` reach the
  hardware or old lists, and `-G` is for the authors of pciutils. Each ends with
  a message.
- These capabilities show their name, and `<?>` or no details: HyperTransport,
  the registers of AGP 3, Power Budgeting, Root Complex Link, Multicast, CXL,
  Device 3, IDE and the two of the Flit mode.
- The letter of a pin of an interrupt is the right one. pciutils 3.15.0 writes `B`
  for the pin A.
- With `-b` and in a dump, a region with an address of 64 bits is one region.
  pciutils also shows its high half as a region of its own.
- pciutils crashes on a bridge with the bus 0 behind it in some trees, and on two
  bridges that hold each other. The applet writes a tree for both.
- Names come from `pci.ids` only. pciutils also reads the database of udev, unless
  `-O hwdb.disable=1` is there.

`lsusb` has `-v`, `-s`, `-d`, `-D`, `-t` and `-V`. It reads only `/sys`, so no user
needs a right on a device. These parts differ from usbutils:

- What only the device itself knows is not there: the descriptor of a hub, the
  qualifier, the status, the BOS descriptor and the reports of HID.
- The strings of the configuration and the interfaces come from `/sys`, so each
  user sees them. usbutils shows them only to a user who can open the device.
- A device whose descriptors lie about their number or their size shows each
  descriptor that is there. usbutils shows none of them.
- Audio of the classes 2 and 3, and the formats of a video stream that usbutils
  leaves out or cuts, show as bytes.

`lsscsi` has each option of lsscsi 0.32. That release has no `-J`. These parts
differ from it:

- `-w` takes the name from the links `wwn-*` of udev. lsscsi 0.32 takes it from
  the links `scsi-*`, and writes the kind of the name as its first digit.
- `-HtL` and `-Htv` show the details of the transport. lsscsi 0.32 loses the path
  to them.
- `-Hd` shows the numbers of a controller of NVMe.
- The namespaces of NVMe come in the order of their numbers.

The tests hold small trees of `/sys` that hail wrote. The references read the
same trees.

| System | `lspci` | `lsusb` | `lsscsi` |
| --- | --- | --- | --- |
| Linux | `/sys/bus/pci`, or `/proc/bus/pci` | `/sys/bus/usb` | `/sys/bus/scsi` and `/sys/class/nvme` |
| FreeBSD | The ioctls of `/dev/pci`. The configuration space needs root | The nodes `/dev/ugen*`, for root or the group `operator` | No |
| NetBSD | The ioctls of `/dev/pci*`, as root | The nodes `/dev/usb*`. The descriptors need a node that the user can write | No |
| OpenBSD | The ioctls of `/dev/pci*`, as root | The nodes `/dev/usb*`, as root. `-t` ends with a message, because the system does not tell the hub of a device | No |
| macOS | The numbers and the classes, from IOKit. There is no configuration space | The devices and the tree, from IOKit. There are no descriptors | No |
| Windows | The numbers, the classes and the drivers, from SetupAPI. There is no configuration space | The devices, the tree and the descriptors, from the hubs | The disks and the CD drives, without `-H`, `-l`, `-u`, `-i`, `-w`, `-g`, `-d`, `-p` and `-P` |

`No` means that the applet ends with a message and the status 1.

### iostat and mpstat

Both follow sysstat 12.8.0 (W263), and share `applets/internal/sysstat`. The
clock comes from the invocation. Ctrl-C ends the wait, and `mpstat` then writes
its averages, as the reference does.

These parts differ from the reference:

- A usage error points to `--help`, where the reference prints its help. The
  reference has no `--help`.
- Dates and times have the form of the C locale. `S_TIME_FORMAT=ISO` works.
- `iostat -g` writes the right totals and the right mean of `%util`. In later
  reports, the reference counts the members of a group again.
- `iostat` shows the disks in the order of the system. For `-g` without a
  device, the reference uses the order of a folder.
- `iostat -N` works at any place on the line. In the reference, it changes only
  the names after it.
- `iostat DEVICE` shows a device that appears after the start. A device that
  goes away and comes back is compared with its last counters. A device that is
  named twice shows once.
- `iostat -o JSON -x` with a group that has no disk writes valid JSON.
- `mpstat -I` without `/proc/interrupts` or `/proc/softirqs` gives an error with
  status 2. The reference shows empty tables.
- `mpstat -H` changes nothing. The applet always finds a processor that goes
  away or comes back.

Outside Linux, the times come from the part `Procs` of the host, as for
`vmstat`. A state that the system does not count, such as `%iowait`, shows
0.00. The counters of the disks come from the part `DiskIO`. A report leaves
out each column whose counter the system does not give, and shows whole disks
only.

| System | `iostat` | `mpstat` |
| --- | --- | --- |
| macOS | `-c` only. The counters of the disks need IOKit, and `iostat` says so with status 1. | Yes, without `-I` |
| FreeBSD | All but the merged requests and the flushes | Yes, with `-I SUM` |
| NetBSD | The counts, the sizes, the queue and `%util` | Yes, without `-I` |
| OpenBSD | The counts, the sizes and `%util` | Yes, without `-I` |
| Windows | All but the discards, the merged requests and the flushes. The names are those of `lsblk`, such as `sda`. | Yes, with `-I SUM` |

`mpstat -T` and `-I CPU` need files of Linux, and give an error on the other
systems.

### sdiff

The maintainer decided on 2026-12-11 that `sdiff` is an applet, in the list
`other` of the manifest (W132). Its reference is sdiff of GNU diffutils
3.12. GNU sdiff starts GNU diff as a child. Without `-o`, it runs `diff -y`
in its place. With `-o FILE`, it reads the output of
`diff --sdiff-merge-assist`, shows each change side by side, and asks the
user which lines go into FILE. The applet runs the applet `diff` in its own
process in the same way. So the two applets share one engine, and the
output, the messages and the statuses of `sdiff` are those of `diff`.
`--diff-program` names another program, which the applet starts through
the runner (D48).

The commands `e`, `eb`, `ed`, `el` and `er` of the merge start an editor
on a temporary file. The editor is the program that `EDITOR` names, or
`ed`. The file is in `TMPDIR`, or in `/tmp`. The applet starts the editor
through the runner, so a build that cannot start a program cannot edit.

The applet differs from GNU sdiff in two ways. GNU sdiff ignores `SIGINT`
while the editor runs. An applet cannot change how its process takes a
signal (D49), so Ctrl-C in the editor also ends the applet. GNU sdiff
reads the output of diff while diff runs. The applet runs diff to its end
first, so a message of diff on the standard error comes before the first
question.

### diff3

`diff3` follows diff3 of GNU diffutils 3.12 (W327). GNU diff3 starts `diff` two times, and the applet
runs the applet `diff` two times in its own process. `--diff-program` names another program, which
the applet starts through the runner (D48). It shows the changes of three files, writes a script for
`ed` with `-e`, `-E`, `-x`, `-X`, `-A` and `-3`, and merges with `-m`.

It differs from GNU diff3 in two ways:

- With `-m`, MYFILE can be the standard input. GNU diff3 opens MYFILE a second time, and fails.
- With `-E`, the command `s` of the script names the lines that the script adds. GNU diff3 also
  counts lines that the script does not have, so its command can change other lines.

### icdiff

The maintainer decided on 2026-12-11 that `icdiff` is an applet. It is the
the program icdiff, which shows two files side by side in color (W133).
D51 makes it the reference, because GNU has no such program. The maintainer
answered the questions of the applet on the same day:

- The reference is icdiff at the tag `release-2.0.10`, commit `e8dd4a3`,
  run by Python 3.14. icdiff takes its matches from the module `difflib`
  of Python, and another release of Python can give other output for the
  same files.
- The code of icdiff and of Python is under the PSF license, and no part
  of hail reads it. The maintainer decided on 2026-12-12 that the applet
  is written from the behavior of icdiff: its documentation, its help and
  the answers that `appletgolden` records.
- The package `applets/icdiff` has its own matcher of lines. It does not
  use the engine of `applets/diff`, because that engine follows GNU diff,
  and icdiff finds other matches.
- The applet gives the help of icdiff 2.0.10, wrapped as icdiff wraps it,
  with the width from `COLUMNS`, and the errors of its options with the
  status 2. This is an exception to D53 for icdiff. The
  help of icdiff is the interface that its users know, and it is not under
  the GPL. `--version` follows D53.
- The applet has no `--encoding` and no `--output-encoding`. It reads and
  writes UTF-8 only, and its help does not list those two options. A file
  that is not valid UTF-8 gives the message of icdiff, with the place of
  the error that Python gives.
- Where icdiff ends with a traceback of Python, or loops without end, the
  applet writes one line `icdiff: ...` to the standard error and ends with
  the status 2. This holds for a value of `--cols`, `--head`, `--tabsize`
  or `-U` that `int()` refuses, a negative `-U`, a label that `str.format`
  refuses, `--is-git-diff` without `BASE`, and a color map without a colon.
  It also holds, without `-t`, for a width that gives the text a column of
  less than 0, or a column too narrow for one wide character. The golden
  files do not hold these cases, because a traceback quotes the source of
  icdiff. A unit test of the package runs them.
- `-E` takes a pattern of the module `re` of Python. The applet turns it
  into a pattern of the package `regexp` of Go, with the classes and the
  meaning of `$` of Python. A pattern that Go cannot run, such as one with
  a backreference or a lookaround, ends the applet with the status 2.
- `git-icdiff` is a second name of the package. It runs
  `git difftool --no-prompt --extcmd="icdiff OPTIONS"` with the options of
  the setting `icdiff.options`, and sends the output to the pager of
  `icdiff.pager`, `core.pager`, `PAGER` or `less`, as the script of the
  release does. It runs both programs through the runner of the
  invocation, so it gives no user more than the script gives (D56).
  `ICDIFF_OPTIONS` is only the name that the script gives to the value of
  `icdiff.options`. icdiff reads no variable of that name.

### tar

`tar` follows GNU tar 1.35. An archive can hold two members with one name. The
last one wins, except in one case: of two symbolic links whose targets are
absolute or hold `..`, the first one wins, as in GNU tar (W328).

A symbolic link can lead a later member out of the folder. So `tar` puts an
empty file in the place of each link, and makes the links at the end. GNU tar
does this only for the targets above, and not with `-P`.

These options say what happens to a file that is there before:

| Option | The old file |
| --- | --- |
| none | `tar` removes it, and makes the member anew. |
| `--overwrite` | `tar` writes into it. It does not go through a symbolic link. |
| `-U`, `--unlink-first` | `tar` removes it before it reads the member. |
| `-k`, `--keep-old-files` | It stays, with an error. |
| `--skip-old-files` | It stays, without an error. |

### unzip and zip

The maintainer decided on 2026-12-19 that `unzip` and `zip` are applets on
archive/zip of Go. `unzip` follows Info-ZIP UnZip 6.00, and `zip` follows
Info-ZIP Zip 3.0, which is in the list `other` (W153). Under D63, `zip`
need not write the bytes of Info-ZIP. The unit tests check the round trip
in both directions: Info-ZIP UnZip reads what the applet `zip` writes, and
the applet `unzip` reads what Info-ZIP Zip writes. Both give back the
files, their modes and their times. The golden answers hold the messages,
the statuses, the listings and the extracted files, and not the bytes of
an archive that `zip` writes.

`unzip` lists with `-l`, `-v`, `-Z` and `-Z1`, tests with `-t`, writes
the data to the standard output with `-p`, or with `-c` and the names, shows
the comment with `-z`, and extracts. `-u` extracts the members that are newer
than their file or have none, and `-f` only those that have an older file. It
takes `-d`, `-o`, `-n`, `-q`, `-j`, `-x`, `-C` and the wildcards of Info-ZIP,
in which `*` also matches `/`. It reads its flags as Info-ZIP does: flags before the
archive, and only `-x` and `-d` after it. Without `-o` or `-n`, it asks
before it replaces a file, as Info-ZIP asks. An extraction never writes
outside its folder:

- A leading `/` and each `..` part of a name are removed, with the
  warnings of Info-ZIP.
- A symbolic link of the archive is made only at the end. Until then an
  empty file holds its place, so a later member under the link fails with
  the error of Info-ZIP and is not written. The applet `tar` does the
  same.
- A file that is in the place of a member is removed before the member is
  written. A member is never written through it.

`zip` adds files to a new archive or to one that exists. It takes `-r`,
`-j`, `-q`, `-v`, `-0` to `-9`, `-n`, `-x`, `-i`, `-m`, `-u`, `-f`, `-g`,
`-@`, `-d`, `-y`, `-z`, `-D`, `-X` and `--out`. Without names, `-u` and `-f`
look at the file of each member. An update keeps the comment of the archive.
`zip` writes the archive to a temporary file beside it, and
renames that file at the end, as Info-ZIP does. The archive `-` goes to
the standard output.

The applets differ from Info-ZIP in these ways:

- `zip` walks a folder in the order of the names, and Info-ZIP walks it in
  the order of the file system.
- `zip` compresses with compress/flate, so the sizes, and the percentage
  of a member in the messages, can differ from those of Info-ZIP. Its
  archive has no field of the owner and the group, and does not mark text
  members, so `zipinfo` shows each of its members as binary.
- The help of each applet is the help of hail, after `-h` and after a bad
  flag (D53).
- `unzip` has no passwords. It skips an encrypted member, and a member of
  a method other than Store and Deflate, with the status 81. It has no
  `-a`, `-L`, `-X` or `-K`. `unzip -Z` runs the applet `zipinfo`.
- `zip` has no encryption, no split archives and no `-T`, `-F`, `-l`, `-t`,
  `-o` or `-c`. With `--out` and no names, Info-ZIP copies the members that
  match, and the applet does not.
- A folder that is there before `unzip` keeps its mode and its time, as
  with Info-ZIP (W201).

`unzip` removes the control characters of a name before it looks for `..`
in it, because they can hide a `..`. `-^` keeps them.
The lists show a control character as `^` and a letter.

### zipinfo, funzip and zipgrep

`zipinfo` and `funzip` follow Info-ZIP UnZip 6.00 (W205). `zipinfo` reads
the central directory of the archive itself, because archive/zip of Go
refuses or hides much of what it shows. It takes `-1`, `-2`, `-s`, `-m`,
`-l`, `-v`, `-h`, `-t`, `-C`, `-T`, `-W`, `-z`, `-U`, `-M` and `-Z`. `-M`
changes nothing. `funzip` writes the first member of a zip archive, or the
data of a gzip file, to the standard output. It also reads a member with
the old encryption of zip, with the password in its argument.

They differ from Info-ZIP in these ways:

- For the last entry of an archive that is cut, `zipinfo` stops with the
  status 51. The reference has the same status, and prints random text
  first.
- For the numbers 20 to 29 of a host, `zipinfo` prints `unknown (N)`, and
  the reference prints `(null)`.
- After a zip64 field that is too short, `zipinfo -v` goes on. The
  reference ends the listing.
- `funzip` writes what it could decode of a damaged file. It does not ask
  for a password. It has no Deflate64.

The texts of the verbose listing follow Info-ZIP, so `zipinfo.go` names
the license of Info-ZIP, which is in `applets/zip/LICENSE.infozip`.

`zipgrep` runs the applet `grep` with extended regular expressions on each member of an archive,
in the process of hail (W327). The reference is a script that starts `unzip`, `egrep` and `sed`.
The applet differs in these ways:

- `|` in a pattern separates two patterns. The script puts a backslash before it.
- A flag of `grep` can have its value in the next word, `-e` can stand more than one time, and long
  flags work.
- The name of a member after the archive names only that member. The script takes it as a pattern.
- An archive that it cannot read gives one message and the status 2.

### shasum

`shasum` follows release 6.04 of the program of the Perl module Digest::SHA,
which macOS has too (W231). It lives in `applets/sum`, and shares the
reading, the digests and the loop of a check with `sha256sum`. The applet
comes from the manual of the program and from runs of it, and not from its
code. These parts are its own:

- It reads its arguments as Getopt::Long of Perl does. A long flag can be
  cut short and takes any case, `+tag` is `--tag`, and every mistake gives
  a line. Release 6.04 has no `-S`. `--strict` has no short name.
- `-U` reads the ends of lines of Windows and of old Mac OS as newlines, in
  a file that Perl takes for a text.
- `-0` reads each `0` and `1` as one bit. Go hashes whole bytes only, so the
  applet writes the end of the last block itself.
- In a check, the length of a digest gives the algorithm, and the character
  before the name gives the mode. `-a 512224` and `-a 512256` choose between
  two algorithms of one length. A line that ends with CRLF names a file that
  ends with a carriage return, except in the style of BSD.
- A list that it cannot open ends the check at once. The status is the
  number of the error, such as 2 for a missing list.

The applet differs from the reference in these ways:

- It reports an error of a write, with the status 1. The reference gives no
  message and the status 0.
- It does not write the warnings of Perl, which name a line of a module. The
  reference writes one for a missing file with a newline at the end of its
  name.
- `-U` looks at the first 512 bytes to find out if a file is a text. On a
  pipe, the reference looks only at the bytes that its first read gave.

### ar, ranlib and cpio

`ar` follows GNU binutils 2.47, and `cpio` follows GNU cpio 2.15 (W202).
Each applet reads and writes its formats itself.

`ar` has the operations `d`, `m`, `p`, `q`, `r`, `s`, `t` and `x`, the
modifiers `a`, `b`, `c`, `D`, `f`, `i`, `N`, `o`, `O`, `P`, `S`, `u`, `U`,
`v` and `V`, and `--output`. It writes the table of symbols that a linker
reads. The table holds the symbols of ELF files only. A thin archive, a script of MRI (`-M`) and the dependencies of a
library (`-l`) end with a message. An extraction takes the last part of
the name of a member, as in GNU ar.

On a terminal, `ar`, `cpio` and `more` write a control character of a name
as an escape, such as `\033`. Their references write it as it is. A pipe
gets the name as it is (D82).

`cpio` reads and writes the formats bin, odc, newc, crc, tar, ustar, hpbin
and hpodc, with `-i`, `-o`, `-p` and `-t`. An extraction is safer than that
of GNU cpio:

- `-i` removes a leading `/` from a name, and refuses a name with a part
  `..` with the status 2. GNU cpio keeps both, unless
  `--no-absolute-filenames` is given. `--absolute-filenames` keeps them in
  the applet.
- An empty file holds the place of each symbolic link until the end of the
  run, so no file goes through a link of the archive. The link is made
  only when that file is still in its place.
- `-pu` of a file onto itself keeps the file and writes a message. GNU cpio
  deletes the file.

`cpio` also differs in these ways:

- An archive on another host, `HOST:FILE`, ends with a message, and cpio
  does not ask for the next volume. `--rsh-command` and `-M` do nothing.
- `--only-verify-crc` checks the sums of the format crc only. GNU cpio
  reports false errors for newc and ustar.
- Of a cut archive, the applet keeps every byte that it read of the last
  file. GNU cpio keeps whole blocks of 512 bytes.
- The headers `L` and `x` of GNU tar and of pax are read as regular files,
  as in GNU cpio. The applet `tar` reads them.

`vfs.Mknod` makes a socket for `cpio`. Before, it made a regular file.

`ranlib` writes the symbol table of an archive with the code of `ar s` (W327). It follows ranlib of GNU
binutils 2.47, and takes `-D`, `-U`, `-t`, `-v`, `-V` and `-h`. It has no `--plugin` and no `@FILE`. A flag
that it does not know ends it with the status 1, where the reference goes on.

### nm, size and readelf

These three follow GNU binutils 2.47 (W337). They come from its manuals and its answers, and from the
documents of the formats. `nm` and `size` read ELF, Mach-O with its universal files, and COFF and PE of
Windows. `readelf` reads ELF. Each reads 32 and 64 bits in both byte orders, the members of an archive, and a
thin archive. They work in the same way on every system and in the browser.

A file of these formats is not trusted. `applets/internal/objfile` reads them in place of `debug/elf`,
`debug/macho` and `debug/pe` of Go, which can use much memory for a broken file. The reader checks each offset
and each count against the size of the file before it uses it. `applets/internal/arfile` reads the archives for
them, and for `ar` and `ranlib`.

No control character of a name reaches a terminal (D82). A pipe gets the names of `nm` and `size` as they are.
`readelf` writes a control character of ASCII as `^` and a letter in each case, as the reference does.

What is out, with a message:

- `nm -C`, `readelf -C`: hail holds no code that demangles a name of C++ or Rust.
- `nm -l`, the lines of the source.
- `readelf`: the dump of DWARF (`-w`), CTF, SFrame, the data of LTO (`--lto-syms`), the decompression of a
  section (`-z`), the dump of a relocated section (`-R`) and `-P`.

`nm --plugin` does nothing.

`nm` and `size` differ from the reference in these ways:

- They take an object of Windows for i386. The build of the reference for all systems finds it ambiguous.
- A thin archive whose member is missing ends with the status 1. The reference writes the message and ends
  with 0.
- An empty file gives a message, and `size` ends with the status 3, as for each file that it does not know. The
  reference says nothing and ends with 1.
- A universal file in an archive gives a message.

`readelf` differs in these ways:

- It goes on with the next member when a thin archive lacks one.
- An archive with a cut index, and a file whose headers it cannot read, end with the status 1.
- A place that a table RELR relocates shows the value in the file. The reference shows the value of another
  entry.
- A place far from the start of its section shows its section. The reference writes `<no sym>` after 1 MiB.
- It writes the whole name of a section. The reference cuts it at 255 characters in some lists.
- The notes of the build attributes of GNU show as bytes.
- A wrong value of `--sym-base` is an error.
- It has no names for the relocations of PowerPC VLE. It has names for some new relocations of ARM and RISC-V
  that the reference writes as numbers.

Many messages about a broken file have other words. The names of the relocations come from the constants of Go
and from the documents of the processors. `applets/readelf/unit_test.go` compares them with the constants of Go.

### 7z

`7z` follows 7-Zip 26.06 (W206). The package
`applets/sevenzip/internal/sz` reads and writes the container `.7z`. It is
written from the documents of the format, the public domain C code of the
LZMA SDK, and runs of the program. LZMA and LZMA2 come from
`github.com/ulikunitz/xz/lzma`.

| Part | What works |
| --- | --- |
| Commands | `a`, `u`, `d`, `rn`, `e`, `x`, `t`, `l`, `h` and `i` |
| Read `.7z` | LZMA, LZMA2, Copy, Deflate, BZip2, the filters for x86, ARM and ARM64, Delta, BCJ2, AES-256 and encrypted headers |
| Write `.7z` | LZMA2, LZMA, Deflate, Copy, the same filters without BCJ2, solid blocks, AES-256 and `-mhe` |
| zip | Read and write, with the old encryption ZipCrypto |
| tar, gzip and xz | Read and write |
| bzip2 | Read |

An extraction never writes outside its folder. A name loses a leading `/`
and each part `..`. The links are made after the last archive, and a link
with `..` in its target is refused. The set-user-ID, set-group-ID and
sticky bits are never set. A folder that was there before keeps its mode
and its time, where 7-Zip changes them. Every size of a header has a
limit, and data that `7z` holds in memory has a limit of 1 GiB.

`7z` differs from 7-Zip in these ways:

- The compressed bytes differ (D63). The output of LZMA is about 15 %
  larger, and `7z` uses at most 4 threads by default.
- The first lines show the version and the locale, and no copyright and no
  facts of the machine.
- A password with tar, gzip or xz is an error. 7-Zip writes the data
  without encryption and says nothing.
- `-spf` is refused for `x` and `e`, because it lets a name leave the
  folder.
- `-v`, `-sfx`, `-seml`, `-bt`, `-sse`, `-snld` and `-u` end with the
  status 7. `-scc`, `-scs`, `-slp`, `-stm`, `-w`, `-ssp`, `-ssw` and `-sni`
  are read and change nothing.
- PPMd, Deflate64, the filter for RISC-V and AES in a zip archive end with
  a message (W219).

### rar and unrar

`rar` and `unrar` follow RAR 7.30 of RARLAB (W213). The module
`github.com/xo/magic/compress/rar` reads and writes the format.

| Part | What works |
| --- | --- |
| Commands of `rar` | `a`, `u`, `f`, `m`, `mf`, `d`, `c`, `cw`, `ch`, `k`, `r`, `rc`, `rn`, `rr`, `rv`, `s`, `i` and every command of `unrar` |
| Commands of `unrar` | `e`, `x`, `t`, `p`, `l`, `lt`, `lb`, `v`, `vt` and `vb` |
| Read | RAR 1.3 to 7, solid and encrypted archives, volumes, recovery records, recovery volumes, comments, links and self-extracting archives |
| Write | RAR 5, with all of these. A change keeps the format of an archive of RAR 1.5 to 4. |
| Passwords | `-p`, `-hp`, and a prompt without echo |

An extraction never writes outside its folder:

- A name loses a leading `/` and each part `..`.
- A symbolic link is refused when its target is absolute, or when a `..` in
  the target leads out of the folder or comes after another part.
  RARLAB accepts some targets with a later `..`. `-ola` makes such a link,
  but no member goes through it.
- A member never goes through a link that is below the folder, also when the
  link was there before. A folder takes the place of the link.
- A hard link and a copy can name only a file inside the folder.
- The umask holds for the modes of an archive, and the set-user-ID,
  set-group-ID and sticky bits are never set. RARLAB ignores the umask.
- A control character of a name or of a comment is shown as `\x07`.

An archive that wants a dictionary of more than 4 GiB needs `-md` or `-mdx`,
as with RARLAB.

`m`, `-df` and `-dw` keep a file that changed while `rar` ran. With `-t`,
they keep every file when the test of the new archive finds an error.

They also differ from RARLAB in these ways:

- The packed bytes differ (D63). The tables below show the size and the
  time.
- A new archive holds a service block with the name `RARS`, which `lt`
  shows. The module writes it.
- hail has no self-extracting module. `-sfxNAME` and `sNAME` take the module
  from the file NAME, such as the `default.sfx` of RARLAB.
- The first lines show the version, and no copyright and no state of a
  license. The help is the help of hail (D53).
- The switches `-ilog`, `-me`, `-e` and `-vp` end with the status 7. `-ri`,
  `-isnd`, `-dh`, `-idv` and `-vn` are read and change nothing.
- `-os` ends with the status 7. On Unix, RARLAB does the same. On Windows, a
  message says that hail does not save the streams of NTFS (W230).
- `-mc` names one filter for the whole archive: delta with 1 to 31 channels,
  or x86. The module cannot turn off only one of the filters that it chooses.
  So `-mcd-` and `-mce-` each turn off all filters. A solid archive of RAR 5
  ignores `-mc4d+` and `-mce+`. Only an archive of RAR 2.9 to 4 takes text
  compression (`-mct+`), and the order and the memory of it change nothing.
  The other letters of `-mc` change nothing.
- `-limm` also sets the most memory that the goroutines after the first one
  take. `-limd` does not count the temporary files of the module.
- `-sca` and `-sco` read UTF-8 in every locale.
- `i` finds a text also after bytes that are not UTF-8. RARLAB stops there.
  `i` ends with the status 7 for a letter that it does not know, and RARLAB
  ignores the letter.
- With `-r`, only `i` looks for archives in the folders below. RARLAB does it
  for `t` too.
- `-oi2`, `-oi3` and `-oi4` write groups of the same size in the order of
  their names.
- A percentage can differ for volumes with recovery records or encrypted
  headers, for old volumes, for more than one archive in a run, and in `r`.
- A member with a damaged header is not in the list, and `a` and `u` refuse
  such an archive. RARLAB shows the damaged name.
- A change of an archive that is cut gives a whole archive. RARLAB leaves the
  cut in, and does not find the files that it adds after it.
- `k`, `s-` and `rv` of a file that is no archive end with the status 13,
  and those of RARLAB with 0.
- A link to a folder above it ends the walk of `-r` at once. RARLAB follows
  it about 40 times.
- Volumes of about 10 to 40 kB with a recovery record can fail with "the
  volumes are too small for the headers". The fault is in the module.

`-mtN` packs on N goroutines, from 1 to 64 as in RARLAB. Without it, `rar`
takes one for each processor. The archive has the same bytes for every number.
With RARLAB, the bytes depend on the number.

A goroutine that packs a file takes about 16 MB and 8 times the size of the
file, or of the dictionary when that is smaller. So without `-mt`, the
goroutines after the first one take at most a quarter of the memory that the
system has left, and at most 1 GiB. On Linux, the limit of the control group
counts too. A number after `-mt` holds as it is.

These runs are of 2026-12-27, on 16 processors of a machine that was busy with
other work, so the times are rough. "One" is `-mt1`, which is how hail packed
before.

| Data | hail, one | hail, no `-mt` | RARLAB, `-mt1` | RARLAB, `-mt16` |
| --- | --- | --- | --- | --- |
| Text, one file of 36 MB | 20.3 s, 152 MB | 14.6 s, 160 MB | 9.1 s, 288 MB | 1.5 s, 311 MB |
| Programs, one file of 40 MB | 28.2 s, 214 MB | 20.9 s, 236 MB | 11.8 s, 288 MB | 2.1 s, 311 MB |
| Random bytes, 40 MB | 0.6 s, 80 MB | 0.4 s, 79 MB | 17.5 s, 292 MB | 4.7 s, 316 MB |
| 24 files of 1 MB | 17.3 s, 119 MB | 3.5 s, 509 MB | 4.5 s, 34 MB | 1.6 s, 49 MB |
| Small Go files, 4.5 MB | 2.6 s, 37 MB | 0.5 s, 295 MB | 0.7 s, 20 MB | 0.7 s, 24 MB |
| 8 files of 12 MB | 67.1 s, 209 MB | 11.6 s, 992 MB | not measured | not measured |

In a control group of 200 MB, the 24 files of 1 MB take 13.0 s and 152 MB.

| Data | hail | RARLAB, `-mt1` |
| --- | --- | --- |
| Text, one file of 36 MB | 5,222,098 bytes | 5,039,708 bytes |
| Programs, one file of 40 MB | 12,301,273 bytes | 10,085,218 bytes |
| Random bytes, 40 MB | 40,000,200 bytes | 40,000,156 bytes |
| 24 files of 1 MB | 7,885,305 bytes | 8,083,821 bytes |
| Small Go files, 4.5 MB | 1,254,732 bytes | 1,264,629 bytes |

A build of TinyGo takes at most two goroutines without `-mt`, because more of
them wait for each other in its memory manager. There, the 24 files of 1 MB
take 21 s with one goroutine, 16 s with two, 17 s with four and 26 s with 16.

One large file gains little from more goroutines, because the module then codes
its blocks one after the other.

### column, colrm, look and rename

A maintainer asked on 2026-12-19 for `column`, `colrm`, `look` and
`rename` as applets, in the list `other` of the manifest (W151). Each
follows util-linux 2.42, which Arch Linux installs (D51). `rename` is the
program of util-linux, and not the `rename` of Perl. `colrm` is of tier 1,
`look` and `rename` are of tier 2, and `column` is of tier 3.

`column -t` lays out a table as the library libsmartcols does, and the
output depends on that layout. When the table is wider than the output,
libsmartcols shrinks the columns of `-T`, `-W` and `-E`, and the last
column, in stages. It takes the columns in the order of the mean of the
widths of their cells plus three standard deviations. The applet follows
the stages that the debug output of libsmartcols shows, with
`LIBSMARTCOLS_DEBUG=all`. A column whose cells differ a lot shrinks first.
The applet counts that as a deviation of more than the mean divided by 2.2,
a limit that runs of libsmartcols showed, and not a limit read from its
code. `-m` widens the columns in the same order.

The applets differ from util-linux in these ways:

- `look` has no `-b`, because util-linux 2.42 has none. It has `-a`, which
  reads `/usr/share/dict/web2`.
- `column` does not take `-C` (`--table-column`) or the trees of `-r`,
  `-i` and `-p`, and says so. `--color` and `--table-colorscheme` do
  nothing, because only `-C` gives colors.
- `column` takes `--color` and `--color=` from ox as one empty value, and
  reads the arguments again to tell them apart.

### The small tools of util-linux, and pidwait

`col`, `ul`, `namei`, `mcookie`, `hardlink`, `prlimit`, `choom` and `waitpid` follow util-linux
2.42.4, and `pidwait` follows procps-ng 4.0.8 (W332).

`col` differs in these ways:

- It keeps the 128 lines that the manual names. The reference keeps 32.
- The reference loses text that ends in the first column of the first line, and with `-b` the end
  of a line with a wide character over other text. hail keeps both.
- A read that fails gives a message and the status 1.
- hail keeps about a million characters and half lines. A longer line is written in parts, with a
  message when the text goes back to a part that is written.
- The manual names the digits 7, 8 and 9 after ESC. The reference reads the bytes 7, 8 and 9 there,
  and so does hail.

`ul` differs in these ways:

- The reference drops the end of a line after a character over another one, and after a combining
  mark. hail keeps it.
- A line of more than 1048576 columns is written in parts. With `-i`, and for a terminal that
  prints one character over another, such a line is an error.

`namei` follows at most 20 symbolic links in a path, as the reference does, and then says so. A name
with a control character is escaped on a terminal (D82). `-Z` is out, because it needs SELinux.

`mcookie` takes the random bits from the system, and mixes the files of `-f` into them. A folder for
`-f` gives a message, where the reference counts 0 bytes of it.

`hardlink` makes files with the same data links of one file. It must not lose data when another
program changes the tree at the same time, so it does these steps for each file that it replaces:

1. Open both files, and check that they are the files that it found: the same number, size, mode,
   owner and time.
2. Compare all of their data again, and check that no time of them changed.
3. Give the file to keep a second name, `.hardlink-` and a random text, in the folder of the other
   file. A signal removes this name (W318).
4. Check both files again.
5. Swap the two names in one step, and check the file that was swapped out. When another program
   changed or replaced it, swap it back. Otherwise remove it.

Only a program that has the old file open and writes to it after the last check can lose what it
writes, as after each rename. Where the system or the file system cannot swap two names, a rename
takes the place of step 5. A change between the last check and that rename is then lost.

`hardlink` differs from util-linux in these ways:

- `-F` keeps the file of the first tree, and `-c` leaves `-f`, `-d` and `-X` in force, as the
  manual says. The reference keeps the file of the last tree, and drops these flags.
- It works on the sizes from the smallest to the largest. The order and the numbers of `-l` differ.
- A file that it cannot read gives a message. A link that failed does not count as linked. An
  unknown name for `--method` is an error.
- `--reflink` works on Linux only, on a file system that can share blocks. On another system,
  `--reflink=auto` makes links, and `--reflink=always` is an error for each file.
- Windows gives no owner of a file, so hail asks for `--ignore-owner` or `--content` there.

`prlimit`, `waitpid`, `pidwait` and `choom` differ by system:

| Program | Linux | macOS and the BSD systems | Windows |
| --- | --- | --- | --- |
| `prlimit COMMAND` | yes | yes, with the limits that the system has | no limits |
| `prlimit`, for its own limits | yes | yes | no limits |
| `prlimit --pid` | yes | only for the process itself, and without a change | no limits |
| `waitpid`, `pidwait` | with a descriptor of the process | with kqueue | with a handle of the process |
| `waitpid PID:INODE` | yes, from Linux 6.9 | no | no |
| `choom` | yes | no | no |

"No" stands for a message and a status that is not 0. DragonFly BSD has no `waitpid` and no `pidwait`.

- `prlimit` writes its table and the text of `--verbose` before the program runs. The reference
  loses both when its output is a pipe.
- `prlimit` in the shell shows what `ulimit` set, for a program and for `--pid $$`. Only `ulimit`
  can change these limits.
- The runtime of Go raises the soft limit of open files (D35). So `prlimit --nofile=:100 COMMAND`
  gives the program the soft limit 100 when the limit of hail is larger. The reference refuses a hard
  limit below the soft limit.
- `waitpid` reads its numbers in base 10 only.
- `pidwait -e` writes the names before it waits. The reference writes them to a pipe after the
  wait. When another process has the ID of one that matched, `pidwait` does not wait for it.
- `pgrep`, `pkill` and `pidwait` read the IDs from the standard input for `-F -`.

### curl

The maintainer decided on 2026-12-19 that `curl` is an applet with the
flags that scripts use most, over HTTP and HTTPS (D64, W159). The reference
is curl 8.24.0, as Arch Linux installs it. curl is in neither coreutils nor
BusyBox, so its row in the manifest has the list `other`.

The applet writes each request itself, and reads each response with
`http.ReadResponse` of net/http. It does not use the client or the
transport of net/http, for three reasons:

- The transport of net/http stores the headers in a map. It loses their
  order and the case of their names, and `-i` and `-D` must write them as
  the server sent them. The applet records the bytes of the headers as
  they come.
- The transport dials by itself. An applet reaches the network only
  through the part `Sockets` of the host, and TLS only through
  `inv.TLSClient` (D49). W157 added both for `nc` and `wget`, and curl uses
  them as they are.
- The package net/http of TinyGo has no transport.

What is in:

- HTTP/1.1 and HTTP/1.0 over TCP and over a Unix socket, and HTTPS with
  the authorities of the system, of `--cacert`, of `CURL_CA_BUNDLE`, of
  `SSL_CERT_FILE` or of `SSL_CERT_DIR`. If the system has none, hail trusts
  the list of Mozilla that it holds (D83).
- Output: `-o`, `-O`, `--remote-name-all`, `--output-dir`,
  `--create-dirs`, `-i`, `-I`, `-D`, `-w`, `-s`, `-S`, `-v` and
  `--stderr`.
- Requests: `-X`, `-H` with `@FILE`, `-A`, `-e` with `;auto`, `-d`,
  `--data-ascii`, `--data-binary`, `--data-raw`, `--data-urlencode`,
  `--json`, `-F`, `--form-string`, `-G`, `--url-query`, `-T`, `-r`, `-C`,
  `-u`, `-n`, `--netrc-file`, `--netrc-optional` and `--compressed` for
  gzip and deflate.
- Errors and redirects: `-f`, `--fail-with-body`, `-L`,
  `--location-trusted`, `--max-redirs` and `--post301`, `--post302` and
  `--post303`.
- Time and retries: `-m`, `--connect-timeout`, `--retry`, `--retry-delay`,
  `--retry-max-time`, `--retry-all-errors`, `--retry-connrefused` and
  `--max-filesize`.
- Cookies: `-b` with text or a file, and `-c`, in the format of Netscape.
  A cookie lasts 400 days at most, as in curl. The applet has the bounds of
  curl on the size and the number of cookies, and the rules of curl for
  `Secure`, `__Secure-` and `__Host-`. The applet has the list of public
  suffixes of `golang.org/x/net/publicsuffix`. A public suffix is a domain
  under which anybody can get a name, such as `co.uk` or `github.io`. So a
  server of `a.co.uk` cannot set a cookie for `co.uk`, and a cookie of the
  host `github.io` goes to that host only. curl asks libpsl the same.
- The secrets of the command line, `-u`, `-n` and the headers
  `Authorization` and `Cookie` of `-H`, go only to the first server: the
  same scheme, host and port. A redirect to another one gets them only with
  `--location-trusted`. `wget` has the same rule (D81).
- Connections: `-x` and `-U` for a proxy of HTTP, with CONNECT for HTTPS,
  the variables `http_proxy`, `https_proxy`, `all_proxy` and `no_proxy`,
  `--noproxy`, `-4`, `-6`, `--resolve` and `--unix-socket`.
- `-K` and `.curlrc` in `CURL_HOME`, `XDG_CONFIG_HOME` or `HOME`, unless
  `-q` comes first. Several URLs in one call, and `--url`.
- The variables of `-w` that curl 8.24.0 has, `%{json}`,
  `%{header_json}`, `%header{NAME}`, `%{stderr}`, `%{stdout}` and
  `%{onerror}`.
- `-#`, `--no-progress-meter`, `-g`, `-N`, `--http1.1` and `--http2`. The
  applet takes them and changes nothing.

What is out:

- HTTP/2 and HTTP/3. The applet speaks HTTP/1.1 even when a server offers
  HTTP/2, so `-i` writes `HTTP/1.1 200 OK` where curl writes `HTTP/2 200`.
  `--http2` is accepted, because curl falls back to HTTP/1.1 too.
  `--http2-prior-knowledge` and `--http3` are out.
- Every protocol other than HTTP and HTTPS, such as FTP, SCP and SMTP.
- A proxy of HTTPS and a proxy of SOCKS.
- The certificate of a client: `--cert`, `--key` and their kin. The part
  of TLS of the invocation has no certificate of a client yet.
- Other authentication than basic: `--digest`, `--ntlm`, `--negotiate`
  and `--aws-sigv4`.
- The expansion of `{}` and `[]` in a URL, `--next`, `--parallel`,
  `--limit-rate`, `--trace`, `-J`, `-R` and `-z`.
- brotli and zstd. `--compressed` asks for `deflate, gzip` only, where
  curl asks for `deflate, gzip, br, zstd`.

An option that is out ends the applet with the status 2 and the message
`curl: option NAME: is not supported by the applet curl of hail`. An
option that curl does not know ends it as curl ends.

The applet differs from curl in these ways, which D64 allows:

- It writes no meter of progress.
- The text of `-v` and of some errors differs.
- `-u USER` without a password sends an empty password. curl asks for the
  password at the terminal.
- `-T -` sends the standard input in chunks with no `Expect:
  100-continue`.
- `Expect: 100-continue` is never sent, so a large `-d` or `-F` goes in
  one request.
- `%{certs}`, `%{num_certs}` and the times of `%{json}` are not those of
  curl. The times follow the clock of the invocation.

Outside a browser, a build by TinyGo lists `curl` and does not hold it, because
TinyGo has no TLS on a host (D78). The package of the applet still builds there, for its tests.
It speaks HTTP, and fails for HTTPS with the status 1 and
`Protocol "https" not supported`, as a curl built without TLS fails.

`applets/curl/compare_test.go` runs the curl of the host and the applet
against the same servers of httptest on 127.0.0.1. It compares the bodies,
the headers of `-i` and `-D` with the header `Date` hidden, the output of
`-w` without the times and the ports, the files and the exit statuses. The
YAML cases need no server. They cover the faults of the arguments and
connections to the closed port 1 of 127.0.0.1. No test needs the
internet.

### git

`git` is for a machine that has no git: it fetches the source of a project, checks
out the right version, and leaves the build to the compiler of the system. It is a
thin command line over the library go-git (D124, W295). The Git of the system wins
when `PATH` has one, as for every applet.

| Commands | What is in |
| --- | --- |
| `clone` | `-b` with a branch or a tag, `--depth`, `--single-branch`, `--no-tags`, `--recurse-submodules`, `--shallow-submodules`, `-o`, `-n`, `-c NAME=VALUE`, `--bare`, `--mirror`, `-q` and `--progress`. `--filter` gets every object. |
| `checkout`, `switch`, `restore` | A branch, a tag or a commit, a new branch, and files from the index or from `HEAD` |
| `reset`, `clean` | `--hard`, `--mixed`, `--soft`, and `-n`, `-f`, `-d`, `-x` and `-X` |
| `fetch`, `pull` | `--depth`, `--unshallow`, `--tags`, `--prune`, `--refmap`, and a branch, a tag or a commit by name. `pull` only goes forward. |
| `submodule` | `init`, `update` with `--init` and `--recursive`, `status`, `sync`, and `foreach` with a command |
| `remote` | `add`, `remove`, `rename`, `get-url`, `set-url`, `update` and `-v` |
| `ls-remote`, `init` | |
| `status`, `log`, `show`, `diff`, `ls-files` | The text for a person, `--short`, `--porcelain`, and `--format` with the letters that scripts use. `log` has the options of `diff`, such as `--name-status`, `--stat` and `-p`, and `--follow`. |
| `rev-list` | `--count`, `--left-right` with `--count`, `--no-walk`, `--max-parents`, `--format` and the ranges `A..B` and `A...B` |
| `branch`, `tag` | Making, renaming and deleting. The lists take `--sort`, `--format`, `--merged`, `--no-merged`, `--contains`, `--no-contains` and `--points-at`, and `tag` also `-n`. |
| `rev-parse`, `merge-base` | `merge-base` has `--all`, `--octopus` and `--is-ancestor`. |
| `archive` | `--format` with `tar`, `tar.gz`, `tgz` or `zip`, `--prefix`, `-o`, and the files to take |
| `diff-index`, `diff-files`, `diff-tree`, `update-index --refresh` | The raw form, `--name-only`, `--name-status`, `--quiet`, `--cached` and `-r` |
| `show-ref`, `update-ref`, `ls-tree`, `hash-object`, `check-attr`, `shortlog` | The forms that scripts use |
| `sparse-checkout` | `disable` and `list` only. The applet always writes every file. |
| `config` | Reads a setting or a list. Writes with `NAME VALUE`, `--add`, `--replace-all`, `--unset` and `--unset-all`, to `--global`, `--local`, `--system` or `--file`. `--get-regexp` finds names by a pattern. Newer words such as `config set` work too. |
| `cat-file` | `-t`, `-s`, `-e`, `-p`, `TYPE OBJECT`, and `--batch` and `--batch-check` with the fields `objectname`, `objecttype`, `objectsize` and `rest` |
| `for-each-ref` | Patterns, `--format`, `--sort`, `--count`, `--points-at`, `--merged`, `--no-merged`, `--contains`, `--no-contains`, `--exclude` and `--shell` |
| `symbolic-ref` | Reads with `--short` and `-q`, sets, and deletes with `-d` |
| `describe` | `--tags`, `--always`, `--abbrev`, `--dirty`, `--broken`, `--long`, `--exact-match`, `--first-parent`, `--match` and `--exclude`, for one commit |
| `add`, `commit`, `push`, `rm`, `mv` | No signatures |

A command or an option that is not there ends with a message, as in
`git: hail has no 'git merge': the library go-git cannot merge two histories`.

A path can have the magic words of Git, such as `:(exclude)docs`, `:!docs`, `:/` for the
top folder, `:(glob)`, `:(icase)` and `:(attr:NAME)`.

#### What to know before you use it

- A clone that fails or that Ctrl-C stops removes what it made. It keeps a folder that
  was there.
- `--depth 1` saves most of the time and of the disk for a large project. A clone of
  1.3 GB needed 558 MB of memory.
- A clone with `--depth` or `--single-branch` gets no tags, except the one that `-b`
  names. `git fetch --tags` gets the others. Git gets the tags of the commits that it
  fetched.
- A repository in the format reftable, which Git 2.98 makes by default, gives an error
  that names the reason. `git init --ref-format=files` of Git makes one that the applet
  can read.
- `pull` stops when it is not a fast-forward, because go-git cannot merge.
- `push` refuses a shallow repository and a repository in a local folder. go-git has
  open faults there.
- `restore --source` and `checkout COMMIT -- FILE` take `HEAD` only.
- `describe` needs the tags and the commits up to one of them. After a clone with
  `--depth 1` it finds only a tag of the commit itself. When a commit is not newer than
  its parent, the number of commits can differ from that of Git. Both can then be
  wrong, because both walk by time.
- `submodule status` shows the short name of the commit in parentheses, where Git shows
  `describe`.
- A name with a control character, such as a tab, gives an error in the commands that
  read a whole tree. go-git refuses it.
- The applet has no check of the owner of a repository. Git refuses a repository of
  another user, unless `safe.directory` names it. Git does this because a configuration
  can name programs. The applet runs no program that a repository names, so it opens
  every repository that it can read. `git config --global --add safe.directory DIR`
  stores the value for another Git, and the applet itself does not use it.
- `config` changes only the setting. The comments, the order and the other lines of the
  file stay. Git writes the line of a changed setting again and drops the comment on it,
  and the applet keeps that comment. It writes a new file and renames it, with the lock
  `FILE.lock` as in Git. When it cannot read the file, it changes nothing.
- `remote`, `branch`, `push -u`, `submodule init` and the other commands that store a
  setting change only that setting too. `branch -d` keeps a comment that follows the last
  setting of the branch, and Git drops it.
- `archive` reads `.gitattributes` from the commit, and not from the folder. A file with
  the attribute `export-ignore` is not in the archive. In a file with `export-subst`, a
  text such as `$Format:%H$` becomes the name of the commit. The file
  `$GIT_DIR/info/attributes` wins over both. `go` turns both attributes off there, so
  they do not change a module.
- The archive in the format `tar` has the same bytes as the one of Git. In `tar.gz` and
  `zip`, the files are the same, and the compressed bytes differ.
- `for-each-ref` has the fields of a name, an object, a person, a date, a message,
  `HEAD`, `symref` and `upstream`, and `*` for the object of a tag. It has no `if`,
  `align`, `push`, `describe` or `worktreepath`, and no date in the form `relative`. Such
  a field gives an error.
- `go build` writes the same version into a program as with Git: the one of a tag, or
  the one that `go` makes from the last tag before the commit. With `GOPROXY=direct`,
  `go` gets a module from its repository, and the sums are the same as with Git.
- cmake gets projects with FetchContent and ExternalProject. pip, npm and meson get
  packages from a repository. Only `meson subprojects update` fails, because it needs
  `git rebase`. ExternalProject needs `git stash` for an update of a folder with changes.

#### Files and attributes

The applet refuses a tree with a name that leads out of the work tree or into `.git`,
such as `..`, `.GIT` or `git~1`. It never writes through a link of the repository.

| Setting | What happens |
| --- | --- |
| `core.autocrlf` | go-git applies it. It changes each text, also one that has CR LF in the repository, which Git leaves alone. |
| `core.symlinks` | With `false`, each link of the repository is a plain file that holds the target, as in Git. This is the default on Windows, and there the applet writes the setting into each new repository. |
| `core.filemode` | With `false`, a commit keeps the mode that a tracked file has in the repository. A new file cannot run. The applet writes `false` on Windows. |
| The attribute `text` | `add` refuses a text whose lines end in CR LF, because go-git does not change them to LF. |
| Files of LFS | The checkout stops and names them. With `GIT_LFS_SKIP_SMUDGE=1`, it writes the pointers. |
| `eol=crlf`, `working-tree-encoding`, `ident` | A warning names the files. They get the content that the repository has. |
| Other filters | The files get the content that the repository has, as in Git without the program of the filter. `add` refuses such a file. |

#### Connections

- The applet speaks `https`, `http`, `ssh`, `git` and `file`, and takes a local
  folder. It starts no `git-upload-pack` for a local folder.
- The authorities of TLS come from where `curl` of hail gets them, and also from
  `GIT_SSL_CAINFO` and `http.sslCAInfo`. The proxy comes from `http.proxy`,
  `https_proxy`, `http_proxy`, `all_proxy` and `no_proxy`.
- For `ssh`, it runs the applet `ssh`, with the same `known_hosts`, configuration and
  agent. The check of the key of the host is always on. `GIT_SSH_COMMAND` and
  `GIT_SSH` name another program.
- A login comes from the URL, from `~/.netrc` or from the program of `GIT_ASKPASS`.
  On Windows, `~/_netrc` counts when there is no `~/.netrc`.
  A message never shows the password of a URL.
- `url.BASE.insteadOf` works. `http.extraHeader` and `include.path` do not.
- A submodule from a local folder needs `protocol.file.allow=always`, as in Git.

#### git on Windows

- The applet and Git for Windows can work on the same repository. The address of a
  local repository goes into the configuration as a path of Windows, such as
  `C:/src/project`, because Git for Windows cannot read `/c/src/project`.
- The installer of Git for Windows writes `core.autocrlf=true` into its file
  `etc/gitconfig`. The applet reads that file when Git for Windows is on `PATH`, so
  both write the same files. Without Git for Windows, a text keeps the LF of the
  repository.
- When you type a path with `\`, Git keeps it in the address of a repository, and the
  applet writes it with `/`.
- `core.symlinks=true` gives real links. The user must then have the right to make
  them, as in the developer mode of Windows.
- `ssh` can be the applet, the one of Windows or the one of Git for Windows. The first
  one on `PATH` counts.
- A program of `GIT_ASKPASS` can be a script. The `sh` or the `bash` on `PATH` runs it.
  Where `PATH` has none, hail runs it.

#### Programs that look for git

`make`, `npm`, `go` and other programs look for a file `git` on `PATH`. They do not
know the applets, so they need a link. `hail --install-links=DIR` makes it with all
others. If `DIR` comes before the folder of a real git on `PATH`, the link hides that
git. Put `DIR` last, or remove the link `git`. `git-icdiff` needs a real git, because
it runs `git difftool`.

### curl and wget in a browser

The browser build holds `curl` and `wget` with both compilers (D80, W242). They
send each request with `fetch`, the function of a browser for HTTP. The browser
opens the connection, checks the certificate, follows the redirects and
decompresses the body, and it does not tell a program about these steps.

What the applets do in a browser:

- The body of an answer goes to the output as it comes. `--max-filesize`, `-r`,
  `-C`, `--retry` and the two time limits, `-m` of `curl` and `-T` of `wget`,
  work. Ctrl-C ends the request.
- The body of a request goes to `fetch` in one part, so the whole body is in
  memory, also with `-T` and `--post-file`.
- A request carries no cookie, no login and no address of the page. The browser
  keeps no copy of an answer.
- `curl -i` and `-D` always write `HTTP/1.1`, because the browser does not tell
  the version. The names of the headers are in lower case, in the order of the
  alphabet.

Another site must allow the request with the header
`Access-Control-Allow-Origin`. This rule of a browser is called CORS. On
2026-12-25, raw.githubusercontent.com, api.github.com, PyPI, npm and
proxy.golang.org allowed it. github.com, go.dev, deb.debian.org and ftp.gnu.org
did not. The browser gives no reason when a request fails, so the message names
the likely causes. `curl` ends with the status 7, and `wget` with the status 4
after one try. These are the limits of CORS:

- For a header of `-H`, `--header` or `-u`, or a method such as `PUT`, the
  browser first asks the site if it allows the header or the method. When the
  site can refuse it, the message names it.
- Of the headers of another site, the applets see `Cache-Control`,
  `Content-Language`, `Content-Length`, `Content-Type`, `Expires`,
  `Last-Modified` and `Pragma`, and those that the site shows with
  `Access-Control-Expose-Headers`. No site shows `Set-Cookie`.
- When the site hides `WWW-Authenticate`, `wget` takes a status 401 as a
  question for Basic authentication. When it hides `Content-Range`, `wget -c`
  fails with the status 1, because it cannot know where the data starts.

These options cannot work. Each one ends the applet before it sends a request,
with the status 2 and a message such as `curl: option -k: does not work in a
browser: it checks the certificate of a server itself`:

- The certificate: `-k` and `--cacert` of `curl`, `--no-check-certificate` and
  `--ca-certificate` of `wget`.
- The connection: `-x`, `-U`, `--resolve`, `--unix-socket`, `-4`, `-6`,
  `--connect-timeout`, `--retry-connrefused`, `--http1.0`, `--http1.1` and
  `--path-as-is` of `curl`, and `-4`, `-6`, `--bind-address`, `--dns-timeout`,
  `--connect-timeout` and `--retry-connrefused` of `wget`.
- The redirects: `--max-redirs`, `--location-trusted`, `--post301`, `--post302`
  and `--post303` of `curl`, and `--max-redirect` of `wget`. The value 0 works,
  and refuses each redirect.
- The cookies: `-b` and `-c` of `curl`.
- The headers that the browser sets itself: `-A` and `-e` of `curl`, `-U` and
  `--referer` of `wget`, and a header such as `User-Agent`, `Referer`, `Cookie`,
  `Host`, `Origin` or `Accept-Encoding` in `-H` and `--header`.
- The variables of `-w` for a single step or for the connection, such as
  `%{time_connect}`, `%{remote_ip}`, `%{http_version}` and `%{num_redirects}`.
  `%{json}` gives `null` for them. `%{time_total}`,
  `%{time_starttransfer}`, `%{http_code}` and `%{url_effective}` work.

A variable of the environment for a proxy does not work either, and neither do
`SSL_CERT_FILE`, `SSL_CERT_DIR` and, for `curl`, `CURL_CA_BUNDLE`. `curl` ends
with the status 4 for them, and `wget` with the status 1. So do a body with the method `GET` or `HEAD`, and for
`curl` the methods `CONNECT`, `TRACE` and `TRACK`.

The browser shows no redirect. It follows it, or it gives an answer without the
status, the `Location` and the body. So:

- `curl` without `-L` fails with the status 4 when the server answers with a
  redirect. The message is `The server answered with a redirect. A browser hides
  its status and its target, so only -L works`. `%{http_code}` is `000`.
- With `-L`, `%{url_effective}` gives the last URL. `-i`, `-D` and `-v` show
  the last answer only. The browser changes `POST` to `GET` as curl does for
  the statuses 301, 302 and 303. For a method of `-X`, `curl` warns after a
  redirect, because the browser can have changed the method.
- The browser takes the header `Authorization` off when a redirect leads to
  another origin. It keeps the other headers of `-H`.
- `wget` follows redirects, and the log names the last URL.
- The browser follows 20 redirects at most.

The browser asks for compression by itself and decompresses the body. So
`--compressed` changes nothing, and `%{size_download}` counts the decompressed
bytes.

The function `fetch` of node does not have the rules of CORS, and it shows a
redirect. There `curl` without `-L` writes the redirect as on a host.

`applets/curl/fetch_test.go` and `applets/wget/browser_test.go` give the applets
a browser that is not there, on every system. `TestBrowser` runs them with the
`fetch` of node, and `TestPage` in Chrome against a site that allows the page
and one that does not.

### awk

The maintainer decided on 2026-12-12 that `awk` is an applet that runs
GoAWK, and that it does not have to give every answer of GNU awk (W137).
This changes rule 3 of the request for `awk`. GoAWK is an interpreter of
AWK in pure Go, under the MIT license. The maintainer decided
on 2026-12-18 that hail keeps a copy of its code, in
`applets/awk/internal/goawk`, and follows its commits (D60, W146). The copy
is at the commit 254dc8e70bd9 of 2026-12-25, after v1.34.0. GoAWK has the
hook `Config.Exec` since v1.34.0, and the applet uses it.
`appletvet` checks the copy as a part of the applet. The cases compare the
applet with GNU awk 5.4.1, the `awk` of Arch Linux.

The applet takes `-F`, `-f` and `-v` of POSIX, with their long names of
GNU awk. It also takes `-e`, `-k` (`--csv`), `-S` (`--sandbox`), `--help` and
`--version`. The sandbox stops `system()`, each pipe and each redirection, as
in GNU awk (W337).
GoAWK parses and runs the program. The applet gives it each part of its
world from the invocation (D49):

- The standard input, output and error.
- The environment, for `ENVIRON`.
- The files, for the file operands, `getline < FILE`, `print > FILE` and
  `print >> FILE`. The applet opens them through the invocation (rule 12
  of AGENTS.md).
- The clock and the zone, for `srand()`, `systime()`, `strftime()` and
  `mktime()`.
- The commands of `system()`, `cmd | getline` and `print | cmd`. The
  applet runs each one as `/bin/sh -c LINE` through the runner of the
  invocation, as GNU awk runs it. `system()` and `close()` give its exit
  status, or 256 plus the signal that ended it, as in GNU awk. An
  invocation with no runner, such as one in a unit test, runs no command.
  A program that uses one ends with the status 2 and a message such as
  `awk: fatal: can't call system(): the applet awk does not run commands`.

`contrib/goawk.sh` follows GoAWK. CONTRIBUTING says how.

The applet also differs from GNU awk in these ways:

- The applet has these extensions of GNU awk: `gensub`, `strftime`,
  `systime`, `mktime`, `and`, `or`, `xor`, `compl`, `lshift` and `rshift`
  (W147). As in GNU awk, a function of the program cannot take one of
  their names. `mktime` reads the flag of daylight saving time and does
  not use it, because the zone gives the offset.
- Most other extensions of GNU awk are missing, such as `asort`, `asorti`,
  `IGNORECASE`, `PROCINFO`, `BEGINFILE`, `FPAT` and `|&`.
- A syntax error has the words of GoAWK.
- An error at run time names the line of the program and the input, as
  in GNU awk. A division by zero and a negative `NF` have the words of
  GNU awk. Other errors at run time have the words of GoAWK.
- Under its own name, an applet prints the version line of its reference
  first (D53). The applet awk does not print "GNU Awk", because a script
  that finds those words uses the extensions of GNU awk.

### jq

The maintainer decided on 2026-12-19 that `jq` is an applet that runs
gojq, with the exception to rule 2 of D47 that `awk` has (D62, W158).
gojq is a jq in pure Go by itchyny, under the MIT license. hail imports
the module `github.com/itchyny/gojq` at v0.12.21, and keeps no copy,
because the options of gojq are enough for the rules of an applet. The
cases compare the applet with jq 1.8.2, the `jq` of Arch Linux. Its tier
is 3.

The applet reads its command line as `main.c` of jq 1.8.2 reads it, and
not with ox. It takes every flag of jq 1.8 but `--run-tests` and the flags
for debugging: `-n`, `-R`, `-s`, `-c`, `-r`, `--raw-output0`, `-j`, `-a`,
`-S`, `-C`, `-M`, `--tab`, `--indent`, `--unbuffered`, `--stream`,
`--stream-errors`, `--seq`, `-f`, `-L`, `--arg`, `--argjson`,
`--slurpfile`, `--rawfile`, `--args`, `--jsonargs`, `-e`, `-b`, `-h` and
`-V`. Short flags join, as in `-nr`, and the flags can follow the filter.
The messages of a usage error, the exit statuses 0 to 5 and the status of
the last input are those of jq. gojq parses and runs the program. The
applet reads the input, writes the output and gives gojq each part of its
world from the invocation (D49):

- The input, through `WithInputIter`, for `input` and `inputs`. The applet
  reads the files and the standard input one line at a time, as jq does,
  so that an error names the file and the line as jq names them.
- The environment, through `WithEnvironLoader`, for `$ENV` and `env`.
- The files, for the file operands, `-f`, `--slurpfile`, `--rawfile` and
  the modules. A loader of modules finds `import` and `include` in the
  folders of `-L`, or of `~/.jq`, `$ORIGIN/../lib/jq` and `$ORIGIN/../lib`.
  It also loads `~/.jq` when it is a file.
- The clock and the zone. gojq reads the clock of the process for `now`
  and the zone of the process for `localtime`, `strflocaltime` and the `%Z`
  of `strptime`. A module that the applet loads first hides these
  functions with functions that read the invocation. `appletvet` does not
  check the module, so `TestClock` runs the applet on a fixed clock and
  zone.
- The functions `debug`, `stderr`, `input_filename`, `input_line_number`,
  `get_search_list`, `have_literal_numbers` and `have_decnum`, through
  `WithFunction`, and `$__loc__`, which the applet writes into the program
  before gojq parses it.

The applet writes each value as jq 1.8 writes it, with its indents, its
escapes and the colors of `JQ_COLORS`. A number of the input keeps its
digits, as in jq, such as `1.10` and `1E+2` for `1e2`. A number that the
program computes has the form of jq, such as `1e-05`. gojq differs from jq
in these ways, and the applet gives the answer of gojq:

- gojq keeps the keys of an object in order. jq keeps the order of the
  input or of the program. So `keys_unsorted` gives the keys in order, and
  `-S` changes nothing.
- gojq computes with integers of any size, and jq with floats, so
  `100000000000000000000 + 1` gives `100000000000000000001`.
- gojq reads a number of the program as a float or an integer, and jq
  keeps its digits. So `3.0` gives `3`, `1.10` gives `1.1` and `1E+100`
  gives `1e+100`. `tostring`, `tojson` and `"\(.)"` write numbers in the
  form of gojq, such as `1e-7` where jq writes `1e-07`.
- An error at run time, a syntax error and a function that is not defined
  have the words of gojq, such as `expected an object but got: number (1)`
  for `Cannot index number with string ("a")`. The status, the prefix and
  the place of the input are those of jq. A function that is not defined
  has no place in the program.
- An error in a text of the input has the words of Go, such as
  `invalid character ']' looking for beginning of value`, with the line
  and the column of jq.
- `have_decnum` gives `false`, because gojq has no decimal numbers.
  `gamma` is the gamma function, and jq gives its logarithm.
  `$JQ_BUILD_CONFIGURATION` and `$__prog_args` are not defined.
- `strptime` gives the first day of 1900 for a time with no date, and jq
  gives the day and the day of the week that glibc gives.
- `--seq` reads a record separator as a space. jq reads only a text that
  follows a record separator, and ignores a text that it cut short.
  `--stream` reads each value whole, so a value that does not end gives no
  event. `--stream-errors` is `--stream`.
- Under its own name, the applet prints the version line `jq-1.8.2` first
  (D53). Its help has the words of hail.

### bc

The maintainer decided on 2026-12-25 that `bc` is an applet, with the
exception to rule 2 of D47 that `awk` has (D77, W233). hail has its own
code for it, on `math/big` of Go. The cases compare the applet with GNU bc
1.08.2, the `bc` of Arch Linux. Its tier is 3.

The applet has the language of POSIX and the extensions of GNU bc: long names,
`print`, `else`, `&&`, `||`, `!`, comments that start with `#`, `halt`,
`last`, `.`, `history`, `read()`, `random()`, void functions, array
parameters, also by name, `limits` and `warranty`. It takes `-i`, `-l`, `-w`,
`-s`, `-q`, `-v`, `-h` and their long forms, and the variables `BC_ENV_ARGS`,
`BC_LINE_LENGTH` and `POSIXLY_CORRECT`.

`applets/bc` has these parts:

- `grammar.y` holds the grammar. `goyacc` makes `grammar.go` from it, and
  `go generate ./applets/bc` runs `goyacc`. A parser of this kind finds the
  same errors on the same lines as that of GNU bc. It also needs no
  recursion, so a program with many brackets cannot fill a stack.
- `code.go` emits the code of a small machine, and `machine.go` runs it. Each
  operation has the address that it has in GNU bc, because a message of a
  runtime error holds that address, as in `(func=(main), adr=3)`.
- `num.go`, `big.go` and `text.go` hold the arithmetic. A small number is an
  `int64`, and a longer one is a `big.Int`. `big.go` splits a long
  multiplication, a division or a root into parts, and asks between the
  parts whether the applet must stop. So Ctrl-C ends `2^10000000`.
- `math.go` holds the functions of `-l`: `s`, `c`, `a`, `l`, `e` and `j`. They
  add series in fixed point, with a higher precision where a digit is in
  doubt.

On a terminal, the applet reads one line at a time as the terminal gives it,
and prints the answer before it reads the next line. It has no editing of
lines and no history of its own, and Ctrl-C ends it. GNU bc prints a banner
there, and the applet prints the version of hail. `-q` turns this off.

The answers differ from those of GNU bc in these ways:

- `read()` at the end of the input is an error of the applet. GNU bc waits
  without an end.
- A comment that has no end is an error. GNU bc waits here too.
- The program and `read()` take their bytes from one buffer. GNU bc has two,
  so `read()` there loses or skips input that a pipe gave at once.
- `random()` gives other numbers in each run. GNU bc gives the same ones.
- The last digits of `s` and `c` can differ. GNU bc has too few digits of pi
  for a large argument, so `s(1000000)` at a scale of 5 is `-.27332` there. The
  applet gives `-.34999`, which is right. For a small argument at a scale
  below 20, GNU bc is sometimes wrong in the last digit, and rarely above.
  The same holds for `a` and `j`, and is rare there. No difference is known
  in `e` and `l`.
- A negative number to a power can lose all its digits, as in `(-.25)^5`. GNU
  bc then has the number `-0`, which is less than 0 and not equal to it. The
  applet gives `0`.
- A number between 0 and 1 is an index of 0, and sets `scale` to 0. GNU bc
  takes such a number for one that is too large.
- A backslash at the end of a line can come after a number, with an operator on
  the next line. GNU bc then reports an illegal character.
- An argument of the wrong kind gives one message. GNU bc prints two
  messages, or ends with a fault.
- With `-w` and `-l` and an `ibase` above 16, GNU bc also warns about its own
  library.
- `--help`, the banner, the text of `warranty` and the message of a wrong
  option have the words of hail (D53).

The applet has two limits that GNU bc does not have. A number has at most
2^28 bits, which is about 80 million digits, and the error is `number too
large`. A program can have 500,000 calls of functions open, and the error is
`function calls nested too deeply`.

### sed

The maintainer decided on 2026-12-12 that `sed` is an applet on the engine
of Go.Sed (`github.com/rwtodd/Go.Sed`), which need not match GNU sed in
every case (W138). This changes rule 3 of the request for `sed`. Go.Sed is
not maintained, so the maintainer decided on the same day that hail keeps a
copy of its package `sed` and changes it in hail. The copy is in
`applets/sed/internal/gosed`, from the commit ba712dc84b62. Go.Sed is under
the MIT license, and its file `LICENSE` is in that folder only. hail does
not import the module Go.Sed.

The applet reads the command line itself, with ox, as every applet does:
`-n`, `-e`, `-f`, `-E` and `-r`, `-i` with an optional suffix, `-s`, `-u`,
`--follow-symlinks`, `--posix`, `--sandbox`, `-l` and `--help`. It reads
the files and `-f` through the invocation (D49), and writes the files of
`-i` through it, with a new file in the same folder that it renames over
the old one, as GNU sed does. Its messages and its statuses for the files
and the command line follow GNU sed 4.10. The reference is GNU sed 4.10,
and the golden answers come from it (D51). A case where the applet differs
has a skip that names the difference.

hail changed the copy in these ways:

- The expressions are those of the package `regex` of hail: POSIX basic
  expressions, or extended ones with `-E`. The flag `I` of `s` and of an
  address ignores case, and `M` makes `^` and `$` match at each newline.
  The locale of `LC_CTYPE` says whether the expressions read UTF-8. An
  empty expression is the last expression used.
- A replacement takes `&`, `\1` to `\9`, `\n`, the escaped delimiter, and
  `\L`, `\U`, `\l`, `\u` and `\E`, as in GNU sed.
- The lexer of Go.Sed ran on a goroutine and sent its tokens through a
  channel of 128. When the parser stopped at an error with more than 128
  tokens left, Go.Sed waited for ever. A new lexer replaces it. It reads
  the whole script before the parser runs, byte by byte, as the answers of
  GNU sed 4.10 show that GNU sed reads it.
- Each `-e` and `-f` is a piece of the script, and the end of a piece ends
  its last command, as in GNU sed. So `-e 's/a/b/w' -e x` names no file.
  A block can go on in the next piece, and so can the text of `a`, `i` and
  `c` after `a\` or a line that ends with a backslash. A text that ends
  with a backslash at the end of the script keeps its escapes, as in GNU
  sed. `#n` on the first line of the first piece is `-n`.
- A command needs a `;`, a newline, a `}` or a `#` after it, and the parser
  refuses a script such as `p x` or `1}`, as GNU sed does.
- The messages of a bad script are those of GNU sed 4.10, with the place
  that GNU sed names: the bytes of the `-e` that it read, or the line of
  the file of `-f`. An unmatched `{` names its piece, a label that no `:`
  defines ends sed with the status 4, and an empty expression with none
  before it is an error when sed runs, as in GNU sed. When two `:` define
  a label, the last one counts.
- A `!` without an address runs its command on no line, and a first
  address `+0` or `~0` matches every line, as in GNU sed.
- `r`, `R`, `w` and `W` open their files through the applet, and so
  through the invocation. `/dev/stdin`, `/dev/stdout` and `/dev/stderr`
  are the streams of the invocation, and so is the file of the flag `w`
  of `s`. With `--sandbox`, the applet refuses them, `e` and the flags
  `e` and `w` of `s` with the message of GNU sed.
- A line keeps its carriage return, and a last line without a newline
  stays without one.
- The text of `a`, `i` and `c` follows GNU sed. `q` writes the text that
  `a` queued, and `N` on the last line prints the pattern space.
- The hold space and the last expression stay from one file to the next
  with `-s` and `-i`, and `q` ends every file.
- The commands `Q` and `T`, the exit status of `q` and `Q`, and the
  addresses `FIRST~STEP`, `ADDR,+N`, `ADDR,~N`, `0,/RE/` and `\cREc` of
  GNU sed exist. The status of an input file that sed cannot read replaces
  the status of `q`, as in GNU sed.
- A range follows the line numbers as GNU sed does. A range that ends at
  a line number ends after one line when it starts at or after that line.
  When `N` reads past the line number that ends a range, the next line is
  not in the range. When `N` reads past the line number that starts a
  range, the range starts at the next line. With `-s` and `-i`, each file
  starts the ranges again.
- `c` works in a block.
- The commands `e`, `F`, `l`, `R`, `v`, `W` and `z` of GNU sed exist,
  and so do the flags `e` and `w` of `s`. `-l` sets the length of the
  lines of `l`. The flag `e` runs the pattern space as `e` without a
  command does, after the flag `p` when `p` comes after `e`, and before
  it when `p` comes first.
- `-z` ends each line with a NUL byte in place of a newline, as in GNU
  sed. The NUL byte also joins and splits the lines for `N`, `G`, `H`,
  `D`, `P`, `W` and `R`, and ends the output of `=`, `F`, `l`, `i` and
  `c`. The text of `a` and the files of `r` keep their newlines, and `M`
  no longer anchors at a newline. These follow GNU sed 4.10.
- With `M`, a `.` or a bracket that starts with `^` does not match a
  newline, as in GNU sed. The flag `NotNewline` of the package `regex`
  gives this, as `REG_NEWLINE` does in glibc.
- `--debug` prints the program and a trace of each cycle, as GNU sed 4.10
  prints them. The parser puts an instruction that prints a command
  before the instructions of the command, and the commands that change
  the pattern space or the hold space print them after they run. The
  trace keeps the quirks of GNU sed: `g` prints the hold space, `w`
  prints no blank before its file, a byte of 128 or more prints as the
  octal of a signed char, and the depth of the blocks counts each `{` and
  `}` that the trace prints. With `-i`, the trace goes to the standard
  output and the text to the files.
- A block can have no address, as in `{p;p}`.
- The escapes `\dNNN`, `\oNNN`, `\xHH` and `\cX` give their characters,
  as in GNU sed. In an expression the character keeps its meaning, so
  `\x2e` matches any character. In the replacement of `s` it stands for
  itself, so `\x26` gives `&`. They also work in `y` and in the texts of
  `a`, `i` and `c`.
- `-E` and `--posix` hold only for the `-e` and `-f` after them, and for
  the operand that is the script, as in GNU sed, which compiles each `-e`
  and `-f` when it reads it. When an empty expression of `s` uses an
  address, GNU sed compiles the address again with `-E` and the mode as
  they are at the end of the options, and the copy does the same.
- `--posix` refuses the extensions of GNU sed as GNU sed 4.10 does: the
  commands `e`, `F`, `v`, `z`, `Q`, `T`, `R` and `W`, two addresses for
  `a`, `i`, `l`, `=` and `r`, `FIRST~STEP`, `ADDR,+N`, `0,/RE/`, the
  flags `I`, `M` and `e`, the number of `l` and `q`, and `a` without a
  backslash. In an expression, `\+`, `\?`, `\|`, `\<`, `\w` and the other
  operators of GNU stand for their characters, and a repetition of a
  repetition is an error. In a replacement, `\L`, `\U`, `\l`, `\u` and
  `\E` stand for their letters. `N` on the last line prints nothing.
- `--posix`, and `POSIXLY_CORRECT` in the environment, warn about each
  escape in `s`, as in `sed: warning: using "\+" in the 's' command is not
  portable`. Under both, a `)` that closes no group is a literal, and
  without them it is an error, as in GNU sed. Under `POSIXLY_CORRECT`,
  `N` on the last line prints nothing, and `v` ends this mode. The flags
  `ParenError`, `ParenOrdinary`, `NoGNUOps`, `LimitedOps` and `InvalidDup`
  of the package `regex` give the syntax of each mode, as the syntax bits
  of glibc do.
- A backslash before a letter in `y` stands for the letter, and `\c` at
  the end of a set of `y` is an error, as in GNU sed. A replacement keeps
  its carriage returns.
- The delimiter does not end an expression inside a bracket, as in
  `s/[/]x/y/`, which GNU sed 4.10 reads in the same way. In a bracket, a
  backslash before the delimiter stands for itself.
- `v` compares its version with the release of GNU sed that the applet
  follows, 4.10, as `strverscmp` compares them.
- As in GNU sed, blanks can come between the flags of `s`, and the flags
  of `s` and the label of `b`, `t` and `T` end at a closing brace, as in
  `1{s/a/b/g}`. Go.Sed read the brace as a flag or as a part of the label.
- `e` runs its command as `sh -c`, through the runner of the invocation,
  as `dmesg` runs its pager. So `e` fails with the message of GNU sed
  where hail cannot start a program, as in the WebAssembly builds. The
  command reads the standard input of sed, as with `popen` in GNU sed.
- `F` gives the name of the file of the line in the pattern space. The
  applet keeps the place where each file starts in the stream of the
  engine, and the engine asks for the name at the place of the line.

No difference from GNU sed 4.10 is known in what the applet does. The
help and the version of the applet are those of hail (D53).

### envsubst and sponge

The maintainer added `envsubst` and `sponge` on 2026-12-19, in the list
`other` of the manifest (W152). Both are tier 1.

- `envsubst` follows envsubst of GNU gettext-runtime 1.0. It replaces
  `$NAME` and `${NAME}` with the value of the variable in the environment of
  the invocation, and a variable that is not set with nothing. A `$` before
  a character that cannot start a name stays, and so do the forms of the
  shell such as `${NAME:-x}`. A SHELL-FORMAT limits the names that it
  replaces, and `-v` prints the names of a SHELL-FORMAT.
- `sponge` follows sponge of moreutils 0.70. It reads its whole input
  before it opens the file, so a pipeline can read and write the same
  file. It writes into the file itself, where sponge writes a temporary
  file and renames it. So a file with a second hard link keeps the link,
  and the file keeps its mode in both. It reads its flags as getopt(3)
  does: it warns of a flag that it does not know, and goes on.

The help and the version of both are those of hail (D53). sponge and `ts`
read `--help` and `--version` as flags that they do not know.

### gettext and ngettext

`gettext` and `ngettext` follow the programs of GNU gettext-runtime 1.0 (W327). They read a catalog on
their own, in both orders of the bytes, and check each offset before they use it. A catalog has at most
64 MiB. The plural form comes from the expression in the header, which can have 4096 bytes and a depth
of 100. An expression that is not valid gives the rule of English, and a division by 0 gives the first
form.

The variables `TEXTDOMAIN`, `TEXTDOMAINDIR`, `LANGUAGE`, `LC_ALL`, `LC_MESSAGES` and `LANG` count as in
glibc. For `de_AT.UTF-8`, the applets look in `de_AT.UTF-8`, `de_AT.utf8`, `de_AT`, `de.UTF-8`, `de.utf8`
and `de`. Without `TEXTDOMAINDIR`, these folders have the catalogs:

| System | Folders |
| --- | --- |
| Linux | `/usr/share/locale` |
| macOS | `/usr/share/locale`, and `share/locale` in `/usr/local`, `/opt/homebrew` and `/opt/local` |
| BSD | `/usr/share/locale`, `/usr/local/share/locale` and `/usr/pkg/share/locale` |
| Windows | None. A script sets `TEXTDOMAINDIR`. |

The applets differ from GNU in these ways:

- The locale does not have to be on the system.
- They do not read `locale.alias`, and they skip the messages of a catalog that depend on the system.
- They have no translation from a catalog in a character set of East Asia, because `iconv` does not have
  these sets. A catalog in UTF-8 works.
- Outside of UTF-8, a letter of Greek or Cyrillic becomes `?`. GNU writes Latin letters.

### iconv

`iconv` follows iconv of glibc 2.44 (W327). It has these character sets:

- UTF-8, UTF-16, UTF-32, UCS-2, UCS-4 and UNICODE, with their two orders of the bytes.
- ASCII, ISO 8859, KOI8, the code pages of Windows and of DOS, and those of the Macintosh, which all
  have one byte for each character. Their tables are text in `tables.go`, and take about 12 KB. A test
  compares them with `golang.org/x/text`.

Japanese, Korean and Chinese text converts between the forms of Unicode. The old sets for it, such as
EUC-JP, Shift_JIS, EUC-KR, GBK and Big5, are not in hail, and the maintainer decided so. Their tables
in `golang.org/x/text` add about 620 KB to a binary. A command line that names one gives a message that
says so.

`iconv` differs from glibc in these ways:

- A number over U+10FFFF is an error in every set.
- CP1255 and CP1258 give a letter and its mark as two characters.
- `//TRANSLIT` writes `?` for a letter of Greek or Cyrillic.
- MACINTOSH and MAC-CYRILLIC follow the newer tables of Apple.
- `-o` can name a file that is also an input. The applet writes to a temporary file first.

### locale

`locale` follows locale of glibc 2.44 (W327). hail has the locale C and a UTF-8 locale, and the applet
answers for these two and not for the system, because every applet and builtin of hail follows them.
Only the signs in a number come from the locale of the system (D132), so `decimal_point`,
`thousands_sep` and `grouping` do too.
For a locale with an old character set, such as `fr_FR` in ISO 8859-1, `numeric-thousands-sep-wc` is the
number of the byte. glibc gives the number of the character before it was converted.
Without operands, it writes the variables of the environment as glibc does. `-a` lists `C`, `C.utf8` and
`POSIX`, and `-m` lists the two character sets. A keyword such as `d_fmt` or `charmap`
gives the value of C, with the character set of the locale. The first name that is not known is an error,
and ends the applet.

### getconf

`getconf` follows getconf of glibc 2.44 (W327). The names and the output are those of glibc on every
system. hail has no C library, so the values come from these sources:

| Values | Source |
| --- | --- |
| `ARG_MAX`, `CHILD_MAX`, `OPEN_MAX`, `SIGQUEUE_MAX` | The limits of the process, and those that `ulimit` set in the shell |
| `PAGESIZE`, `_NPROCESSORS_CONF`, `_NPROCESSORS_ONLN`, `_PHYS_PAGES`, `_AVPHYS_PAGES` | The system. On macOS and the BSD systems, `ARG_MAX` and `NGROUPS_MAX` come from `sysctl` too. |
| `LINK_MAX`, `NAME_MAX`, `REC_XFER_ALIGN` and the other variables with a path | The file system of the path |
| `LEVEL1_DCACHE_SIZE` and the other caches | `/sys` on Linux |
| The limits of POSIX, the versions of the standards and the options | A table in `applets/getconf/table.go`, from the standard and from the headers of each system |
| `GNU_LIBC_VERSION`, `GNU_LIBPTHREAD_VERSION` | The text in `libc.so.6`. A system without the GNU C library gives an error. |

When hail does not know a value on a system, the applet writes a message that says so and ends with the
status 2, and `-a` leaves the variable out. On Linux, `getconf -a` gives the values of glibc, with these
differences: `_AVPHYS_PAGES` changes at any time, `FILESIZEBITS` is 64 on every file system, and the caches
have the number of ways that `/sys` gives.

### pv

`pv` follows pv 1.12.7 (W327). It copies files, or the standard input, and writes a line of progress to
the standard error. The line is there when the standard error is a terminal, or with `-f` or `-n`. It has
the display flags `-p`, `-t`, `-e`, `-r`, `-a`, `-b`, `-n`, `-q`, `-N`, `-8`, `-k`, `-w` and `-f`, the times
`-i`, `-D` and `-W`, the sizes `-s`, `-l`, `-0` and `-S`, and `-L`, `-B`, `-C`, `-X` and `-o` for the copy.

The clock of the invocation gives every time, so the tests need no real time.

Each other flag is an error with a message that names it:

- `-d`, `-R`, `-Q`, `-M` and `-P` watch or change another process.
- `-F`, `-x`, `-u`, `-g`, `-9`, `-v`, `-c`, `-A`, `-T`, `-I`, `-m` and `-H` change the display.
- `-K`, `-Y`, `-J`, `-O`, `-U`, `-E` and `-Z` change how pv reads and writes.

An output file that is also an input stays as it is, and gives an error. pv empties the file first.

### whereis

`whereis` follows whereis of util-linux 2.42.4 (W327). It looks in the folders of `PATH` and `MANPATH`,
and in these folders of the system. `applets/whereis/dirs.go` has the full lists.

| System | Programs | Manuals | Sources |
| --- | --- | --- | --- |
| Linux | The folders for programs and libraries in `/`, `/usr` and `/usr/local`, and `/etc` | `man` and `share/man` in `/usr` and `/usr/local`, and `share/info` | `/usr/src`, `/usr/local/src` |
| macOS | `/usr`, `/usr/local`, Homebrew, MacPorts and the command line tools | The same places | `/usr/src`, `/usr/local/src` |
| BSD | `/bin`, `/usr`, `/rescue`, `/usr/local`, `/usr/pkg`, X11 | The same places | `/usr/src`, `/usr/ports`, `/usr/pkgsrc` |
| Windows | `PATH`, with the endings of `PATHEXT` | `MANPATH` | None |

It differs from util-linux in these ways:

- The names of a folder come in their order.
- A folder of `MANPATH` also stands for the folders `man*` in it.
- An empty name finds nothing.

### entr and inotifywait

`entr` follows entr 5.9, and `inotifywait` follows inotifywait of inotify-tools 4.26.318 (W337). Both wait for
changes of files, which the part `Watcher` of `applet.Host` tells (D134). The standalone binaries, the links
and the shell of hail have them. The browser has neither, because no other program changes its files.

| System | How | What it does not tell |
| --- | --- | --- |
| Linux | inotify | Nothing |
| FreeBSD | kqueue | The change of a symbolic link itself |
| macOS | kqueue | That a program opened, read or closed a file |
| NetBSD, OpenBSD, DragonFly BSD | kqueue | The same, and the change of a symbolic link itself |
| Windows | `ReadDirectoryChangesW` | That a program opened, read or closed a file |

`inotifywait -e` with an event that the system does not tell ends with a message and the status 1. Without `-e`,
`inotifywait` waits for the events that the system tells.

These rules hold outside Linux:

- kqueue tells only that a directory changed, so hail compares its entries. A file that comes and goes at once
  can stay unseen. A file that moves in from another place shows as `CREATE`.
- kqueue keeps one open file for each watched file and for each entry of a watched directory. A large tree can need
  a higher `ulimit -n`.
- hail cannot see the changes in an entry that it cannot read, on a system with kqueue.
- On Windows, a file that moves to another watched directory shows as `DELETE` and `CREATE`, a deleted directory
  shows without `ISDIR`, and a watch of a file follows its name and not the file.

When the system drops events because its queue is full, both applets say so. `inotifywait` then looks for new
directories with `-r`, and ends with the status 1 without `-m`. inotifywait of inotify-tools does not tell the
loss. `entr` runs the command and watches each file again.

`inotifywait` has every option of the reference but those of fanotify: `-F`, `-S` and `-M` give a message and
the status 1. It differs in these ways:

- `-r` writes a message for a directory that it cannot read, and goes on.
- `-d` starts a copy of hail, so a standalone binary refuses it. It does not need the file of `-o` to exist.
- `-e` takes no empty name in the middle of a list as the end of the list.
- On a terminal, a control character of a name shows as an escape (D82).

`entr` differs in these ways:

- It has no `EV_TRACE`.
- A signal that ends `entr` also goes to the command that runs without `-r`.
- `-x` starts `awk` from `PATH`, as the reference does. It uses the safe mode of that awk, which is `-S` of GNU awk
  and of hail, and `-safe` on macOS and the BSD systems.

A change that comes while the command runs, or just after it, does not start the command again, unless `-a` is
given. The reference works in the same way.

### ts

`ts` follows ts of moreutils 0.70 (W152). It reads the time from the clock
of the invocation, as `date` does, so a unit test fixes it. A YAML case
uses a format without the time of day, or the times in its input with
`-r`. The formats are those of strftime of glibc, which the package of
`date` writes, with `%.S`, `%.s` and `%.T`, which add the microseconds.
`-i` and `-s` write the time since the last line or since the start. `-m`
changes nothing, because the clock of the invocation already gives a
monotonic time to the durations.

ts reads `-r` with the module Date::Parse of Perl. The applet has its own
reader of the five forms of timestamps that ts finds in a line:

- `21 dec 17:05`, `21-dec 17:05:33 +0100` and `19/Dec/2026:10:00:00 +0000`.
- `Dec 19 10:00:00`, as syslog writes it.
- `2026-12-19T10:00:00.123Z`, with a fraction of a second.
- `Sat, 16 Jun 94 07:29:35 GMT`, as RFC 822 writes it, with an offset or
  a name of a zone of three letters.
- `Sat Jun 16 07:29`, as lastlog writes it.

A form without a year takes this year, or the last year when its day comes
after today. A year of two digits from 69 is in the 1900s, and below 69 in
the 2000s. A timestamp that a form matches and that is not a time, such as
`31 Feb 94 07:29:35`, gives the start of 1970, as in ts. ts then also
writes a warning of Perl, and the applet does not. Without a format, the
applet writes the time since then as `concise(ago(N, 2))` of the module
Time::Duration writes it, such as `1d3h ago` or `5m from now`. These cases
of Date::Parse give another answer from the applet:

- `21 dec/93 17:05`, with a year after a space, which Date::Parse refuses.
  The applet also refuses it. It reads the year only in `21/dec/93`.
- `Dec 99 01:02:03`, which Date::Parse reads as December 1999. The applet
  refuses the day 99, and gives the start of 1970.
- A name of a zone that the applet does not know, which gives the start of
  1970. The applet knows the common names of Europe, North America and
  Asia.

### The programs of moreutils

The maintainer chose `chronic`, `combine`, `errno`, `ifne`, `isutf8`, `mispipe`,
`pee`, `vidir`, `vipe` and `zrun` on 2026-12-28 (W321, W326). They follow
moreutils 0.70. Several of them are Perl programs under the GPL. The applets
come from the manual pages and from the answers of the programs. `parallel`
of moreutils stays out, because GNU parallel gets that name (W321). The
package `applets/internal/moreutils` holds what the applets share.

**Programs.** `chronic`, `ifne` and `zrun` run a program through the runner of
the invocation, so they find the applets as `env` and `xargs` do. `pee` and
`mispipe` give a command line to `/bin/sh`, as `popen` and `system` do. On
Windows that is the `sh` of `PATH`, and hail itself where `PATH` has none.
The data between two programs goes through a pipe in memory of 64 KiB
(`applets/internal/mempipe`), which the scripts of `zcmp` use too. When the
context ends, each program ends.

**The editor.** `vipe` and `vidir` take `VISUAL`, then `EDITOR`, then `vi`, as
the reference does. Where there is no `vi`, they start the nano of hail. They
split the value at blanks, and do not give it to a shell. An empty variable
counts as not set. The reference tries to run the file of the editor then.
`vipe` opens `/dev/tty` for the editor, and the console on Windows. Without
one, it ends with the status 6.

**Data.** `chronic` keeps 4 MiB of each stream in memory, and the rest in a
temporary file. When it cannot make that file, it shows the output from there
on, so that nothing is lost. The reference keeps everything in memory. `vipe`
copies its input into the file of the editor. `combine` keeps the second file
in memory, and `isutf8` keeps one buffer.

**errno.** On Linux and in the WebAssembly builds, `errno` has the errors of
Linux with the texts of glibc. On macOS, FreeBSD, NetBSD and OpenBSD it has
the names of `golang.org/x/sys` and the texts of the system. On macOS 15.8.3
the table equals that of the module Errno of Perl, without the mark `ELAST`.
On Windows it has the numbers of `errno.h` of the C runtime of Microsoft, with
the texts of glibc. The error codes of the Windows API, such as
`ERROR_ACCESS_DENIED`, are other numbers, and `errno` does not know them.

**vidir** can lose files, so it does more checks than the reference:

- It reads every line before it changes a file. A line without a tab after the
  number, a number that is not in the list or that comes twice, and a new name
  with a control character change nothing. The reference stops at the first
  wrong line, after the changes of the lines before it.
- `./a` and `a` are one name. The reference moves `./a` to `a~` when a line
  gives it the name `a`. On macOS and Windows, a name that changes only its
  case is a plain rename.
- A file that must give its name to another moves to `NAME~`, then `NAME~1`
  and so on, as in the reference. When that fails, the rename does not happen.
- vidir does not remove a file that has a line under another name in the list,
  or a file that got the name of a removed one through another path.
- An error of one file does not stop the others, and the status is 1. The
  reference stops when it cannot make a directory.

The other differences are:

- `chronic -v` shows the status 128 plus the signal for a program that a
  signal ended. The reference shows 0. The status of `chronic` is 1 in both.
- `combine` and `isutf8` fail for a directory. The reference reads a
  directory as an empty file. `isutf8 -i` lists an empty file, which is valid.
  The reference leaves it out.
- A wrong option ends `errno` with the status 1. The reference goes on and
  gives 0. `errno -S` does the same as `-s`, because hail has the texts of one
  language.
- `zrun` ends with the status 255 when a signal ended its program. The
  reference gives 255 or 25. The reference also acts as `zrun PROGRAM` under
  the name `zPROGRAM`, and hail has no such name.
- A name with a control character that goes to a terminal has escapes such as
  `\033` (D82).
- A program that does not start gives a message of hail. The reference writes a
  message of Perl, or none.
- `--help` and `--version` as the only argument give the texts of hail (D53).

### parallel and sem

`parallel` runs a command line for each argument, several at once. `sem` is `parallel --semaphore`: it runs
one command when a counter allows it. They follow GNU parallel 20261122 (W335). GNU parallel is a Perl
script under the GPLv3. The applets come from its manuals and from its answers, and nobody read the script
for them. `parallel` of moreutils is another program and stays out.

GNU parallel asks its users to cite a paper. hail writes no such notice. `--citation` ends at once and
`--will-cite` does nothing, so that a script that has them works.

**The shell.** A job is a command line that a shell runs with `-c`. The shell is the first of these:

1. The program of the variable `PARALLEL_SHELL`.
2. hail, when hail runs the applet inside its own shell.
3. The nearest shell among the processes above `parallel`. A program between them, such as `make` or
   `env`, does not count. When that shell is hail, the job runs in hail.
4. The program of the variable `SHELL`.
5. `/bin/sh`, or hail where the system has none.

**Quotes.** `parallel` puts an argument between single quotes, and a single quote between double quotes, so
that the shell gives the job the same bytes. csh, tcsh, rc and fish have rules of their own, and hail has a
form for each. `TestQuotes` and `FuzzQuotes` compare the arguments that a job got with those that went in.
They do it for the shell of hail and for each POSIX shell on the host.

**The options.** These are in:

| Group | Options |
| --- | --- |
| Sources | `:::`, `:::+`, `::::`, `::::+`, `-a`, the standard input, `--arg-sep`, `--arg-file-sep`, `-0`, `-d`, `--colsep`, `--csv`, `--header`, `--link`, `--trim`, `-E`, `-r`, `--match`, `--filter`, `--shuf`, `--skip-first-line`, `--template`, `--milestone`, `--total-jobs` |
| Replacement strings | `{}`, `{.}`, `{/}`, `{//}`, `{/.}`, `{#}`, `{%}`, the forms with a position such as `{2/.}` and `{-1}`, the formats such as `{#:%04d}`, `{= =}`, `-I`, `-i`, `--rpl`, `--plus`, `--parens`, and the options that rename one string |
| Command line | `-n`, `-N`, `-L`, `-l`, `-X`, `-m`, `--xargs`, `-s`, `-q`, `--shell-quote`, `--show-limits` |
| Running | `-j` with N, +N, -N, N% and a file, `--delay`, `--load`, `--memfree`, `--memsuspend`, `--noswap`, `--limit`, `--nice`, `--retries`, `--timeout`, `--term-seq`, `--halt`, `--workdir`, `--dry-run`, `-p`, `--tty`, `--env` |
| Output | `--group`, `--line-buffer`, `-u`, `-k`, `--tag`, `--tagstring`, `--color`, `--files`, `--results` with a folder or a file of the kind csv, tsv or json, `-v`, `-t`, `--progress`, `--eta`, `--bar` |
| Log | `--joblog`, `--resume`, `--resume-failed`, `--retry-failed` |
| Parts of the input | `--pipe`, `--pipe-part`, `--block`, `--block-timeout`, `--recstart`, `--recend`, `--regexp`, `--rrs`, `--cat`, `--fifo` |
| Counter | `sem`, `--semaphore`, `--id`, `--fg`, `--bg`, `--wait`, `--st` |

An option that is out ends `parallel` with the status 255 and a message that says why:

| Options | Reason |
| --- | --- |
| `-S` with another computer, `--sshloginfile`, `--transfer`, `--return`, `--trc`, `--basefile`, `--onall`, `--nonall`, `--hostgroups`, `--filter-hosts` | hail runs jobs on this computer only. `-S :` works. |
| `--sql`, `--sqlmaster`, `--sqlworker`, `--sqlandworker` | hail has no client of a database. |
| `--tmux`, `--tmuxpane`, `--latest-line` | `hail tmux` can run `parallel`. |
| `--shard`, `--bin`, `--group-by`, `--round-robin`, `--tee` | They are other ways to spread the input. |
| `--embed`, `--shebang-wrap`, `--combine-executable`, `--shell-completion` | They make a program that holds GNU parallel. |
| `--record-env`, `--session` | They need `env_parallel`, which is not in hail. |

**Perl.** `{= =}`, `--rpl` and `--filter` take Perl. hail runs the simple expressions itself: `s///`,
`tr///`, the operators, the variables, and functions such as `uc`, `substr` and `sprintf`. It gives any
other expression to the perl of hail, or to `perl` of `PATH`. One perl then serves the whole run. Without
both, the expression is an error.

**Output.** A job writes each of its two outputs to a temporary file (D133), and `parallel` copies the files
when the job ended. So the output of a job is never in memory as a whole, and a job never waits for a
slow reader. A child that the job left behind does not hold `parallel`. With `-k`, an output of at most 4 KiB
that waits for its turn moves into memory, so that it holds no file open. With `--line-buffer`, a job writes
to a pipe, and it waits when the reader is slow. `parallel` does not wait for a child there either, except
on Windows and in a build by TinyGo.

**Signals.** hail follows the manual and the answers of the release 20261122:

| Signal | What parallel does |
| --- | --- |
| SIGHUP | It starts no other job, waits for the jobs that run, and names them. |
| SIGTERM, SIGINT | It ends the jobs with the steps of `--term-seq`, and then ends with the status 255. A second signal kills the jobs at once. |
| SIGUSR1 | It writes the jobs that run to the standard error. |
| SIGUSR2 | It turns `--progress` on or off. |

**The counter of sem.** Each counter is a folder below `~/.parallel/semaphores`. A command holds a lock on a
file in it. The system drops the lock when the process ends, so a command that a signal killed does not
block the counter. GNU `sem` uses other files, so a counter of hail and a counter of GNU are two counters.
Windows and the WebAssembly builds have no such locks in hail, and `sem` fails there with a message.

**xargs.** `parallel` and `xargs` share the runner, the search for a program and the writer for several
jobs. Their loops are different. `xargs` waits for a free slot and then starts the next command. `parallel`
must also answer the end of a job, a limit of time, a signal and the change of a file. So one loop waits for
all events.

The other differences from GNU parallel are:

- The help, the errors of the command line and `--version` have the texts of hail.
- A value that is not a number is an error, for example `--delay x`. The reference takes it as 0.
- `--halt now,done=2` gives the status 0 when no job failed. The reference gives 101.
- `--halt now` also writes the output of the jobs that ended, when `-k` still waited for an earlier job.
- A position after the last argument, such as `{-3}` of two arguments, is empty. The reference counts
  around.
- An error of an expression gives the status 255. The reference gives 25 or runs the job.
- When the standard output cannot take the data, `parallel` ends with a message and the status 1. The
  reference gives 0.
- The standard input of a job is `/dev/null`. The reference gives it a pipe with no data.
- With `--fifo`, a job that never reads its pipe does not stop `parallel`. The reference waits without end.
- `--compress` and `--controlmaster` change nothing.
- A control character in a message about a job has the form `\033` on a terminal (D82).

### uuencode and uudecode

`uuencode` and `uudecode` follow GNU sharutils 4.15.2 (W152). They read
their arguments as AutoOpts does, and write its messages: an option that
they do not know, an option twice, and a usage error with the status 64
for `uuencode`. The applets differ in these points:

- They read no `.sharrc` from `HOME`. They do not take `--save-opts` and
  `--load-opts`, and they take `--no-load-opts` and do nothing.
- `--version=MODE` writes the version of hail for every MODE (D53).
- A line of uuencode that is shorter than its count gives zeros for the
  missing characters. sharutils reads what is left in its buffer from the
  line before.
- Both take the numbers of the errors of the system from the
  errors of Linux, as sharutils writes them in `fserr 2 (No such file or
  directory)`, on every system.

### getfattr and setfattr

`getfattr` and `setfattr` follow attr 2.6.0 (W264). They have every flag of the
manual pages. Both reach the attributes through the interface `Xattrs` of
`vfs`.

| System | What the applets reach |
| --- | --- |
| Linux | Every namespace that the kernel gives to the user. |
| macOS | Names without a namespace, such as `com.apple.quarantine`. `getfattr` without `-m` shows all of them, because the default pattern `^user\.` would hide them. The maintainer decided this on 2026-12-26. |
| FreeBSD, NetBSD | The namespaces `user` and `system`. A device, a FIFO or a socket gives an error, and so does a link itself with `-h`. |
| OpenBSD | Nothing. The system has no extended attributes, and the applets say so and end with status 1. |
| Windows, the browser | Nothing. Windows has no close match, and the applets say so and end with status 1. |

`-R` does not follow a link out of the tree with `-P`, because it opens each
directory relative to the one before. It keeps at most 4096 directories open,
and names a directory that is deeper.

`setfattr --restore` reads a dump, and another person can write that dump. A
name in it can be absolute or hold `..`, as in the reference. So a dump can
change the attributes of each file that the user can change. With `-P`, no part
of a name can be a symbolic link. Read a dump of another person before you
restore it.

The applets differ from the reference in these points:

- On a terminal, a control character of a name or of a value shows as an octal
  escape, such as `\033` (D82). `--only-values` keeps the newline and the tab.
- `setfattr -v 0s` sets an empty value. The reference sets nothing and gives no
  error.
- `setfattr -P --restore` refuses the name `l/` when `l` is a link. The
  reference follows that link. The applet also needs the right to read each
  directory of the name.
- A name in a dump that holds a NUL gives an error. The reference cuts the name
  at the NUL.
- A line of a dump can have 33 MiB at most.

### getfacl and setfacl

`getfacl` and `setfacl` follow acl 2.4.0 (W336), with every flag of the manual pages. Both
reach the ACLs through the interface `ACLs` of `vfs`. `setfacl` computes the mask as the
reference does.

| System | What the applets reach |
| --- | --- |
| Linux | The access ACL and the default ACL of POSIX, from the attributes `system.posix_acl_access` and `system.posix_acl_default`. |
| FreeBSD, NetBSD | The same two ACLs, through the system calls for ACLs. A file system with ACLs of NFSv4, such as ZFS, gives an error. The walk of `-R` opens each file, so it needs the right to read it. |
| macOS, Windows | Nothing. Their ACLs are of another kind, and the applets say so and end with status 1. |
| OpenBSD, the browser | Nothing. They have no ACLs, and the applets say so and end with status 1. |

`setfacl -R` opens each directory relative to the one before, and changes a file through
the directory that holds it. So a user who puts a symbolic link into the tree during the
walk cannot send the change to another file. `-L` follows links, because the user asks for
that.

`setfacl --restore` reads a dump, and another person can write that dump. A name in it can
be absolute or hold `..`, as in the reference. The dump also sets the owner, the group and the
mode of a file. So a dump can change each file that the user can change. With `-P`, no part of
a name can be a symbolic link. Read a dump of another person before you restore it.

The applets differ from the reference in these points:

- With `-R`, some pairs of errors give status 1 where the reference gives 0.
- `setfacl -P --restore` refuses the name `link/`, and needs the right to read each directory
  of a name.
- Where the reference shows the text of an old error for an entry that is not valid, the
  applet writes `Invalid argument`.

### getcap and setcap

`getcap` and `setcap` follow libcap 2.78 (W336). They read and write the attribute
`security.capability` of Linux, in its versions 1, 2 and 3. The text form has all the operators
of `cap_from_text(3)`. `setpriv` uses the same names. On every other system, both say that
only Linux has these capabilities, and end with status 1. `setcap` needs the capability
`CAP_SETFCAP`, as the reference does.

The applets differ from the reference in these points:

- `setcap` writes no help after a usage error.
- `setcap -v` gives an error for a file that it cannot read. The reference compares it as
  a file without capabilities.
- `setcap` does not turn on `CAP_SETFCAP` for itself when the process has it only as a
  permitted capability.
- `setcap -n` refuses a user number that does not fit in 32 bits.
- A control character of a name shows as an escape on a terminal (D82).

`getcap` gives status 0 also after an error, as the reference does.

### slabtop

`slabtop` follows procps-ng 4.0.8 (W336). It reads `/proc/slabinfo`, which only root can read.
On another system, it says that only Linux has that file. `vmstat -m` uses the same reader.

`slabtop` differs from the reference in these points:

- A percentage of nothing is `0.0%`, where the reference writes `-nan%`. The sizes of an empty
  table are 0.
- When the output is not a terminal, it writes the list one time, as with `--once`.
- Each cache has one line, cut at the width of the terminal. A control character of a name
  shows as `?` (D82).
- The keys of the arrows do nothing.

### lsfd

`lsfd` follows util-linux 2.42.4 (W336). It has the columns, the options, the filters, the counters
and the formats of the reference. "The filters of lsblk, lsns and findmnt" above describes the
filters. It shares the reader of the open files with `lsof` and `fuser`, and the table of the
sockets with `ss`. The part `FileProbe` of the host asks the kernel for what `/proc` does not say:
whether a thread shares its files, what it waits for, and the namespace of a TUN interface.

Only Linux has it. On another system, `lsfd` says so and ends with status 1. `lsof` lists the open files
there. A normal user sees the files of the processes that the user can trace, and the other
processes with the type `ERROR`, as with the reference.

These parts differ from the reference:

- `OWNER` holds the name of the owner of a file. The reference leaves it empty.
- `SIGNALFD.MASK` is empty for an empty mask. The reference stops with an error there.
- `PIDFD.COMM` names a process that `-p` leaves out. The reference leaves it empty.
- `SOCK.NETNS` is there for each socket. The reference gives it for some sockets only when
  another column needs it.
- `BPF.NAME` is empty, because hail does not read the names of BPF objects. Only root can read
  them. The other columns for BPF come from `/proc`.
- The sockets of another network namespace come from `/proc/PID/net`, which needs no right to enter
  the namespace. They have no `UNIX.IPEER`, no `ENDPOINTS` for a socket of the kind UNIX, and `??` in
  `SOCK.SHUTDOWN`.
- A link of `--hyperlink` has every special byte of a name as `%HH`. The reference writes the bytes
  as they are, and a name can end the link there.
- When a terminal is too narrow, `lsfd` cuts `NAME` first, and then the columns before it. The
  reference divides the cut among `COMMAND`, `KNAME` and `NAME`, by the lengths of all the values.
- The option `--_drop-privilege`, which only the tests of util-linux use, is not there.
- The texts of `--help` and of `lsfd -H` are those of hail (D53).

### mount and umount

`mount` and `umount` follow util-linux 2.42.4 (W289). One package holds both. The
part `Mounter` of the host makes the calls. `applets/internal/mounts` reads the
table of mounts for them, and for `df`, `lsblk` and `mountpoint`.

`mountpoint` asks this table too (W292). A bind mount on the same file system has
the device of its parent folder, so the numbers of the devices do not show it. The
applet looks at the devices only where there is no table.

| System | What the applets do |
| --- | --- |
| Linux | All that is below. They use the calls of Linux 5.12, such as `fsopen` and `mount_setattr`, and `mount(2)` where the kernel does not have them. |
| macOS, NetBSD, OpenBSD, DragonFly BSD | The list, and `umount`. `mount` runs the program `/sbin/mount_TYPE` of the system. |
| FreeBSD | As above. Where the system has no program for the type, `mount` calls `nmount(2)`. |
| Windows | The list, with the drives of `df`. Each other use gives a message and the status 1. |
| The browser | Nothing. The commands say that this build does not have them. |

macOS and the BSD systems have no propagation, no loop devices and no move of a
mount, and `mount` says so. `--bind` works on FreeBSD, NetBSD and DragonFly BSD,
through their null file system. An option that starts with `-`, such as
`-o -s=32m`, becomes a flag of the program of the type, as in `mount` of these
systems. The list has the form of util-linux on every system.

The applets take the symbolic links out of a path one time. The call then refuses
a link in that path, so nobody can change the place between the two steps. They
look for the helper of a type, `mount.TYPE` or `umount.TYPE`, only in `/sbin`,
`/usr/sbin`, `/sbin/fs.d` and `/sbin/fs`, and never on `PATH`.

hail is never installed with the set-user-ID bit. So the options `user`, `users`,
`owner` and `group` of an `fstab` give a normal user no right. They mean only
`noexec`, `nosuid` and `nodev`, as they do for root.

The applets differ from util-linux in these points:

- No message shows the value of an option, because it can be a password.
- They do not write `/run/mount/utab`. An option that only `mount` knows, such as
  `x-systemd.automount` or `uhelper=udisks2`, does not show in the list later. The
  applets read the file, so they know what `mount` of util-linux wrote there.
- `ID=` needs the links of udev in `/dev/disk`. `LABEL=`, `UUID=`, `PARTLABEL=` and
  `PARTUUID=` use these links too. Without a link, the applets read the devices, as
  `findfs` does, which needs the right to read them.
- Without `-t`, `mount` finds the type with the package of `blkid`. For a content
  that this package does not know, it tries each type of `/etc/filesystems` and
  `/proc/filesystems`.
- `-N`, `--map-users`, `--map-groups`, `X-mount.subdir` and `X-mount.idmap` give an
  error. The contexts of SELinux go to the kernel as they are, and the options of
  dm-verity do not work.
- `-F` has no effect. `mount -a` mounts one file system after the other.
- A special device that does not exist gives that message where util-linux says
  `permission denied`, for a user without rights.
- `umount -r` of a busy file system writes `remounted read-only` with `-v`.
  util-linux writes `unmounted`, although the mount is still there.

### blkid, findfs and losetup

The three follow util-linux 2.42.4 (W302). `blkid` shows the label, the UUID and the
type of what a device or a file holds. `findfs` finds the device with a tag such as
`LABEL=root`. `losetup` lists and sets up loop devices.

`applets/internal/superblock` reads the content, from any `io.ReaderAt`. Each format is
written from its public description. A disk is hostile data, so the package reads at most
2048 pages of 4 KiB, never outside the part that the caller names, and checks each offset
that it finds. `applets/internal/disks` lists the devices of the system and finds a tag.
`mount`, `umount` and `lsblk` use both packages.

The package knows these types:

| Kind | Types |
| --- | --- |
| File system | ext2, ext3, ext4, xfs, btrfs, bcachefs, f2fs, vfat, exfat, ntfs, iso9660, udf, squashfs, squashfs3, erofs, jfs, nilfs2, minix, cramfs, romfs, bfs, hfsplus, apfs |
| Member of a RAID or a volume | linux_raid_member, LVM2_member, zfs_member |
| Encrypted or checked | crypto_LUKS, versions 1 and 2, and DM_verity_hash |
| Other | swap, swsuspend, jbd |
| Table of partitions | dos, with logical partitions, and gpt |

These are missing, and a device with one of them shows no type:

- The tables bsd, sun, sgi, mac, aix and the others of util-linux.
- BitLocker, ReFS, hfs, ufs, reiserfs, reiser4, befs, gfs, ocfs, zonefs and VMFS.
- bcache, drbd, LVM1, DM_integrity, ubi, vdo, and the RAID of a controller, such as
  isw_raid_member and ddf_raid_member.
- A btrfs on a zoned disk, and High Sierra, the format before ISO 9660.

| System | `blkid` on a file | `blkid` on the devices, and `findfs` | `losetup` |
| --- | --- | --- | --- |
| Linux | yes | yes, from `/sys/block` | yes |
| macOS, FreeBSD, NetBSD, OpenBSD, DragonFly BSD, Windows | yes | the devices that `lsblk` lists | It says that the system has no loop devices of Linux, and names `hdiutil`, `mdconfig` or `vnconfig` where the system has one |
| The browser and WASI | yes | no, with a message | no, with a message |

Outside Linux, a user who cannot read a device still sees what the system tells about it,
such as the label of a mounted volume.

`blkid` differs from util-linux in these points:

- It keeps no cache. `-c` and `-g` do nothing, so each run reads the devices again, and a
  user without rights does not see what root found before.
- For a device with two contents, `-p` writes a message and gives the status 8, and
  `-o udev` writes `ID_FS_AMBIVALENT`, as the manual says. The program of util-linux
  2.42.4 gives the status 2 and writes nothing.
- It says when the user cannot read a device. util-linux says it only with `-p` and `-i`.
  The status is the same.
- On a terminal, `?` stands for a control character that a format writes as it is (D82).
- `-o json` is correct JSON also after an error of `-p`.
- `-k` lists the types of the first table.
- It leaves out a disk whose partitions it lists, as util-linux does without a cache.

`findfs` and `mount` find a UUID in upper and in lower case. util-linux does not. Both use
the links of udev first, and `findfs` reads the devices only when no link fits.

`losetup` differs in these points:

- The devices are in the order of their numbers. util-linux gives the order of the folder
  `/sys/block`.
- `--remove` gives the status 1 when the kernel refuses. util-linux gives 0.
- A wrong path never gets a call: the applet checks that the device is a loop device first.

### last and lastb

`last` and `lastb` follow util-linux 2.42.4 (W264). The package
`applets/internal/utmp` reads the log from its end, in blocks of 64 KiB, so a
large log costs little memory.

| System | The log of `last` | A record |
| --- | --- | --- |
| Linux | `/var/log/wtmp`, and `/var/log/btmp` for `lastb` | 384 bytes, or 400 bytes on arm64 and loong64 |
| FreeBSD | `/var/log/utx.log` | A length, and then the record without the zeros at its end |
| NetBSD | `/var/log/wtmpx`, or `/var/log/wtmp` when it is missing | 520, 516 or 40 bytes |
| OpenBSD | `/var/log/wtmp` | 304 bytes |
| macOS | The C library, which reads the log of the system (ASL) | The part `Logins` of the host gives each entry |
| Windows | None. The event log needs another reader, so `last` asks for `-f`. | |

`-f` reads a log of each of these systems on every system. The applet finds the
form from the records, and tries the form of its own system first. It reads
logs of little-endian machines only. Outside Linux, `lastb` needs `-f`.

util-linux does not read the database of wtmpdb, and neither does hail. A Linux
system that has only wtmpdb has no `/var/log/wtmp`, and `last` says that it
cannot open the file.

The applet differs from the reference in these points:

- On a terminal, a tab, a newline, a carriage return and a bell in a name show
  as `*` and a letter, as the other control characters do (D82).
- When the size of a log is not a multiple of the record, the applet counts the
  records from the start of the file. The reference counts from the end, and
  reads wrong records.
- A directory and a pipe give an error and status 1, with no line `begins`.
- An interrupt prints no line about the interrupt.

### utmpdump

`utmpdump` follows util-linux 2.42.4 (W333). It writes the records of a file as text, one line for each,
and `-r` makes a file from that text. It reads with `applets/internal/utmp`, so it takes the files of
each system in the two tables above and below, on every system. `-r` makes the records of Linux, and works
on Linux only, where a record has 384 bytes, or 400 bytes on arm64 and loong64.

`-f` shows the records that come later. It looks at the file once a second.

It differs from the reference in these points:

- `-r` gives a name with blanks inside it, and an ID with fewer than four characters, back as they were.
  The reference cuts a name at its first blank, and adds blanks to an ID.
- `-r` refuses a time, a type, a process or an address that does not parse, with the line, and goes on.
  The reference writes a wrong value, or stops with signal 11 on a line that ends early.
- `-r` keeps an address of IPv4 that is written in IPv6.
- A line of more than 1 MiB is an error.
- A folder is an error with status 1. The reference writes nothing.
- When the size of a file is not a multiple of the record, `-f` goes on at the start of a record.

As with the reference, the text has no session and no exit status, so `-r` cannot give them back.

### utmp and the sessions of systemd-logind

`who`, `users`, `pinky`, `uptime`, `w` and `top` share the package
`applets/internal/utmp`. It reads the files of the logged-in users of each
system through the file system of the invocation. It also reads the sessions
of systemd-logind, the files in `/run/systemd/sessions`.

| System | The file | A record |
| --- | --- | --- |
| Linux | `/var/run/utmp` | 384 bytes, or 400 bytes on arm64 and loong64 |
| FreeBSD | `/var/run/utx.active` | 197 bytes, with numbers in big-endian order |
| NetBSD | `/var/run/utmpx`, and `/var/run/utmp` for a user on a terminal that utmpx does not have | 520 or 516 bytes, and 40 bytes |
| OpenBSD | `/var/run/utmp` | 304 bytes, with no type, no process and no record of the boot |
| macOS | `/var/run/utmpx` | 628 bytes |
| Windows | None, so it has no users. | |

- `who`, `users` and `pinky` read only the utmp file, as GNU coreutils
  does when it is built without systemd. Arch Linux builds it so (D51).
  A file that is missing or that cannot be read gives no records and no
  error, as glibc gives. On a system with only systemd-logind they print
  no users and end with status 0.
- In the file of the system, `who` and `users` leave out a user process
  whose process does not exist, as gnulib does. On Linux and OpenBSD, a
  file with no record of the boot gets one with the time of a file that
  the boot writes. That is the first boot file of gnulib on Linux, such as
  `/var/lib/systemd/random-seed`, and `/var/db/host.random` on OpenBSD.
- `uptime` and `w` follow procps-ng built with systemd. When
  `/run/systemd/sessions` has a session, they read the sessions and not
  utmp. `uptime` counts the sessions whose class starts with `user`. When
  there is no session, they read the user processes of the utmp file.
  `top` counts the users as `uptime` does.
- `w` leaves out a user whose process does not exist. A record of OpenBSD
  names no process, so there the user shows while the terminal exists, and
  `-p` gives the process -1.
- On Linux, `pinky` and `w` find a user in `/etc/passwd` only. NSS modules,
  such as that of systemd for the user `nobody`, are not read.

On Linux, a file named as an operand is read as records of glibc. On the
other systems, the applet finds the form from the records, and tries the form
of its own system first, as `last` does. It leaves out the records of a
shutdown and the empty records. A part of a record at the end does not count.

On FreeBSD, NetBSD, OpenBSD, macOS and Windows, `uptime`, `w` and `top` take
the rest of their answer from the host (W210, W220). On DragonFly BSD, which
has no such part, `uptime` and `w` fail with the messages of procps-ng.

### wget

`wget` follows GNU Wget 1.25.0 (W157). It fetches files over HTTP and
HTTPS with the flags that scripts and Dockerfiles use. In the spirit of
D64, the files that it writes, its exit statuses and the lines of `-nv`
and `-S` keep the form of wget, because scripts read them. The meter of
progress and the other lines of the log can differ.

- The applet speaks HTTP/1.1 itself over a connection of the part
  `Sockets`, with its own writer of requests and reader of responses. It
  does not use `net/http`. So it sends the fields of a request in the order
  of wget, prints the fields of a response in the order that the server
  sent them for `-S`, writes each redirection in the log, and keeps the
  connection for the next request to the same host. A build by TinyGo also
  fetches over HTTP, because its `net/http` follows no redirection and
  ignores the dialer.
- HTTPS starts through `inv.TLSClient`, which checks the certificate of the
  server with `crypto/x509` and returns each fault. The applet writes the
  faults as wget does, and ends with the status 5, unless
  `--no-check-certificate` is given. `--ca-certificate` names a file of
  PEM that replaces the authorities of the system, and so do
  `SSL_CERT_FILE` and `SSL_CERT_DIR`. If the system has none, hail trusts the
  list of Mozilla that it holds (D83). The `crypto/tls` of
  TinyGo sends the data without TLS. So outside a browser, a build by TinyGo
  lists `wget` and does not hold it (D78).
- In the browser build, `wget` uses the function `fetch` of the browser. "curl
  and wget in a browser" above holds its limits (D80).
- The flags that are in: `-O`, `-q`, `-nv`, `-v`, `-S`, `-c`, `-t`,
  `--retry-connrefused`, `--waitretry`, `-T`, `--timeout`, `--dns-timeout`,
  `--connect-timeout`, `--read-timeout`, `-P`, `-U`, `--user-agent`,
  `--header`, `--referer`, `--post-data`, `--post-file`, `--method`,
  `--body-data`, `--body-file`, `--no-check-certificate`,
  `--ca-certificate`, `-i`, `-nc`, `--spider`, `--max-redirect`, `--user`,
  `--password`, `--auth-no-challenge`, `-o`, `-a`, `--content-disposition`,
  `-N`, `--no-use-server-timestamps`, `--save-headers`, `--no-cache`,
  `--default-page`, `--bind-address`, `-4`, `-6` and `--no-proxy`.
  `--progress`, `--show-progress`, `-nd`, `-nH` and `-np` are taken and
  change nothing, because the applet has one meter, makes no folders and
  does not recurse.
- The applet reads `http_proxy`, `https_proxy` and `no_proxy`. It sends a
  request for HTTP to the proxy, and asks the proxy for a tunnel with
  `CONNECT` for HTTPS.
- The flags that are out: the recursion and the mirror (`-r`, `-l`, `-m`,
  `-k`, `-K`, `-p`, `-A`, `-R`, `-D`, `-H`, `-L`, `-I`, `-X` and the
  rest), FTP, cookies, WARC, HSTS, `-e` and `.wgetrc`, `-b`, `-d`, `-F`,
  `-B`, `-x`, `-E`, `-w`, `--random-wait`, `-Q`, `--limit-rate`,
  `--compression`, the certificates of the client, `--crl-file`,
  `--pinnedpubkey`, `--secure-protocol`, `--https-only`, `--proxy-user`,
  `--proxy-password`, `--retry-on-http-error`, `--start-pos`, `--xattr`
  and the other flags of names of files. Each fails with the message
  `wget: --NAME is not supported by this wget` and the status 2, so that a
  script does not go on with a wrong result. An unknown flag fails as in
  wget, with its usage and the status 2.
- The authentication is Basic only. Digest and NTLM are out.
- The user and the password of a URL do not go with a redirect to another
  URL.
- `--user`, `--password` and the fields `Authorization` and `Cookie` of
  `--header` go only to the origin of the URL that the user gave: the same
  scheme, host and port (D81). A redirect from `http` to `https` on the same
  host leads to another origin. GNU Wget sends them to every server, which
  CVE-2021-31879 describes. When the other origin asks for a user, the applet
  writes `The user and the password go only to` with the origin, and ends with
  the status 6.
- The applet keeps no cookie of a server, so it needs no list of public
  suffixes. GNU Wget has cookies, and asks libpsl.
- The name of a file holds no control character, and the log shows the
  text of a server without one. The head of a response has a bound.
- A URL with a scheme other than `http` or `https`, such as `ftp`, fails
  with "Unsupported scheme." and the status 1. wget fetches `ftp` and
  `ftps`.
- The meter of progress is always the style `dot` of wget, with a dot for
  each kilobyte. The applet has no bar.

The applet reads no `.wgetrc` and no `/etc/wgetrc`. A test in
`applets/wget` runs GNU Wget and the applet against the same server on
127.0.0.1, and compares the statuses, the files, the lines of `-nv` and
those of `-S`. The YAML cases hold no `--help` and no `--version`, because
the texts of GNU Wget for them are under the GPL (AGENTS.md rule 6).

### nc

`nc` and `netcat` follow OpenBSD netcat, the build 1.239 of Debian, which
Arch Linux installs as openbsd-netcat (W157). The data goes from the
standard input to the socket and from the socket to the standard output,
as `readwrite` of netcat moves it.

- The flags that are in: `-4`, `-6`, `-C`, `-d`, `-h`, `-i`, `-k`, `-l`,
  `-N`, `-n`, `-p`, `-q`, `-s`, `-U`, `-u`, `-v`, `-W`, `-w` and `-z`.
  `-l` with `-s` and `-p` and no operand listens on that address, as in
  Debian.
- The flags that are out: `-b`, `-D`, `-F`, `-I`, `-M`, `-m`, `-O`, `-P`,
  `-r`, `-S`, `-T`, `-t`, `-V`, `-X`, `-x` and `-Z`. These are the
  broadcast, the socket options, the passing of a descriptor, the random
  order of ports, MD5 signatures, TOS, telnet, the routing table, the
  proxies and DCCP. Each fails with the message
  `nc: the flag -X is not supported by this nc` and the status 1.
- `-U` works on Unix. Windows has no sockets of Unix for `nc`.
- `nc -zu` against an open port of UDP prints its success at once. netcat
  waits without end there unless `-w` is given.
- The name of a host in a message comes from `/etc/hosts`, and a loopback
  address that `/etc/hosts` does not name is `localhost`, as
  nss-myhostname gives it. The applet does not look up other names of
  addresses.
- A port above 65535 with `-l` fails with "port number too large". netcat
  waits without end there.
- `-i` waits between ports only, not between the lines that it sends.
- `-U -u` sends datagrams to a socket of Unix, and receives no answer.
- A build by TinyGo on Linux makes the system calls of the sockets itself,
  because the package `net` of TinyGo has no sockets of Unix, no local
  address and no `CloseWrite`.

The tests in `applets/nc` run netcat and the applet against listeners on
127.0.0.1 and compare what each sends, receives and writes. `-h` writes the
help of hail (D53) to the standard error, as netcat does.

### whois

`whois` follows the client of the whois package, release 5.6.6 (W255). It has
every flag of the manual page, `WHOIS_OPTIONS`, `WHOIS_SERVER` and
`/etc/whois.conf`. D87 holds how it finds a server, and which referrals it
follows.

These parts differ from the reference:

- The server of a domain, an address or an AS number comes from
  `whois.iana.org`, and not from a table. `--verbose` shows this query too, and
  shows the query to each server. The reference leaves some of them out.
- When IANA has a record that names no server, the applet writes that record
  and ends with the status 1. A private network and a top-level domain with no
  whois server have such a record.
- The registrar gets a query when the answer of the registry names its server
  and holds no data of the registrant.
- `-H` hides what follows the line `>>> Last update of`, which ends a record of
  a domain by the rules of ICANN. It hides nothing in another answer. The
  reference can keep a notice that comes first.
- On a terminal, a control character, a byte that is not UTF-8 and a character
  that changes the direction of the text come out as an escape, such as `\033`
  (D82). A pipe and a file get each byte as it is. The reference ends a line at
  a byte NUL.
- The applet does not change the character set of an answer. It asks
  `whois.ripe.net` and the server of `.dk` for UTF-8, and the servers of Japan
  for English.
- A server of the RIPE kind does not get the flag `-V` with the version of the
  client.
- `-p` takes a number, and no name of a service.
- A usage error points to `--help`, where the reference prints its help. The
  long flags of RIPE that the manual page does not list are not there. Give
  them after `--`, as in `whois -h whois.ripe.net -- --list-versions AS3333`.
- A server can be silent for 60 seconds. The whole answer has a limit of 10
  minutes and 256 MB. The reference waits 60 seconds in all.

The browser build has no `whois`, because a browser gives a program no sockets.

### gpgv

`gpgv` follows gpgv of GnuPG 2.4.9 (W290). It checks a detached signature, a signed
message and a cleartext message, in armor or as packets. A keyring is a series of
packets or a keybox, the format of `trustedkeys.kbx`. The applet has RSA, DSA, ECDSA on
the curves of NIST and Ed25519, and the hashes SHA-1, SHA-2 and RIPEMD-160. It works
on every system and in the browser. hail reads OpenPGP itself (D117).

The messages, the lines of `--status-fd` and the exit statuses are those of gpgv. Three
of them can surprise a caller:

- A signature by a key that has expired or that its owner revoked ends with the
  status 0. Only the lines `EXPKEYSIG` and `REVKEYSIG` say it. A script must read the
  status lines, as `debootstrap` and `apt` do.
- With a good signature and one whose key is not in the keyring, both are reported, and
  the status is 2.
- A signature with SHA-1 is good. Give `--weak-digest SHA1` to refuse it.

The tests know two cases where hail takes a signature that gpgv refuses. The algorithm
Ed25519 of RFC 9580 is one, because GnuPG 2.4 does not have it. The other is a message in
bzip2 with a fault that the bzip2 of Go does not see. The signature covers the text that
comes out, so the text is still what the key signed. hail refuses more than gpgv:

- A file with a fault at any place holds no good signature. gpgv repairs some faults of
  armor, and still checks the signatures before a fault. In hail, armor needs the
  empty line after its headers and its last line, and a checksum that is there must be
  right.
- A detached signature is a file of signatures only, and a signed message holds nothing
  but its data and signatures. gpgv skips some other packets.
- A keybox with a wrong checksum is an error. gpgv does not look at it.
- A keyring is only for keys. One that also holds data or a secret key, or a key that
  cannot be read, ends the search.
- A revocation counts at any place of the key, with MD5 too, and with a subpacket that
  hail does not know. When hail does not know the hash of a revocation, it does not use
  the key.
- A newer self signature that has expired gives no rights to a key.
- hail does not use a key with a signature that names this key and another one as its
  maker.
- A key with bytes after its numbers is not used, and a number in a key must have the
  right length in bits.

These parts are not there:

- The Brainpool curves, secp256k1, Ed448, and the keys of the version 5. A signature by
  such a key is an error. The other keys of the keyring still work.
- The home folder of GnuPG in the registry of Windows.
- `--help` prints the help of hail (D53).

A text of a file that reaches a terminal has its control characters as escapes (D82).
In a status line, an escape such as `%0A` also stands for a byte that is not UTF-8 and
for a character that ends a line, such as U+2028. gpgv lets these through. The time of a
message has the form of the locale C. The limits are 1,000 signatures and 4 MB of them in
a file, 4 compressed packets inside each other, and 5,000 signatures and 16 MB in one
key.

### ping

`ping` and `ping6` follow iputils 20250605 (W256). `ping6` is `ping -6`, as
iputils installs it. The part `Pinger` of `Host` opens one socket for one
destination. It sends an echo request with a time to live, and gives back
each answer: a reply, or a message of a router with its address.

| System | How `Pinger` sends | Root |
| --- | --- | --- |
| Linux | A socket of datagrams for ICMP, with the queue of errors (`IP_RECVERR`). When `net.ipv4.ping_group_range` does not hold the group of the user, a raw socket | Only for the raw socket |
| macOS | A socket of datagrams for ICMP | No |
| Windows | `IcmpSendEcho2Ex` and `Icmp6SendEcho2` | No |
| FreeBSD, NetBSD, OpenBSD, DragonFly BSD | A raw socket | Yes |
| The browser, WASI and other systems | It fails with `errors.ErrUnsupported` | |

The `ping` of the BSD systems is setuid root. hail is never setuid root, so
its `ping` says there that only root can send ICMP.

The tests of `ping` and `mtr` ran on Linux, macOS 15, Windows 11, FreeBSD, NetBSD
and OpenBSD on 2026-12-26, on the BSD systems as root too (W256). NetBSD, OpenBSD and
DragonFly BSD have no option for the flag "don't fragment" of IPv4, so
`-M do` and `-M probe` fail there with a message.

- The flags that are in: `-3`, `-4`, `-6`, `-a`, `-A`, `-b`, `-B`, `-c`,
  `-C`, `-d`, `-D`, `-e`, `-f`, `-h`, `-H`, `-i`, `-I`, `-l`, `-L`, `-M`,
  `-n`, `-O`, `-p`, `-q`, `-Q`, `-s`, `-t`, `-U`, `-v`, `-V`, `-w` and
  `-W`. `-B`, `-C`, `-d` and `-U` change nothing.
- The flags that are out: `-F`, `-m`, `-N`, `-r`, `-R`, `-S` and `-T`.
  These are the flow label, the mark, the queries of node information, the
  direct route, the record of the route, the size of the buffer, and the
  times of the routers. Each fails with the message `ping: -X is not in
  hail` and the status 2.
- `ping` takes one destination. iputils takes a list of routers before it,
  for the source route, which the Internet does not carry.
- A normal user has the limits of iputils: 2 ms between two requests, one
  second for a broadcast address, and 3 requests at once for `-l`.
- SIGINT ends `ping` with its statistics, and SIGQUIT writes a short line.
  Both work in the process of the shell too: "Signals, pipes and job
  control" below says how.
- A name that DNS gives goes through `SafeName`, so it sends no control
  character to the terminal (D82).
- On a raw socket, `ping` counts a redirect and a source quench as an error,
  as iputils does on a socket of datagrams.
- Outside Linux, the time of an answer is the time when `ping` read it. On
  Linux, it is the time when the kernel got it. Windows measures it itself.

The tests in `applets/ping` run whole commands on a network in memory with a
clock of its own, `applettest.PingNet`. They also run the `ping` of iputils
and the applet against 127.0.0.1 and ::1, and compare the output without the
times.

### mtr

`mtr` follows mtr 0.96 (W257, D88). It sends an echo request of ICMP for each
time to live, and shows each router that answers, with its loss and its
times. It uses the part `Pinger` that "ping" above describes, so it needs
root on the BSD systems only.

- The forms of the output are the screen, and the reports of `-r`, `-w`,
  `--json`, `--xml`, `--csv`, `--raw` and `--split`. Each report has the
  format of the reference.
- The other flags that are in: `-4`, `-6`, `-a`, `-b`, `-B`, `-c`, `-E`,
  `-f`, `-F`, `-G`, `-i`, `-I`, `-m`, `-n`, `-o`, `-Q`, `-s`, `-t`, `-U` and
  `--displaymode`, and the variable `MTR_OPTIONS`. `-L`, `-P` and `-Z` change
  nothing, because ICMP has no port and one socket sends every request.
- `-z`, `-y`, `--ipinfo_provider4` and `--ipinfo_provider6` show the owner of
  each address, as "The owner of an address" below describes.
- The flags that are out: `-u`, `-T`, `-S`, `-e` and `-M`. These are the
  probes of UDP, TCP and SCTP, the labels of MPLS, and the mark of a packet
  (D88). Each fails with the message `mtr: --udp is not in hail`, or that of
  its own name, and the status 1.
- The keys of the screen: `h`, `q`, `p` and the space bar, `r`, `d`, `j`, `o`,
  `n`, `a`, `c`, `y`, `z`, `+`, `-`, `i`, `f`, `m`, `s`, `b` and `Q`. `a` shows
  the names with their addresses, which the reference has as a flag only. The
  keys `e`, `t` and `u` belong to the flags that are out. Backspace and Escape
  work in a question.
- The screen does not count a request that can still get its answer as
  lost. The reports count each request with no answer at the end.
- `--raw` writes the address of a new router once. The reference writes it
  twice.
- An empty line in a file of `-F` is no host. The reference reports an error
  for it.
- On Linux, a socket of datagrams gives no message for a packet that lost a
  part on the way (type 11, code 1). The reference uses a raw socket, and
  shows it.
- A name of a router goes through `SafeName`, so it sends no control
  character to the terminal (D82).
- In an interactive hail with `shopt -u applet_process`, no applet can set
  the mode of the terminal, so the screen of `mtr` fails as that of `nano`
  does.

The tests in `applets/mtr` run each report and the screen on
`applettest.PingNet`, and compare the reports for 127.0.0.1 and ::1 with the
`mtr` of the system.

#### The owner of an address

`-z` shows the number of the network (AS) of each router. `-y N` shows the
field N: 0 for that number, 1 for the prefix, 2 for the country, 3 for the
registry, and 4 for the date of the prefix. The key `z` shows and hides the
number, and the key `y` goes to the next field.

`mtr` gets a field from a record TXT in DNS. So it sends the address of each
router to the DNS service of the company Team Cymru, through the DNS server of
the system. The zones are `origin.asn.cymru.com` for IPv4 and
`origin6.asn.cymru.com` for IPv6. `--ipinfo_provider4` and
`--ipinfo_provider6` name other zones. Without `-y` or `-z`, and before the
key `y` or `z`, `mtr` asks for nothing (D88). `TestInfoKeys` and
`TestInfoReports` check this.

- `-r`, `-w` and the screen show each field. `--json` and `--csv` show the
  field 0 only. `--xml`, `--raw` and `--split` show none, and then `mtr` asks
  for nothing. The reference does the same.
- `mtr` asks once for each address of IPv4, and once for the first 64 bits of
  an address of IPv6. It sends no other bit of that address. At most eight
  questions run at the same time, and each one has ten seconds. The requests
  and the screen do not wait for them. The reference stops its screen until
  an answer comes.
- `mtr` asks for private and reserved addresses too, as the reference does.
  For a router that gave no answer, the reference asks for `0.0.0.0`, and
  hail asks for nothing.
- A field that is not there shows as `???`. The reference shows the first
  field in its place. The strings of one record are one text for hail, and
  the reference reads the first string only. So a service that gives each
  field in a string of its own shows `???`.
- A field has at most 31 characters. Its control characters become escapes,
  so they do not reach the terminal (D82).
- The key `z` or `y` can hide the field again. In the reference, the number
  of the network stays without the letters `AS`.
- A report writes each further address of a router once, with its field. The
  reference writes such an address twice.
- `applet.Host` gives the records through the part `TXTResolver`. The build
  of TinyGo on Linux asks the first server of `/etc/resolv.conf` over UDP
  only. On a system with no such part, `-y` and `-z` fail with a message.

### tracepath

`tracepath` follows iputils 20250605 (W333). It finds the routers on the way to a host, and the largest
packet that the way takes, the MTU of the path. It has all the flags of the reference: `-4`, `-6`, `-b`,
`-l`, `-m`, `-n`, `-p` and `-V`.

| System | How `tracepath` asks | Root |
| --- | --- | --- |
| Linux | Packets of UDP, with the queue of errors of the socket (`IP_RECVERR`), as the reference does. This is the part `PathPinger` of the host. | No |
| macOS, Windows | Echo requests of ICMP through the part `Pinger`, as `ping` sends them | No |
| FreeBSD, DragonFly BSD | The same, on a raw socket | Yes |
| NetBSD, OpenBSD | The same, for IPv6 only. The system has no option for the flag "don't fragment" of IPv4, so hail cannot find the MTU there and says so. | Yes |
| The browser, WASI and other systems | It fails with a message | |

With ICMP, a host answers on no port, so `-p` and `HOST/PORT` are an error there. A firewall can also
treat ICMP in another way than UDP.

- With ICMP, the first line shows the MTU of the interface that the packets leave from.
- macOS has no flag "don't fragment" for the ICMP of IPv6. There the first line shows the MTU that the
  system knows for the path, which can already be that of a later router.
- Windows does not say which MTU a router named. `tracepath` then finds the largest packet that the
  router takes with at most 16 more packets. It does this on every system for a router that gives the
  MTU 0, where the reference stops with `send failed`.

It differs from the reference in these points:

- A late answer counts for the router that it is about. The reference shows it in the line of the router
  that it asks at that time, which is then wrong.
- The time of an answer counts from its own packet, and not from the last one.
- After 64 changes of the MTU at one router, `tracepath` goes on to the next. The reference goes on without
  end.
- A name from DNS goes through `SafeName` (D82), and `tracepath` asks for each name once.
- A message has no empty line after it, and the texts of `--help` are those of hail (D53).

The tests in `applets/tracepath` hold the rules of a network with its routers in `testdata/cases.yaml`.
`TestGolden` runs them on `applettest.PingNet` on every system. On Linux, `TestRecord` runs the reference
and `TestNamespace` the applet on an interface `tun` in a namespace of its own, whose routers follow the same
rules. All three must give the same lines, and send packets of the same sizes to the same ports. No packet
leaves the namespace.

### nmap

`nmap` is the port scanner of hail (W265). It is not Nmap. It has no code, no data
and no text of Nmap, and never reads a data file of Nmap (D93). It takes options of
Nmap 7.993 by the same names, and writes the same forms of output, because scripts
read them.

It finds the hosts that are up with an echo request of ICMP and with connections
to the ports 80 and 443. Then it connects to the ports of each host. This is the
scan `-sT`, for root too, where Nmap takes `-sS`.

- The flags that are in are those of D93: `-iL`, `--exclude`, `--excludefile`,
  `-6`, `-n`, `-R`, `-sT`, `-sn`, `-sL`, `-Pn`, `-p`, `-F`, `--top-ports`,
  `--exclude-ports`, `-r`, `-T0` to `-T5`, `--min-rate`, `--max-rate`,
  `--max-retries`, `--host-timeout`, `--scan-delay`, `--max-parallelism`, `-oN`,
  `-oG`, `-oX`, `-oA`, `--open`, `--reason`, `-v`, `-h` and `-V`.
- Each other option of Nmap fails with a message that names it and gives the
  reason, and the status 1. An unknown option gives the status 255.
- The first line of each form names hail and its version. In the XML,
  `scanner="nmap"` stays, because parsers ask for it, and `version` holds `hail`
  and the version of hail. The XML names no stylesheet and has no `hosthint`.
- The name of a port comes from `/etc/services`. A system without this file, such
  as Windows, gets the names of the registry of IANA from the build. So a port can
  have another name than Nmap gives it, such as `http-alt` for 8080.
- Without `-p`, the scan takes the ports below 1024 that have a name, and the
  ports of `applets/nmap/common.go` above them. That list is hail's own, and so is
  the order of `-F` and `--top-ports`. These scans can find other ports than Nmap
  finds. `-p-` scans the same ports in both.
- The engine asks a silent port once more. It asks again, up to `--max-retries`,
  only when an answer shows that the network loses packets.
- It holds at most a quarter of the files that the process can open, and at most
  4096 sockets. A build by TinyGo holds 64.
- It holds 256 hosts at a time, so the size of a network does not count for the
  memory.
- A size of a network that is too large, such as `/33`, leaves the target out. Nmap
  scans the one host.
- The latency is the shortest time of an answer. Nmap shows a mean.
- `--open` with no open port leaves a host out, as in Nmap.

| System | The scan | The echo request | The names of ports |
| --- | --- | --- | --- |
| Linux | yes | for a user in `net.ipv4.ping_group_range`, or root | `/etc/services`, or IANA |
| macOS | yes, but not port 0 | yes | `/etc/services` |
| FreeBSD, NetBSD, OpenBSD | yes | root only | `/etc/services` |
| Windows | yes. A closed port takes about two seconds | yes | IANA |
| A browser | no applet | | |

Windows tries a refused connection again by itself, for about two seconds. So the
engine waits at least three seconds for each port there, and takes no time of an
answer from a refused connection.

A port 0 on macOS shows as `filtered`, with a warning, because the system does not
connect to it. A name from DNS goes through `SafeName` (D82).

"Testing nmap" in [CONTRIBUTING.md](../CONTRIBUTING.md) describes the tests.

### dig, drill and nslookup

`dig` and `nslookup` follow BIND 9.20.32, and `drill` follows ldns 1.9.2. The
three share the engine `applets/internal/dnsclient`, on the module
`codeberg.org/miekg/dns` (D89, W258, W259). The output, the messages and the
exit statuses are those of the references. The help is in the words of hail
(D53).

The engine sends a question over UDP, and asks again over TCP when the answer
says that it is cut. Each question has an ID from `crypto/rand` and a port of its
own. An answer counts only when it comes from the asked server, with the same ID
and the same question. The engine bounds the size of a message, the pointers of a
name, the number of messages of a transfer, and each wait. The output holds
no control character of an answer.

**Where the servers come from.** On Linux, macOS and the BSD systems, the
engine reads `/etc/resolv.conf`. macOS writes this file for the servers of its
first network, and leaves out the servers that it uses for one domain only, such
as those of a VPN. Windows has no such file. There the part
`NameServers` of the host asks `GetAdaptersAddresses` for the servers of the
adapters that are up. The engine takes no search domains from Windows. If the
system names no server, the applets ask the host itself, as the references do.

| System | dig, drill and nslookup |
| --- | --- |
| Linux | In a build by Go. Tested against the references. |
| macOS, Windows, FreeBSD, NetBSD, OpenBSD | In a build by Go. The tests and a question to the server of the system ran there on 2026-12-26, on amd64. |
| Linux with TinyGo, the browser, WASI | Left out, because the module does not build there (D89). The name gives an error and the status 126. |

**dig** has the query options of BIND, and these are out or differ:

- It does not read `~/.digrc`.
- `-k` and `-y`, which sign a question with TSIG, give an error. So do
  `+proxy`, `+proxy-plain` and a certificate of the client for `+tls`.
- `+https` speaks HTTP/1.1. BIND speaks HTTP/2 only.
- `+tls` and `+https` check the certificate as in BIND, only with `+tls-ca`.
  Without a file, `+tls-ca` trusts the authorities that `curl` of hail trusts
  (D83).
- A name in Punycode stays in ASCII. BIND with libidn2 shows it in the
  script of the language on a terminal.
- An option `+u...` that BIND does not know and passes over is an error.
- The line of statistics of a transfer with IXFR counts the records. BIND
  writes 1.
- `+nssearch` works with one server too, where BIND says that it reached none.

**drill** has `-T`, `-S` and `-D`, and these are out or differ:

- `-S` checks the signatures from the record up to a key of `-k`. It does not
  prove that a name does not exist, and does not check the proof of a wildcard.
- `-T` with `-k` gives an error that names `-S`, and `-T` together with `-S` is
  an error. `-y` is an error.
- It passes over an answer with another ID or another question. drill of ldns
  takes it.
- `-S` names the key that made the signature. drill of ldns names the first
  key of the file.
- `-S` stops after 64 checks and 512 lines.

**nslookup** has the form with arguments and the form with commands, and these
differ:

- `example.test 127.0.0.1` as a command asks that server for this name. BIND
  ignores the server there, against its manual page.
- An answer that nslookup cannot read, or a transfer, does not end the form
  with commands. BIND ends there.
- `set d2` has no effect. `set type=ixfr` is an error.

A server of the tests on 127.0.0.1 and ::1 gives every answer.
`applets/internal/dnsclient/dnstest` holds that server, its zones and its broken
answers. CONTRIBUTING.md says how to record the answers of the references.

### btop

`btop` follows btop 1.4.8 (W261, D91). It shows the processors, the memory, the
disks, the network and the processes on the whole terminal, and draws again at
each update. The code and the first theme are written for hail.

What is in:

- The boxes `cpu`, `mem` with the disks, `net` and `proc`, in the places of the
  reference. The options for the places work, and so do the presets.
- Graphs of braille, of blocks and of the characters of a simple console.
- The flags of the manual page: `-c`, `-d`, `-f`, `-l`, `-p`, `-t`, `--no-tty`,
  `-u`, `--force-utf`, `--themes-dir`, `--default-config`, `-h` and `-V`. As in
  the reference, an error of the flags goes to the standard output.
- The keys of the reference, also those of `vim_keys`, and the mouse. In the
  tree, `Space`, `C` and `E` open and close branches.
- The list of the processes, with 8 orders, a filter, a regular expression after
  `!`, the tree, a pause, and the details of one process.
- The menus for the help, the options, the signals and the nice value. The keys
  `t` and `k` ask first, and the first answer is no.
- Themes from `~/.config/btop/themes`, from `--themes-dir`, and from the folders
  `share/btop/themes` of an installed btop. A terminal with 256 or 16 colors gets
  the nearest color.

`btop` reads `~/.config/btop/btop.conf`. As the reference does, it writes the file
at the end when an option changed or when there was no file. The option
`save_config_on_exit` stops this. A file that is right stays as it is, and a file
that `btop` cannot read is not written. An option of a later release stays in the
file.

What is off:

- GPUs. The options for them stay in the file and do nothing. The same holds for
  `show_cpu_watts`, `proc_info_smaps`, `selected_battery` and `log_level`. hail
  writes no log.
- Remote file systems and those of FUSE do not show, because one that does not
  answer stops the program. `ntfs-3g` and other local drivers show.
- The reads and writes of a pool of ZFS.
- The large letters in the menu, and the help with one column for each word of the
  reference. The texts are those of hail.

What each system gives:

| System | What is missing |
| --- | --- |
| Linux | Only what the list above names. The temperatures come from `/sys/class/hwmon` or from the thermal zones, and the battery from `/sys/class/power_supply`. |
| macOS | The reads and writes of the disks, the temperatures and the battery. Only the framework IOKit gives them. A processor of Apple gives no speed. |
| Windows | The temperatures and the load average. The disks are the drives with a letter. |
| FreeBSD | A temperature needs the driver `coretemp` or `amdtemp`, or a thermal zone of ACPI. |
| NetBSD, OpenBSD | The temperatures and the battery. |
| DragonFly BSD | hail cannot read the processes there, so `btop` fails with a message. |

`btop` leaves out a part that the system does not give. It shows no zero in its
place.

A frame sends only the cells that changed. At one update in each second, in a
terminal of 120 columns and 40 rows with about 400 processes, `btop` of hail
used 1.8 percent of one processor and sent 11 kB each second. btop used
1.3 percent and sent 23 kB (2026-12-26, Linux on amd64).

The tests in `applets/btop` draw a system in memory at several sizes and compare
whole frames. They also run the applet on `applettest.Console` with a clock that
the test moves, and make sure that the terminal gets its state back after `q`, a
signal, a hang up, a stop and a panic. `TestHost` reads the system that runs it.

### ss and netstat

`ss` follows iproute2 7.4.0, and `netstat` follows net-tools 2.10 (W262). Both
list the sockets through the part `SocketTable` of `Host`. The columns, the
messages and the exit statuses are those of the references. The help is in the
words of hail (D53). `netstat` takes the flags of net-tools on every system
(D51), and not those of the `netstat` that macOS, Windows and the BSD systems
have.

A socket has a kind, such as TCP or Unix, and each system lists some kinds and
some fields:

| System | Where the sockets come from | Kinds |
| --- | --- | --- |
| Linux | Netlink, with the protocol `sock_diag`. When the kernel has no `sock_diag` for a kind, the files of `/proc/net` | TCP, MPTCP, UDP, UDP-Lite, SCTP, raw, Unix, packet, netlink, vsock, XDP |
| macOS | The tables `pcblist_n` of sysctl | TCP, UDP, raw, Unix |
| FreeBSD | The tables `pcblist` and `kern.file` of sysctl | TCP, UDP, UDP-Lite, raw, Unix |
| NetBSD | The tables `pcblist` and `kern.file2` of sysctl | TCP, UDP, raw, Unix |
| OpenBSD | The table `kern.file` of sysctl | TCP, UDP, raw, Unix |
| Windows | `GetExtendedTcpTable` and `GetExtendedUdpTable` | TCP, UDP |
| The browser and WASI | None. The commands fail with a message | |

| Field | Linux | macOS, FreeBSD | NetBSD | OpenBSD | Windows |
| --- | --- | --- | --- | --- | --- |
| The queues | Yes | Yes | Yes | Yes | `-` |
| The process, `-p` | Yes | Yes | Root only | Yes | Yes |
| The user, `-e` | Yes | Yes | No | Yes | No |
| Whether a Unix socket listens | Yes | Yes | No | No | No Unix sockets |
| Timers, `-o` | Yes | No | No | No | No |
| `ss -i`, `-m`, `--tos`, `--cgroup` | Yes | No | No | No | No |

A column that the system cannot fill shows `-`. A flag that asks for such a field,
or a kind that the user names and the system does not list, fails with a
message and the status 1. Without a named kind, the two commands list the kinds
that the system has. A normal user sees the processes that the system shows to
that user.

`netstat` has more than the list of sockets:

| Flag | Linux | macOS, FreeBSD, NetBSD, OpenBSD | Windows |
| --- | --- | --- | --- |
| `-r`, the routes | `NetConfig`, and `/proc/net/ipv6_route` | `NetConfig`, as `ip route` | A message |
| `-i`, the links | `NetConfig` | `NetConfig`, as `ip -s link` | A message |
| `-g`, the groups of multicast | `/proc/net/igmp` and `igmp6` | macOS and FreeBSD, without the counts. NetBSD and OpenBSD give a message | Without the counts |
| `-s`, the counters | `/proc/net/snmp`, `netstat` and `snmp6` | A message | A message |

`ss -s` reads the counts of `/proc/net/sockstat`. On another system it counts the
sockets that the system lists, and shows `-` for the orphans and the fragments.

The names of ports come from `/etc/services`, and those of protocols from
`/etc/protocols`. A system without these files shows numbers.

The language of filters of `ss` is in: `state`, `exclude`, `src`, `dst`,
`sport`, `dport`, `dev`, `fwmark`, `cgroup`, `autobound`, and the words `and`,
`or` and `not`.

These flags of `ss` are out, and each fails with a message:

- `-K`, because hail does not close the sockets of other programs.
- `-E`, which waits for the sockets that end.
- `-N`. Run `ip netns exec` in its place.
- `-Z` and `-z`. hail does not read the contexts of SELinux.
- `-b`, `--bpf-maps`, `--bpf-map-id` and `--tipc`.

`ss` differs from the reference in these points:

- A control character in the name of a program or of a socket shows as `?` (D82).
  The widths of the columns count characters, and not bytes.
- In a filter, a name such as `:ssh` gives the port of any protocol of
  `/etc/services`. The reference takes the protocol of the table.
- The filter `dst netlink:rtnl` matches no socket. The reference matches some.
  The CID of an address of vsock counts in a filter. The reference ignores it.
- `-A packet_raw` and `-A packet_dgram` each show one type. The reference shows
  both.
- The names of the ports of SCTP and MPTCP come from any protocol of
  `/etc/services`.
- `-O` writes no `t` before `umem`, which the reference adds by mistake.
- The reference says on the standard error that it cannot open a control group.
  hail does not.
- The reference has no list when the kernel has no `sock_diag`. hail reads
  `/proc/net`.

`netstat` differs from the reference in these points:

- `-ie`, which writes the links as `ifconfig` does, is out. The message names
  `ip -s addr`.
- `-M`, `-Z` and the families AX.25, IPX, NET/ROM, ROSE and X.25 give a message.
  `--ddp`, `--l2cap` and `--rfcomm` are unknown flags.
- The path of a Unix socket shows whole. The reference cuts it at the first
  space.
- `-4` and `-6` choose the associations of SCTP too, and each address of IPv6
  of an association shows. The reference repeats the first one.
- The name of a host in the domain of this host shows whole.
- A byte that a terminal does not print shows as `?` (D82).
- A line of `/proc` that hail cannot read gives a warning. The reference shows the
  values of the line before it.

The part `SocketTable` can serve `fuser` outside Linux later, as it serves `lsof`.
W262 says where.

The tests in `applets/ss` and `applets/netstat` hold the answers of the
references to sockets that never change. On Linux, they also open sockets in a
network namespace of their own, and compare the applets with the references there.
CONTRIBUTING.md says how to record the answers.

### lsof

`lsof` follows lsof 4.99.7 (W286). The columns, the messages and the exit statuses
are those of the reference, and the help is in the words of hail (D53). The code is
written for hail and takes nothing from lsof.

The package `applets/internal/openfiles` reads the open files from the part `Procs`
of the host. `fuser`, `ss -p` and `netstat -p` use it too, so hail has one reader.
The sockets come from the part `SocketTable`.

On Linux, `lsof` lists the working folder, the root, the program, the maps and each
descriptor: files, folders, devices, pipes, sockets, and the files without a path,
such as `eventfd`, `epoll`, `timerfd` and `pidfd`. These options are in:

- To select: names, `-p`, `-u`, `-c`, `-g`, `-d`, `-i`, `-U`, `-N`, `+L`, `+d`,
  `+D`, `-x`, `-f`, `-s` with states, `-K`, `-X` and `-a`. A `^` leaves an item out.
- To show: `-F` with every field of the reference and with NUL, `-J`, `-j`, `-t`,
  `-l`, `-n`, `-P`, `-R`, `-g`, `-o`, `-s`, `-H`, `-T`, `+f`, `+c` and `+L`.
- `-r` and `+r`, `-V`, `-Q`, `-w` and `-b`.

These options are out, and each gives a message:

- `-E` and `+E`, the other ends of pipes and sockets.
- `-e` and `+e`, the file systems to leave alone. `-b` leaves all of them alone.
- `+m`, a list of the devices of mounts, and `+M`, the names of a port mapper.
- `-A`, `-C`, `-D`, `-k`, `-m`, `-z` and `-Z`, which the build of the
  reference in Arch Linux refuses too.

`-S` and `-O` have no effect, because the applet starts no process that a stopped
file system can block. `-T f` shows nothing.

What each system gives:

| System | Files | Sockets |
| --- | --- | --- |
| Linux | All | TCP, UDP, UDP-Lite, SCTP, ICMP, raw, Unix, packet and netlink |
| macOS | The working folder, the program, the maps, and the descriptors that have a path | TCP, UDP, raw, Unix |
| FreeBSD | As macOS | TCP, UDP, UDP-Lite, raw, Unix |
| NetBSD | The working folder, the program and the maps | TCP, UDP, raw, Unix, for root only |
| OpenBSD | The working folder | TCP, UDP, raw, Unix |
| Windows | The files that hail finds for `fuser` | TCP, UDP |
| The browser and WASI | None. The command fails with a message | None |

Outside Linux, these limits hold:

- When the system does not give the descriptor of a socket, the column FD shows `?`.
- Pipes and other files without a path do not show. A warning says so when the
  options ask for all files of a process. `-w` turns it off.
- There are no threads, no flags of files and no locks.
- On Windows, the column USER shows `?` for a process whose user hail cannot read.

`lsof` differs from the reference in these points:

- A byte that a terminal does not print shows as an escape (D82), also where the
  reference writes it, and so does a character that shows as nothing.
- The threads of `lsof` itself show with `-K` only. They come from Go.
- A lock for reading and writing on the same file shows as `u`, as the manual page
  says. The reference shows one of the two. Locks on btrfs show.
- A map in another mount namespace shows its size. The reference shows an error.
- A name finds the maps of a file on btrfs too. The reference finds only the
  descriptors there.
- A Unix socket with a space in its path shows the whole path.
- The same argument two times does not change the exit status.
- A name of a mount point that is relative, or that goes through a link, counts as
  the file system.
- In JSON, a socket of IP has a name, and a Unix socket has a state.
- `-b` gives no warning for each file.
- `-r` with `c` and a count stops after that many listings. The reference takes the
  count for `-c` too.
- `-s` with the states of UDP is an error, and `-i` with `@localhost` works. The
  build of the reference in Arch Linux crashes on both.

CONTRIBUTING.md says how the tests compare the applet with the reference.

### The programs of SSH

`ssh`, `sshd`, `scp`, `sftp`, `sftp-server`, `ssh-keygen`, `ssh-agent` and
`ssh-add` follow OpenSSH 10.6p2 (W207 to W209). They use
`golang.org/x/crypto/ssh`, which hail had already. The version string of
the protocol is `SSH-2.0-hail`, because a peer turns on workarounds for the
name OpenSSH. The keys are Ed25519, ECDSA, RSA and ML-DSA-44 with Ed25519.
No applet has keys of a FIDO device or PKCS #11.

| Package | What it holds |
| --- | --- |
| `applets/internal/sshkey` | Key files, `known_hosts`, `authorized_keys`, certificates, signatures of files, and the client of the agent |
| `applets/internal/sshconf` | The lines, patterns and forwardings of `ssh_config` and `sshd_config` |
| `applets/internal/sshpipe` | The messages and the copies of a forwarding |
| `applets/internal/sftp` | The SFTP protocol, version 3, as a client and as a server, with the extensions of OpenSSH |
| `applets/internal/sshrun` | How `scp` and `sftp` start `ssh` |

The home folder of a user comes from the database of users and not from
`$HOME`, as in OpenSSH.

#### ssh

`ssh` runs a command or a shell on another host. It reads `ssh_config` with
`Host`, `Match` and `Include`, and takes `-L`, `-R`, `-D`, `-J`, `-W`, `-A`
and `-t`. The methods are publickey, keyboard-interactive and password.
Forwardings are over TCP, sockets of Unix, and SOCKS 4, 4A and 5.

- `ssh` refuses a changed key of a host with every value of
  `StrictHostKeyChecking`. OpenSSH goes on for `no`.
- `-B`, `-f`, `-I`, `-K`, `-M`, `-O`, `-w`, `-y` and `-Z` end with a
  message. So `ssh` has no shared connection of ControlMaster, no
  compression, no GSSAPI, no X11 and no tunnel.
- `-t` gives a basic terminal: raw mode, the keys, and the size of the
  window. The escape character does not work yet (W214).
- `ssh -G` prints only the keywords that are set.
- A user or a host of the command line, also in `-J`, cannot hold a
  character that a shell reads in another way, because `ProxyCommand` and
  `Match exec` can pass it to a shell. A user in the configuration has no
  such rule. OpenSSH 10.6 does the same.
- In a build by TinyGo, `ssh` reads a private key only in the form of
  OpenSSH and without a passphrase. A key with a passphrase works through
  an agent (W215).

#### sshd

`sshd` serves one user, the user that runs it, because no applet changes
the user of a process (D47, D56). Only a key of `authorized_keys` lets the
user in. Started from hail, its sessions run in hail:
`hail -c COMMAND`, or a login shell `-hail`. A standalone binary of `sshd`
runs the shell of the user, and needs `-D`, because it cannot start itself
again.

- On Windows, `StrictModes` checks nothing, because hail does not read the
  rights of a file there. Make sure that no other user can change
  `authorized_keys`, and that no other user can read the key of the host.
  A session gets `PATH` and the other variables that programs of Windows
  need from the server. At the end of the server, a program of a session ends
  at once, because Windows has no SIGHUP. A standalone binary runs the `sh` of
  `PATH` (W343).
- `sshd` refuses a request for a terminal. So `ssh HOST` from a terminal
  fails, and `ssh -T HOST` and `ssh HOST COMMAND` work (W214).
- `PermitRootLogin` is `no` by default. OpenSSH has `prohibit-password`.
- Each failure gives the client the same answer. The files are read for a
  wrong user too, so that the time says nothing. `MaxAuthTries` counts each
  key that a client offers.
- `StrictModes` checks `authorized_keys` and each folder up to the home
  folder. A key of the host that others can read is refused.
- An option of `authorized_keys` that `sshd` does not know, or cannot
  keep, refuses the line. A keyword such as `ChrootDirectory`, which would
  let a user do more than the file says when it is ignored, stops the
  start. A keyword that only adds something goes to the log.
- `Subsystem sftp internal-sftp` runs `sftp-server` of hail, and needs a
  `sshd` that runs from hail.
- The PATH of a session holds `/usr/local/sbin`, `/usr/local/bin`,
  `/usr/sbin`, `/usr/bin`, `/sbin` and `/bin`. FreeBSD has `cat` and `ls`
  only in `/bin`.
- Certificates, X11, `~/.ssh/rc`, `PerSourcePenalties`, and `-R` to a
  socket of Unix do not work.
- SIGTERM and SIGQUIT end `sshd` in order, as in OpenSSH, with the statuses
  0 and 255. It removes the file of its process ID, and the programs of the
  sessions get SIGHUP. In OpenSSH, the sessions go on.
- SIGHUP and SIGINT end `sshd` in the same order. OpenSSH starts again and
  reads its files again after SIGHUP, and leaves the file of the process ID
  after SIGINT.

#### scp, sftp and sftp-server

`scp` copies over SFTP, or over the old protocol of rcp with `-O`. `sftp`
takes commands or a batch file. Both start the program `ssh` of `PATH`,
where OpenSSH has a fixed path.

Two rules of `scp` are stricter than OpenSSH, against a hostile server:

- `scp -O -r` checks the first name of each tree that the server sends.
  OpenSSH checks the names only without `-r`. `-T` turns the check off.
- For `host:~user/file`, `scp` asks the server only for `~user`, and adds
  the rest itself. OpenSSH lets the server expand the whole path, and so
  choose the name of the local file.

A name of a listing that is empty, holds `/` or is `..` is never used, and
every length and count from the other side has a limit. A symbolic link that
the local target already holds is followed, as in OpenSSH. The other
differences:

- `sftp` has no line editor, no history and no completion. SIGINT ends
  `sftp`, and not only the command that runs (W216).
- A folder is copied in the order of the names. OpenSSH uses the order of
  the file system.
- `sftp-server` answers every request before it ends at the end of its
  input. OpenSSH drops the answers that wait.

#### ssh-keygen, ssh-agent and ssh-add

`ssh-keygen` makes, reads, changes and converts keys, signs certificates
and files, and edits `known_hosts`. `-D`, `-K`, `-k`, `-M`, `-Q`, `-u` and
`-w` end with a message. It encrypts a private key with AES only.

`ssh-agent` cannot fork, because it is a Go program. It starts itself again
as a new process with the argument `--hail-agent=`, through
`Invocation.Self`. The new process makes the socket with the umask 077,
forbids core files, and on Linux forbids tracing. It has a limit of 2048
keys and 256 connections. It does not ask the system for the user of a
client. The mode of the socket keeps other users out. `-O` and `-P` are
taken and change nothing.

`ssh-add` lists, adds, removes and locks keys. `-e`, `-h`, `-H`, `-K`, `-s`
and `-S` do not work. Go can copy a secret in memory, so a secret can stay
in memory after the applet clears it.

### rsync

`rsync` copies trees between directories and hosts, and sends only what changed (W334). It is code of
hail, and follows rsync 3.5.3. It speaks the protocols 27 to 32. rsync 3.5.3 also speaks 33, and
both sides then use 32.

Protocol 29 is that of rsync 2.6.4 to 2.6.9, and of openrsync, the `/usr/bin/rsync` of macOS. It has no
ACLs, no extended attributes, no times below a second and no lists in steps, and its checksum is MD4. When
openrsync of macOS is the receiver, `--delete-excluded` works with `--delete-before`, and not alone or
with `--delete`. rsync 3.5.3 fails with it in the same way.

Protocol 28 is that of rsync 2.6.1 to 2.6.3, and 27 is that of rsync 2.6.0 and of openrsync of
OpenBSD (W345). They can carry less than 29. `--protocol=27` and `--protocol=28` ask for them:

- Two or more of `--compare-dest`, `--copy-dest` and `--link-dest`, one of them with `--inplace`, and
  `--prune-empty-dirs` give an error, as in the reference. With 27, so does `--atimes`.
- A receiver on the other side takes only plain filter rules. hail refuses a push with any other rule, such
  as those of `-F` or one with the modifier `/` or `!`.
- An item of `-i` says nothing about a file that the other side has to update. It shows `?` for each part.
- A time has 32 bits without a sign. So a time before 1970 comes out as one after 2038.

openrsync of OpenBSD differs from rsync, and hail allows for it as the client:

- openrsync ignores `-z` in the arguments and then sends data that is not compressed. hail refuses `-z` when
  the other side knows no version above 27, and says so.
- openrsync knows few options. It ends with its usage for `-H`, `-S`, `-c`, `--inplace` and `--partial`,
  among others.
- openrsync as the server that sends reads the filter rules only after it made its list, so `--exclude` has no
  effect there. hail then refuses the list, as rsync 3.5.3 does.
- openrsync as the receiver ends when a directory of the source cannot be read, or when a source is not
  there. As the sender, it ends at the first file that it cannot read. hail prints its message.
- openrsync as the receiver crashes with `--delete` when a name in the source sorts before `.`, such as one that
  starts with a space, `!`, `#` or `-`. It does so with itself, too.
- openrsync as the sender fails when the end of the run comes too early. hail waits 0.1 seconds before
  it.

hail can be each side: the client, the server of `rsync --server`, the sender and the receiver. It
reaches the other host with the program `ssh` of `PATH`, or with that of `-e`. It is also the client of a
daemon (`host::module` and `rsync://host/module`), with a password, a proxy of `RSYNC_PROXY` and the
program of `RSYNC_CONNECT_PROG`. It is not a daemon.

| Part | What hail has |
| --- | --- |
| Checksums | `xxh128`, `xxh3`, `xxh64`, `md5`, `md4`, `sha1` and `none`. A daemon can also ask for `sha256` and `sha512` for the password. |
| Compressors | `zstd`, `lz4`, `zlibx`, `zlib` and `none` |
| Attributes | Permissions, times to the nanosecond, owners, groups, devices, hard links, ACLs and extended attributes |

These options give an error with their name: `--daemon` and its options, `--debug`, `--fuzzy`,
`--fake-super`, `--copy-as`, `--crtimes`, `--copy-devices`, `--write-devices`, `--open-noatime`,
`--write-batch`, `--only-write-batch`, `--read-batch`, `--iconv`, `--sockopts`, `--early-input` and
`--stop-at`. `--max-alloc`, `--skip-compress`, `--blocking-io` and `--outbuf` change nothing.

**Safety.** The other side is not trusted:

- The receiver opens each directory below its target step by step, and never through a link. So a link
  that appears during the run leads no file out of the target. `--keep-dirlinks` follows links that stay
  below the target.
- The client refuses a list with a file that it did not ask for, and a name that is absolute or holds
  `..`. `--trust-sender` turns off the first of these two.
- Each length from the other side has a limit, and so has the memory for a list.
- A new file has a temporary name until it is whole, except with `--inplace` and `--append`. SIGHUP, SIGINT and
  SIGTERM remove it, or keep it for `--partial`, and the run ends with the status 20.
- An error of the sender turns off `--delete`, as in the reference. hail also does this for a
  source that does not exist, where the reference can still delete.

**What differs from the reference:**

- The messages of an error have no line of C code at their end, and a few have other words.
- `--stats` has no line about blocks of 4 KiB.
- The numbers of bytes sent and received differ a little, because hail puts its data into other frames.
- `--log-file` holds a few lines in another order, and names no file of a dry run.
- rsync 3.5.3 leaves the time of a directory and of a new pipe as it is when it differs from the wanted time
  only below a second. hail sets the exact time.
- With `-A`, rsync 3.5.3 takes the rights of the group away from a directory that has an entry for a
  user or a group and a mode such as 1755. hail keeps them.
- A name that a filter matches is a string of bytes. The reference does the same outside a locale of UTF-8.
- A list for `--files-from` can be on the receiving side. rsync 3.5.3 then sends a line that starts with
  `#` or `;` as a name, and hail leaves it out, as both do on the sending side.
- `--files-from=:FILE`, a list on the other host, works only when the other host is the sender. When it
  is the receiver, hail ends with an error.
- When the program of `-e` closes the connection, rsync 3.5.3 ends at once. hail closes the input of the
  program, gives it 2 seconds to end, and then sends SIGTERM. So the status of hail can be that of the
  program where it is 12 in the reference.

**Other systems.** Linux has everything above.

- macOS, FreeBSD and NetBSD have extended attributes, and no ACLs. OpenBSD has neither.
- Windows has no owners, no special files and no ACLs of POSIX. The receiver takes only the bit for
  writing from the permissions, and it leaves the time of a link as it is. A name with `:` or `\` is an error for that file.
- A browser and WASI do not have `rsync`, because they cannot start `ssh`.

### The programs of ncurses

`tput`, `tset`, `reset`, `tabs`, `tic`, `toe`, `infocmp` and `clear` follow ncurses 6.6 (W325). `tset` and
`reset` are one program with two names, in `applets/tset`. `captoinfo` and `infotocap` are not in
hail.

All of them find an entry through `applets/internal/tinfo`, as `less`, `more`, `nano` and `pstree` do.
It searches the databases in the order of ncurses: `TERMINFO`, which can also hold an entry itself
after `b64:` or `hex:`, then `~/.terminfo`, `TERMINFO_DIRS`, `/etc/terminfo`, `/lib/terminfo` and
`/usr/share/terminfo`. FreeBSD and OpenBSD also have the folders of their packages under
`/usr/local/share`. The database of FreeBSD and NetBSD is one text file, and it comes next (W314).
When the system does not have the terminal, the entry comes from the list in `internal/terminals`. It holds 39 common terminals with every capability, from the database of
ncurses 6.6, and the port of tmux reads the same list. The list is packed, and nothing unpacks it
before a program asks for a terminal that the system does not know.

| Command | What it does | What is left out |
| --- | --- | --- |
| `tput` | Every capability by its name of terminfo or of termcap, such as `tput colors` or `tput Co`, with parameters, and `init`, `reset`, `clear` and `longname`. `-S`, `-T`, `-v` and `-x`. | Nothing |
| `tset`, `reset` | Every flag of the manual, and the old forms of the flags | The files `/etc/ttytype` and `/etc/ttys`, which give a type to a line |
| `tabs` | Every list and interval, `+m`, `-d` and `-n` | Nothing |
| `toe` | `-a`, `-h`, `-s`, `-u` and `-U` | Nothing |
| `tic` | "tic" below lists it | `-a`, `-N`, `-Q`, `-U` and the checks of `-v` |
| `infocmp` | The source form with `-0`, `-1`, `-f`, `-g`, `-G`, `-I`, `-l`, `-L`, `-q`, `-R`, `-s`, `-w`, `-W` and `-x`, the form of termcap with `-C`, `-K`, `-r`, `-t` and `-T`, the compiled form with `-Q`, the comparisons `-c`, `-d`, `-n`, `-p` and `-u`, two files with `-F`, the tables `-e` and `-E`, and `-i`, `-A`, `-B` and `-D` | `-a` and `-U` |

| System | Its database | What hail reads |
| --- | --- | --- |
| Linux, macOS, OpenBSD | folders of compiled entries | the folders |
| FreeBSD | `/usr/share/misc/termcap` with the link `/etc/termcap`, and `termcap.db` | the text file |
| NetBSD | `/usr/share/misc/terminfo` and `terminfo.cdb` | the text file |
| Windows, a web page | none | the list of hail |

hail reads a text file only for a terminal that has no compiled entry, and at most 4 MiB of it. On
2026-12-29 that took 2 ms for the file of FreeBSD and 6 ms for that of NetBSD. The system makes `termcap.db` and
`terminfo.cdb` from the text file, so hail does not read them. A database that a user makes with `cap_mkdb` or
with `tic` of NetBSD stays out, and so do `~/.termcap` and the variables `TERMCAP` and `TERMPATH`.

The flags `-a` and `-U` of `infocmp` give a message that names what is missing, and the status 1. `-a`
keeps the capabilities that a source puts in comments, and `-U` does not complete an entry. The reader of
`xo/terminfo` drops these capabilities, and always completes an entry.

What differs from ncurses 6.6:

- On a system without a database, `infocmp` and `toe` name the list of hail `$HAIL`. `infocmp -D`
  prints nothing there. On FreeBSD and NetBSD, `infocmp -D` prints the text file, and `toe`
  lists its terminals. `toe FILE` lists those of any text file. ncurses does that only when its build
  supports termcap.
- `tput` knows the names of termcap, as `tput` of FreeBSD does. ncurses knows them only when its build
  supports termcap. The ncurses of Arch Linux does not, and gives an error.
- `infocmp -C` leaves the text `<10*>` of a string as it is. ncurses 6.6 takes it for padding, although
  padding starts with `$<`. Its database has such a string in `act4`, `act5` and `superbrain`.
- `infocmp -C` converts the string `cup` of `dm2500`. ncurses 6.6 cannot convert it, and writes it as a
  comment.
- `infocmp -F` stops at a file in which two entries have the same name. ncurses 6.6 can take the name
  away from one of them.
- `infocmp -F` completes an entry in the form of termcap, as `tic` does. ncurses 6.6 compares what the
  file says. So `-c` and `-n` can show a capability that the file does not give, such as `ht`.
- `tset -m` knows every speed. ncurses 6.6 knows none above 134, although its manual uses 9600.
- `tabs -Tvt100 -d` obeys `-d`. ncurses 6.6 skips the argument after a type that is a part of `-T`.
- `infocmp -i` names a sequence with parameters and goes on after it. ncurses 6.6 writes a part of
  the sequence again, as in `{DEC+CKM}[?1h`.
- `infocmp -x` compares three terminals or more. ncurses 6.6 mixes up their extended capabilities,
  and can crash.
- `toe` lists the terminals in the order of their names. Without `-s`, ncurses lists them in the
  order of the file system. It also finds only the first letter of a folder with a relative name.
- `infocmp -R HP` writes `meml` and `memu` in the source form. ncurses writes the raw control
  characters (D82).
- A name with a control character has a `?` in its place in a message (D82).
- `tset` and `reset` do not ask whether the line has a modem. They turn `clocal` off only on a
  pseudo-terminal.

The console of Windows has no modes that a program can set as on Unix. `tput init`, `tput reset`,
`tset` and `reset` write the strings of the terminal there, and leave the modes as they are. Windows
does not set `TERM`. When it is not set or is empty there, each of these applets acts as on an
`xterm-256color` (D131).

On macOS and the BSD systems, the bits of the modes of a terminal differ from those of Linux.
`applet/termmodes_bsd.go` translates them, for `tset`, `reset` and `tput`.

A string can ask for padding, such as `$<50>`. `tput NAME` writes only the padding that is mandatory,
and `tput clear`, `clear`, `tabs`, `tset` and `reset` write all of it, by the speed of the line, as the programs
of ncurses do. A pipe has no speed and gets none.

The tests compare the applets with ncurses when it is on `PATH`: `tput` on every capability of 20
terminals, with and without parameters, and `infocmp` with 82 sets of flags on the same terminals.
On 2026-12-29, `infocmp` gave the same bytes as ncurses 6.6 for each of the 1,861 terminals of its
database, with six sets of flags for the source form. On 2026-12-30, it did so with `-Q2`, with `-Q3 -x`,
and, but for the four terminals above, with seven sets of flags for termcap. `infocmp -F` and
`toe -u` and `-U` gave the same bytes for the whole source of the database and a changed copy of it.

#### tic

`tic` reads a file in the source form or in the form of termcap, and writes the compiled entries to a
database. That is the folder of `-o`, or of `TERMINFO`, or `/usr/share/terminfo`. When it cannot write the
last two, it takes `~/.terminfo`. `tic -D` prints the folders that it can write.

It writes each entry to a new file beside the old one, and then renames it. So a program never reads a part
of an entry, and a signal leaves no temporary file (D133). The other names of an entry are links to its
file, or copies where the file system has no links.

An entry can use one that is not in the file. As in ncurses, `tic` looks for it with `TERMINFO` and in the
databases of the system, and not in the folder of `-o`. hail then also knows the terminals of its own list.
When two entries have one name, the last one counts, also for an entry that uses the name, and `tic` warns.

| Flags | What they do |
| --- | --- |
| `-x`, `-e`, `-o`, `-s`, `-D` | Compile, with the extended capabilities, only some entries, into a folder, with a count, or list the folders |
| `-c` | Check the text of the file and every `use=`, and write nothing. With `-C` or `-I`, also name each entry that is too long |
| `-I`, `-L`, `-C` | Print the file with its comments in the source form, with the names of the variables of C, or in the form of termcap |
| `-r`, `-q`, `-0`, `-1`, `-f`, `-g`, `-G`, `-K`, `-R`, `-t`, `-T`, `-w`, `-W` | Change what is printed. `-K` alone prints nothing and compiles the file, as in ncurses |

These parts stay out, and each one gives a message:

- `-v` adds many checks of the capabilities in ncurses, such as whether `smso` and `sgr0` agree. hail does
  not have them. It says so and goes on.
- `-a`, `-N` and `-U` need a reader that keeps the capabilities in comments, or that does not complete an
  entry.
- `-Q` prints the compiled entry. `infocmp -Q` does that.
- `captoinfo` and `infotocap`, which are `tic -I` and `tic -C` under other names, are not in hail.

What differs from ncurses 6.6:

- A message has the line of a fault, and not its column. Some messages have other words, such
  as the one about a value of the wrong type. Some are missing, such as the one about a `tc=` that is not the
  last capability of its entry.
- When the first name of a new entry is an alias of an old one, `tic` puts a new file there. ncurses writes
  into the old file, and so also changes the old entry under its other names.
- With `-c -C`, the length of a long entry is the one of its listing. ncurses gives a few bytes more for some
  entries.
- On macOS and Windows, the folders in the database have a number for a name, such as `78` for `x`, because
  a file system there does not tell the case of letters. ncurses of macOS does the same.

On 2026-12-30, `tic` wrote the same 2,899 files as `tic` 6.6 from the source of the database of ncurses, byte
for byte. It also wrote the same files from the form of termcap of these entries. Both held with `-x` and
without it. `-I` and `-L` printed the same text for all of them, and `-C` did so but for the three terminals
with `<10*>` that are named above. The tests compare small files with `tic` when it is on `PATH`.

### The system commands outside Linux

`uname`, `arch`, `hostid`, `df`, `findmnt`, `sysctl`, `dmesg`, `setarch`, `lsblk`,
`mount`, `umount`, `mountpoint`, `blkid` and `findfs` run on Linux, macOS, Windows
and the BSD systems (W211, W289, W294, W302). Linux keeps its
files in `/proc` and `/sys`. Elsewhere three parts of `applet.Host` serve
the applets: `Params` for `sysctl`, `Mounts` for `df`, `findmnt`, `lsblk`, `mount`,
`umount` and `mountpoint`, and `Blocks` for `lsblk`, `blkid` and `findfs`. Each part is nil on Linux. The flags and the form of
the output stay those of the reference on Linux (D51), and the facts come
from the system. W212 holds the results on the real systems.

| Applet | FreeBSD | NetBSD | OpenBSD | DragonFly BSD | macOS | Windows |
| --- | --- | --- | --- | --- | --- | --- |
| `uname`, `arch`, `df`, `mountpoint` | yes | yes | yes | yes | yes | yes |
| `mount`, `umount` | yes | yes | yes | yes | yes | the list |
| `hostid` | `kern.hostid` | `kern.hostid` | `kern.hostid` | `kern.hostid` | `kern.hostid` | from `MachineGuid` |
| `sysctl` | read and set | read and set | reads a fixed table of names | read and set | read and set | no |
| `dmesg` | yes, with `-a` | yes | yes, without `-C` | yes, with `-a` | as root, without `-C` | no |
| `lsblk` | partial | partial | partial | partial | partial | partial |
| `blkid`, `findfs` | the devices of `lsblk` | the same | the same | the same | the same | the same |
| `losetup` | no | no | no | no | no | no |
| `findmnt` | without the numbers of a mount | the same | the same | the same | the same | the same |
| `setarch` | the machine itself, and `-R` on 64 bits | the machine itself | the machine itself | the machine itself | the machine itself, and `x86_64` on arm64 | the machine itself |

- `uname -p` prints the architecture that the system gives, such as
  `amd64` on FreeBSD. Linux still prints `unknown`. On Windows, `uname`
  names Git Bash, as in `MINGW64_NT-10.0-22631` (D74).
- `hostid` on FreeBSD read `/etc/hostid` before, which holds text there,
  and printed a wrong number. It now asks the kernel. Windows has no such
  number, so `hostid` prints the first 32 bits of `MachineGuid`.
- `df` shows a suffix such as `K` when `BLOCKSIZE` holds a unit, as GNU
  `df` does. FreeBSD sets `BLOCKSIZE=K` for a login.
- `sysctl` writes `name = value`, as procps-ng does, with the names and
  the text of a value of the system. A structure that hail does not know
  is left out of a list, and is an error when it is named.
- `dmesg` on FreeBSD and DragonFly BSD leaves out the messages of programs
  unless `-a` is given (D73). A message that has no time prints none.

`lsblk` shows less than on Linux, and leaves a value empty when the system
does not give it:

| System | What it shows | What is missing |
| --- | --- | --- |
| FreeBSD | Disks, partitions, labels, geli and mirrors | The model, the serial number, swap and the mounts of ZFS |
| NetBSD | Disks and wedges, with sizes for a user who can read the devices | The model, and partitions of a disklabel that are not mounted |
| OpenBSD, DragonFly BSD | Disks, and the partitions that are mounted | Most sizes, and the other partitions |
| macOS | The devices `/dev/disk*`, with sizes for root or from a mount | The model, and the disk under a container of APFS |
| Windows | Disks, partitions, volumes and CD drives, with the names of Cygwin, such as `sda1` | Swap, and volumes with no letter |

`cygpath` turns a path from one form of D36 into another, for scripts that
Git Bash runs (D74). It has `-u`, `-w` and `-m`, and the last one counts.
A path under `C:\hail` shows as `/c/hail/x`, and not as `/x` (D36). A build
with every applet has `cygpath` only on Windows, because scripts look for
it to find out if they run in Git Bash. The key `windows: true` of the
manifest says so. The tag `applet_cygpath` adds it on any system.

### Users outside Linux

`id`, `whoami`, `groups`, `logname`, `ls -l`, `ps`, `ssh` and the others ask
the part `Users` of the host. On Linux and on the BSD systems it reads
`/etc/passwd` and `/etc/group`.

On macOS, those files hold only the accounts of the system. Open Directory
holds the others. `Users` reads the files first, and then calls `getpwnam_r`,
`getpwuid_r`, `getgrnam_r`, `getgrgid_r` and `getgrouplist` of libSystem,
without cgo. The shell finds `~user` there too.

Windows has no numbers for its users. It has a SID, such as `S-1-5-32-544`.
`Users` gives each SID the number that Git Bash gives it, so that `id` of both
agree. For example, `Administrators` is 544, and the first user of a machine is
197608 or 197609. `$UID`, `$EUID` and `$GROUPS` of the shell hold the same
numbers. These limits hold:

- hail knows the groups of the user of the process only. `id OTHER` shows one
  group.
- Each domain gets the numbers that Git Bash gives to the primary domain.
- A service with a SID of its own, such as `TrustedInstaller`, has no number.
- A file shows no owner, as before.

### The process commands outside Linux

`ps`, `pgrep`, `pkill`, `pidwait`, `pidof`, `killall`, `kill`, `pstree`, `pwdx`,
`pmap`, `fuser`, `free`, `uptime`, `w`, `vmstat`, `top`, `renice` and
`tail --pid` work on FreeBSD, NetBSD, macOS and Windows (W210), and on
OpenBSD (W220). DragonFly BSD has no such part yet.

The part `Procs` of the host reads the processes through the calls of the
system, and writes them in the layout of `/proc` of Linux
(`applet/hostprocs.go`). So the applets keep one reader. A page is 4 KiB
and a clock tick is 10 ms on every system. On macOS, hail calls libSystem
without cgo.

These limits hold on all five systems: `ps -L` and `top -H` show no
threads, `fuser` finds no sockets, `vmstat -d` shows no disks, and there are
no control groups and no namespaces. `fuser` says when it cannot read the
sockets or the open files. Each system has more limits:

| System | Limits |
| --- | --- |
| FreeBSD | 64-bit builds only. |
| NetBSD | `fuser` sees the working folder, the program and the maps of a process, and no other open files. `pmap -x` shows no resident pages. |
| OpenBSD | `fuser` sees only the working folder of a process. `killall` cannot find a process by the path of its program, and says so. `pidof` compares such a path with the first argument only. `pmap` needs root, and shows a map of a file as `[ anon ]` and no resident pages. Only root sees the working folder and the environment of another user. |
| macOS | The times, sizes and files of a process show only to its user and to root. |
| Windows | The user of a process shows only when Windows lets hail read it, and is `?` otherwise. Without elevation, that is the processes of the user, and `System`. With it, that is most processes, and every process when the right to debug programs is on, as in a session of SSH. A user without a number, such as `DWM-1`, shows by its name, and `ps -o uid` gives -1. The load is 0. Most signals end the process, and STOP and CONT fail. `fuser -m` does not find every open file. |

On Windows, a nice value becomes a priority class: -20 to -11 is high, -10 to
-1 above normal, 0 normal, 1 to 14 below normal, and 15 to 19 idle. `nice` and
`renice` never give the class of real time, because a program with it can stop
the rest of the system (W312). `ps` shows -20 for a program that has it.

`ps` and `top` show a name with `.exe`. `kill`, `killall`, `pidof`, `pgrep`,
`pkill` and `fuser` compare a name without `.exe` and without its case. A
pattern of `pgrep` and `pkill` that holds `.exe` matches the whole name too,
so `pkill exe` does not match every program. With `-f`, they compare the
command line as it is.

`pgrep` and `killall` cut a name at 15 characters on Linux. FreeBSD keeps
19, and OpenBSD keeps 23. The message of `pgrep` about a long pattern names
the length of the system.

On OpenBSD, the lists leave out the threads of the kernel, as `ps` of
OpenBSD does without `-k`. The size in the column `VSZ` is that of `ps` of
OpenBSD: the text, the data and the stack. `free` counts the cache of the
files as available memory, and does not count the inactive pages.

## How hail finds an applet

D48 holds the rules. They follow the idea of the maintainer, with the
details that the models and the code added.

1. The order of the search stays as in bash: a function, then a builtin,
   then a file. An applet is not a builtin. `type cp`, `command -v cp`,
   `type -t cp` and `hash` show what they show for any file, such as
   `/usr/bin/cp`. When no file has the name and `applet_fallback` is on,
   `type cp` prints `cp is an applet of hail`, `type -t cp` prints `applet`,
   and `command -v cp` prints `cp` (W226).
2. When the search finds a file, or a command names a path such as
   `/bin/cp`, hail compares that file with its own binary. The identity of a
   file is its device and inode, as `os.SameFile` compares them, so a chain
   of symbolic links and a hard link both match. The text of a link does not
   decide. hail records its own identity once at start-up, from
   `/proc/self/exe` on Linux and `os.Executable` elsewhere.
3. If the file is hail and the last element of its name is an applet of
   this build, hail runs the applet in its own process. A link to hail with
   any other name runs as a program. The identity of a file names the file,
   but does not prove that the kernel runs it. So hail also checks that the
   file is executable for the effective IDs, that its file system is not
   mounted `noexec`, that it has no set-ID bit and no file capabilities,
   and that no security module such as SELinux or AppArmor confines hail.
   If one check fails, or hail cannot make it, the file runs as a program
   (D56). hail holds its own binary open from start-up, so that no other
   file takes its inode. On Linux without `/proc`, every file runs as a
   program.
4. If the file is another program, hail starts it as today. This holds for
   a real GNU `cp` installed over the link, and for a link to another copy
   of hail, such as an older release.
5. A hashed path gets one `stat` before each run, so that a link that a
   package replaced runs the new program. The search already reads the
   `stat` of each file that it tries, so a command that is not hashed costs
   nothing more.
6. A name that is not on `PATH` is not found. The shell prints its usual
   message, such as `hail: cp: command not found`, with status 127, as in
   bash. The image must install the links. BusyBox has a mode that runs an
   applet with no link. The maintainer decided on 2026-12-06 that hail has
   such a mode: the option `applet_fallback` of `shopt`. When it is on, an
   applet of this build runs when the search finds no file of its name. The
   maintainer decided on 2026-12-25 that it is on under the name `hail`, and
   off under `bash`, `sh` and `rbash` (D76). `config.yaml` can change it for
   an interactive shell, and a script changes it with `shopt`. A restricted
   shell never runs an applet this way.
7. A build that cannot start a process, such as the WebAssembly builds, has
   no binary to compare with. It starts with `applet_fallback` on.
8. `exec cp` replaces the shell with a copy of hail named `cp`, as it
   replaces the shell with any program.

A wrapper finds its program as GNU does: a file on `PATH`, and never a
function, an alias or a builtin of the shell (D56). GNU `env` executes a
file, so `env cp` never runs a function named `cp`. If the file is hail,
the rules above run the applet: `env cp`, `xargs rm` and
`find -exec rm {} +` run the applet in hail. A wrapper that gives its
program an attribute of a process runs it as a process. `timeout 5 cp` is
such a wrapper until W83, because an applet in the shell cannot yet end in
the middle of a read. `nice cp`,
`nohup cp`, `chroot / cp` and `setsid cp` start a real process, because the
attribute belongs to a process. Their program is then a copy of hail named
`cp`.

A program that an applet starts gets the state of the shell, as a program that the
shell starts itself (W305). `applet.ProcessRunner` gives it, so an applet does nothing
for it. `TestWrapperState` in `app` compares each part with bash, for each wrapper:

| State | What the program gets | Where it comes from |
| --- | --- | --- |
| Directory, environment, umask | Those of the shell | `Invocation` |
| Limits of `ulimit` | The soft and the hard limits | `ProgramState.Limits` |
| A signal that `trap ''` ignores, and SIGINT and SIGQUIT in a job of `&` | Ignored | `ProgramState.Ignore` |
| A signal with a command of `trap`, and one that only hail ignores | The default action | `ProgramState.Default` |
| Descriptors 0, 1 and 2 | The file or the terminal itself, or closed. A reader or a writer of the applet itself, such as the output that `watch` takes, is a pipe. | `ProgramFiler` |
| Descriptors above 2 | Those that a program of the shell gets | `ProgramDescriptors` |
| Process group | The group of the job, for a job of `&` with job control | `ProgramState.Group` |
| Niceness | That of the process of hail, which the kernel gives | None |

An attribute of the wrapper wins over the state. `nohup` ignores SIGHUP, `env` has
`--ignore-signal` and `--default-signal`, and `timeout` gives its program the default
action of the signal that it sends, and of SIGALRM, SIGCHLD, SIGTTIN and SIGTTOU, as GNU
`timeout` does. An applet in an applet, such as `env nice sh`, uses the same runner. Under
Go, a limit and an ignored signal need the starter. A program without them starts
directly.

These parts differ from bash:

- With job control and `applet_process` off, as after `set -m` in a script, a program of
  the foreground stays in the process group of hail. SIGTSTP does not stop it, because its
  applet has no job. bash gives the program a group of its own.
- hail tells a copy of itself which signals it ignores (D128), because the runtime of Go
  replaces the action of every signal except SIGHUP and SIGINT. Another program does not
  do this. So a link to hail that `make` starts, and a standalone binary built with Go, do not
  ignore the signals that they started with ignored. The same holds for a copy of hail that is
  the first process of a new PID namespace. A build by TinyGo keeps the signals. Its links and
  standalone binaries close the descriptors above 2 of their programs, and give them the raised
  soft limit of open files.
- An applet that runs in the shell obeys the umask, and no limit of `ulimit`. The limits
  belong to a process, and hail does not set them on its own (D7). So `ulimit -f`, `-t`,
  `-v` and `-n` do not end `head` or `sort` in the shell. They count for an applet that
  runs as a process, as with `shopt -s applet_process`.

`hail --install-links=DIR` makes a link to hail in the folder DIR for each
applet of the build, and `hail --remove-links=DIR` removes them (D79).
`hail --list-applets` prints the names, one on each line, for a package that
makes the links on its own. Each option counts only as the first argument of
hail, and never under the name of an applet or of another shell. The folder
must exist. hail makes symbolic links, and hard links on Windows. It keeps
a link to hail that is there. It leaves every other file alone, names it, and
ends with status 1. It
removes only a file with the name of an applet that is hail itself.

### When another program runs a link

`make`, `git` or a GNU `xargs` that runs `/usr/bin/cp` starts hail with
`argv[0]` set to `cp`. The main function of hail does three things in this
order:

1. If the last element of `argv[0]` is a known applet name, it runs that
   applet as a whole process, with the real directory, environment and
   descriptors, and none of the start-up of the shell. It gives every
   argument to the applet, and reads no option of hail. If the applet ends
   by a signal, such as SIGPIPE, hail ends itself with that signal, so that
   its parent sees what it sees from GNU `cp`. A known name that this build
   lacks fails with status 127.
2. Otherwise, it runs the starter or the keeper if the arguments ask for
   one, as today, after the check of the parent below.
3. Otherwise it starts the shell, as today.

The order matters for security. Today `RunStarter` in `proc/starter.go`
runs when the second argument is `--hail-starter`, whatever `argv[0]` is.
With the starter first, a link `/usr/bin/ls` to hail turns the sudoers
rule `user ALL=(root) /usr/bin/ls *`, which is safe with GNU `ls`, into a
shell as root: `sudo ls --hail-starter -- /bin/sh`. So D48 and D56 add
these rules:

- A binary that runs under the name of an applet never reads
  `--hail-starter`. hail starts its starter and its keeper with `argv[0]`
  set to `hail`, whatever the name of the file is.
- On Linux, a starter or a keeper checks that its parent process is the
  same binary, by device and inode of `/proc/<ppid>/exe`, with the same
  user and group IDs. A user can pass any argument through `sudo`, but
  cannot make `sudo` a copy of hail. hail starts the starter through
  `/proc/self/exe` on Linux, so that the check holds after a package
  replaces the binary on the disk. The starter reads the parent ID from
  `/proc/self/status`, so that a starter that is the first process of a
  new PID namespace finds its parent. After it reads `/proc/<ppid>/exe`, the
  starter reads the parent ID again and fails if it changed. On the other
  systems the check of the name holds alone.
- A starter that hail starts in a new user namespace, as for `unshare
  --mount-proc` in a build by Go, cannot read `/proc/<ppid>/exe`. In that
  namespace it holds no right that the process that made the namespace
  lacks. So it skips the check of the binary there, and still checks the
  IDs.
- For `unshare --map-auto` and the other maps of ranges, the starter waits in
  its new user namespace before it reads its request. hail runs `newuidmap`
  and `newgidmap` in that time, and then sends the request. If a map fails, or
  if hail ends, the request ends too, and the starter ends without the
  program.
- For `nsenter`, the open namespaces come after the files of the child, and the request
  says what each one is. The starter makes the program with a clone, writes its process
  ID to the pipe of errors, and ends. The program is a child of hail (D127).
- The check of the parent is not proof of who asked. So the request of the
  starter comes on a pipe that hail opens for it on descriptor 3, and the
  arguments hold only `--hail-starter` (D56). The files of the child come
  two places above their own, and the starter moves them down at its
  start-up.
- hail and its links are never installed setuid or setgid. `sudo`,
  `doas`, `su` and the other programs that change the user stay out of the
  applets (D47). W82 tests `sudo cp` and `sudo ls --hail-starter` through a
  link.

The build holds the list of every applet that the project knows, not only
those of the build. `hail`, `sh`, `bash` and `rbash` are never in it, so
that the list never takes the start of a shell. A name of that list that this build lacks fails with a
message and status 127. Without that list, a link named `cp` to a build
without `cp` starts a shell, which reads the file `a` of `cp a b` as a
script.

A form that names the applet in the arguments, as `busybox cp` does, helps
tests and systems without links. The command line of hail is the command
line of bash, so `hail cp` runs a script named `cp`. The maintainer accepted
`hail --applet=cp` on 2026-12-06. bash has no option of that name.

The options `applet_fallback` and `applet_process` of `shopt` exist only in
a build that holds an applet. `shopt` lists them under the name `hail` only, so
that under `bash`, `sh` and `rbash` it lists what bash lists (D76).

### Windows and the other systems

Windows has hard links, and few programs follow a symbolic link to an
executable. A hard link `cp.exe` to `hail.exe` matches by `os.SameFile`. A
copy does not match, and runs as a program. The embedded image is Linux, so
Windows and macOS are places to test the applets, and not targets of the
image. "The system commands outside Linux" and "The process commands
outside Linux" above say which applets read these systems in another way.

## How an applet runs without a process

D49 holds the rules. An applet runs on a goroutine, on the state that the
shell gives it. It is a subshell of D6 that runs Go code instead of shell
code.

### What an applet never touches

An applet takes its whole world from its invocation. It does not call:

- `os.Exit`, `log.Fatal`, or anything that ends the process.
- `os.Stdin`, `os.Stdout`, `os.Stderr`, `os.Getenv`, `os.Environ`,
  `os.Getwd`, `os.Chdir` or `os.Setenv`.
- A function of the package `os` that reaches a file, as rule 12 of
  AGENTS.md already says.
- `flag`, or any other global state of a command line.
- `signal.Notify`, `syscall.Umask`, `setuid`, `chroot`, `setrlimit` or
  `setpriority` on its own process.
- `runtime.LockOSThread`, except in a package of hail that a review
  accepted.

An analyzer of `go/analysis` finds these calls in the packages of the
applets and in the packages that they import. A scan of the source misses
what an imported package or an `init` function does, so the analyzer also
refuses `unsafe`, `go:linkname`, mutable state of a package, an `init`
with side effects, and an import that is not on an allowed list (D56).

An applet starts a goroutine only through `applet.Go`, which recovers a
panic in that goroutine and waits for it, because a panic in a bare
goroutine ends the whole process. Every goroutine ends before the applet
returns. Each run gets its own copy of the environment and of the table of
descriptors. A panic in an applet is caught where hail called it. hail
prints one line that names the applet and the panic, and sets the status to
134, as for a program that ended by SIGABRT. The stack goes to the standard
error only in a build with the tag `appletdebug`, because a stack can show
data of a privileged run. A fault of the runtime, such as an end
of memory, still ends hail. So does any fault that corrupts memory that
other goroutines use.

### Signals, pipes and job control

- A pipe whose reader closed gives `EPIPE` to the write of an applet. The
  applet then ends as if SIGPIPE ended it, silently, with status 141, as GNU
  `yes` does in `yes | head -1`. If the shell ignores SIGPIPE, as after
  `trap '' PIPE`, the applet sees the error and reports it, as a program
  does that starts with SIGPIPE ignored.
- Ctrl-C, `kill -TERM` to the job, and the end of `timeout` cancel the
  context of the applet with the signal as its cause. hail closes or
  unblocks the descriptors that only the applet holds, so that a blocked
  read returns. The status is 128 plus the number of the signal, and the
  shell reports the signal as it reports it for a program.
- An applet can catch SIGINT and SIGQUIT through `inv.CatchSignals`, as
  `ping` does. Its context then goes on. After the applet ends, the shell
  runs its own trap for the signal, and goes on without one, as bash does
  after a program that did not die of SIGINT.
- A job of an applet gets a keeper when a job of a program gets one (D29).
  The keeper gives the job a real process ID and a process group, and passes
  each signal on to hail.
- SIGTSTP and SIGSTOP stop an applet at its next read, write or sleep. Every
  read, write and sleep of an applet passes through hail, so a gate there
  holds the applet until SIGCONT, `fg` or `bg`. A goroutine cannot be
  stopped in another way.
- An applet in a construct that needs a real process, by the rules of D6,
  runs as a copy of hail with the name of the applet.

### Files that a signal removes

An applet that runs as a process of its own gets no end of its context from a signal. This
holds for a link, `hail --applet=NAME` and a standalone binary. So the signal must remove the
files that the applet did not finish (W318, D133). An applet opens such a file with
`inv.OpenUnfinished`, or with `inv.OpenUnfinishedIn` for a name that `inv.Resolve` gave.
`inv.LinkUnfinishedIn` gives a file a second name in the same way. The applet gets the file and the
function `done`:

- Until `done`, SIGHUP, SIGINT and SIGTERM remove the file. The process then ends by the same
  signal, so its parent sees the signal. On Windows, Ctrl-C and Ctrl-Break do this, and the
  process exits with `STATUS_CONTROL_C_EXIT`. The end of the console does it too.
- The applet calls `done` after the rename of a temporary file, before it removes the input of
  a whole output, and before it changes a file of the user that only the new file can restore.
  `ar` calls it before it copies the new archive over the old one.
- While a signal ends the process, `done` does not return, and a file that cannot open gives no
  message. So the applet does nothing with a file that is gone. A second signal changes nothing.
- A signal that the process ignores stays ignored. A signal that the applet takes with
  `inv.WatchSignals` removes nothing.
- SIGPIPE does not end the process in the middle of a write. The write fails, and the applet
  removes its files and ends by SIGPIPE, as it does in the shell.
- An applet that opens no such file keeps the default action, and starts no goroutine.

In the process of the shell, `done` does nothing. The end of the context removes the files there.

These applets remove their files: `7z`, `ar`, `bzip2`, `compress`, `csplit`, `dos2unix`, `gzip`,
`hardlink`, `lzip`, `patch`, `rar`, `sdiff`, `sed -i`, `sort`, `split -n`, `ssh-keygen`, `tic`, `xz`, `zip`, `zstd`,
and `zcmp`, `zgrep` and their relatives. The other names of these applets, such as `gunzip`, do
the same. An applet leaves its output where the reference leaves it:

- `zstd` removes it after SIGINT, and leaves it after SIGTERM and SIGHUP.
- `brotli`, `lz4`, `lzop`, `csplit -k`, `split`, `cp`, `dd`, `tar`, `cpio`, `unzip`, `7z x`,
  `curl` and `wget` leave it.

The end differs from some references. `bzip2`, `lzip`, `compress`, `zip`, `7z`, `rar` and `zstd`
exit with a status of their own, such as 1 or 255, and some write a message. hail writes nothing
and ends by the signal. `zip`, `7z` and `rar` leave their file after SIGHUP, and GNU `sed` 4.10 and
GNU `ar` leave their temporary file after each signal. hail removes these files.

### Memory

An applet shares the heap of the shell. A runaway `sort` or a bug fills the
memory of the shell, and on an embedded system the kernel then ends the
shell. Applets bound their buffers. `sort` writes temporary files past its
buffer, as GNU `sort` does. The option `applet_process` of `shopt` turns
off the run in the process, so that each applet runs as a copy of hail. It
is on by default in an interactive shell and off in a script, and a shell
of root runs every applet as a copy of hail (D48). Under TinyGo each goroutine has a stack of 8 MB (D28), and W88
measures what a pipeline of many applets costs.

## The common interface

D49 sets the shape. The package `applet` holds it. A sketch:

```go
// Package applet is the interface between hail and the commands that hail
// runs in its own process.
package applet

// Command is one applet.
type Command struct {
	// Name is the name that runs the applet, such as "cp".
	Name string
	// Run runs the applet. It returns when the applet ends.
	Run func(ctx context.Context, inv *Invocation) Result
}

// Invocation is everything that one run of an applet can see.
type Invocation struct {
	// Args holds the arguments. Args[0] is the name that ran the applet.
	Args []string

	// Stdin, Stdout and Stderr are descriptors 0, 1 and 2 of the shell.
	Stdin, Stdout, Stderr File
	// Files gives the other descriptors, for an applet such as dd.
	Files FileTable

	// FS resolves an absolute path to a file system (D23).
	FS vfs.Namespace
	// Dir is the working directory of the shell, an absolute path.
	Dir string
	// Env holds the exported variables.
	Env Environ
	// Umask is the umask of the shell.
	Umask fs.FileMode

	// Host gives what the system gives, one small interface for each part.
	Host Host
	// Runner runs another command through the dispatch of hail.
	Runner Runner
	// Self is the command that starts this applet as a process of its own,
	// for an applet that goes on in the background, such as ssh-agent.
	Self []string
}

// Result is how an applet ended: with a status, or by a signal.
type Result struct {
	Status int
	Signal syscall.Signal
}

// Host groups the parts of the system that an applet can ask about. A test
// replaces one field and keeps the others.
type Host struct {
	Clock  Clock  // the time, timers and sleep
	Users  Users  // the users and groups, by name and number
	System System // uname, the host name, the number of processors
	Procs  Procs  // the processes, for ps, pgrep and kill
	Net    Net    // netlink and the routing socket, for ip
	Pinger Pinger // the echo requests of ICMP and their answers, for ping, mtr and tracepath
	IPC    IPC    // the objects of System V and POSIX IPC, for ipcs, ipcrm, ipcmk and lsipc

	Resolver Resolver // the addresses of names, for nc and wget
	Sockets  Sockets  // connections, listeners and datagrams, for nc and wget
	// NameServers gives the servers of DNS on Windows, for dig, drill and
	// nslookup. It is nil where /etc/resolv.conf names them.
	NameServers NameServers
	// SocketTable lists the sockets of the system, for ss and netstat.
	SocketTable SocketTable
	Fetch    Fetcher  // the requests of a browser, for curl and wget, nil outside one

	Params Params // the parameters of the kernel, for sysctl outside Linux
	Mounts Mounts // the table of mounts, for df, lsblk, mount and mountpoint outside Linux
	Mounter Mounter // the calls that mount and unmount, for mount and umount
	Loops Loops // the calls of the loop devices, for losetup and mount
	Blocks Blocks // the block devices, for lsblk, blkid and findfs outside Linux
	Logins Logins // the log of logins, for last on macOS
	// Counters gives the counters of the disks and of the network
	// interfaces, and the state of the machine, for btop.
	Counters Counters
	CPUs   CPUs   // the processors, for lscpu
	DiskIO DiskIO // the counters of the disks, for iostat
	// Namespaces describes the namespaces of Linux, for lsns.
	Namespaces Namespaces
	ProcLimits ProcLimits // the limits of a process, for prlimit
	OOMScores  OOMScores  // the OOM scores of Linux, for choom
	Exits      Exits      // the end of a process that is no child, for waitpid and pidwait
	// FileProbe asks for what /proc does not say about open files, for lsfd.
	FileProbe FileProber
	PCI  PCIBus  // the devices of PCI, for lspci outside Linux
	USB  USBBus  // the devices of USB, for lsusb outside Linux
	SCSI SCSIBus // the devices of SCSI, for lsscsi on Windows
}
```

`File` is `io.Reader`, `io.Writer` and `io.Closer`. A file can also give
`Stat`, `Seek`, `Truncate`, `Sync`, a test for a terminal, and its real
descriptor. An applet finds each of them with a type assertion, as `io/fs`
finds `fs.ReadDirFS`. The parts of `Host` follow the same rule: each is an
interface of one to three methods, and a part that a platform lacks returns
an error that wraps `errors.ErrUnsupported`.

`vfs` grows in the same way (W84). Each new operation is a small interface
that a file system gives or does not give: `ChmodFS`, `ChownFS`,
`ChtimesFS`, `LinkFS`, `MknodFS`, `TruncateFS`, `SyncFS`, `XattrFS`, and the
statistics of a file system under a name that does not clash with
`fs.StatFS`. The backend on `os` uses `os.Root` of Go for the operations
relative to an open directory, where TinyGo builds it. W84 finds out where
it does not. The backend in memory gives each operation, so that a test of
`cp -a` runs on any system.

The applets share code through packages that are not applets: the parser
of symbolic modes, the quoting of names, the walk of a tree, the messages of
GNU, and the parser of dates.

## The session of the terminal

A full-screen applet, such as `top`, `watch`, `more`, `less` and hail nano
(D58), waits for keys and for changes of its terminal in one loop. A
session of the terminal gives it that loop through `Host`, so that the
applet never calls `os`, `os/signal` or `time` itself. The maintainer
decided on 2026-12-09 that the session comes before hail nano, with W83
(W128). This section holds its design. It was built on 2026-12-10.

### The types

The package `applet` gives these types:

```go
// OpenSession opens a session on the terminal of the files in and out.
// The applet reads its keys from in, which can be nil, and finds the size
// of the window on out.
func (inv *Invocation) OpenSession(in, out any) (*Session, error)

// Next waits for the next event, for at most d on the clock of the
// invocation. A negative d waits without a limit.
func (s *Session) Next(ctx context.Context, d time.Duration) (Event, error)

// SetMode puts the terminal in the mode m.
func (s *Session) SetMode(m Mode) error

// Size returns the size of the window.
func (s *Session) Size() (WinSize, error)

// Close gives the terminal back the mode that the session found.
func (s *Session) Close() error

type Event struct {
	Kind  EventKind // EventInput, EventTimeout, EventResize, EventStop,
	                // EventResume or EventHangup
	Input []byte    // the bytes of EventInput
	Size  WinSize   // the size of EventResize
}

type Mode struct {
	Echo    bool // keep the echo of the keys
	Lines   bool // keep the reads of a whole line at a time
	Signals bool // keep the signals of Ctrl-C, Ctrl-\ and Ctrl-Z
	Suspend bool // without Signals, Ctrl-Z still stops the applet
	Newline bool // keep the output of a newline as CR LF
	Flow    bool // keep the flow control of Ctrl-S and Ctrl-Q
}
```

A field that is true keeps that part of the mode that the session found,
and a field that is false turns it off. The session never turns on a part
that was off. The zero `Mode` is the raw mode of a full-screen program. `less` asks for
`Mode{Suspend: true, Flow: true}`, because it reads Ctrl-C as a key. `more`,
`top` and `watch` ask for `Mode{Signals: true, Newline: true, Flow: true}`.
hail nano asks for `Mode{Suspend: true}`, so that Ctrl-S and Ctrl-Q reach it
as keys, as in GNU nano. `Flow` is IXON on Linux, macOS and the BSD
systems. The console of Windows has no such flow control, so `Flow`
changes nothing there. A `Mode` names what the
applet wants, and not the bits of a system, so the same applet runs on
Linux, macOS, the BSD systems and Windows.

### The events

`Next` returns one event at a time:

- `EventInput` gives the bytes of one read of the terminal. A read gives
  what the terminal holds, so an arrow key comes whole when the person
  types it.
- `EventTimeout` says that the time `d` passed with no other event. An
  applet that reads Escape calls `Next` again with `applet.EscapeWait`,
  40 ms. If the time passes, the Escape was a key of its own.
- `EventResize` gives the new size of the window, after SIGWINCH, or after
  a change of the size of the console on Windows.
- `EventStop` says that the applet is to stop, after Ctrl-Z or SIGTSTP.
  The applet leaves its screen, such as the alternate screen, and calls
  `Next` again. That call gives the terminal back its mode, stops the
  applet, and returns `EventResume` when the applet goes on.
- `EventResume` says that the applet goes on after a stop, through `fg`,
  `bg` or SIGCONT. The session set the mode of the applet again. The
  applet draws its whole screen again.
- `EventHangup` says that the terminal hung up: SIGHUP, the end of the
  file, or EIO on a read. Each call after it returns `EventHangup` again.

When the context ends, `Next` returns its error, and `context.Cause`
gives the signal that ended it (W83). The session gives the terminal back
its mode at a stop, at `Close`, and at the end of the context, as soon as
the applet calls `Next` or `Close`. An applet calls `Close` on every path
out of `Run`, with `defer`.

### How a test drives a session

The part `Terms` of `Host` opens the session. A test gives
`applettest.Terms`, whose sessions read the files of the terminal in
memory. `applettest.Console` is a terminal that a test drives: `Type`
gives keys, `Resize` changes the size, `Stop` and `Continue` stop and
release the applet, and `Hangup` hangs up. `WaitOutput`, `WaitStopped`
and `WaitIdle` wait for at most a time that the test gives, so that no
test waits without end. `WaitIdle` waits until the applet waits for its
next key, so that a test sends a key or a hang up only after the applet
wrote its screen. The harness of the cases keeps its terminal: a case with
`keys:` gives one key on each read, and then the end of the file, which
the session gives as `EventHangup`. The recorder of `appletgolden` does
not change.

### How it maps to each system

On Linux, macOS and the BSD systems, the session reads the settings with
`TCGETS` or `TIOCGETA` through `golang.org/x/sys/unix`, and sets the bits
that the `Mode` names. It waits in `poll` for the descriptor and for a
pipe that a signal, the end of the context or the gate of the job makes
readable, so that a wait never stays in a read. It catches SIGWINCH and
SIGCONT. In a whole process, it also catches SIGTSTP, SIGINT, SIGQUIT,
SIGTERM and SIGHUP. SIGTSTP gives `EventStop`. The stop gives SIGTSTP its
default action and sends it to the process again, as `less` does.
SIGINT, SIGQUIT and SIGTERM end the context of the applet with the signal
as the cause, and `Main` then ends the process by that signal.

In the process of the shell, the shell owns SIGINT, SIGTERM and SIGHUP,
and gives them to the applet through its context (W83). With job control,
the field `job` of `applets/manifest.yaml` says which applets run as a job
of their own, with a keeper (D29): `always` for an applet that reads the
terminal or can run long, such as `less`, `more`, `top`, `watch` and
`sleep`, and `stdin` for an applet that reads its standard input, when
that input is a terminal, such as `cat` at the prompt. `appletgen` writes
the field into `applet.Known` as `Info.Job`. Ctrl-Z stops the keeper, and
the gate of the job stops the applet at its next read, write, sleep or
call of `Next`. In raw mode, the key of a stop asks the gate to stop the
keeper. Any other applet, such as `true` or `printf`, runs in the process
of the shell with no keeper, so that it starts no copy of hail. Ctrl-C
still ends it, but Ctrl-Z does not stop it. Such an applet, like an applet
past the limit of subshells, gets a gate that never stops, because a shell
with job control catches SIGTSTP. Without job control, as in a script, the
session catches SIGTSTP itself and stops the whole process of hail, as
bash and its child stop together.

On Windows, the session reads the console with `ReadConsoleInputW`, and
waits for the console and for an event of its own with
`WaitForMultipleObjects`. It turns on `ENABLE_VIRTUAL_TERMINAL_INPUT` on the
input and `ENABLE_VIRTUAL_TERMINAL_PROCESSING` on the output, so that the
keys and the screen use the same sequences as on Unix. A resize comes as
an event of the console. The console has no stop, so `EventStop` never
comes.

The browser build and WASI give no terminal. `OpenSession` fails there with
an error that wraps `errors.ErrUnsupported`, and the applet acts as it
does when its output is not a terminal.

## Flags and help

Each applet builds its command line with ox, when it runs and not at
start-up, so that a build with 200 applets does not build 200 trees at
start-up. `ox/_tools/oximport` can read the flags of a GNU command and write
the first draft of its ox command. The names and the kinds of the flags are
facts about the interface. The descriptions are text of GNU and stay out of
the code (see below).

GNU programs need these changes in ox (W85). Each goes to the ox repository
by rule 7 of AGENTS.md, in a session that a maintainer starts there:

1. A flag with a short name only, such as `ls -1`. oximport writes `--1,
   -1` today, because a flag of ox needs a long name.
2. The old numeric options: `head -5`, `tail +3`, `tail -3c`, `nice -10`,
   `fold -80`, `uniq -2`, `pr -2` and `split -1000`.
3. Errors that carry their kind, so that the applet prints the text of GNU,
   such as `cp: missing file operand` and `Try 'cp --help' for more
   information.`, and the status of the command. Most commands use 1. `ls`,
   `grep`, `diff`, `cmp`, `sort` and `test` use 2. `env`, `nice`,
   `timeout`, `chroot`, `nohup` and `stdbuf` use 125.
4. The texts of getopt for a wrong option: `invalid option -- 'z'`,
   `unrecognized option '--foo'`, `option requires an argument -- 'n'`, and
   the list of an ambiguous abbreviation.
5. Permutation of operands and flags, which stops at the first operand
   under `POSIXLY_CORRECT`, and always for `env`, `nice`, `timeout`,
   `chroot`, `nohup`, `xargs` and `setsid`.
6. A way to turn off `--help` and `--version` for one command, or to take
   them only as the sole argument, as GNU `true` and `[` take them.

The help of an applet is the layout of ox. The texts of GNU are under the
GPL, version 3 or later, and those of util-linux and iproute2 under version
2. hail is under the MIT license, so a release build cannot hold them, for
the same reason as D38. The maintainer decided on 2026-12-06 that an applet
follows the pattern of hail (D53):

- A release build gives texts that hail writes in its own words, with the
  options of the reference in the same order.
- A build with the tag `gnuapplets` gives the texts of the reference under
  the name of the applet. A tool writes them into files that git ignores,
  as `internal/cmd/gnutexts` writes the texts of bash.
- Started under the name of the applet, `--version` gives the version of
  the reference on its first line, such as `cp (GNU coreutils) 9.13`. Some
  scripts look for "GNU" in that line. The lines after it name hail.
- Started in another way, such as `hail --applet=cp --version`, it gives
  the version of hail and the release of the reference.

## Packages and build tags

D50 holds the layout:

| Path | What it holds |
| --- | --- |
| `applet` | The interface, the registry, the messages of GNU, and the list of every known applet name. |
| `applets/<name>` | One package for each command, or for a family that shares its code: `applets/sum` for every checksum command, `applets/ls` for `ls`, `dir` and `vdir`, and `applets/test` for `test` and `[`. |
| `applets/internal/...` | Code that applets share: modes, quoting, the walk of a tree, dates. |
| `applets/all` | One generated file for each applet. Each holds one blank import behind its tags. |
| `applets/manifest.yaml` | The tier, the tag, the reference, the license notes and the size of each applet. The generator writes `applets/all` and the known names from it. |
| `cmd/<name>` | The `main.go` of the standalone binary of each applet and each guest, which the generator writes (D54, D95). |

The folders `all` and `internal` under `applets/` are not applets. A
test or a generator that takes each folder under `applets/` as an applet
skips those two. No applet and no family of applets has one of those
names. The entry point of the standalone binaries stays in the package
`applet`, as in `applet.Main(cp.Command)`.

Each file of `applets/all` has a line such as `//go:build (!no_applets ||
applet_cp) && !no_applet_cp`. A build holds every applet by default. The tag
`no_applets` leaves them all out, `applet_cp` puts one back, and
`no_applet_cp` leaves one out (D76). Go has no tag that implies another, so
the generator writes the whole line. An applet of tier "Later" or "Out" has
no tag. `internal/cmd/appletgen` is the generator.

A row of the manifest with `browser: false` names a command that the
browser build cannot run, because it needs the processes, the kernel or the
users of a real system, or starts a process of its own (W139). Examples are
`ps`, `top`, `free`, `nice` and `nohup`. The file of such an applet in
`applets/all` adds `&& !js` to each tag, so the browser build leaves the
applet out. The generator also writes `applets/all/<name>_js.go`, under the
same tags, which adds a command of that name that fails. It writes
`hail: ps: command not available in js/wasm build` and ends with the
status 126 (W142), which bash gives to a command that it finds and
cannot run. The name keeps its link in `/usr/bin`, so a user who types
`ps aux` learns why it fails. A row of tier "Later" or "Out" can have the
field too. Its tag then adds only the command that fails. A row with `tinygo: false`, such as `curl`, does the same for a
build by TinyGo, in `applets/all/<name>_tinygo.go` (D78). Its tags leave out
the browser build, where TinyGo builds the applet too (D80). A row with
`wasip1: false`, such as `dig`, has the other two fields too. The file for
TinyGo then holds for WASI with both compilers (D89). A row with
`process: true`, such as `git`, names an applet that the shell always runs as a copy
of hail (D124). Each guest has
such a file for every build by TinyGo. The generator joins the tools of rule 13 of AGENTS.md, and rules 4, 12 and
14 do not apply to it.

Some applets are large Go programs that must have a process of their own,
such as `python3`, `perl` and `tmux` (D52). A row of the manifest with `guest: true`
names one. Its package is a folder under `guests/`, and it builds with Go only.
`guests/internal/host` holds the code that guests share. The main function of hail is the package
`app`, and `main.go` at the root calls it (W86).

Another module can build hail with commands of its own. It calls `app.Main`
with `app.WithApplets`. The shell runs a command that the project does not
know as a job of its own, and as a copy of hail where hail can start a process
(D52). In the browser build, `app.WithFiles` gives the files of the page.

### Standalone binaries

The maintainer asked on 2026-12-06 that each applet also builds as a
standalone binary, from its own equivalent of `main.go` at
`applets/cmd/<name>`. The maintainer moved them on 2026-12-26 to `cmd/<name>`,
with Python, Perl and tmux (D95). D54 holds the other rules:

- Each `main.go` is a few lines that call one shared entry point, such as
  `applet.Main(cp.Command)`. Step 1 of "When another program runs a link"
  calls the same function, so the standalone binary and a link to hail
  give the same answers.
- `internal/cmd/appletgen` writes the files from the manifest. A test fails
  when a file differs from what the generator writes.
- Each name has its own directory. `cmd/ls`, `cmd/dir` and
  `cmd/vdir` each call the family `ls` under their own name. `[`
  cannot be a directory of a Go import path, so the binary `test` answers
  as `[` when its `argv[0]` is `[`.
- A standalone binary imports its applet package directly and needs no
  build tag. The tags of D50 stay for the binary of hail.
- A standalone binary is part of hail, so rules 1, 2, 4, 12 and 14 of
  AGENTS.md apply to it, and it builds and is tested with Go and TinyGo.
  It holds no shell and no starter, and reads no option of hail.
- It does not change D48. A standalone `cp` on `PATH` is not hail, so hail
  starts it as an external program.

A user installs one command with Go:

```sh
go install github.com/xo/hail/cmd/date@latest
```

`python3`, `perl` and `tmux` as standalone binaries hold no hail. `python3` and
`python` on Windows start a program through hail, so they look for `hail` on
`PATH`. Without it, they start no program, and the error says so. `tmux` on Windows opens the program of `SHELL`, or PowerShell, in a new pane.

A standalone binary also gives the size of each applet alone for W88. W107
holds the work.

## Large programs: usql, iv, kubectl and podman

D52 holds the rules. The maintainer proposed two ways for a large tool: a
front end of ox, which oximport can draft from the tree of cobra commands,
or the tool's own cobra tree, called with the streams of hail. Both models
agreed with the code on one point: either way, the code under the front end
reads the process and not the shell.

- `client-go` reads `KUBECONFIG` and `HOME` with `os.Getenv`. hail never
  calls `os.Setenv` (D7), so `export KUBECONFIG=...` in the shell does not
  reach it.
- A relative path such as `kubectl apply -f x.yaml` opens from the directory
  of the process, which is where hail started and not the directory of the
  shell.
- klog has global flags. kubectl starts plugins with `os/exec`, which rule
  14 allows only in `proc`.
- Full podman needs cgo, which rule 2 forbids. `podman-remote`, built with
  the tags `remote`, `exclude_graphdriver_btrfs` and
  `containers_image_openpgp`, has no cgo. It is a client, and needs a podman
  service on the same or another host.

So such an applet always runs as a copy of hail with its own name, and
never in the process of the shell. The maintainer decided this on
2026-12-06 (D52).
That process gets the real environment and directory from the starter, so
the code of the applet sees what it expects. The image saves the disk of a
second Go runtime and of the modules that hail and the applet share. It does
not save the start of a process. The front end of ox is still worth it for
completion and for help in the style of hail.

`iv` is the sister project `github.com/kenshaw/iv`, a command line image
viewer that draws in the terminal with the Kitty, iTerm or Sixel graphics
protocol. Its own repository and its own agents maintain it. `iv` parses its
command line with ox already, so it needs no new front end. By default `iv`
is cgo code, because its `blitz` decoder is. With the tag `noblitz`, or with
cgo off, it builds in pure Go, without the decoder that draws Markdown, HTML
and web pages. So hail builds `iv` with the tag `noblitz`.
Its command package calls `os/signal` for animated playback, which works
in a copy of hail as it works in the binary of `iv`.

W88 measures the size that each such applet adds: the size of the stripped
build with it, less the size without it, for Go and for TinyGo. Modules that
two applets share count once. The maintainer decided on 2026-12-06 that no
build has a limit of size for now.

### tmux

D96 holds the rules. The applet `tmux` is a port of tmux to pure Go in
`guests/tmux`, which follows the version `next-3.9`. It has the commands, the keys,
the options and the files of tmux. It builds with Go only, and stays out of the
browser build. This tag leaves it out of a build:

```sh
go build -tags no_applet_tmux -o hail .
```

The first `tmux` starts a server, which is one more copy of hail. A list of
processes shows it as `tmux`. The server goes on when the shell or the terminal
ends, and `tmux attach` connects to it again. The server keeps the binary that
started it. After an update of hail, `tmux kill-server` ends the old one.

A new pane opens the shell of the user, which `SHELL` names. To open hail in each
pane, give tmux the path of hail:

```sh
tmux set-option -g default-shell /usr/local/bin/hail
```

On Windows a new pane opens hail, unless `SHELL` holds a path of Windows. [TMUX.md](TMUX.md) lists what differs on each system.

`hail --manual=tmux` shows the manual, with what differs in hail (D130).

`TestTmux` in the root runs the guest from the shell, through a link and with
`--applet=tmux`. `TestStandalone` does the same with the standalone binary.

### Python and Perl

D65 and D76 hold the rules. The applets `python3` and `python` run CPython
3.14.6 from `github.com/goccy/go-python`, and `perl` runs Perl 5.44.0 from
`github.com/goccy/go-perl`. Each module is the interpreter compiled to
WebAssembly and translated to Go. They build with Go only, and stay out of the
browser build. Perl also stays out of the builds for 32 bits. A build without
the two has these tags:

```sh
go build -tags no_applet_python,no_applet_python3,no_applet_perl -o hail .
```

Each one runs as a copy of hail: from a shell with the name `hail`, from a link
with its name, or as `hail --applet=python3`. The interpreter gets the files of
the host, the environment, the directory, the standard streams, the network,
the resolver and the programs of the host.

`python3` takes:

- `-c cmd`, `-m mod`, a program file and its arguments, and `-` or a
  standard input that is not a terminal for a program on the standard
  input.
- `-u`, `-V`, `--version`, `-h` and `--help`.
- `-B`, `-b`, `-d`, `-E`, `-I`, `-O`, `-P`, `-q`, `-R`, `-s`, `-S`, `-v`,
  `-x`, `-W arg` and `-X opt`, which change nothing.

`python3` has no interactive mode. go-python has no fork, so the applet
gives `subprocess` a `_fork_exec` and gives `os` a `system`, both on
`os.posix_spawn`. A child cannot get `preexec_fn`, a new session, a
process group, a user, groups or a umask. An error of a child gives the
numbers of errors of WASI, such as 44 for a file that does not exist,
where CPython gives 2.

`perl` takes the switches of perlrun: `-0`, `-a`, `-C`, `-c`, `-e`, `-E`,
`-f`, `-F`, `-g`, `-h`, `-i`, `-I`, `-l`, `-m`, `-M`, `-n`, `-p`, `-s`,
`-S`, `-t`, `-T`, `-U`, `-v`, `-w`, `-W`, `-x` and `-X`, a program file,
`-` and `--`, and the variable `PERL5OPT`. It has no `-d`, `-D`, `-u` and
`-V`. The program is the process, as for the perl of the host: its process
ID, its signals, its descriptors and its user are those of the copy of
hail, and `fork` makes a pseudo-process in that copy. `system`, `exec`,
`qx` and pipes start the programs of the host. A command line that perl
refuses ends with status 255. `utime undef, undef, path` needs the owner of the
file, where perl needs only the right to write it, because the module reads the
clock and gives the system that time (W246).

On Windows, both interpreters name a path as the shell does, as in `/c/x`
(D36). A path of Windows, such as `C:\x`, also opens, but the interpreters take
it for a relative path, so `os.path.isabs` reports false. hail opens the files,
because the modules do not know these paths.

Both interpreters start a program through a copy of hail there, so a script can
start an applet, a program of Windows or a script of the shell. The arguments
change as in the shell, so a script writes `cmd //c`, and not `cmd /c`.

On the BSD systems, `kill` ends a program that Perl started for each signal that ends
one by default, and hail sends the signal to every other process. The number of an error is that of WASI there, as in Python, so `$! + 0` is 44
for a file that does not exist, and `perl` ends with that status when it cannot open
its program. The names, such as `$!{ENOENT}`, and the texts are right (W298).

Perl on Windows has these limits (D122):

- hail replaces `system`, `exec`, `qx`, `open`, `kill` and `getppid`. A program
  that calls the operator of the core, such as `CORE::system`, does not start a
  program. The same holds for the module `autodie` and for a name such as
  `ls |` in `@ARGV`.
- `system` and `exec` with a block, as in `system { $file } @args`, are syntax
  errors. Perl has no form of them for a replacement.
- `$$` is the process ID of hail. A program that Perl starts has a number that
  only Perl knows, so another program cannot use it.
- `kill` ends a program that Perl started for each signal that ends one by
  default. `$?` then holds the status 1 and no signal.
- A signal of another process does not reach `%SIG`, and Perl gets no
  descriptors above 2.
- `$$` of a child of `fork` is a number of that kind too.

hail gives both interpreters the local time (D121). In Python, it replaces the
functions of `time` that use the zone, and the methods `now`, `today`,
`fromtimestamp`, `timestamp` and `astimezone` of `datetime`. They read `TZ` at
the start and at `time.tzset`, as CPython does. `zoneinfo` reads the database of
the system, or the one in hail when the system has none. Perl gets the zone of
Windows in `TZ` when it is not set, with the rules of this year.

Windows 11 has a program `python3.exe` on `PATH` that only opens the Microsoft
Store. A program on `PATH` wins over an applet (D76), so `python3` runs that
one until the user turns it off in the settings of Windows.

In both modules, the code of the module starts the children, and not the
package `proc` of hail (D65). W160 holds the sizes and the tests.

## How the applets are tested

D51 holds the rules.

- The reference is the GNU program, or the program that D51 names for a
  command that GNU does not have, on Linux on amd64, built from source at a
  pinned release, as CI builds bash 5.3. On every other system, an applet
  gives what the reference gives on Linux, as D43 holds for hail. What the
  kernel gives stays as the kernel gives it: the fields of `stat`, the
  output of `df`, `uname` and `ps`.
- Cases are YAML files under `testdata/applets`, one file for each command.
  A case gives the arguments, the input, the environment and the tree of
  files before the run. It records the output, the standard error, the
  status and the tree after the run, with modes, sizes, link targets and
  set times. hail writes the cases, so they are under the MIT license.
- A tool records the answers of the reference on Linux into golden files,
  which git holds, as D25 holds them for bash. Every system then runs every
  case without the GNU programs.
- Each case runs twice: on the backend in memory in `go test`, under Go and
  under TinyGo and in the WebAssembly builds, and on a real directory
  through a link to hail.
- Each applet has a test suite that covers it well, beyond the cases of
  hail. The test suites of GNU coreutils, of BusyBox and of toybox, and the
  suite of the reference of each other applet, such as util-linux or
  iproute2, are fetched at test time and never committed, as D8 and D42
  hold. They run with a directory of links to hail first on `PATH`. uutils,
  a port of coreutils in Rust, runs the suite of GNU the same way. The
  manifest names the suite of each applet, and hail records how many tests
  of each suite pass, in the style of the table in PLAN.md.
- The existing tests of hail run again with a build that holds every
  applet, with links to it first on `PATH`: the YAML cases, the tests of GNU
  bash and the suites of D42. The commands that their scripts call are then
  applets, and each answer is still compared with bash on GNU coreutils.
- A fuzz test runs an applet and the reference on the same random
  arguments and input, on Linux, in a temporary directory, for the applets
  that change no file outside it.
- Each run of a binary of hail goes through `contrib/contain.sh`, by rule 15
  of AGENTS.md. That includes the runs of the fetched suites and of the
  fuzz tests.
- An incus container with an image built by TinyGo for embedded use runs real
  programs over the links: `make`, `git`, a GNU `xargs` and the external
  suites of D42 (W89). The image holds hail, its links, and the real `sed`
  and `awk`.
- The VMs of docs/VMS.md run the golden cases on Windows, FreeBSD, NetBSD
  and OpenBSD. A case that needs a part that a system lacks, such as `chown`
  on Windows, says so in the case, and is skipped there. There is no VM for
  macOS now. W212 holds the results of the applets that W210 and W211
  changed.

### What an applet reads beyond its flags

On 2026-12-06 the maintainer asked that the tests show what the reference
does on a terminal, such as the colors of `ls`. GPT-6 Astra and Gemini 3.1
Pro listed what each command reads beyond its flags. The parent checked the
main points on the host, on a pseudo-terminal of 40 columns. W122 holds the
work. An applet reads these inputs:

- Whether each descriptor is a terminal, and the size of that terminal.
  Columns, quoting and `--color=auto` depend on stdout. `tty`, `stty` and
  the prompts of `rm` depend on stdin.
- The variables of its reference, such as `LS_COLORS`, `GREP_COLORS`,
  `TERM`, `COLORTERM`, `COLUMNS`, `TABSIZE`, `TIME_STYLE`, `TZ`,
  `QUOTING_STYLE`, the variables of block sizes, `POSIXLY_CORRECT`,
  `SIMPLE_BACKUP_SUFFIX`, `VERSION_CONTROL`, `TMPDIR`, `PS_FORMAT` and
  `WATCH_INTERVAL`. Unset and empty are different values.
- The variables that add options before the command line: `GZIP`, `BZIP2`,
  `XZ_DEFAULTS`, `XZ_OPT`, `TAR_OPTIONS`, `TIME` and `GETOPT_COMPATIBLE`.
- The locale: `LC_ALL`, then each `LC_*`, then `LANG`. hail gives the C
  locale and a UTF-8 locale, and no other. Only the signs in a number follow
  the language and the country too (D132). An applet asks
  `applet.Invocation.Numbers` for them, and only where its reference follows
  `LC_NUMERIC`.
- The time zone, from `TZ` or `/etc/localtime`, through vfs. Windows has no
  such file, and the zone comes from Go there (D121). When vfs has
  no file for a zone name, the applet takes the zone from the database
  that Go builds into the binary, `time/tzdata`. The maintainer decided
  this on 2026-12-07, for Windows and for containers without zone files.
  It adds about 400 KB to a binary.
- Names, through vfs: `/etc/services` and `/etc/protocols`, for `ss` and
  `netstat`. `ss` also reads the variable `TCPDIAG_FILE`.
- Files of configuration, through vfs: the `terminal-colors.d` of
  util-linux, the `toprc` of top, `sysctl.conf` and `sysctl.d`, the magic
  files of file, and the terminfo database.

The checks on the host gave these facts:

| Program | On a terminal |
| --- | --- |
| `ls` | No color without `--color`. With `--color=auto`, it colors when `LS_COLORS` is set, even when it is empty. When `LS_COLORS` is unset, it colors only for a `TERM` that the database of dircolors names, or when `COLORTERM` is set. It ignores `NO_COLOR`. |
| `grep` | `--color=auto` colors unless `TERM` is `dumb`. It ignores `NO_COLOR`. `GREP_COLOR` gives a warning that it is deprecated. |
| `diff` | No color without `--color`. `--color=auto` colors. |
| `cal` | Colors the current day by default. `NO_COLOR`, `TERM=dumb`, `--color=never` and the file `cal.disable` in `terminal-colors.d` turn it off. |
| `xxd` | Colors by default. `NO_COLOR` and `TERM=dumb` turn it off. |
| `tree` | Colors when `LS_COLORS` or `TREE_COLORS` is set. `NO_COLOR` turns it off, and `CLICOLOR_FORCE` colors a pipe. |
| `ip` | Colors without `-c` on a terminal, unless `NO_COLOR` is set. This is the default that the build of Arch Linux chose, and the maintainer kept it on 2026-12-07. `-c` colors a pipe too. `-c=auto` colors and ignores `NO_COLOR`. `COLORFGBG` with a light background gives colors that are not bold. |

`NO_COLOR` is not a rule of GNU. Each applet follows its own reference.

## Fuzzing

The maintainer asked on 2026-12-06 for a plan to fuzz the applets, so that
bad options, bad arguments and bad input cannot easily be used to abuse an
applet. D55 proposes the rules. Two facts set the stakes. An applet runs in
the process of the shell, so its fault is a fault of the shell. A link to
hail can run under `sudo` with a rule such as `/usr/bin/ls *`, so an
applet takes arguments from a user with fewer rights.

### The fuzz targets

Each applet has a fuzz target of native Go fuzzing in its package. A shared
harness in the package `applet` turns the bytes of the fuzzer into four
inputs:

- The arguments: words from a dictionary of the flags of the applet, which
  the harness reads from its ox command, and words that are not flags.
  These are unknown options, abbreviations of long options, `=` forms,
  `--`, empty strings, huge and negative numbers such as `head -n
  99999999999999999999`, invalid UTF-8, names with a newline or a leading
  `-`, and the options of hail, such as `--hail-starter`, `--applet=sh`
  and `-c`.
- The standard input: NUL bytes, very long lines, no final newline, and
  invalid UTF-8.
- A tree of files in memory: loops of symbolic links, deep trees, `..`,
  links that point out of the tree, FIFOs and devices, directories that
  cannot be read, and names with a newline.
- The environment: `POSIXLY_CORRECT`, `LC_ALL`, `TZ`, `COLUMNS`, and
  values that are not valid for them.

### The properties of every run

D55 lists nine properties: no panic, a limit of time and of memory from
the cost model of the applet, a status that the reference can give, no
goroutine left behind, every file operation inside the tree unless an
operand names a path outside it, no change after a usage error, no file
read or changed by `--help` and `--version`, no symbolic link followed out
of the tree where GNU does not follow it, and no option of hail taken by an
applet. The backend in memory records every operation, so the harness can
check the paths and compare the tree before and after a run.

The review of 2026-12-06 corrected three of these properties:

- The limit of time and memory is not linear for every applet. `sort`
  costs n log n. Each applet states its cost model in its fuzz target.
- A usage error is an error that the applet finds while it reads its
  options and operands, before it acts. GNU reads all of them first, so
  such an error changes nothing. An error later, such as the third of four
  operands of `rm`, can follow changes, as in GNU.
- An applet can reach a path outside the tree when an operand names it, as
  GNU does. The property covers the paths that no operand names.

A hang inside the process of the fuzzer defeats a gate that waits for a
read. So each input runs with a deadline, in the worker processes that `go
test -fuzz` starts, under `contrib/contain.sh` with limits of time and
memory. The harness also builds arguments that do not come from the ox
command, so that a flag that ox does not describe still gets tested.

Some inputs get seeds and dictionary words of their own:

- Numbers and sizes: `dd bs=`, `count=`, `skip=` and `seek=`, `head -c`
  and `-n`, `tail -n +N`, `split -b` and `-l`, `seq`, `numfmt`, `od -N`,
  `shuf -n`, `truncate -s`, `fold -w`, `pr -w` and `sleep`. A number that
  overflows gives the error of GNU, such as `invalid number`. It never
  wraps, and the applet never allocates that size before the input comes.
- Formats: the formats of `printf`, `date +FORMAT`, `stat --format` and
  `find -printf`, with widths such as `%999999999d`. An applet writes a
  wide field in pieces, and gives what GNU gives.
- Names: `patch` refuses an absolute name and a name with `..`, as GNU
  patch refuses it. `tar`, `cpio` and `unzip` follow their reference for
  such names when they come.

### Fuzzing against GNU

A tool beside `internal/cmd/golden` runs the same arguments, input and tree
under the GNU program in a temporary directory and under hail through a
link. It compares the standard output, the standard error, the status and
the tree after the run. It runs real programs that change files, so it runs
on Linux, as a user without rights, through `contrib/contain.sh` or in the
image of W89, and not in each run of CI. Its seeds are the golden cases.
The fetched suites of GNU serve as seeds only outside the repository (D8).
A case that differs becomes a YAML case with a golden answer, after a
review. The backend in memory does not show hard links, mount points,
case-insensitive names or the quirks of overlayfs, so this fuzzing runs on
real file systems: ext4, tmpfs, btrfs and xfs, on loop devices in a VM.

### When an applet goes wrong in the shell

W83 catches a panic. A goroutine cannot be stopped from outside, so an
endless loop or an allocation without end still hits the shell. The plan
does four things about that:

- The properties of time and memory find such inputs before a release.
- Every loop of an applet over its input reads input, which passes through
  the gate of W83 and sees a context that a signal cancelled, or checks
  its context. A review checks this, and the time property tests it.
- An applet bounds what it holds. `sort` writes temporary files past its
  buffer, as GNU `sort` does. An applet that must hold a whole line holds
  it as GNU does, and the memory property measures it against the input.
- The option `applet_process` of `shopt` runs every applet as a copy of
  hail, so that a fault ends only that copy. A system that runs untrusted
  input through applets turns it on. The maintainer decided on 2026-12-06
  that an interactive shell starts with it on, and that a shell of root or
  a confined shell runs every applet as a copy of hail, whatever the
  option says (D48).

A loop that only computes, with no read, no write and no check of its
context, never reaches the gate, so Ctrl-C does not end it. SIGKILL to the
keeper of a job ends the keeper, and not the goroutines of its applets.
Both models of the review said that an interactive shell needs real
processes for this reason, and that a shell of root or a confined shell
always needs them. The maintainer accepted both on 2026-12-06. A script
still runs its applets in its own process, unless it turns the option on.

### How often

- A job of CI on a schedule runs each fuzz target for a short time. A
  person runs long sessions on a host.
- Each input that broke a property goes into `testdata/fuzz` of its
  package, and runs as a normal test after that.
- TinyGo cannot run `go test -fuzz`. Under TinyGo the seeds run as normal
  tests, as `go test` runs them without `-fuzz`.
- The parser of ox gets fuzz targets of its own in the ox repository, by
  rule 7 of AGENTS.md. W85 asks for them.

W108 holds the harness and the targets, and W109 the fuzzing against GNU.

## Security

The maintainer asked on 2026-12-06 for a plan for the security of the
applets, and for tests of nested `sudo`, `su` and the like in VMs. GPT-6
Astra and Gemini 3.1 Pro reviewed the plan and proposed parts of this one.
DeepSeek Pro had no credit, and Kimi K3 timed out twice. D56 holds the
rules.

The oracle is the same system with GNU coreutils and GNU bash in place of
hail. A run that gives a user more than that system gives is a hole. A
danger that GNU and bash share, such as `sudo find . -exec /bin/sh \;`
under a rule that allows `find`, is not a hole of hail. GTFOBins lists such
dangers, and the tests use it as a list of what GNU allows.

### The ways in

These are the paths by which a user with fewer rights can reach more
through hail:

| Path | Example | What prevents it |
| --- | --- | --- |
| The starter | `sudo ls --hail-starter -- /bin/sh` under a rule for `ls` | The name of the applet comes first, the request comes on a pipe, and the starter checks its parent (D48, D56). |
| hail as `/bin/sh` | A set-user-ID program calls `system(3)`, and the user exported a function `BASH_FUNC_cp%%` | The privileged mode of bash (W110). hail lacks it on 2026-12-06. |
| The Go runtime | `sudo -E` with `GOTRACEBACK=crash`, or a weak `env_reset` | A new start without those variables in privileged mode and as root, and `env_reset` under sudo (W117). |
| Configuration | `HOME` or `XDG_CONFIG_HOME` that the user chose, under `sudo -E` | An applet under its own name reads no `config.yaml`, no `HAIL_*` and no option of `shopt`. hail nano reads only its section of `config.yaml`, which gives no more than its flags, and never quotes the file (D58). |
| Dispatch | A link on a file system mounted `noexec`, a file with capabilities, or a file that SELinux or AppArmor treats in another way | The applet runs only when the kernel runs the file with no change of rights or rules. |
| Wrappers | `sudo env cp` when the environment holds a function `cp` | A wrapper finds a file on `PATH`, never a function, an alias or a builtin. |
| Trees | A directory that becomes a symbolic link during `sudo rm -r` | Operations relative to an open directory, and no fallback to paths. |
| The shell of root | A loop or an allocation without end in an applet of an interactive shell of root | The fuzz properties, and a copy of hail for each applet of a shell of root (D48). |
| Large programs | The `init` of a package of `kubectl` runs when hail runs as `cp` | An audit of `init`, or a binary of its own (D52). |
| The supply chain | A fetched suite or a module that changed | Pinned checksums, `govulncheck`, and fetched code run in containers. |

### The tests

W111 writes a probe and canaries. The probe is a small Go program that
records its arguments, directory, environment, IDs, groups, capabilities,
umask, limits, descriptors, session and process group. Each canary writes
to a place that only root can write, when it runs. Each case runs on hail
and on the reference system, and compares what they saw.

The launchers, by system:

| Launcher | Linux, in an ephemeral incus container | FreeBSD and NetBSD | OpenBSD | macOS |
| --- | --- | --- | --- | --- |
| `sudo`, `-E`, `-s`, `-i` | yes | from packages | | yes |
| `sudo -u a sudo -u b` | yes | from packages | | yes |
| `sudoedit` with a hostile `EDITOR` | yes | from packages | | yes |
| `su`, `su -`, `su -c`, `su -s` | yes | yes | yes | yes |
| `sudo su -c`, `su -c sudo` | yes | from packages | | yes |
| doas | opendoas | from packages | yes | |
| `runuser`, `setpriv` | yes | | | |
| `pkexec` | in a Linux VM | | | |
| cron and a systemd unit | cron in a container, systemd in a VM | cron | cron | launchd, by hand |
| An SSH forced command | yes | yes | yes | yes |
| A set-user-ID fixture that runs `/bin/sh -c` | yes | yes | yes | yes |

Each launcher runs with hail as `/bin/sh`, as the login shell of root, as
the target of `SHELL`, and through the links of the applets. Each runs
under a strict rule that allows one applet, and under a wide rule. W112
runs the cases on Linux, and W113 on the other systems. W114 attacks
dispatch and the starter, W115 compares the wrappers with GNU, W116 races
the applets that change trees, and W117 tests the environment of the Go
runtime.

The rules of the VMs of [VMS.md](VMS.md) hold. One VM runs at a time. No
test touches the incus projects `ivy`, `topi` or `default`. A maintainer
agrees before a test changes a setting of the system in the macOS or the
Windows VM. A container is ephemeral, and a VM goes back to a snapshot
after each run, because the cases change users, sudoers and doas.

When the tests run:

- Each pull request runs what needs no root: dispatch, wrappers, start-up,
  the analyzer, the race detector, and the fuzz seeds.
- A job on a schedule runs the matrix in containers, the races on trees,
  and the long fuzzing.
- A person runs the VMs, the security modules, `pkexec`, systemd and the
  forced commands of SSH before each release.

## Licenses

- hail is under the MIT license. GNU coreutils and its tests are under the
  GPL, version 3 or later. BusyBox, util-linux and iproute2 are under version
  2.
- The test suites of GPL programs are fetched and never committed (D8,
  D42). The golden files hold answers of the programs, not their files
  (D25).
- The help texts of GPL programs stay out of a release build (D53).
- No applet ports code of a GNU program. The maintainer decided this on
  2026-12-06. Code to read and port comes from MIT and BSD projects: toybox
  (0BSD), u-root (BSD-3-Clause), uutils (MIT), musl (MIT) and FreeBSD. The
  GNU programs only give the answers to compare. The same holds for icdiff
  and Python, which are under the PSF license. `icdiff` is written from
  the behavior of icdiff, and not from its code (W133). The same holds for
  `shasum`, whose reference is under the license of Perl.
- `git` uses go-git and go-billy, under Apache-2.0 (D124). It has no code and no text
  of Git, which is under version 2 of the GPL.
- `nmap` takes nothing from Nmap, whose license hail cannot take (D93). Its names
  of ports are a copy of the registry of IANA, which is under CC0 1.0, in
  `applets/internal/services/iana` (W265).
- `lspci` and `lsusb` carry copies of `pci.ids` and `usb.ids`, under the 3-clause BSD
  license, in `applets/internal/sysdev/pciids` and `applets/internal/sysdev/usbids`.
  Each folder holds the license (D125).
- The applet awk runs a copy of GoAWK, under the MIT license, in
  `applets/awk/internal/goawk` (W137, D60).
  GNU programs only give the answers to compare.
- The applet `sed` holds a copy of Go.Sed, under the MIT license, in
  `applets/sed/internal/gosed`, with the license of Go.Sed in that folder
  (W138).
- `zstd` uses `github.com/klauspost/compress`, under the BSD license, and
  `brotli` uses `github.com/andybalholm/brotli`, under the MIT license
  (W203, W204).
- `applets/bc` has no code of GNU bc or of another bc (D77). The tool
  goyacc of `golang.org/x/tools`, under the BSD license, writes
  `applets/bc/grammar.go` from the grammar of hail.
- OpenSSH, ncompress, brotli, and zstd under its BSD option have licenses
  that let the author of an applet read the code. The applets for lz4 and
  lzip come from the documents of the format and from runs of the program,
  because those programs are under the GPL. The code of 7-Zip in C++ is
  under the LGPL and was not read.
- `gpgv` comes from RFC 4880, RFC 9580, the manual of GnuPG and runs of gpgv. GnuPG is
  under the GPL, and its code was not read (W290).
- `diff3`, `getconf`, `iconv`, `locale`, `gettext`, `ngettext`, `pv`, `ranlib` and `whereis` come from the
  manuals and the output of their references, which are under the GPL or the LGPL. Their code was not
  read. The tables of `iconv` come from the codecs of Python, which are made from the mappings of
  Unicode, and from `golang.org/x/text` (W327).
- `nm`, `size`, `readelf` and `inotifywait` come from the manuals and the output of their references, which are
  under the GPL, and from the documents of the formats. Their code was not read. entr is under the ISC license,
  and `applets/entr` follows its rules without a copy of its code (W337).
- `rsync` comes from the manual of rsync, and from what two of its programs send to each other. rsync is
  under version 3 of the GPL, and its code was not read. openrsync is under the ISC license. Its source and
  its description of the protocol were read for the versions 27 to 29, and no code comes from it. xxHash in
  `applets/internal/xxh` is written from its specification (W334).
- `tput`, `tset`, `tabs`, `tic`, `toe`, `infocmp` and `applets/internal/ttyset` follow the code of ncurses,
  and `internal/terminals` holds entries of its database (W325). ncurses is under a license of the
  MIT style. Each of these folders holds it in `LICENSE.ncurses`. The source of the database has no
  notice of its own. It says that its changes since 1996 are under the license of ncurses.
- Parts of `tset.c` of ncurses come from 4.4BSD, under the 3-clause BSD license of the University of
  California. `applets/tset` and `applets/internal/ttyset` hold that license in `LICENSE.bsd`.
  `internal/cmd/licenses` puts both texts into the `LICENSE` of a release (W267).
- `applets/zip/zipinfo.go` follows the texts of Info-ZIP, and names the
  license in `applets/zip/LICENSE.infozip` (W205).

## What the plan does not promise

- Byte-for-byte output in every locale. Locales other than C and UTF-8, and
  the order of glibc for `sort`, `join` and `comm` in them, come later or
  never. The signs in a number are the exception (D132).
- The same compressed bytes as a reference (D63).
- An `sshd` for a whole system. It serves the user that runs it, and no
  other user.
- A sandbox. An applet is trusted code in the shell. hail is never
  installed setuid, and `chroot` is not a jail.
- A smaller image than BusyBox. BusyBox is about 1 MB. hail with its applets
  is larger. The gain is bash and GNU behavior in one binary.
- The NSS modules of glibc, such as LDAP. Users and groups come from the
  files in `/etc`.

## Milestones

Each milestone ends with its tests passing under Go and under TinyGo on
Linux (rules 1 and 8 of AGENTS.md).

1. Decide. The maintainer answered most questions of the plan on
   2026-12-06 (D53, and the dates in D47, D48, D51 and D52). A maintainer
   confirms or changes the rest of D47 to D52 and answers the questions
   still open in PLAN.md. W80 makes the inventory of every command from the
   pinned releases.
2. Build what hail lacks: the package `applet` and the generator (W81),
   dispatch by identity and the fast path of `main` (W82), cancellation, the
   stop gate and the statuses of applets (W83), the new parts of `vfs`
   (W84), the changes to ox in its repository (W85), the main function as a
   package (W86), and the harness of the
   cases (W87).
3. Measure. W88 records the size, the time to start through a link, and the
   memory, with a first applet. No build has a limit of size for now.
4. Tier 1 (W90), which proves `yes | head -1`, Ctrl-C on `cat`, Ctrl-Z on
   `sleep`, `timeout 1 sleep 5`, and the golden cases on every system. Then
   the image in incus with its links (W89).
5. Tier 2: the text applets (W91), then the file applets (W92), then the
   engine of regular expressions and the applets that wait for it (W93).
6. Tier 3, one project at a time, in this order: `ls` (W94), `cp`, `mv` and
   `install` (W95), `sort` (W96), `date` and `touch -d` (W97), `grep` (W98),
   `find` and `xargs` (W99), the archivers (W100), the processes (W101),
   `ip` (W102), the wrappers and the other applets of tier 3 (W103), and
   `patch` (W106).
7. Large programs: `usql` first, then the others that a maintainer chooses, such
   as `iv`, `kubectl` and `podman-remote`, each as a copy of hail (W104). The standalone binaries (W107) and the fuzz targets (W108) come
   with each applet from milestone 4 on, and the fuzzing against GNU (W109)
   starts with tier 1.
8. A run of every case on every VM (W105, W212).
