package superblock

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
)

// castagnoli is the table of CRC-32C.
var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// crc32c returns the raw CRC-32C of b, which starts from seed and is not
// inverted at its end.
func crc32c(seed uint32, b []byte) uint32 {
	return ^crc32.Update(^seed, castagnoli, b)
}

// probeMD finds a member of a RAID of the Linux driver md. The versions 0.90
// and 1.0 are at the end of the device.
func probeMD(r *reader) *Content {
	if r.size > 0 {
		if r.size >= 64<<10 {
			if c := md090(r, r.size&^(64<<10-1)-64<<10); c != nil {
				return c
			}
		}
		if r.size >= 8<<10 {
			// Version 1.0 is 8 KiB before the end, on a border of 4 KiB.
			if c := md1(r, (r.size/512-16)&^7*512, "1.0"); c != nil {
				return c
			}
		}
	}
	if c := md1(r, 0, "1.1"); c != nil {
		return c
	}
	return md1(r, 4096, "1.2")
}

const mdMagic = 0xa92b4efc

func md090(r *reader, off int64) *Content {
	b := r.at(off, 4096)
	if b == nil {
		return nil
	}
	var o binary.ByteOrder = le
	if o.Uint32(b) != mdMagic {
		if o = be; o.Uint32(b) != mdMagic {
			return nil
		}
	}
	major, minor, patch := o.Uint32(b[4:]), o.Uint32(b[8:]), o.Uint32(b[12:])
	if r.inPartition(off, 4096) {
		return nil
	}
	c := &Content{Type: "linux_raid_member", Usage: RAID}
	c.add("VERSION", fmt.Sprintf("%d.%d.%d", major, minor, patch))
	id := make([]byte, 0, 16)
	for _, at := range [...]int{20, 52, 56, 60} {
		n := o.Uint32(b[at:])
		if minor < 90 && at > 20 {
			// The first versions have only one number.
			n = 0
		}
		id = be.AppendUint32(id, n)
	}
	c.add("UUID", uuid(id))
	return c
}

func md1(r *reader, off int64, version string) *Content {
	b := r.at(off, 256)
	if b == nil || le.Uint32(b) != mdMagic || le.Uint32(b[4:]) != 1 || le.Uint64(b[144:]) != uint64(off)/512 {
		return nil
	}
	if off > 4096 && r.inPartition(off, 256) {
		return nil
	}
	// The checksum is the sum of the 32-bit words, with the states of the
	// members after the superblock.
	n := le.Uint32(b[220:])
	if n > 4096 {
		return nil
	}
	full := r.at(off, 256+int(n)*2)
	if full == nil {
		return nil
	}
	var sum uint64
	for i := 0; i+4 <= len(full); i += 4 {
		if i != 216 {
			sum += uint64(le.Uint32(full[i:]))
		}
	}
	if n%2 == 1 {
		sum += uint64(le.Uint16(full[len(full)-2:]))
	}
	if uint32(sum)+uint32(sum>>32) != le.Uint32(b[216:]) {
		return nil
	}
	c := &Content{Type: "linux_raid_member", Usage: RAID}
	c.add("UUID", uuid(b[16:32]))
	c.add("UUID_SUB", uuid(b[168:184]))
	c.add("LABEL", label(b[32:64]))
	c.add("VERSION", version)
	return c
}

// probeLVM2 finds a physical volume of LVM2. Its label is in one of the first
// four sectors.
func probeLVM2(r *reader) *Content {
	for n := range int64(4) {
		b := r.at(n*512, 512)
		if b == nil {
			return nil
		}
		if string(b[:8]) != "LABELONE" || string(b[24:32]) != "LVM2 001" || le.Uint64(b[8:]) != uint64(n) {
			continue
		}
		// The CRC of LVM2 starts from its own number.
		if ^crc32.Update(^uint32(0xf597a6cf), crc32.IEEETable, b[20:]) != le.Uint32(b[16:]) {
			continue
		}
		at := le.Uint32(b[20:])
		if at < 32 || at > 512-32 {
			continue
		}
		c := &Content{Type: "LVM2_member", Usage: RAID, wiped: 8192}
		s := label(b[at : at+32])
		if len(s) == 32 {
			s = s[:6] + "-" + s[6:10] + "-" + s[10:14] + "-" + s[14:18] + "-" + s[18:22] + "-" + s[22:26] + "-" + s[26:]
		}
		c.add("UUID", s)
		c.add("VERSION", "LVM2 001")
		return c
	}
	return nil
}

// probeVerity finds the hashes of dm-verity.
func probeVerity(r *reader) *Content {
	b := r.at(0, 512)
	if b == nil || string(b[:8]) != "verity\x00\x00" || le.Uint32(b[8:]) != 1 {
		return nil
	}
	c := &Content{Type: "DM_verity_hash", Usage: Crypto}
	c.add("UUID", uuid(b[16:32]))
	c.addUint("VERSION", 1)
	return c
}

// probeLUKS finds a volume of LUKS 1 or 2. LUKS 2 keeps a second header, which
// it finds when the first one is damaged.
func probeLUKS(r *reader) *Content {
	b := r.at(0, 512)
	if b == nil {
		return nil
	}
	if string(b[:6]) == "LUKS\xba\xbe" {
		c := &Content{Type: "crypto_LUKS", Usage: Crypto}
		switch be.Uint16(b[6:]) {
		case 1:
			c.addUint("VERSION", 1)
			c.add("UUID", label(b[168:208]))
			return c
		case 2:
			if c := luks2(b, 0); c != nil {
				return c
			}
		}
		return nil
	}
	for off := int64(16 << 10); off <= 4<<20; off *= 2 {
		b := r.at(off, 512)
		if b == nil {
			return nil
		}
		if string(b[:6]) == "SKUL\xba\xbe" && be.Uint16(b[6:]) == 2 {
			if c := luks2(b, off); c != nil {
				return c
			}
		}
	}
	return nil
}

func luks2(b []byte, off int64) *Content {
	if be.Uint64(b[256:]) != uint64(off) {
		return nil
	}
	c := &Content{Type: "crypto_LUKS", Usage: Crypto}
	c.addUint("VERSION", 2)
	c.add("UUID", label(b[168:208]))
	c.add("LABEL", label(b[24:72]))
	c.add("SUBSYSTEM", label(b[208:256]))
	return c
}

// The fields of the superblock of bcachefs that the package reads.
const (
	bcachefsFields  = 752
	bcachefsMembers = 1
	bcachefsGroups  = 5
	bcachefsNewer   = 11
	// maxBcachefs is the largest superblock of bcachefs.
	maxBcachefs = 1 << 20
)

// probeBcachefs finds bcachefs. Its superblock is a header with fields of
// different lengths behind it. A copy follows 1 MiB later.
func probeBcachefs(r *reader) *Content {
	for _, off := range [...]int64{4096, 1<<20 + 4096} {
		if b := r.at(off, bcachefsFields); b != nil && isBcachefs(b) {
			return bcachefsAt(r, off)
		}
	}
	return nil
}

func isBcachefs(b []byte) bool {
	magic := string(b[24:40])
	return magic == "\xc6\x85\x73\xf6\x66\xce\x90\xa9\xd9\x6a\x60\xcf\x80\x3d\xf7\xef" ||
		magic == "\xc6\x85\x73\xf6\x4e\x1a\x45\xca\x82\x65\xf5\x7f\x48\xba\x6d\x81"
}

func bcachefsAt(r *reader, off int64) *Content {
	b := r.at(off, bcachefsFields)
	if le.Uint64(b[104:]) != uint64(off)/512 {
		return nil
	}
	size := bcachefsFields + uint64(le.Uint32(b[124:]))*8
	if size > maxBcachefs {
		return nil
	}
	if b = r.at(off, int(size)); b == nil {
		return nil
	}
	index, count := int(b[122]), int(b[123])
	if index >= count {
		return nil
	}
	// The type of the checksum is in the flags. 1 and 5 are CRC-32C.
	if t := le.Uint64(b[144:]) >> 2 & 0x3f; t == 1 && crc32.Checksum(b[16:], castagnoli) != le.Uint32(b) {
		return nil
	}
	c := &Content{Type: "bcachefs", Usage: FileSystem, wiped: 4096}
	c.add("UUID", uuid(b[56:72]))
	c.add("LABEL", label(b[72:104]))
	v := le.Uint16(b[16:])
	c.add("VERSION", fmt.Sprintf("%d.%d", v>>10, v&0x3ff))
	block := uint64(le.Uint16(b[120:])) * 512
	c.addUint("BLOCK_SIZE", block)
	c.addUint("FSBLOCKSIZE", block)
	var members, groups []byte
	memberSize := 0
	for f := b[bcachefsFields:]; len(f) >= 8; {
		n := uint64(le.Uint32(f)) * 8
		if n < 8 || n > uint64(len(f)) {
			break
		}
		switch le.Uint32(f[4:]) {
		case bcachefsMembers:
			if members == nil {
				members, memberSize = f[8:n], 56
			}
		case bcachefsNewer:
			if n >= 16 && le.Uint16(f[8:]) >= 56 {
				members, memberSize = f[16:n], int(le.Uint16(f[8:]))
			}
		case bcachefsGroups:
			groups = f[8:n]
		}
		f = f[n:]
	}
	if memberSize == 0 || len(members) < count*memberSize {
		return c
	}
	var total uint64
	for i := range count {
		m := members[i*memberSize:]
		total += le.Uint64(m[16:]) * uint64(le.Uint16(m[26:])) * 512
	}
	m := members[index*memberSize:]
	c.add("UUID_SUB", uuid(m[:16]))
	c.addUint("FSSIZE", total)
	const groupSize = 48
	if g := int(le.Uint64(m[40:]) >> 20 & 0xff); g > 0 && g*groupSize <= len(groups) {
		c.add("LABEL_SUB", label(groups[(g-1)*groupSize:][:32]))
	}
	return c
}

// The parts of a label of ZFS. A device holds two labels at its start and two
// at its end.
const (
	zfsLabel     = 256 << 10
	zfsList      = 16 << 10
	zfsListSize  = 112 << 10
	zfsUberblock = 0x00bab10c
)

// probeZFS finds a member of a pool of ZFS.
func probeZFS(r *reader) *Content {
	offs := []int64{0, zfsLabel}
	if r.size > 0 {
		end := r.size &^ (zfsLabel - 1)
		offs = append(offs, end-2*zfsLabel, end-zfsLabel)
	}
	for _, off := range offs {
		if off < 0 {
			continue
		}
		if c := zfsAt(r, off); c != nil {
			return c
		}
	}
	return nil
}

func zfsAt(r *reader, off int64) *Content {
	var order binary.ByteOrder
	var version uint64
	for i := int64(0); i < 128 && order == nil; i++ {
		b := r.at(off+128<<10+i<<10, 16)
		if b == nil {
			return nil
		}
		switch {
		case le.Uint64(b) == zfsUberblock:
			order = le
		case be.Uint64(b) == zfsUberblock:
			order = be
		default:
			continue
		}
		version = order.Uint64(b[8:])
	}
	if order == nil || r.inPartition(off+zfsList, zfsListSize) {
		return nil
	}
	list := r.at(off+zfsList, zfsListSize)
	// The list of names and values is in the form XDR.
	if list == nil || list[0] != 1 {
		return nil
	}
	c := &Content{Type: "zfs_member", Usage: FileSystem}
	c.addUint("VERSION", version)
	var block uint64
	xdrPairs(list[12:], func(name string, kind uint32, v []byte) {
		const number, text, nested = 8, 9, 19
		switch {
		case name == "name" && kind == text:
			if s, _, ok := xdrString(v); ok {
				c.add("LABEL", s)
			}
		case name == "pool_guid" && kind == number && len(v) >= 8:
			c.addUint("UUID", be.Uint64(v))
		case name == "guid" && kind == number && len(v) >= 8:
			c.addUint("UUID_SUB", be.Uint64(v))
		case name == "vdev_tree" && kind == nested && len(v) >= 8:
			xdrPairs(v[8:], func(name string, kind uint32, v []byte) {
				if name == "ashift" && kind == number && len(v) >= 8 && be.Uint64(v) < 32 {
					block = 1 << be.Uint64(v)
				}
			})
		}
	})
	if block > 0 {
		c.blockSizes(block, block)
	}
	if order == be {
		c.add("ENDIANNESS", "BIG")
	} else {
		c.add("ENDIANNESS", "LITTLE")
	}
	return c
}

// xdrPairs calls f with each name of a list of ZFS, with the type of its value
// and the bytes from the value on.
func xdrPairs(b []byte, f func(name string, kind uint32, v []byte)) {
	for len(b) >= 12 {
		n := uint64(be.Uint32(b))
		if n < 12 || n > uint64(len(b)) {
			return
		}
		if name, rest, ok := xdrString(b[8:n]); ok && len(rest) >= 8 {
			f(name, be.Uint32(rest), rest[8:])
		}
		b = b[n:]
	}
}

// xdrString reads a text with its length before it. The length of the whole is
// a multiple of 4.
func xdrString(b []byte) (s string, rest []byte, ok bool) {
	if len(b) < 4 {
		return "", nil, false
	}
	n := uint64(be.Uint32(b))
	full := 4 + (n+3)&^3
	if n > 1024 || full > uint64(len(b)) {
		return "", nil, false
	}
	b, rest = b[4:4+n], b[full:]
	b, _, _ = bytes.Cut(b, []byte{0})
	return string(b), rest, true
}

// swapSizes holds the sizes of a page of the systems of Linux.
var swapSizes = [...]int64{4 << 10, 8 << 10, 16 << 10, 32 << 10, 64 << 10}

// probeSwap finds a swap area of Linux, or one with the memory of a system
// that sleeps.
func probeSwap(r *reader) *Content {
	for _, page := range swapSizes {
		switch string(r.at(page-10, 10)) {
		case "SWAPSPACE2":
			return swapArea(r, uint64(page))
		case "SWAP-SPACE":
			c := &Content{Type: "swap", Usage: Other}
			c.addUint("VERSION", 0)
			return c
		case "S1SUSPEND\x00", "S2SUSPEND\x00", "ULSUSPEND\x00", "LINHIB0001":
			c := &Content{Type: "swsuspend", Usage: Other}
			if b := r.at(1024, 44); b != nil && (le.Uint32(b) == 1 || be.Uint32(b) == 1) {
				c.add("LABEL", label(b[28:44]))
				c.add("UUID", uuid(b[12:28]))
			}
			return c
		}
	}
	return nil
}

func swapArea(r *reader, page uint64) *Content {
	b := r.at(1024, 44)
	if b == nil {
		return nil
	}
	var o binary.ByteOrder = le
	name := "LITTLE"
	if o.Uint32(b) != 1 {
		if o, name = be, "BIG"; o.Uint32(b) != 1 {
			return nil
		}
	}
	last := uint64(o.Uint32(b[4:]))
	if last == 0 {
		return nil
	}
	c := &Content{Type: "swap", Usage: Other}
	c.add("ENDIANNESS", name)
	c.addUint("FSBLOCKSIZE", page)
	c.addUint("FSSIZE", page*last)
	c.addUint("FSLASTBLOCK", last+1)
	c.add("LABEL", label(b[28:44]))
	c.add("UUID", uuid(b[12:28]))
	c.addUint("VERSION", 1)
	return c
}
