# D125. hail carries the names of devices for a system with no list

Status: Decided.

`lspci` and `lsusb` show the names of vendors and devices, which come from the lists
`pci.ids` and `usb.ids`. A full system with Linux has both. macOS, Windows, the BSD
systems and small images of Linux often have none, and the applets showed only numbers
there. The maintainer decided on 2026-12-27 that hail carries a copy of both lists for
such a system.

## The rules

1. The option `-i` of `lspci` names a list. When hail cannot read it, `lspci` shows
   numbers, as pciutils does.
2. Without `-i`, the list of the system comes first, because it can be newer. A file
   with no name in it does not count.
3. When the system has no list, the applet uses the copy in hail.

`lspci -n` without `-v` reads no list. hail unpacks a copy only when one of the two
applets needs it, so no other command pays time for it. On a loaded host, the copy added
about 20 ms to a run of `lspci`, and about 10 ms to a run of `lsusb`.

## The source and the license

`internal/cmd/deviceids` fetches the lists from the PCI ID Project
(<https://pci-ids.ucw.cz/v2.2/pci.ids>) and the USB ID Repository
(<https://usb-ids.gowdy.us/usb.ids>). <http://www.linux-usb.org> has the same `usb.ids`,
but its certificate had expired on 2026-12-27. The command checks the size, the version,
the date, the form of each line, the characters and the number of vendors and devices. A
list that fails stops it, and then it writes nothing.

Both projects give their list under the GPL, version 2 or later, or the 3-clause BSD
license. hail takes the BSD license. Each copy is in a package of its own, with the
license beside it, and `internal/cmd/licenses` puts both into the file `LICENSE` of a
release. The header of `pci.ids` names the holders of the copyright. `usb.ids` names none,
so its notice is the one that the documentation of Qt WebEngine gives for this list.

## The form

The copy holds no comments. It leaves out the parts of `usb.ids` that `lsusb` does not
read: `BIAS`, `HUT`, `L`, `PHY` and `R`. `internal/idlist` splits a list into its numbers
and its names, and writes each number as the difference to the one before. gzip then packs
both. In bytes, for the lists of 2026-12-25:

| | `pci.ids` | `usb.ids` | Both |
| --- | --- | --- | --- |
| The file of the project, with gzip | 379,967 | 255,013 | 634,980 |
| The copy in hail | 304,328 | 200,664 | 504,992 |
| The same form with zstd | 266,198 | 180,389 | 446,587 |
| The same form with xz | 251,172 | 172,048 | 423,220 |

hail uses gzip. `lspci` and `lsusb` have a reader of gzip already, for the lists of the
system. xz would save 82 kB in hail. But `lspci` and `lsusb` as programs of their own would
also need a reader of xz.

`lspci` holds only `pci.ids`, and `lsusb` only `usb.ids`. No other program of its own
grows. The browser build has neither applet, so it has no list.

The copy is as old as the binary. So a release takes the newest lists (CONTRIBUTING.md).
