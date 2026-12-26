# D93. nmap is a small scanner that takes nothing from Nmap

Status: Decided.

The maintainer asked for `nmap` on 2026-12-26 (W260). This decision says what
the applet does. The maintainer accepted it the same day, with the name `nmap`
for the command. W265 holds the work.

## What the license of Nmap says

Nmap 7.993 is under the Nmap Public Source License 0.95. Its section 3 counts a
program as derived when it includes source code of Nmap, or when it reads or
includes a data file of Nmap, such as `nmap-os-db`. Its section 7 gives no right
to the name of Nmap. The license also says that it does not control a program
that needs no right from it.

hail is under the MIT license. So the applet follows these rules:

1. No code, no table and no text of the help of Nmap comes in.
2. The applet reads no data file of Nmap, also when the system has them.
3. The help and `--version` say that this is the scanner of hail and not Nmap.
   No document of hail says that it is Nmap.

The options and the forms of the output are the same, because scripts read them.
The tests can run the Nmap of the system and compare.

## What is in

- The targets: names, addresses, prefixes and ranges, `-iL`, `--exclude`,
  `--excludefile`, `-6`, `-n` and `-R`.
- The search for hosts: `-sn`, `-sL` and `-Pn`. The applet sends an echo request
  through the part `Pinger` of the host, and connects to the ports 80 and 443. If
  the user cannot send ICMP, it only connects.
- The scan `-sT`, which connects to each port. It needs no root, and works on
  every system.
- The ports: `-p`, `-F`, `--top-ports`, `--exclude-ports` and `-r`.
- The pace: `-T0` to `-T5`, `--min-rate`, `--max-rate`, `--max-retries`,
  `--host-timeout`, `--scan-delay` and `--max-parallelism`.
- The output: the normal form, `-oN`, `-oG`, `-oX`, `-oA`, `--open`, `--reason`
  and `-v`.

As root, Nmap uses the scan `-sS`. The applet uses `-sT` for each user, and its
output names the scan that it did.

## What can come later

`-sU` works with a normal socket, but is slow. `-sS` needs a raw socket, and so
root. Windows gives no raw socket for TCP. W265 keeps both open.

## What is out

- The guess of the system and of versions (`-O`, `-sV`, `-A`). They need the data
  files of Nmap.
- The scripts (`-sC`, `--script`). They are programs in Lua, and rule 2 of D47
  keeps languages out.
- What hides or forges the source of a scan: `-D`, `-S`, `--spoof-mac`, `-sI`,
  `-b`, `-f`, `--badsum` and `--proxies`. An administrator does not need them for
  the own network.
- `-iR`, which scans hosts at random.

Each of these fails with a message that names the option.

## The names and the choice of the ports

The names come from `/etc/services`. When the system has no such file, they come
from a copy of the registry of IANA in hail. IANA and the IETF put their
registries under CC0. The registry has about 11,500 names, and they take 66 KB
when compressed. The names differ from those of Nmap at some ports: 8080 is
`http-alt`, and Nmap writes `http-proxy`.

Nmap scans its 1000 most common ports, from its own measurements. The applet
cannot use that list. It scans the ports below 1024 that have a name for TCP, 681
on Arch Linux, and a list of hail with common ports above 1023, such as 3306,
5432, 6379, 8080 and 8443. `-F` and `--top-ports` use an order of hail. So a scan
without `-p` can find other ports than Nmap. The help says this, and
`-p-` scans each port in both.

## Why

A connection scan answers the usual question: which hosts are up, and which ports
are open. It needs no right from the license of Nmap, and no root. The parts that
are out are most of the code of Nmap, and need its data.
