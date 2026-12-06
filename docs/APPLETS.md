# Applets

This document plans a build of hail for small images of embedded Linux. In
that build, one `hail` binary runs the standard commands, such as `cp`, `ls`
and `cat`, inside the shell, without a process for each. BusyBox does the
same in C. Nothing in this document is built yet. The decisions it proposes
are D47 to D52, and its work items are W80 to W105.

An applet is a command that hail holds in its own code and runs in the
process of the shell. A link is a file on the disk, such as `/usr/bin/cp`,
that is a symbolic link or a hard link to the `hail` binary. A guest is a
large Go program, such as `usql` or `kubectl`, that a build links into hail.

## What the maintainer asked for

The maintainer asked on 2026-12-06 for these properties:

1. hail gives the commands of GNU coreutils and of BusyBox that are fairly
   simple, and only where their output and their side effects can be the
   same as GNU for real use. An applet takes the same flags as the GNU
   command, so that a script written on a host works the same.
2. `--help` comes from ox, as for hail itself, with a text close to the text
   of the original command.
3. A command that interprets a language, such as awk, sed, perl or python,
   stays out. Its real binary goes into the image.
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
| Regular expressions | `=~` turns a POSIX ERE into the syntax of the package `regexp` of Go (`interp/regex.go`). It has no back references. | An engine for POSIX BRE and ERE with back references, for `grep`, `expr`, `csplit`, `nl` and `find -regex` (W93). |
| Text and time | `printf`, `test`, `echo` and `strftime` are in `interp`. The module `pattern` matches globs (D40). Locales C, UTF-8 and Big5 are known (D41). | These pieces as packages that an applet can import, outside `interp`. |
| Main | `main.go` is the package `main` at the root of the module. It reads the name of the binary for `bash`, `sh` and `rbash` (D19). | A fast path for the name of an applet, and a package that another module can import to build hail with guests (W86). |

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

### GNU coreutils

The reference is upstream GNU coreutils, built from source at a pinned
release (D51). A distribution can patch a command, as some patch `uname -p`
and `cut -c`, and the patch is not the reference.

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
| `logname`, `hostid` | 2 | They follow `getlogin` and `gethostid` of glibc: `/proc/self/loginuid`, `/etc/hostid` and the address of the host. |
| `env`, `timeout` | Wrapper | Without a program, `env` is tier 1. With one, both run the program through the dispatch of D48, so an applet runs in hail. `timeout` ends it with status 124. |
| `nice`, `nohup`, `chroot` | Wrapper | A priority, an ignored SIGHUP and a root directory belong to a process. The program runs through the starter with the attribute, even when it is an applet. |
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
| `id`, `groups` | 2 | Pure Go reads `/etc/passwd` and `/etc/group`. NSS modules, such as LDAP, are not read, and an embedded image rarely has them. |
| `stat`, `du`, `mktemp`, `shuf` | 2 | `stat` needs `statx` for the time of birth, and `stat -f` the statistics of a file system. `du` counts hard links once. `shuf` is random, so tests fix the source. |
| `df` | 3 | The mount table, bind mounts, `--output`, and the rounding of `-h`. |
| `ls`, `dir`, `vdir`, `dircolors` | 3 | Columns, quoting styles, colors, times, and `LS_COLORS`. The license of the database of `dircolors` needs a look before hail copies it. |
| `cp`, `mv`, `install` | 3 | Sparse files, reflinks, hard links, owners, times, extended attributes, `--backup`, the same file twice, and `mv` across file systems. `install -s` runs `strip`. |
| `sort` | 3 | Keys, numeric modes, stability, `-S` and temporary files. The order of glibc in a locale other than C has no copy in Go. `sort` starts with the C locale only, and says so. |
| `date` | 3 | The grammar of `-d`, the extensions of GNU to `strftime`, and the time zones. Names of months in locales other than C stay out at first. |
| `dd` | 3 | Blocks, short reads, conversions, `seek`, `status=progress`, and SIGUSR1. |
| `tail -f`, `tail -F` | 3 | Rotation, truncation, `--pid`, and inotify with polling as the fallback. |
| `stty` | 3 | The table of settings is long. `stty` changes the terminal, which the shell shares, as it does today. |
| `fmt`, `pr`, `ptx` | 3 | Each has an algorithm of layout that the output depends on. |
| `who`, `users`, `pinky`, `uptime` | Later | GNU reads utmp, or the sessions of systemd-logind in recent releases. An embedded image often has neither. `uptime` without the count of users is tier 2. |
| `chcon`, `runcon` | Out | SELinux, through libselinux. |
| `kill`, `hostname` | 2 | Not in coreutils on most systems. `kill` is a builtin. `hostname` follows the GNU inetutils program, which Arch Linux installs (D51). |

### BusyBox

The list comes from the page of BusyBox on 2026-12-06, which is older than
BusyBox 1.38.0. W80 makes the list again from the source of the pinned
release, and gives each new applet a tier. The commands of the table above
are not repeated.

| Commands | Tier | Reason |
| --- | --- | --- |
| `sh`, `ash`, `hush` | Out | hail is the shell. A link named `sh` starts hail as `sh` (D19). `ash` and `hush` are other shells. |
| `awk`, `sed`, `ed`, `vi`, `dc`, `man` | Out | Interpreters and editors, by rule 3 of the request. |
| `less`, `more` | Out | Pagers. The maintainer decided on 2026-12-06 that they stay out. |
| `patch` | 3 | The maintainer decided on 2026-12-06 that `patch` is an applet with the scope of toybox and BusyBox: unified diffs only. "patch" below lists what is in and what is out (W106). |
| `cmp`, `rev` | 1 | Byte streams. `rev` follows util-linux. |
| `grep`, `egrep`, `fgrep` | 3 | Needs the engine of W93, `-r`, context, binary files and the exit statuses. |
| `diff` | 3 | The same edits are not the same output. The choice among equal edits follows GNU diffutils. |
| `find`, `xargs` | 3 | `find` walks and evaluates a fixed expression. `-exec` and `xargs` run programs through the dispatch of D48. |
| `strings`, `hexdump`, `hd`, `xxd`, `uuencode`, `uudecode`, `dos2unix`, `unix2dos`, `tree`, `getopt`, `which`, `run-parts`, `mountpoint`, `flock`, `logger`, `mesg`, `cal` | 2 | Small programs with one reference each: binutils, util-linux, vim, sharutils, dos2unix, tree, debianutils or GNU which. `which` follows GNU which, which Arch Linux installs. D51 names the reference of each. |
| `gunzip`, `zcat`, `bunzip2`, `bzcat` | 2 | Go decompresses both formats, and the output is the same bytes. |
| `gzip` | 3 | The compressed bytes of Go differ from those of GNU gzip. A script that compares checksums of `.gz` files sees it. |
| `tar` | 3 | GNU tar formats, `--transform`, sparse files, and the safety of extraction. |
| `cpio`, `unzip`, `ar`, `bzip2`, `xz`, `unxz`, `lzma`, `unlzma`, `lzcat`, `lzop`, `uncompress` | Later | Each needs a format that Go does not have, or a pure Go module whose output is not yet compared. |
| `rpm`, `rpm2cpio`, `dpkg`, `dpkg-deb`, `makemime`, `reformime` | Out | Package managers and mail tools. |
| `ps`, `top`, `vmstat`, `watch` | 3 | `ps` has three syntaxes of options and many formats. `top` and `watch` draw the screen. |
| `pgrep`, `pkill`, `pidof`, `killall`, `free`, `fuser`, `sysctl`, `dmesg`, `lsmod`, `chattr`, `lsattr`, `ipcs`, `ipcrm`, `renice`, `clear`, `reset`, `time` | 2 | Each reads `/proc`, `/sys` or one system call, and has one format. `clear` and `reset` read terminfo. `time` is GNU time, which needs the use of resources of its program. |
| `setsid`, `chrt`, `taskset`, `ionice`, `setarch`, `linux32`, `linux64` | Wrapper | Each sets an attribute of a process for the program that it runs. |
| `ip`, `ipaddr`, `iplink`, `iproute`, `iprule`, `iptunnel` | 3 | Netlink in pure Go, and the output and `-json` of iproute2. It starts with `ip addr`, `ip link`, `ip route` and `ip neigh`. |
| `ping`, `ping6`, `nslookup`, `wget`, `nc` | Later | Each has its own output format and a network to test against. `nc` has two incompatible families, and follows openbsd-netcat, which Arch Linux installs. `ping` follows iputils (D51). |
| `ifconfig`, `route`, `arp`, `netstat`, `nameif` | Later | net-tools, which iproute2 replaced. |
| `blkid`, `findfs`, `losetup`, `lsblk`, `mount`, `umount` | Later | `mount` and `losetup` are simple system calls, and util-linux adds option parsing, `fstab` and helpers. `blkid` probes superblocks. |
| `init`, `linuxrc`, `runlevel`, `getty`, `login`, `su`, `sulogin`, `passwd`, `chpasswd`, `cryptpw`, `mkpasswd`, `adduser`, `addgroup`, `deluser`, `delgroup` | Out | Login, users and the first process. A fault there locks a system. |
| `crond`, `crontab`, `syslogd`, `klogd`, `logread`, `httpd`, `ftpd`, `telnetd`, `tftpd`, `dnsd`, `inetd`, `tcpsvd`, `udpsvd`, `udhcpc`, `udhcpd`, `dhcprelay`, `dumpleases`, `zcip`, `fakeidentd`, `lpd`, `acpid`, `inotifyd`, `watchdog`, `ifplugd` | Out | Daemons. They run once, for a long time, so the shell saves nothing. |
| `runsv`, `runsvdir`, `sv`, `svlogd`, `chpst`, `envdir`, `envuidgid`, `setuidgid`, `softlimit`, `start-stop-daemon` | Out | Supervisors of services. |
| `ifup`, `ifdown`, `ifenslave`, `brctl`, `vconfig`, `slattach`, `arping`, `traceroute`, `telnet`, `tftp`, `ftpget`, `ftpput`, `rdate`, `sendmail`, `popmaildir`, `lpq`, `lpr`, `microcom`, `chat`, `rx`, `pscan`, `ipcalc` | Out | Network clients and setup tools that are obsolete, rare, or differ between distributions. |
| `fdisk`, `mkfs.minix`, `mkfs.vfat`, `mkdosfs`, `mkswap`, `fsck`, `fsck.minix`, `swapon`, `swapoff`, `hdparm`, `pivot_root`, `switch_root`, `freeramdisk`, `fdflush`, `fdformat`, `raidautorun`, `rdev`, `volname`, `eject`, `mt`, `flash_lock`, `flash_unlock` | Out | They write disks or change the root of the system. |
| `insmod`, `rmmod`, `modprobe`, `depmod`, `mdev`, `devmem`, `hwclock`, `adjtimex`, `rtcwake`, `readprofile` | Out | Kernel modules, devices and clocks, as root. |
| `chvt`, `deallocvt`, `openvt`, `kbd_mode`, `loadfont`, `setfont`, `loadkmap`, `dumpkmap`, `setkeycodes`, `showkey`, `setconsole`, `setlogcons`, `fbset`, `fbsplash`, `beep`, `resize` | Out | The hardware of the console. |
| `script`, `scriptreplay`, `last`, `nmeter`, `killall5` | Later | A pseudo-terminal of their own, wtmp, or a format of BusyBox only. |
| `catv`, `length`, `usleep`, `fsync`, `pipe_progress`, `ttysize` | Out | Commands of BusyBox only. A script for a host does not use them. |

### patch

The maintainer decided on 2026-12-06 that `patch` is an applet, with a
scope similar to the `patch` of toybox and of BusyBox. On that date, both
read only unified diffs. The `patch` of BusyBox is a port of the `patch` of
toybox. Inside that scope, the applet gives what GNU patch 2.8 gives, as
D51 holds for every applet: its messages, its files and its statuses.

The input that is in:

- A unified diff, as `diff -u` and `git diff` write it, with any text before
  and between the files, such as the header of a mail.
- A file that the diff compares with `/dev/null`, which the applet creates
  or removes. Both toybox and BusyBox do this.
- Lines that end in CR and LF.

The input that is out: context diffs, normal diffs, ed scripts, the
extended headers of git for a rename, a copy, a mode or a binary file, and
`-D` with `#ifdef`. Neither toybox nor BusyBox reads them. GNU patch
applies a context or a normal diff, so there the applet differs from GNU. It
applies no hunk, names the format that it does not read, and ends with
status 2, as GNU patch ends for trouble.

The flags that are in are the union of the flags of toybox and of BusyBox,
with the meaning that GNU gives them:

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

These flags of GNU patch are out for now, because neither toybox nor
BusyBox has them: `-b`, `-o`, `-r`, `-B`, `-V`, `-z`, `-Y`, `-t`, `-T`,
`-Z`, `-e`, `-n`, `-c`, `--merge`, `--posix` and `--set-time`. W106 can
add one when a case needs it.

## How hail finds an applet

D48 holds the rules. They follow the idea of the maintainer, with the
details that the models and the code added.

1. The order of the search stays as in bash: a function, then a builtin,
   then a file. An applet is not a builtin. `type cp`, `command -v cp`,
   `type -t cp` and `hash` show what they show for any file, such as
   `/usr/bin/cp`.
2. When the search finds a file, or a command names a path such as
   `/bin/cp`, hail compares that file with its own binary. The identity of a
   file is its device and inode, as `os.SameFile` compares them, so a chain
   of symbolic links and a hard link both match. The text of a link does not
   decide. hail records its own identity once at start-up, from
   `/proc/self/exe` on Linux and `os.Executable` elsewhere.
3. If the file is hail and the last element of its name is an applet of
   this build, hail runs the applet in its own process. A link to hail with
   any other name runs as a program.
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
   such a mode behind a setting that is off by default: the option
   `applet_fallback` of `shopt`. When it is on, an applet of this build runs
   when the search finds no file of its name. `config.yaml` can turn it on
   for an interactive shell, and a script turns it on with
   `shopt -s applet_fallback`.
7. A build that cannot start a process, such as the WebAssembly builds, has
   no binary to compare with. It starts with `applet_fallback` on.
8. `exec cp` replaces the shell with a copy of hail named `cp`, as it
   replaces the shell with any program.

A wrapper runs its program through the same dispatch. `env cp`, `timeout 5
cp`, `xargs rm` and `find -exec rm {} +` run the applet in hail. `nice cp`,
`nohup cp`, `chroot / cp` and `setsid cp` start a real process, because the
attribute belongs to a process. Their program is then a copy of hail named
`cp`.

### When another program runs a link

`make`, `git` or a GNU `xargs` that runs `/usr/bin/cp` starts hail with
`argv[0]` set to `cp`. The main function of hail does three things in this
order:

1. It runs the starter if the arguments ask for one, as today.
2. If the name of the binary is an applet, it runs that applet as a whole
   process, with the real directory, environment and descriptors, and none
   of the start-up of the shell. If the applet ends by a signal, such as
   SIGPIPE, hail ends itself with that signal, so that its parent sees what
   it sees from GNU `cp`.
3. Otherwise it starts the shell, as today.

The build holds the list of every applet that the project knows, not only
those of the build. A name of that list that this build lacks fails with a
message and status 127. Without that list, a link named `cp` to a build
without `cp` starts a shell, which reads the file `a` of `cp a b` as a
script.

A form that names the applet in the arguments, as `busybox cp` does, helps
tests and systems without links. The command line of hail is the command
line of bash, so `hail cp` runs a script named `cp`. The maintainer accepted
`hail --applet=cp` on 2026-12-06. bash has no option of that name.

The options `applet_fallback` and `applet_process` of `shopt` exist only in
a build that holds an applet. So `shopt` in any other build lists what bash
lists.

### Windows and the other systems

Windows has hard links, and few programs follow a symbolic link to an
executable. A hard link `cp.exe` to `hail.exe` matches by `os.SameFile`. A
copy does not match, and runs as a program. The embedded image is Linux, so
Windows and macOS are places to test the applets, and not targets of the
image.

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

A test in the style of `agents_test.go` finds these calls in the packages of
the applets. A goroutine that an applet starts ends before the applet
returns. A panic in an applet is caught where hail called it. hail prints
the panic and its stack on the standard error and sets the status to 134, as
for a program that ended by SIGABRT. A fault of the runtime, such as an end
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
- A job of an applet gets a keeper when a job of a program gets one (D29).
  The keeper gives the job a real process ID and a process group, and passes
  each signal on to hail.
- SIGTSTP and SIGSTOP stop an applet at its next read, write or sleep. Every
  read, write and sleep of an applet passes through hail, so a gate there
  holds the applet until SIGCONT, `fg` or `bg`. A goroutine cannot be
  stopped in another way.
- An applet in a construct that needs a real process, by the rules of D6,
  runs as a copy of hail with the name of the applet.

### Memory

An applet shares the heap of the shell. A runaway `sort` or a bug fills the
memory of the shell, and on an embedded system the kernel then ends the
shell. Applets bound their buffers. `sort` writes temporary files past its
buffer, as GNU `sort` does. The option `applet_process` of `shopt` turns
off the run in the process, so that each applet runs as a copy of hail. It
is off by default. Under TinyGo each goroutine has a stack of 8 MB (D28), and W88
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
	Net    Net    // netlink and sockets, for ip and ping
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
  the reference on its first line, such as `cp (GNU coreutils) 9.12`. Some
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

Each file of `applets/all` has a line such as `//go:build applet_cp ||
applets`. So `-tags applet_cp,applet_ls` builds two applets, and `-tags
applets` builds every applet of tiers 1 to 3 that its milestone finished. Go
has no tag that implies another, so the generator writes the `||`. An applet
of tier "Later" or "Out" has no tag. `internal/cmd/appletgen` is the
generator. It joins the tools of rule 13 of AGENTS.md, and rules 4, 12 and
14 do not apply to it.

A guest has the tag `guest_<name>`, and `-tags guests` builds them all. A
guest brings large modules, such as those of Kubernetes. `go mod tidy`
reads every tag, so a module that a tagged file of hail imports goes into
the `go.mod` and `go.sum` of hail. So the guests live in a module of their own,
`github.com/xo/hail/full`, with its own `go.mod`. That module builds the
full binary. It needs the shell as a package that it can import, so the
main function of hail moves into a package, and `main.go` at the root calls
it (W86). D40 made `pattern` a module for a similar reason.

## Guests: usql, iv, kubectl and podman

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

So a guest runs as a copy of hail with the name of the guest, by default.
That process gets the real environment and directory from the starter, so
the code of the guest sees what it expects. The image saves the disk of a
second Go runtime and of the modules that hail and the guest share. It does
not save the start of a process. The front end of ox is still worth it for
completion and for help in the style of hail.

A guest runs in the process of the shell only after an audit (W104) shows
that its whole path takes the environment, the directory and the files from
its invocation, has no global state, and ends when its context ends. `usql`
is an `xo` program, so its own repository can make it such a guest.

`iv` is the sister project `github.com/kenshaw/iv`, a command line image
viewer that draws in the terminal with the Kitty, iTerm or Sixel graphics
protocol. Its own repository and its own agents maintain it. `iv` parses its
command line with ox already, so it needs no new front end. By default `iv`
is cgo code, because its `blitz` decoder is. With the tag `noblitz`, or with
cgo off, it builds in pure Go, without the decoder that draws Markdown, HTML
and web pages. So the module `full` builds `iv` with the tag `noblitz`.
Its command package calls `os/signal` for animated playback, so `iv` runs
as a copy of hail until an audit in its own repository says otherwise.

W88 measures the size that each guest adds: the size of the stripped build
with the guest, less the size without it, for Go and for TinyGo. Modules that
two guests share count once, so W88 also measures the full build. The
maintainer decided on 2026-12-06 that no build has a limit of size for
now.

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
- An incus container with an image built for embedded use runs real
  programs over the links: `make`, `git`, a GNU `xargs` and the external
  suites of D42 (W89). The image holds hail, its links, and the real `sed`
  and `awk`.
- The VMs of docs/VMS.md run the golden cases on FreeBSD, NetBSD, macOS and
  Windows. A case that needs a part that a system lacks, such as `chown` on
  Windows, says so in the case, and is skipped there. No OpenBSD VM exists
  yet, and W105 adds one.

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
  GNU programs only give the answers to compare.

## What the plan does not promise

- Byte-for-byte output in every locale. Locales other than C and UTF-8, and
  the order of glibc for `sort`, `join` and `comm` in them, come later or
  never.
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
   package and the module of the full build (W86), and the harness of the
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
7. Guests: `usql` first, then the others that question 6 of PLAN.md names
   (W104).
8. The VM for OpenBSD (W105), and a run of every case on every VM.
