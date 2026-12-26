package mount

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/realpath"
)

// canonicalize returns the path p without a symbolic link.
func canonicalize(inv *applet.Invocation, p string) (string, error) {
	return realpath.Canonicalize(inv, p, realpath.Options{Missing: realpath.Existing})
}

// tagFolders holds the folder of the links of each tag. udev makes the links.
var tagFolders = map[string]string{
	"LABEL":     "by-label",
	"UUID":      "by-uuid",
	"PARTLABEL": "by-partlabel",
	"PARTUUID":  "by-partuuid",
	"ID":        "by-id",
}

// splitTag returns the parts of a source such as LABEL=root or
// UUID="1234-ABCD", and false for another source.
func splitTag(s string) (tag, value string, ok bool) {
	tag, value, ok = strings.Cut(s, "=")
	if !ok || tagFolders[tag] == "" {
		return "", "", false
	}
	for _, q := range [...]string{`"`, `'`} {
		if len(value) >= 2 && strings.HasPrefix(value, q) && strings.HasSuffix(value, q) {
			value = value[1 : len(value)-1]
			break
		}
	}
	return tag, value, true
}

// udevName returns the name of the link of the value s. udev writes a byte
// that is not safe in a name as \xNN.
func udevName(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if c >= 0x80 || c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || strings.IndexByte("#+-.:=@_", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, `\x%02x`, c)
		}
	}
	return b.String()
}

// errNoTag is the error of a tag that no device has.
var errNoTag = errors.New("can't find the tag")

// resolveTag returns the device of the source s when s is a tag, and s
// itself otherwise.
func (c *caller) resolveTag(s string) (string, error) {
	tag, value, ok := splitTag(s)
	if !ok {
		return s, nil
	}
	names := []string{value}
	if tag == "UUID" || tag == "PARTUUID" {
		names = append(names, strings.ToLower(value), strings.ToUpper(value))
	}
	for _, name := range names {
		if name == "" {
			continue
		}
		if p, ok := c.canonical(path.Join("/dev/disk", tagFolders[tag], udevName(name))); ok {
			return c.mapperName(p), nil
		}
	}
	return "", errNoTag
}

// mapperName returns the name in /dev/mapper of the device p, when p is a
// device of the device mapper such as /dev/dm-0.
func (c *caller) mapperName(p string) string {
	name, ok := strings.CutPrefix(p, "/dev/dm-")
	if !ok || strings.Contains(name, "/") {
		return p
	}
	s, err := readFile(c.inv, "/sys/block/dm-"+name+"/dm/name", 4096)
	if s = strings.TrimSuffix(s, "\n"); err != nil || s == "" || strings.Contains(s, "/") {
		return p
	}
	if _, err := c.inv.Stat("/dev/mapper/" + s); err != nil {
		return p
	}
	return "/dev/mapper/" + s
}

// devicePath returns the path of the device or of the file s without a
// symbolic link, and s itself when it names no file.
func (c *caller) devicePath(s string) string {
	if p, ok := c.canonical(s); ok {
		return c.mapperName(p)
	}
	return s
}

// remoteType returns the type of the file system of a server that the
// source names, or "".
func remoteType(source string) string {
	switch {
	case strings.HasPrefix(source, "//"):
		return "cifs"
	case strings.Contains(source, ":/") && !strings.HasPrefix(source, "/"):
		return "nfs"
	}
	return ""
}

// signature is a fixed text at a fixed place of a file system.
type signature struct {
	fstype string
	at     int
	text   string
}

// signatures holds the texts that name a file system or another content.
var signatures = []signature{
	{"xfs", 0, "XFSB"},
	{"btrfs", 0x10040, "_BHRfS_M"},
	{"squashfs", 0, "hsqs"},
	{"erofs", 0x400, "\xe2\xe1\xf5\xe0"},
	{"f2fs", 0x400, "\x10\x20\xf5\xf2"},
	{"exfat", 3, "EXFAT   "},
	{"ntfs", 3, "NTFS    "},
	{"vfat", 82, "FAT32   "},
	{"vfat", 54, "FAT16   "},
	{"vfat", 54, "FAT12   "},
	{"jfs", 0x8000, "JFS1"},
	{"hfsplus", 0x400, "H+\x00\x04"},
	{"hfsplus", 0x400, "HX\x00\x05"},
	{"apfs", 32, "NXSB"},
	{"romfs", 0, "-rom1fs-"},
	{"cramfs", 0, "\x45\x3d\xcd\x28"},
	{"crypto_LUKS", 0, "LUKS\xba\xbe"},
	{"swap", 4086, "SWAPSPACE2"},
}

// probeSize is how much of a device probe reads.
const probeSize = 0x10000 + 0x1000

// The features of ext2 that ext3 and ext4 add to. An unknown feature makes
// the file system an ext4.
const (
	extCompatJournal = 0x4
	extIncompatOld   = 0x2 | 0x4 | 0x10
	extROCompatOld   = 0x1 | 0x2 | 0x4
	extJournalDevice = 0x8
)

// probe returns the types whose signature the content b has. A device with
// the rest of an old file system can have two.
func probe(b []byte) []string {
	var list []string
	has := func(at int, text string) bool {
		return at+len(text) <= len(b) && string(b[at:at+len(text)]) == text
	}
	for _, s := range signatures {
		if has(s.at, s.text) && !slices.Contains(list, s.fstype) {
			list = append(list, s.fstype)
		}
	}
	const super = 0x400
	if len(b) >= super+0x68 && binary.LittleEndian.Uint16(b[super+0x38:]) == 0xef53 {
		compat := binary.LittleEndian.Uint32(b[super+0x5c:])
		incompat := binary.LittleEndian.Uint32(b[super+0x60:])
		roCompat := binary.LittleEndian.Uint32(b[super+0x64:])
		switch {
		case incompat&extJournalDevice != 0:
			list = append(list, "jbd")
		case incompat&^extIncompatOld != 0, roCompat&^extROCompatOld != 0:
			list = append(list, "ext4")
		case compat&extCompatJournal != 0:
			list = append(list, "ext3")
		default:
			list = append(list, "ext2")
		}
	}
	// A disc starts with a list of descriptors of 2048 bytes. A disc with
	// both formats is read as UDF.
	disc := ""
	for at := 0x8001; has(at, "CD001") || has(at, "BEA01") || has(at, "NSR02") || has(at, "NSR03") || has(at, "TEA01"); at += 2048 {
		if has(at, "NSR0") {
			disc = "udf"
		} else if disc == "" && has(at, "CD001") {
			disc = "iso9660"
		}
	}
	if disc != "" {
		list = append(list, disc)
	}
	return list
}

// probeFile reads the start of the file system in the file p, from offset.
func probeFile(inv *applet.Invocation, p string, offset uint64) ([]string, error) {
	f, err := inv.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b := make([]byte, probeSize)
	n := 0
	if r, ok := f.(io.ReaderAt); ok && offset <= 1<<62 {
		n, err = r.ReadAt(b, int64(offset))
	} else if offset == 0 {
		n, err = io.ReadFull(f, b)
	}
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	return probe(b[:n]), nil
}

// kernelTypes returns the types that mount tries when the device does not
// tell its own: those of /etc/filesystems, and those that the kernel has now.
// A line "*" at the end of the first file asks for the second.
func (c *caller) kernelTypes() []string {
	var list []string
	if s, err := readFile(c.inv, "/etc/filesystems", maxFstab); err == nil {
		more := false
		for line := range strings.SplitSeq(s, "\n") {
			f := strings.Fields(line)
			if len(f) == 0 || strings.HasPrefix(f[0], "#") {
				continue
			}
			if more = f[0] == "*"; !more && f[0] != "nodev" {
				list = append(list, f[0])
			}
		}
		if !more {
			return list
		}
	}
	return append(list, c.diskTypes()...)
}

// diskTypes returns the types of the kernel that need a device.
func (c *caller) diskTypes() []string {
	s, err := readFile(c.inv, "/proc/filesystems", maxFstab)
	if err != nil {
		return nil
	}
	var list []string
	for line := range strings.SplitSeq(s, "\n") {
		if name, ok := strings.CutPrefix(line, "\t"); ok && name != "" {
			list = append(list, name)
		}
	}
	return list
}

// needsNoDevice reports whether the type is a file system of the kernel
// whose source is only a name, such as tmpfs.
func (c *caller) needsNoDevice(fstype string) bool {
	s, err := readFile(c.inv, "/proc/filesystems", maxFstab)
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(s, "\n") {
		if name, ok := strings.CutPrefix(line, "nodev\t"); ok && name == fstype {
			return true
		}
	}
	return false
}

// attachLoop connects the file p to a loop device for the plan, or finds the
// device that shows the same part of the file already.
func (c *caller) attachLoop(p string, pl *plan) (applet.Loop, error) {
	used, err := c.usedLoop(p, pl)
	if err != nil || used.Path != "" {
		return used, err
	}
	m := c.inv.Host.Mounter
	if m == nil {
		return applet.Loop{}, errors.ErrUnsupported
	}
	return m.AttachLoop(applet.LoopRequest{File: p, Device: pl.loopDevice, Offset: pl.offset, SizeLimit: pl.sizeLimit, ReadOnly: pl.readOnly})
}

// errOverlap is the error of a file with another loop device on a part of
// it. Two file systems on the same bytes destroy each other.
var errOverlap = errors.New("overlapping loop device")

// loopDevices calls f with the name, such as loop0, of each loop device that
// has a file, and with the path of the file, until f returns false.
func (c *caller) loopDevices(f func(name, file string) bool) {
	fsys, name, err := c.inv.Resolve("/sys/block")
	if err != nil {
		return
	}
	entries, err := fs.ReadDir(fsys, name)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "loop") {
			continue
		}
		if file, ok := c.loopAttr(e.Name(), "loop/backing_file"); ok && !f(e.Name(), file) {
			return
		}
	}
}

func (c *caller) loopAttr(device, name string) (string, bool) {
	s, err := readFile(c.inv, "/sys/block/"+device+"/"+name, 1<<16)
	return strings.TrimSuffix(s, "\n"), err == nil
}

func (c *caller) usedLoop(p string, pl *plan) (found applet.Loop, err error) {
	number := func(device, name string) uint64 {
		s, _ := c.loopAttr(device, name)
		n, _ := strconv.ParseUint(s, 10, 64)
		return n
	}
	c.loopDevices(func(device, file string) bool {
		if file != p {
			return true
		}
		offset, size := number(device, "loop/offset"), number(device, "loop/sizelimit")
		if offset != pl.offset || size != pl.sizeLimit {
			if (size == 0 || pl.offset < offset+size) && (pl.sizeLimit == 0 || offset < pl.offset+pl.sizeLimit) {
				err = errOverlap
				return false
			}
			return true
		}
		// The open device keeps its file until the mount holds it.
		f, openErr := c.inv.Open("/dev/" + device)
		if openErr != nil {
			err = openErr
			return false
		}
		if again, ok := c.loopAttr(device, "loop/backing_file"); !ok || again != p {
			f.Close()
			return true
		}
		found = applet.Loop{Path: "/dev/" + device, ReadOnly: number(device, "ro") == 1, Close: f.Close}
		return false
	})
	return found, err
}
