package superblock

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
)

// The features of ext2 that ext3 and ext4 add to. An unknown feature makes
// the file system an ext4.
const (
	extCompatJournal    = 0x4
	extIncompatOld      = 0x2 | 0x4 | 0x10
	extROCompatOld      = 0x1 | 0x2 | 0x4
	extJournalDevice    = 0x8
	ext64Bit            = 0x80
	extMetadataChecksum = 0x400
)

// probeExt finds ext2, ext3, ext4 and the device of a journal of them.
func probeExt(r *reader) *Content {
	b := r.at(1024, 1024)
	if b == nil || le.Uint16(b[56:]) != 0xef53 {
		return nil
	}
	compat, incompat, roCompat := le.Uint32(b[92:]), le.Uint32(b[96:]), le.Uint32(b[100:])
	if roCompat&extMetadataChecksum != 0 && crc32c(^uint32(0), b[:1020]) != le.Uint32(b[1020:]) {
		return nil
	}
	shift := le.Uint32(b[24:])
	if shift > 6 {
		return nil
	}
	c := &Content{Usage: FileSystem}
	switch {
	case incompat&extJournalDevice != 0:
		c.Type, c.Usage = "jbd", Other
	case incompat&^extIncompatOld != 0, roCompat&^extROCompatOld != 0:
		c.Type = "ext4"
	case compat&extCompatJournal != 0:
		c.Type = "ext3"
	default:
		c.Type = "ext2"
	}
	c.add("LABEL", label(b[120:136]))
	c.add("UUID", uuid(b[104:120]))
	if compat&extCompatJournal != 0 && c.Type != "jbd" {
		c.add("EXT_JOURNAL", uuid(b[208:224]))
	}
	if c.Type != "ext2" && c.Type != "jbd" && incompat&^0x12 == 0 {
		// A system that knows only ext2 can read it.
		c.add("SEC_TYPE", "ext2")
	}
	c.add("VERSION", fmt.Sprintf("%d.%d", le.Uint32(b[76:]), le.Uint16(b[62:])))
	size := uint64(1024) << shift
	c.blockSizes(size, size)
	blocks := uint64(le.Uint32(b[4:]))
	if incompat&ext64Bit != 0 {
		blocks |= uint64(le.Uint32(b[336:])) << 32
	}
	c.addUint("FSLASTBLOCK", blocks)
	c.addUint("FSSIZE", blocks*size)
	if c.Type == "jbd" {
		c.add("LOGUUID", uuid(b[104:120]))
	}
	return c
}

// probeXFS finds XFS.
func probeXFS(r *reader) *Content {
	b := r.at(0, 512)
	if b == nil || string(b[:4]) != "XFSB" {
		return nil
	}
	block, sector := uint64(be.Uint32(b[4:])), uint64(be.Uint16(b[102:]))
	blocks, groupBlocks := be.Uint64(b[8:]), uint64(be.Uint32(b[84:]))
	groups, logBlocks := uint64(be.Uint32(b[88:])), uint64(be.Uint32(b[96:]))
	if !isPower2(block, 512, 64<<10) || !isPower2(sector, 512, 32<<10) ||
		1<<b[120] != block || 1<<b[121] != sector || 1<<b[122] != uint64(be.Uint16(b[104:])) || b[120]-b[122] != b[123] || groups == 0 ||
		blocks > groups*groupBlocks || blocks <= (groups-1)*groupBlocks {
		return nil
	}
	if be.Uint16(b[100:])&0xf == 5 {
		// Version 5 has a checksum over its sector, with zeros in its place.
		b = r.at(0, int(sector))
		if b == nil {
			return nil
		}
		crc := crc32.Update(0, castagnoli, b[:224])
		crc = crc32.Update(crc, castagnoli, make([]byte, 4))
		if crc32.Update(crc, castagnoli, b[228:]) != le.Uint32(b[224:]) {
			return nil
		}
	}
	c := &Content{Type: "xfs", Usage: FileSystem}
	c.add("LABEL", label(b[108:120]))
	c.add("UUID", uuid(b[32:48]))
	inside := blocks
	if be.Uint64(b[48:]) != 0 && logBlocks < blocks {
		// The log is in the file system.
		inside -= logBlocks
	}
	c.addUint("FSSIZE", inside*block)
	c.addUint("FSLASTBLOCK", blocks)
	c.blockSizes(block, sector)
	return c
}

// probeJFS finds JFS.
func probeJFS(r *reader) *Content {
	b := r.at(32<<10, 184)
	if b == nil || string(b[:4]) != "JFS1" {
		return nil
	}
	block, physical := le.Uint32(b[16:]), le.Uint32(b[24:])
	bits, physicalBits, factor := le.Uint16(b[20:]), le.Uint16(b[28:]), le.Uint16(b[22:])
	if bits > 31 || physicalBits > 31 || 1<<bits != block || 1<<physicalBits != physical || bits-physicalBits != factor {
		return nil
	}
	c := &Content{Type: "jfs", Usage: FileSystem}
	c.add("LABEL", label(b[152:168]))
	c.add("UUID", uuid(b[136:152]))
	c.blockSizes(uint64(block), uint64(block))
	return c
}

// probeBtrfs finds btrfs.
func probeBtrfs(r *reader) *Content {
	const off = 64 << 10
	b := r.at(off, 4096)
	if b == nil || string(b[64:72]) != "_BHRfS_M" {
		return nil
	}
	// The other types of a checksum are not computed.
	if le.Uint16(b[196:]) == 0 && crc32.Checksum(b[32:], castagnoli) != le.Uint32(b) {
		return nil
	}
	sector := uint64(le.Uint32(b[144:]))
	if le.Uint64(b[48:]) != off || !isPower2(sector, 512, 1<<20) {
		return nil
	}
	c := &Content{Type: "btrfs", Usage: FileSystem}
	c.add("LABEL", label(b[299:299+256]))
	c.add("UUID", uuid(b[32:48]))
	c.add("UUID_SUB", uuid(b[267:283]))
	c.blockSizes(sector, sector)
	total := le.Uint64(b[112:])
	c.addUint("FSLASTBLOCK", total/sector)
	c.addUint("FSSIZE", total)
	return c
}

// probeF2FS finds F2FS.
func probeF2FS(r *reader) *Content {
	b := r.at(1024, 3072)
	if b == nil || le.Uint32(b) != 0xf2f52010 {
		return nil
	}
	major, minor := le.Uint16(b[4:]), le.Uint16(b[6:])
	c := &Content{Type: "f2fs", Usage: FileSystem}
	if major == 1 && minor == 0 {
		// Version 1.0 has no label.
		c.add("VERSION", "1.0")
		return c
	}
	if at := le.Uint32(b[32:]); at != 0 {
		if at > 3072-4 || ^crc32.Update(^uint32(0xf2f52010), crc32.IEEETable, b[:at]) != le.Uint32(b[at:]) {
			return nil
		}
	}
	c.add("LABEL", label16(b[124:124+1024], le.Uint16))
	c.add("UUID", uuid(b[108:124]))
	c.add("VERSION", fmt.Sprintf("%d.%d", major, minor))
	if shift := le.Uint32(b[16:]); shift < 32 {
		block := uint64(1) << shift
		c.blockSizes(block, block)
		c.addUint("FSSIZE", le.Uint64(b[36:])*block)
	}
	return c
}

// probeEROFS finds EROFS.
func probeEROFS(r *reader) *Content {
	b := r.at(1024, 128)
	if b == nil || le.Uint32(b) != 0xe0f5e1e2 || b[12] < 9 || b[12] > 16 {
		return nil
	}
	block := uint64(1) << b[12]
	if le.Uint32(b[8:])&1 != 0 {
		// The checksum covers the rest of the block, with zeros in its place.
		n := int(block) - 1024
		if block <= 1024 {
			n = int(block)
		}
		full := r.at(1024, n)
		if full == nil {
			return nil
		}
		crc := crc32c(^uint32(0), full[:4])
		crc = crc32c(crc, make([]byte, 4))
		if crc32c(crc, full[8:]) != le.Uint32(b[4:]) {
			return nil
		}
	}
	c := &Content{Type: "erofs", Usage: FileSystem}
	c.add("LABEL", label(b[64:80]))
	c.add("UUID", uuid(b[48:64]))
	c.blockSizes(block, block)
	c.addUint("FSSIZE", uint64(le.Uint32(b[36:]))*block)
	return c
}

// probeSquashfs finds squashfs 4, and the versions before it, which have a
// type of their own.
func probeSquashfs(r *reader) *Content {
	b := r.at(0, 96)
	if b == nil {
		return nil
	}
	var o binary.ByteOrder = le
	switch string(b[:4]) {
	case "hsqs":
	case "sqsh":
		o = be
	default:
		return nil
	}
	major, minor := o.Uint16(b[28:]), o.Uint16(b[30:])
	c := &Content{Type: "squashfs", Usage: FileSystem}
	version := fmt.Sprintf("%d.%d", major, minor)
	switch {
	case major < 4:
		c.Type = "squashfs3"
		c.add("VERSION", version)
		c.blockSizes(1024, 1024)
	case o == be:
		return nil
	default:
		c.add("VERSION", version)
		block := uint64(le.Uint32(b[12:]))
		c.blockSizes(block, block)
		c.addUint("FSSIZE", le.Uint64(b[40:]))
	}
	return c
}

// probeNILFS2 finds NILFS2. It keeps a second superblock at its end.
func probeNILFS2(r *reader) *Content {
	b := nilfs2At(r, 1024)
	if b == nil && r.size > 8192 {
		b = nilfs2At(r, r.size&^4095-4096)
	}
	if b == nil {
		return nil
	}
	c := &Content{Type: "nilfs2", Usage: FileSystem}
	c.add("LABEL", label(b[168:248]))
	c.add("UUID", uuid(b[152:168]))
	c.addUint("VERSION", uint64(le.Uint32(b)))
	if shift := le.Uint32(b[20:]); shift < 32 {
		block := uint64(1024) << shift
		c.blockSizes(block, block)
	}
	return c
}

func nilfs2At(r *reader, off int64) []byte {
	b := r.at(off, 1024)
	if b == nil || le.Uint16(b[6:]) != 0x3434 {
		return nil
	}
	n := int(le.Uint16(b[8:]))
	if n < 280 || n > 1024 {
		return nil
	}
	seed := le.Uint32(b[12:])
	// The checksum is the one of the function crc32_le of Linux, which does
	// not invert its number.
	crc := ^crc32.Update(^seed, crc32.IEEETable, b[:16])
	crc = ^crc32.Update(^crc, crc32.IEEETable, make([]byte, 4))
	if ^crc32.Update(^crc, crc32.IEEETable, b[20:n]) != le.Uint32(b[16:]) {
		return nil
	}
	return b
}

// probeMinix finds the versions 1, 2 and 3 of the file system of Minix.
func probeMinix(r *reader) *Content {
	b := r.at(1024, 32)
	if b == nil {
		return nil
	}
	version, name := uint64(0), "LITTLE"
	var o binary.ByteOrder = le
	for _, o = range [...]binary.ByteOrder{le, be} {
		switch o.Uint16(b[16:]) {
		case 0x137f, 0x138f:
			version = 1
		case 0x2468, 0x2478:
			version = 2
		}
		if o.Uint16(b[24:]) == 0x4d5a {
			version = 3
		}
		if version != 0 {
			break
		}
		name = "BIG"
	}
	if version == 0 {
		return nil
	}
	block := uint64(1024)
	inodes, zones := uint64(o.Uint16(b)), uint64(o.Uint16(b[2:]))
	inodeMaps, zoneMaps, first, shift := uint64(o.Uint16(b[4:])), uint64(o.Uint16(b[6:])), uint64(o.Uint16(b[8:])), o.Uint16(b[10:])
	perBlock := block / 32
	switch version {
	case 2:
		zones, perBlock = uint64(o.Uint32(b[20:])), block/64
	case 3:
		inodes, zones = uint64(o.Uint32(b)), uint64(o.Uint32(b[20:]))
		inodeMaps, zoneMaps, first, shift = uint64(o.Uint16(b[6:])), uint64(o.Uint16(b[8:])), uint64(o.Uint16(b[10:])), o.Uint16(b[12:])
		block = uint64(o.Uint16(b[28:]))
		if !isPower2(block, 1024, 32<<10) {
			return nil
		}
		perBlock = block / 64
	}
	// The magic number is short, so the numbers of the superblock must fit
	// each other: the maps hold a bit for each inode and each zone.
	if shift != 0 || inodes == 0 || zones <= first || inodeMaps*block*8 < inodes+1 || zoneMaps*block*8 < zones-first+1 ||
		first < 2+inodeMaps+zoneMaps+(inodes+perBlock-1)/perBlock {
		return nil
	}
	c := &Content{Type: "minix", Usage: FileSystem}
	c.addUint("VERSION", version)
	c.blockSizes(block, block)
	c.add("ENDIANNESS", name)
	return c
}

// probeCramfs finds cramfs.
func probeCramfs(r *reader) *Content {
	b := r.at(0, 64)
	if b == nil {
		return nil
	}
	var o binary.ByteOrder = le
	name := "LITTLE"
	if o.Uint32(b) != 0x28cd3d45 {
		if o, name = be, "BIG"; o.Uint32(b) != 0x28cd3d45 {
			return nil
		}
	}
	size, version := o.Uint32(b[4:]), uint64(1)
	if o.Uint32(b[8:])&1 != 0 {
		version = 2
		if size < 64 || r.size > 0 && int64(size) > r.size {
			return nil
		}
		if size <= maxRead {
			// The checksum has zeros in its place.
			full := r.at(0, int(size))
			if full == nil {
				return nil
			}
			crc := crc32.Update(0, crc32.IEEETable, full[:32])
			crc = crc32.Update(crc, crc32.IEEETable, make([]byte, 4))
			if crc32.Update(crc, crc32.IEEETable, full[36:]) != o.Uint32(b[32:]) {
				return nil
			}
		}
	}
	c := &Content{Type: "cramfs", Usage: FileSystem}
	c.add("LABEL", label(b[48:64]))
	c.addUint("FSSIZE", uint64(size))
	c.addUint("VERSION", version)
	c.add("ENDIANNESS", name)
	return c
}

// probeRomfs finds romfs.
func probeRomfs(r *reader) *Content {
	b := r.at(0, 32)
	if b == nil || string(b[:8]) != "-rom1fs-" {
		return nil
	}
	size := be.Uint32(b[8:])
	n := min(size, 512)
	full := r.at(0, int(n))
	if full == nil || n%4 != 0 {
		return nil
	}
	// The sum of the first 512 bytes is 0.
	var sum uint32
	for i := 0; i < len(full); i += 4 {
		sum += be.Uint32(full[i:])
	}
	if sum != 0 {
		return nil
	}
	c := &Content{Type: "romfs", Usage: FileSystem}
	c.add("LABEL", label(b[16:32]))
	c.addUint("FSBLOCKSIZE", 1024)
	c.addUint("FSSIZE", uint64(size))
	c.addUint("BLOCK_SIZE", 1024)
	return c
}

// probeBFS finds the file system for the start of SCO UnixWare.
func probeBFS(r *reader) *Content {
	b := r.at(0, 4)
	if b == nil || le.Uint32(b) != 0x1badface {
		return nil
	}
	return &Content{Type: "bfs", Usage: FileSystem}
}
