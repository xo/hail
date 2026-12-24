package cpio

import (
	"encoding/binary"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/internal/mode"
)

// format is a format of an archive.
type format uint8

// The formats. formatNone is the format of an archive that cpio did not look
// at yet.
const (
	formatNone format = iota
	formatBin
	formatODC
	formatNewc
	formatCRC
	formatUstar
	formatTar
	formatHPBin
	formatHPODC
)

// formatOf returns the format with the name name, in letters of either case.
func formatOf(name string) (format, bool) {
	for f, s := range map[format]string{
		formatBin: "bin", formatODC: "odc", formatNewc: "newc", formatCRC: "crc",
		formatUstar: "ustar", formatTar: "tar", formatHPBin: "hpbin", formatHPODC: "hpodc",
	} {
		if strings.EqualFold(name, s) {
			return f, true
		}
	}
	return formatNone, false
}

// base returns the format whose reader reads f: the formats of HP-UX differ
// only in what they store for special files, and crc adds a sum to newc.
func (f format) base() format {
	switch f {
	case formatHPBin:
		return formatBin
	case formatHPODC:
		return formatODC
	case formatTar:
		return formatUstar
	}
	return f
}

// isTar reports whether f is a format of tar.
func (f format) isTar() bool {
	return f.base() == formatUstar
}

// isNew reports whether f is newc or crc, which store the data of a file with
// more names only once.
func (f format) isNew() bool {
	return f == formatNewc || f == formatCRC
}

// align returns the number of bytes that the data of a file ends at a
// multiple of.
func (f format) align() int64 {
	switch f.base() {
	case formatNewc, formatCRC:
		return 4
	case formatBin:
		return 2
	case formatUstar:
		return tarBlock
	}
	return 1
}

// pad returns the number of bytes after n bytes up to a multiple of align.
func pad(n, align int64) int64 {
	return (align - n%align) % align
}

// The bits of the type of a file in its mode.
const (
	typeMask   = 0o170000
	typeSocket = 0o140000
	typeLink   = 0o120000
	typeFile   = 0o100000
	typeBlock  = 0o060000
	typeDir    = 0o040000
	typeChar   = 0o020000
	typeFifo   = 0o010000
)

// trailer is the name of the entry that ends an archive.
const trailer = "TRAILER!!!"

// tarBlock is the size of a block of tar.
const tarBlock = 512

// header describes a file in an archive.
type header struct {
	name     string
	ino      uint64
	mode     uint32
	uid, gid uint32
	nlink    uint32
	mtime    int64
	size     int64
	// devMajor and devMinor name the device that holds the file, and
	// rdevMajor and rdevMinor the device that a special file names.
	devMajor, devMinor   uint32
	rdevMajor, rdevMinor uint32
	// check is the sum of the bytes of the file in the format crc.
	check uint32
	// link is the text of a symbolic link, or the name of the file that a
	// hard link of tar links to.
	link string
	// hard is true for a hard link of tar.
	hard bool
	// uname and gname are the names of the owner and the group in ustar.
	uname, gname string
}

// kind returns the type of the file.
func (h *header) kind() uint32 {
	return h.mode & typeMask
}

// key returns the key of the file in the archive.
func (h *header) key() fileKey {
	return fileKey{uint64(h.devMajor)<<32 | uint64(h.devMinor), h.ino}
}

// special reports whether the file is a device, a named pipe or a socket.
func (h *header) special() bool {
	switch h.kind() {
	case typeChar, typeBlock, typeFifo, typeSocket:
		return true
	}
	return false
}

// modeOf returns the mode m with the bits of its type as an archive holds
// them.
func modeOf(m fs.FileMode) uint32 {
	bits := mode.FromFileMode(m)
	switch m.Type() {
	case 0:
		return bits | typeFile
	case fs.ModeDir:
		return bits | typeDir
	case fs.ModeSymlink:
		return bits | typeLink
	case fs.ModeNamedPipe:
		return bits | typeFifo
	case fs.ModeSocket:
		return bits | typeSocket
	case fs.ModeDevice:
		return bits | typeBlock
	case fs.ModeDevice | fs.ModeCharDevice:
		return bits | typeChar
	}
	return bits
}

// field is a number in a header that has a limit.
type field struct {
	name  string
	value int64
	max   int64
}

// checkRange returns an error for the first of the fields that does not fit.
func checkRange(fields ...field) error {
	for _, f := range fields {
		if f.value < 0 || f.value > f.max {
			return fmt.Errorf("value %s %d out of allowed range 0..%d", f.name, f.value, f.max)
		}
	}
	return nil
}

// textError is the reason why a format cannot hold a file.
type textError string

func (e textError) Error() string { return string(e) }

const (
	errNameLong = textError("file name too long")
	errLinkLong = textError("symbolic link too long")
)

// truncated returns the names of the numbers of h that the format f holds
// only in part.
func (h *header) truncated(f format) []string {
	var most uint64
	switch f.base() {
	case formatBin:
		most = 1<<16 - 1
	case formatODC:
		most = 1<<18 - 1
	default:
		return nil
	}
	var names []string
	if h.ino > most {
		names = append(names, "inode number")
		if f.base() == formatBin {
			// The reference names it twice.
			names = append(names, "inode number")
		}
	}
	if uint64(h.uid) > most {
		names = append(names, "uid")
	}
	if uint64(h.gid) > most {
		names = append(names, "gid")
	}
	return names
}

// encode returns the bytes of h in the format f, with the name and the bytes
// after the name. The data of a symbolic link is not a part of them.
func (h *header) encode(f format) ([]byte, error) {
	switch f.base() {
	case formatNewc, formatCRC:
		return h.encodeNew(f)
	case formatODC:
		return h.encodeODC(f)
	case formatBin:
		return h.encodeBin(f)
	}
	return h.encodeTar(f)
}

// sizeLimit is the largest size of a file in newc, crc and bin.
const sizeLimit = 1<<32 - 1

// encodeNew returns h in the format newc or crc: 13 numbers of 8 digits in
// base 16.
func (h *header) encodeNew(f format) ([]byte, error) {
	if err := checkRange(field{"file size", h.size, sizeLimit}); err != nil {
		return nil, err
	}
	magic := "070701"
	if f == formatCRC {
		magic = "070702"
	}
	b := []byte(magic)
	for _, v := range []uint32{
		uint32(h.ino), h.mode, h.uid, h.gid, h.nlink, uint32(h.mtime), uint32(h.size),
		h.devMajor, h.devMinor, h.rdevMajor, h.rdevMinor, uint32(len(h.name) + 1), h.check,
	} {
		b = fmt.Appendf(b, "%08X", v)
	}
	b = append(append(b, h.name...), 0)
	return append(b, make([]byte, pad(int64(len(b)), 4))...), nil
}

// device returns the number of a device in 16 bits.
func device(major, minor uint32) uint32 {
	return major<<8 | minor&0xff
}

// old returns the numbers of h that the formats bin and odc hold in their own
// way: the device of the file, the device that it names, and its size. HP-UX
// stores 1 for both devices of a special file, and the device that the file
// names as its size.
func (h *header) old(f format) (dev, rdev uint32, size int64) {
	dev, rdev, size = device(h.devMajor, h.devMinor), device(h.rdevMajor, h.rdevMinor), h.size
	if !h.special() {
		return dev, rdev, size
	}
	switch f {
	case formatHPBin:
		return dev, 1, int64(rdev)
	case formatHPODC:
		return 1, 1, int64(rdev)
	}
	return dev, rdev, size
}

// encodeODC returns h in the format odc: numbers of 6 and of 11 digits in base
// 8.
func (h *header) encodeODC(f format) ([]byte, error) {
	err := checkRange(field{"file size", h.size, 1<<33 - 1}, field{"name size", int64(len(h.name)), 1<<18 - 2})
	if err != nil {
		return nil, err
	}
	dev, rdev, size := h.old(f)
	b := []byte("070707")
	for _, v := range []uint32{dev, uint32(h.ino), h.mode, h.uid, h.gid, h.nlink, rdev} {
		b = fmt.Appendf(b, "%06o", v&0o777777)
	}
	b = fmt.Appendf(b, "%011o%06o%011o", uint64(h.mtime)&(1<<33-1), len(h.name)+1, size)
	return append(append(b, h.name...), 0), nil
}

// binMagic is the first number of a header of the format bin.
const binMagic = 0o070707

// encodeBin returns h in the format bin: 13 numbers of 16 bits, with the least
// byte first, and the high half of a number of 32 bits first.
func (h *header) encodeBin(f format) ([]byte, error) {
	err := checkRange(field{"file size", h.size, sizeLimit}, field{"name size", int64(len(h.name)), 1<<16 - 2})
	if err != nil {
		return nil, err
	}
	dev, rdev, size := h.old(f)
	var b []byte
	for _, v := range []uint32{
		binMagic, dev, uint32(h.ino), h.mode, h.uid, h.gid, h.nlink, rdev,
		uint32(h.mtime) >> 16, uint32(h.mtime), uint32(len(h.name) + 1), uint32(size) >> 16, uint32(size),
	} {
		b = binary.LittleEndian.AppendUint16(b, uint16(v))
	}
	b = append(append(b, h.name...), 0)
	return append(b, make([]byte, pad(int64(len(b)), 2))...), nil
}

// The offsets of the fields of a header of tar.
const (
	tarName     = 0
	tarMode     = 100
	tarUID      = 108
	tarGID      = 116
	tarSize     = 124
	tarMtime    = 136
	tarSum      = 148
	tarType     = 156
	tarLink     = 157
	tarMagic    = 257
	tarUname    = 265
	tarGname    = 297
	tarDevMajor = 329
	tarDevMinor = 337
	tarPrefix   = 345
)

// The sizes of the text fields of a header of tar.
const (
	tarNameSize   = 100
	tarOwnerSize  = 32
	tarPrefixSize = 155
)

// encodeTar returns h in the format ustar or tar. tar has no names of owners
// and no prefix.
func (h *header) encodeTar(f format) ([]byte, error) {
	name, prefix := h.name, ""
	if len(name) > tarNameSize {
		var ok bool
		if f == formatUstar {
			prefix, name, ok = splitName(name)
		}
		if !ok {
			return nil, errNameLong
		}
	}
	if len(h.link) > tarNameSize || h.kind() == typeLink && len(h.link) == tarNameSize {
		return nil, errLinkLong
	}
	err := checkRange(
		field{"uid", int64(h.uid), 1<<21 - 1}, field{"gid", int64(h.gid), 1<<21 - 1},
		field{"file size", h.size, 1<<33 - 1}, field{"modification time", h.mtime, 1<<33 - 1},
		field{"rdev major", int64(h.rdevMajor), 1<<21 - 1}, field{"rdev minor", int64(h.rdevMinor), 1<<21 - 1},
	)
	if err != nil {
		return nil, err
	}
	b := make([]byte, tarBlock)
	copy(b[tarName:], name)
	copy(b[tarMode:], fmt.Sprintf("%07o", h.mode&mode.All))
	copy(b[tarUID:], fmt.Sprintf("%07o", h.uid))
	copy(b[tarGID:], fmt.Sprintf("%07o", h.gid))
	copy(b[tarSize:], fmt.Sprintf("%011o", h.size))
	copy(b[tarMtime:], fmt.Sprintf("%011o", h.mtime))
	b[tarType] = h.typeflag()
	copy(b[tarLink:], h.link)
	if f == formatUstar {
		copy(b[tarMagic:], "ustar\x0000")
		copy(b[tarUname:tarUname+tarOwnerSize-1], h.uname)
		copy(b[tarGname:tarGname+tarOwnerSize-1], h.gname)
		var major, minor uint32
		if h.kind() == typeChar || h.kind() == typeBlock {
			major, minor = h.rdevMajor, h.rdevMinor
		}
		copy(b[tarDevMajor:], fmt.Sprintf("%07o", major))
		copy(b[tarDevMinor:], fmt.Sprintf("%07o", minor))
		copy(b[tarPrefix:], prefix)
	}
	copy(b[tarSum:], fmt.Sprintf("%07o", tarChecksum(b)))
	return b, nil
}

// typeflag returns the type of h in a header of tar.
func (h *header) typeflag() byte {
	if h.hard {
		return '1'
	}
	switch h.kind() {
	case typeFile:
		return '0'
	case typeLink:
		return '2'
	case typeChar:
		return '3'
	case typeBlock:
		return '4'
	case typeDir:
		return '5'
	case typeFifo:
		return '6'
	}
	return 0
}

// splitName splits name at a "/", so that the format ustar can hold its two
// parts.
func splitName(name string) (prefix, rest string, ok bool) {
	for i := min(len(name)-1, tarPrefixSize); i > 0; i-- {
		if name[i] == '/' {
			return name[:i], name[i+1:], len(name)-i-1 <= tarNameSize
		}
	}
	return "", "", false
}

// tarChecksum returns the sum of the bytes of the header b, with a space for
// each byte of the field of the sum.
func tarChecksum(b []byte) uint64 {
	var n uint64
	for i, c := range b {
		if i >= tarSum && i < tarSum+8 {
			c = ' '
		}
		n += uint64(c)
	}
	return n
}

// parseField reads the number of the field b in the base 1<<shift. bad is true
// when a character is not a digit. The number then holds the digits before
// it, as in the reference.
func parseField(b []byte, shift int) (n uint64, bad bool) {
	s := cString(b)
	s = strings.TrimLeft(s, " ")
	for i := range len(s) {
		if i > 0 {
			n <<= shift
		}
		d, err := strconv.ParseUint(s[i:i+1], 1<<shift, 8)
		if err != nil {
			// A space ends a number of tar.
			if s[i] == ' ' && i > 0 {
				return n >> shift, false
			}
			return n, true
		}
		n |= d
	}
	return n, false
}

// cString returns the text of b up to its first NUL.
func cString(b []byte) string {
	s, _, _ := strings.Cut(string(b), "\x00")
	return s
}

// isTarHeader reports whether the block b has the sum of a header of tar.
func isTarHeader(b []byte) bool {
	if len(b) < tarBlock || b[tarName] == 0 {
		return false
	}
	n, bad := parseField(b[tarSum:tarSum+8], 3)
	return !bad && n != 0 && n == tarChecksum(b[:tarBlock])
}
