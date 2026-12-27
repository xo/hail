package lsscsi

import (
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/xo/hail/vfs"
)

// node is a device file: its kind and the numbers of its device, such as
// "8:0".
type node struct {
	char bool
	dev  string
}

// maxNodes bounds the number of files in a folder of /dev.
const maxNodes = 1 << 16

// node returns the name of the device file of the folder dir of sysfs, and
// the numbers of the device. With -k the name is the one that the kernel
// gives. Otherwise it is that of the file in /dev with the same numbers.
func (l *lister) node(dir string) (name, dev string) {
	dev, ok := l.sys.Text(dir + "/dev")
	if !ok {
		return "-", ""
	}
	real := l.sys.Real(dir)
	if l.kernel {
		return "/dev/" + path.Base(real), dev
	}
	if l.nodes == nil {
		l.nodes = l.readNodes()
	}
	// Only the folder of a block device has "block" above it, other than that
	// of a namespace of NVMe, such as nvme0n1. Its controller nvme0 is a
	// character device.
	_, rest, nvme := numberAfter(path.Base(real), "nvme")
	char := path.Base(path.Dir(real)) != "block" && (!nvme || rest == "")
	if name, ok := l.nodes[node{char, dev}]; ok {
		return "/dev/" + name, dev
	}
	return "-", dev
}

// readNodes reads the device files of /dev.
func (l *lister) readNodes() map[node]string {
	nodes := make(map[node]string)
	names, _ := l.dev.Names("/dev")
	for _, name := range names[:min(len(names), maxNodes)] {
		fi, err := l.dev.Inv.Lstat("/dev/" + name)
		if err != nil || fi.Mode()&fs.ModeDevice == 0 {
			continue
		}
		dev, ok := deviceNumbers(fi)
		if !ok {
			continue
		}
		n := node{fi.Mode()&fs.ModeCharDevice != 0, dev}
		if _, ok := nodes[n]; !ok {
			nodes[n] = name
		}
	}
	return nodes
}

// deviceNumbers returns the numbers of the device of a device file, as Linux
// packs them.
func deviceNumbers(fi fs.FileInfo) (string, bool) {
	st, ok := vfs.StatOf(fi)
	if !ok {
		return "", false
	}
	major := st.Rdev>>8&0xfff | st.Rdev>>32&^0xfff
	minor := st.Rdev&0xff | st.Rdev>>12&^0xff
	return strconv.FormatUint(major, 10) + ":" + strconv.FormatUint(minor, 10), true
}

// byID is the folder of the links that udev makes to the disks.
const byID = "/dev/disk/by-id"

// idKinds holds the kinds of identifiers of a disk after "scsi-", the best
// one first.
const idKinds = "328S10"

// idLink returns the identifier in /dev/disk/by-id of the disk of d, or "".
func (l *lister) idLink(d *device) string {
	if d.block == "" {
		return ""
	}
	dev, ok := l.sys.Text(d.block + "/dev")
	if !ok {
		return ""
	}
	if s := l.idOf(dev); s != "" {
		return s
	}
	// A disk that is a part of a multipath device has the name of that one.
	holders, _ := l.sys.Names(d.block + "/holders")
	for _, h := range holders {
		if dev, ok := l.sys.Text(d.block + "/holders/" + h + "/dev"); ok {
			if s := l.idOf(dev); s != "" {
				return s
			}
		}
	}
	return ""
}

// idOf returns the identifier of the disk with the numbers dev.
func (l *lister) idOf(dev string) string {
	names, _ := l.dev.Names(byID)
	best, rank := "", len(idKinds)+2
	for _, name := range names[:min(len(names), maxNodes)] {
		kind, text := len(idKinds)+2, name
		switch {
		case strings.HasPrefix(name, "scsi-") && len(name) > len("scsi-"):
			text = name[len("scsi-"):]
			if kind = strings.IndexByte(idKinds, text[0]); kind < 0 {
				kind = len(idKinds) + 2
			}
		case strings.HasPrefix(name, "dm-uuid-mpath"):
			kind = len(idKinds)
		case strings.HasPrefix(name, "usb"):
			kind = len(idKinds) + 1
		}
		if kind >= rank {
			continue
		}
		fi, err := l.dev.Inv.Stat(byID + "/" + name)
		if err != nil {
			continue
		}
		if have, ok := deviceNumbers(fi); ok && have == dev && fi.Mode()&fs.ModeCharDevice == 0 {
			best, rank = text, kind
		}
	}
	return best
}

// wwnLink returns the World Wide Name of the disk of d, or "". It comes from
// the links "wwn-0x..." of /dev/disk/by-id. Without one, it comes from the
// links "scsi-3..." and "scsi-2...", where the first digit is the kind of the
// name and not a part of it.
func (l *lister) wwnLink(d *device) string {
	if d.block == "" {
		return ""
	}
	disk := path.Base(l.sys.Real(d.block))
	names, _ := l.dev.Names(byID)
	other := ""
	for _, name := range names[:min(len(names), maxNodes)] {
		wwn, ok := strings.CutPrefix(name, "wwn-")
		scsi := !ok && other == "" && (strings.HasPrefix(name, "scsi-3") || strings.HasPrefix(name, "scsi-2"))
		if !ok && !scsi || path.Base(l.dev.Link(byID+"/"+name)) != disk {
			continue
		}
		if ok {
			return wwn
		}
		other = "0x" + name[len("scsi-3"):]
	}
	return other
}

// wwnColumn returns the column of -w. A name of 16 bytes fits in it.
func wwnColumn(wwn string) string {
	if wwn == "" {
		return strings.Repeat(" ", 32)
	}
	return fmt.Sprintf("%-34s  ", wwn)
}
