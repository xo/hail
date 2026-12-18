# Applets

This document plans a build of hail for small images of embedded Linux. In
that build, one `hail` binary runs the standard commands, such as `cp`, `ls`
and `cat`, inside the shell, without a process for each. BusyBox does the
same in C. Nothing in this document is built yet. The decisions it proposes
are D47 to D52, and its work items are W80 to W105.

The maintainer decided on 2026-12-06 that TinyGo builds the release for
embedded use. hail and every applet also build with Go, by rule 1 of
AGENTS.md, and every build and test by TinyGo passes `-stack-size=8MB`
(D28).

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
| Regular expressions | On 2026-12-06, `=~` turned a POSIX ERE into the syntax of the package `regexp` of Go (`interp/regex.go`), with no back references. The package `regex` of W93 now gives POSIX BRE and ERE with back references to `=~` and to the applets. | An engine for POSIX BRE and ERE with back references, for `grep`, `expr`, `csplit`, `nl` and `find -regex` (W93). |
| Text and time | `printf`, `test`, `echo` and `strftime` are in `interp`. The module `pattern` matches globs (D40). Locales C, UTF-8 and Big5 are known (D41). | These pieces as packages that an applet can import, outside `interp`. |
| Main | `main.go` at the root of the module calls `app.Main`. The package `app` reads the name of the binary for `bash`, `sh` and `rbash` (D19), and another module can import it to build hail with guests (W86). | A fast path for the name of an applet. |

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

### The pinned releases

W80 made the list of candidates on 2026-12-06 from these releases.
`contrib/fetch-applet-sources.sh` fetches them outside the repository, and
checks the SHA-256 sum of each archive:

| Release | Names | Use |
| --- | --- | --- |
| GNU coreutils 9.12 | 109 | The programs of `build-aux/gen-lists-of-programs.sh`, without `libstdbuf.so`, and with `install` for `ginstall`. The reference of most applets, and its tests. |
| BusyBox 1.38.0 | 440 | The first argument of each `APPLET` macro in the lines `//applet:` of the sources. Its tests. |
| toybox 0.8.15 | | Its tests, under the 0BSD license, and the code to read for `patch` (W106). |
| icdiff 2.0.10 | | The reference of `icdiff` and `git-icdiff`, run by Python 3.14, and the cases of its `test.sh` (D51, W133). |

The two lists share 93 names, so 456 names are candidates.
[applets/manifest.yaml](../applets/manifest.yaml) gives each one its tier,
its reason, its reference and its suites. On 2026-12-06 it held 43 names of
tier 1, 77 of tier 2, 35 of tier 3, 15 wrappers, 7 builtins, 55 for later,
and 224 out. Later that day the maintainer moved `uuencode`, `uudecode` and
`iptunnel` to later, because few systems use them now. Where two programs of a command are common, the reference is
the program that Arch Linux installs (D51). So four programs of coreutils
follow another reference, because Arch installs another program under
their names: `groups` follows shadow, `hostname` GNU inetutils, `kill`
util-linux, and `uptime` procps-ng. The maintainer added `file` later that day, in
the list `other` of names that neither release has (W120). On 2026-12-11
the maintainer added `icdiff` and `git-icdiff` to that list (D51, W133).
`applets/manifest_test.go`
fails on a name of either release with no row, when the variables
`HAIL_COREUTILS_SRC` and `HAIL_BUSYBOX_SRC` name the fetched sources.

The tables below group the names. Where a table and the manifest differ,
the manifest holds the current state.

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
| `id`, `groups` | 2 | Pure Go reads `/etc/passwd` and `/etc/group`. NSS modules, such as LDAP, are not read, and an embedded image rarely has them. |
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
| `who`, `users`, `pinky`, `uptime` | Later | GNU reads utmp, or the sessions of systemd-logind in recent releases. An embedded image often has neither. `uptime` without the count of users is tier 2. |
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
| `patch` | 3 | The maintainer decided on 2026-12-06 that `patch` is an applet with the scope of toybox and BusyBox: unified diffs only. "patch" below lists what is in and what is out (W106). |
| `cmp`, `rev` | 1 | Byte streams. `rev` follows util-linux. |
| `grep`, `egrep`, `fgrep` | 3 | Needs the engine of W93, `-r`, context, binary files and the exit statuses. |
| `diff` | 3 | The same edits are not the same output. The choice among equal edits follows GNU diffutils. |
| `find`, `xargs` | 3 | `find` walks and evaluates a fixed expression. `-exec` and `xargs` run programs through the dispatch of D48. |
| `strings`, `hexdump`, `hd`, `xxd`, `dos2unix`, `unix2dos`, `tree`, `getopt`, `which`, `run-parts`, `mountpoint`, `flock`, `logger`, `mesg`, `cal` | 2 | Small programs with one reference each: binutils, util-linux, vim, dos2unix, tree, debianutils or GNU which. `which` follows GNU which, which Arch Linux installs. D51 names the reference of each. |
| `gunzip`, `zcat`, `bunzip2`, `bzcat` | 2 | Go decompresses both formats, and the output is the same bytes. |
| `gzip` | 3 | The compressed bytes of Go differ from those of GNU gzip. A script that compares checksums of `.gz` files sees it. |
| `tar` | 3 | GNU tar formats, `--transform`, sparse files, and the safety of extraction. |
| `cpio`, `unzip`, `ar`, `bzip2`, `xz`, `unxz`, `lzma`, `unlzma`, `lzcat`, `lzop`, `uncompress` | Later | Each needs a format that Go does not have, or a pure Go module whose output is not yet compared. |
| `rpm`, `rpm2cpio`, `dpkg`, `dpkg-deb`, `makemime`, `reformime` | Out | Package managers and mail tools. |
| `ps`, `top`, `vmstat`, `watch` | 3 | `ps` has three syntaxes of options and many formats. `top` and `watch` draw the screen. |
| `pgrep`, `pkill`, `pidof`, `killall`, `free`, `fuser`, `sysctl`, `dmesg`, `lsmod`, `chattr`, `lsattr`, `ipcs`, `ipcrm`, `renice`, `clear`, `reset`, `time` | 2 | Each reads `/proc`, `/sys` or one system call, and has one format. `clear` and `reset` read terminfo. `time` is GNU time, which needs the use of resources of its program. |
| `setsid`, `chrt`, `taskset`, `ionice`, `setarch`, `linux32`, `linux64` | Wrapper | Each sets an attribute of a process for the program that it runs. |
| `ip`, `ipaddr`, `iplink`, `iproute`, `iprule` | 3 | Netlink in pure Go, and the output and `-json` of iproute2. It starts with `ip addr`, `ip link`, `ip route` and `ip neigh`. On macOS and the BSD systems it reads the routing socket, and shows these four without changes (W148). |
| `ping`, `ping6`, `nslookup`, `wget`, `nc` | Later | Each has its own output format and a network to test against. `nc` has two incompatible families, and follows openbsd-netcat, which Arch Linux installs. `ping` follows iputils (D51). |
| `ifconfig`, `route`, `arp`, `netstat`, `nameif`, `iptunnel` | Later | net-tools, which iproute2 replaced. |
| `uuencode`, `uudecode` | Later | Few systems use them now. |
| `blkid`, `findfs`, `losetup`, `lsblk`, `mount`, `umount` | Later | `mount` and `losetup` are simple system calls, and util-linux adds option parsing, `fstab` and helpers. `blkid` probes superblocks. |
| `init`, `linuxrc`, `runlevel`, `getty`, `login`, `su`, `sulogin`, `passwd`, `chpasswd`, `cryptpw`, `mkpasswd`, `adduser`, `addgroup`, `deluser`, `delgroup` | Out | Login, users and the first process. A fault there locks a system. |
| `crond`, `crontab`, `syslogd`, `klogd`, `logread`, `httpd`, `ftpd`, `telnetd`, `tftpd`, `dnsd`, `inetd`, `tcpsvd`, `udpsvd`, `udhcpc`, `udhcpd`, `dhcprelay`, `dumpleases`, `zcip`, `fakeidentd`, `lpd`, `acpid`, `inotifyd`, `watchdog`, `ifplugd` | Out | Daemons. They run once, for a long time, so the shell saves nothing. |
| `runsv`, `runsvdir`, `sv`, `svlogd`, `chpst`, `envdir`, `envuidgid`, `setuidgid`, `softlimit`, `start-stop-daemon` | Out | Supervisors of services. |
| `ifup`, `ifdown`, `ifenslave`, `brctl`, `vconfig`, `slattach`, `arping`, `traceroute`, `telnet`, `tftp`, `ftpget`, `ftpput`, `rdate`, `sendmail`, `popmaildir`, `lpq`, `lpr`, `microcom`, `chat`, `rx`, `pscan`, `ipcalc` | Out | Network clients and setup tools that are obsolete, rare, or differ between distributions. |
| `fdisk`, `mkfs.minix`, `mkfs.vfat`, `mkdosfs`, `mkswap`, `fsck`, `fsck.minix`, `swapon`, `swapoff`, `hdparm`, `pivot_root`, `switch_root`, `freeramdisk`, `fdflush`, `fdformat`, `raidautorun`, `rdev`, `volname`, `eject`, `mt`, `flash_lock`, `flash_unlock` | Out | They write disks or change the root of the system. |
| `insmod`, `rmmod`, `modprobe`, `depmod`, `mdev`, `devmem`, `hwclock`, `adjtimex`, `rtcwake`, `readprofile` | Out | Kernel modules, devices and clocks, as root. |
| `chvt`, `deallocvt`, `openvt`, `kbd_mode`, `loadfont`, `setfont`, `loadkmap`, `dumpkmap`, `setkeycodes`, `showkey`, `setconsole`, `setlogcons`, `fbset`, `fbsplash`, `beep`, `resize` | Out | The hardware of the console. |
| `script`, `scriptreplay`, `last` | Later | A pseudo-terminal of their own, or wtmp. |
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
| `nsenter` | Later | `setns` fails in a process with more than one thread, and Go has no `setns` between the fork and `execve` (D57). |
| `add-shell`, `remove-shell` | Later | They edit `/etc/shells`, a file of the system, as debianutils does. |
| `getfattr`, `setfattr` | Later | Extended attributes, which W84 adds to vfs. The format of the attr package. |
| `iostat`, `mpstat` | Later | The formats of sysstat, and the statistics of the kernel over time. |
| `lsof` | Later | Many formats, and every kind of open file in `/proc`. |
| `lspci`, `lsscsi`, `lsusb` | Later | The names of devices come from databases of IDs that the image does not hold. |
| `lzopcat`, `unlzop`, `xzcat` | Later | Each needs a format that Go does not have, as for `lzop` and `xz`. |
| `netcat` | Later | The same program as `nc`, which follows openbsd-netcat (D51). |
| `pstree` | Later | The tree of processes, drawn with the characters of the terminal, as psmisc does. |
| `rfkill` | Later | Radio devices, with the format of util-linux. |
| `tc` | Later | Traffic control of iproute2, a large language of options. |
| `ts` | Later | The `ts` of moreutils, with formats of time. |
| `w` | Later | utmp and `/proc`, with the format of procps-ng. |
| `wall` | Later | It writes to the terminals of other users. |
| `whois` | Later | A network client with its own format, as the whois package gives it. |
| `[[` | Out | A keyword of bash, which the parser of hail reads. It is not a command. |
| `ascii`, `crc32`, `fatattr`, `makedevs`, `minips`, `smemcap`, `ssl_client`, `ssl_server`, `unit`, `nuke`, `mim` | Out | Commands of BusyBox only, or its helpers. A script for a host does not use them. |
| `bash` | Out | hail is the shell. A link named `bash` starts hail as `bash` (D19). |
| `bc` | Out | An interpreter of a language, by rule 3 of the request. |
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

### file

The maintainer decided on 2026-12-06 that `file` is an applet, built on
`github.com/xo/magic`. That module is a pure Go port of libmagic 5.48, the
library of `file`, with the rules of `file` compiled in. Its own repository
and the peer session `magic` maintain it. A change that the applet needs in
it goes to that repository, by rule 7 of AGENTS.md. The reference is file
5.48, under the BSD license, and the applet gives its messages, flags and
statuses (W120). On 2026-12-10 the maintainer moved the reference to file
at commit 43504829, after 5.48, which magic v0.10.3 follows (D51). On
2026-12-15 it moved to commit 10b79dc6, which magic v0.10.4 follows.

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
read a stream in bounded memory (W121).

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

### icdiff

The maintainer decided on 2026-12-11 that `icdiff` is an applet. It is the
icdiff of Jeff Kaufman, which shows two files side by side in color (W133).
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

### awk

The maintainer decided on 2026-12-12 that `awk` is an applet that runs
GoAWK, and that it does not have to give every answer of GNU awk (W137).
This changes rule 3 of the request for `awk`. GoAWK is an interpreter of
AWK in pure Go by Ben Hoyt, under the MIT license. The maintainer decided
on 2026-12-18 that hail keeps a copy of its code, in
`applets/awk/internal/goawk`, and follows its commits (D60, W146). The copy
is at v1.33.0, with the hook `Config.Exec` that hail offered to GoAWK.
`appletvet` checks the copy as a part of the applet. The cases compare the
applet with GNU awk 5.4.1, the `awk` of Arch Linux.

The applet takes `-F`, `-f` and `-v` of POSIX, with their long names of
GNU awk. It also takes `-e`, `-k` (`--csv`), `--help` and `--version`.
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
   such a mode behind a setting that is off by default: the option
   `applet_fallback` of `shopt`. When it is on, an applet of this build runs
   when the search finds no file of its name. `config.yaml` can turn it on
   for an interactive shell, and a script turns it on with
   `shopt -s applet_fallback`.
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
	Net    Net    // netlink, the routing socket and sockets, for ip and ping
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
| `applets/cmd/<name>` | The `main.go` of the standalone binary of each applet, which the generator writes (D54). |

The folders `cmd`, `all` and `internal` under `applets/` are not applets. A
test or a generator that takes each folder under `applets/` as an applet
skips those three. No applet and no family of applets has one of those
names. The entry point of the standalone binaries stays in the package
`applet`, as in `applet.Main(cp.Command)`.

Each file of `applets/all` has a line such as `//go:build applet_cp ||
applets`. So `-tags applet_cp,applet_ls` builds two applets, and `-tags
applets` builds every applet of tiers 1 to 3 that its milestone finished. Go
has no tag that implies another, so the generator writes the `||`. An applet
of tier "Later" or "Out" has no tag. `internal/cmd/appletgen` is the
generator.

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
field too, such as `uptime`, `w` and `mount`. Its tag adds only the command
that fails. It joins the tools of rule 13 of AGENTS.md, and rules 4, 12 and
14 do not apply to it.

A guest has the tag `guest_<name>`, and `-tags guests` builds them all. A
guest brings large modules, such as those of Kubernetes. `go mod tidy`
reads every tag, so a module that a tagged file of hail imports goes into
the `go.mod` and `go.sum` of hail. So the guests live in a module of their own,
`github.com/xo/hail/full`, with its own `go.mod`. That module builds the
full binary. It needs the shell as a package that it can import, so the
main function of hail moved into the package `app`, and `main.go` at the
root calls it (W86). D40 made `pattern` a module for a similar reason.

A module that builds hail with a guest calls `app.Main` with
`app.WithApplets`. A command that the project does not know as an applet
becomes known as a guest: the shell runs it as a job of its own, and as a
copy of hail where hail can start a process (D52). In the browser build,
`app.WithFiles` gives the files of the page.

### Standalone binaries

The maintainer asked on 2026-12-06 that each applet also builds as a
standalone binary, from its own equivalent of `main.go` at
`applets/cmd/<name>`. D54 proposes the rules:

- Each `main.go` is a few lines that call one shared entry point, such as
  `applet.Main(cp.Command)`. Step 1 of "When another program runs a link"
  calls the same function, so the standalone binary and a link to hail
  give the same answers.
- `internal/cmd/appletgen` writes the files from the manifest. A test fails
  when a file differs from what the generator writes.
- Each name has its own directory. `applets/cmd/ls`, `applets/cmd/dir` and
  `applets/cmd/vdir` each call the family `ls` under their own name. `[`
  cannot be a directory of a Go import path, so the binary `test` answers
  as `[` when its `argv[0]` is `[`.
- A standalone binary imports its applet package directly and needs no
  build tag. The tags of D50 stay for the binary of hail.
- A standalone binary is part of hail, so rules 1, 2, 4, 12 and 14 of
  AGENTS.md apply to it, and it builds and is tested with Go and TinyGo.
  It holds no shell and no starter, and reads no option of hail.
- It does not change D48. A standalone `cp` on `PATH` is not hail, so hail
  starts it as an external program.

A standalone binary also gives the size of each applet alone for W88. W107
holds the work.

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

So a guest always runs as a copy of hail with the name of the guest, and
never in the process of the shell. The maintainer decided this on
2026-12-06 (D52).
That process gets the real environment and directory from the starter, so
the code of the guest sees what it expects. The image saves the disk of a
second Go runtime and of the modules that hail and the guest share. It does
not save the start of a process. The front end of ox is still worth it for
completion and for help in the style of hail.

`iv` is the sister project `github.com/kenshaw/iv`, a command line image
viewer that draws in the terminal with the Kitty, iTerm or Sixel graphics
protocol. Its own repository and its own agents maintain it. `iv` parses its
command line with ox already, so it needs no new front end. By default `iv`
is cgo code, because its `blitz` decoder is. With the tag `noblitz`, or with
cgo off, it builds in pure Go, without the decoder that draws Markdown, HTML
and web pages. So the module `full` builds `iv` with the tag `noblitz`.
Its command package calls `os/signal` for animated playback, which works
in a copy of hail as it works in the binary of `iv`.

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
- An incus container with an image built by TinyGo for embedded use runs real
  programs over the links: `make`, `git`, a GNU `xargs` and the external
  suites of D42 (W89). The image holds hail, its links, and the real `sed`
  and `awk`.
- The VMs of docs/VMS.md run the golden cases on FreeBSD, NetBSD, macOS and
  Windows. A case that needs a part that a system lacks, such as `chown` on
  Windows, says so in the case, and is skipped there. No OpenBSD VM exists
  yet, and W105 adds one.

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
  locale and a UTF-8 locale, and no other.
- The time zone, from `TZ` or `/etc/localtime`, through vfs. When vfs has
  no file for a zone name, the applet takes the zone from the database
  that Go builds into the binary, `time/tzdata`. The maintainer decided
  this on 2026-12-07, for Windows and for containers without zone files.
  It adds about 400 KB to a binary.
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
| Guests | The `init` of a package of `kubectl` runs when the full binary runs as `cp` | An audit of `init`, or a binary of its own (D52). |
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
  the behavior of icdiff, and not from its code (W133).
- The applet awk runs a copy of GoAWK, under the MIT license, in
  `applets/awk/internal/goawk` (W137, D60).
  GNU programs only give the answers to compare.
- The applet `sed` holds a copy of Go.Sed, under the MIT license, in
  `applets/sed/internal/gosed`, with the license of Go.Sed in that folder
  (W138).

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
7. Guests: `usql` first, then the others that a maintainer chooses, such
   as `iv`, `kubectl` and `podman-remote`, each as a copy of hail (W104). The standalone binaries (W107) and the fuzz targets (W108) come
   with each applet from milestone 4 on, and the fuzzing against GNU (W109)
   starts with tier 1.
8. The VM for OpenBSD (W105), and a run of every case on every VM.
