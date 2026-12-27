package superblock

import (
	"crypto/md5"
	"fmt"
	"strings"
)

// The offset of the entries of partitions in the first sector, and of the two
// bytes that end it.
const (
	bootEntries = 446
	bootEnd     = 510
)

// fatInfo holds the sizes in the first sector of FAT, in bytes and sectors.
type fatInfo struct {
	bits            int
	sector, cluster int64
	// fats, root and data are the first sectors of the tables, of the root
	// folder and of the files.
	fats, root, data  int64
	rootEntries       int64
	sectors, clusters int64
	rootCluster       uint32
	fatSectors, nfats int64
	label, serial     int
}

// readFAT reads the first sector of FAT, and checks that its numbers fit each
// other.
func readFAT(b []byte) (f fatInfo, ok bool) {
	if !namedFAT(b) || string(b[3:11]) == "NTFS    " || string(b[3:11]) == "EXFAT   " {
		return f, false
	}
	f.sector, f.cluster = int64(le.Uint16(b[11:])), int64(b[13])
	reserved := int64(le.Uint16(b[14:]))
	f.nfats, f.rootEntries = int64(b[16]), int64(le.Uint16(b[17:]))
	f.sectors = int64(le.Uint16(b[19:]))
	if f.sectors == 0 {
		f.sectors = int64(le.Uint32(b[32:]))
	}
	f.fatSectors = int64(le.Uint16(b[22:]))
	old := f.fatSectors != 0
	if !old {
		f.fatSectors = int64(le.Uint32(b[36:]))
	}
	media := b[21]
	if !isPower2(uint64(f.sector), 512, 4096) || !isPower2(uint64(f.cluster), 1, 128) ||
		reserved == 0 || f.nfats == 0 || media < 0xf8 && media != 0xf0 || f.fatSectors == 0 {
		return f, false
	}
	rootSectors := (f.rootEntries*32 + f.sector - 1) / f.sector
	f.fats = reserved
	f.root = reserved + f.nfats*f.fatSectors
	f.data = f.root + rootSectors
	if f.data > f.sectors {
		return f, false
	}
	f.clusters = (f.sectors - f.data) / f.cluster
	const maxClusters = 0x0ffffff6
	if f.clusters > maxClusters {
		return f, false
	}
	switch {
	case !old:
		f.bits, f.label, f.serial = 32, 71, 67
		f.rootCluster = le.Uint32(b[44:])
	case f.clusters < 4085:
		f.bits, f.label, f.serial = 12, 43, 39
	default:
		f.bits, f.label, f.serial = 16, 43, 39
	}
	return f, true
}

// probeFAT finds FAT12, FAT16 and FAT32.
func probeFAT(r *reader) *Content {
	b := r.at(0, 512)
	if b == nil {
		return nil
	}
	f, ok := readFAT(b)
	if !ok || f.bits == 32 && !freeSpaceSector(r, b, f.sector) {
		return nil
	}
	c := &Content{Type: "vfat", Usage: FileSystem}
	version := map[int]string{12: "FAT12", 16: "FAT16", 32: "FAT32"}[f.bits]
	if f.bits != 32 {
		c.add("SEC_TYPE", "msdos")
	}
	// The byte before the number is 0x28 or 0x29 when the fields are there.
	extended := b[f.serial-1] == 0x28 || b[f.serial-1] == 0x29
	if name := b[f.label : f.label+11]; extended && string(name) != "NO NAME    " {
		c.add("LABEL_FATBOOT", fatLabel(name))
	}
	c.add("LABEL", f.rootLabel(r))
	if extended || f.bits == 32 {
		c.add("UUID", serial(le.Uint32(b[f.serial:])))
	}
	c.add("VERSION", version)
	c.blockSizes(uint64(f.sector*f.cluster), uint64(f.sector))
	c.addUint("FSSIZE", uint64(f.sectors*f.sector))
	return c
}

// namedFAT reports whether the first sector b looks like one of FAT: it starts
// with a jump, it has the end of a boot sector, or it names the type.
func namedFAT(b []byte) bool {
	if b[0] == 0xeb || b[0] == 0xe9 || b[bootEnd] == 0x55 && b[bootEnd+1] == 0xaa {
		return true
	}
	switch string(b[54:62]) {
	case "FAT12   ", "FAT16   ", "FAT     ", "MSDOS\x00\x00\x00":
		return true
	}
	return string(b[82:90]) == "FAT32   " || string(b[82:87]) == "MSWIN"
}

// freeSpaceSector reports whether the sector with the free space of FAT32 is
// correct, or not used.
func freeSpaceSector(r *reader, b []byte, sector int64) bool {
	n := int64(le.Uint16(b[48:]))
	if n == 0 || n == 0xffff {
		return true
	}
	s := r.at(n*sector, 512)
	return s != nil && (string(s[:4]) == "RRaA" && string(s[484:488]) == "rrAa" || allZero(s[:4]) && allZero(s[484:488]))
}

func fatLabel(b []byte) string {
	s := label(b)
	if strings.HasPrefix(s, "\x05") {
		// The byte 0xe5 marks a file that was removed, so 0x05 stands for it.
		s = "\xe5" + s[1:]
	}
	return s
}

// rootLabel returns the label of the volume in the root folder.
func (f *fatInfo) rootLabel(r *reader) string {
	if f.bits != 32 {
		s, _ := folderLabel(r.upTo(f.root*f.sector, f.rootEntries*32))
		return s
	}
	const maxClusters = 64
	next := f.rootCluster
	for range maxClusters {
		if next < 2 || int64(next)-2 >= f.clusters {
			return ""
		}
		off := (f.data + (int64(next)-2)*f.cluster) * f.sector
		if s, done := folderLabel(r.upTo(off, f.cluster*f.sector)); done {
			return s
		}
		e := r.at(f.fats*f.sector+int64(next)*4, 4)
		if e == nil {
			return ""
		}
		next = le.Uint32(e) & 0x0fffffff
	}
	return ""
}

// upTo returns n bytes from off, or less when the data ends before them.
func (r *reader) upTo(off, n int64) []byte {
	if r.size > 0 {
		n = min(n, r.size-off)
	}
	return r.at(off, int(min(n, maxRead)))
}

// folderLabel finds the label in the entries b of a folder of FAT. done is
// true when the folder has no more entries, or when the label is found.
func folderLabel(b []byte) (s string, done bool) {
	const volume, folder, long = 0x08, 0x10, 0x0f
	for ; len(b) >= 32; b = b[32:] {
		switch {
		case b[0] == 0:
			return "", true
		case b[0] == 0xe5, b[11]&0x3f == long, b[11]&(volume|folder) != volume,
			le.Uint16(b[20:]) != 0 || le.Uint16(b[26:]) != 0:
			continue
		}
		return fatLabel(b[:11]), true
	}
	return "", false
}

// probeExFAT finds exFAT.
func probeExFAT(r *reader) *Content {
	b := r.at(0, 512)
	if b == nil || string(b[3:11]) != "EXFAT   " || !allZero(b[11:64]) || b[bootEnd] != 0x55 || b[bootEnd+1] != 0xaa {
		return nil
	}
	sectorBits, clusterBits := b[108], b[109]
	if sectorBits < 9 || sectorBits > 12 || clusterBits > 25-sectorBits {
		return nil
	}
	sector := int64(1) << sectorBits
	// The checksum covers the first 11 sectors, without the fields that change.
	boot, sums := r.at(0, int(11*sector)), r.at(11*sector, int(sector))
	if boot == nil || sums == nil {
		return nil
	}
	var crc uint32
	for i, c := range boot {
		if i != 106 && i != 107 && i != 112 {
			crc = (crc<<31 | crc>>1) + uint32(c)
		}
	}
	for ; len(sums) >= 4 && le.Uint32(sums) == crc; sums = sums[4:] {
	}
	if len(sums) != 0 {
		return nil
	}
	c := &Content{Type: "exfat", Usage: FileSystem}
	c.add("LABEL", exfatLabel(r, b, sectorBits, clusterBits))
	c.add("UUID", serial(le.Uint32(b[100:])))
	c.add("VERSION", fmt.Sprintf("%d.%d", b[105], b[104]))
	c.blockSizes(uint64(sector), uint64(sector))
	c.addUint("FSSIZE", le.Uint64(b[72:])<<sectorBits)
	return c
}

// exfatLabel returns the label in the root folder of exFAT.
func exfatLabel(r *reader, b []byte, sectorBits, clusterBits uint8) string {
	fat, heap := int64(le.Uint32(b[80:]))<<sectorBits, int64(le.Uint32(b[88:]))<<sectorBits
	clusters, next := le.Uint32(b[92:]), le.Uint32(b[96:])
	size := int64(1) << (sectorBits + clusterBits)
	const maxEntries = 10000
	for seen := int64(0); seen < maxEntries; {
		if next < 2 || next-2 >= clusters {
			return ""
		}
		off := heap + int64(next-2)*size
		for at := int64(0); at < size && seen < maxEntries; at, seen = at+32, seen+1 {
			e := r.at(off+at, 32)
			if e == nil || e[0] == 0 {
				return ""
			}
			if e[0] == 0x83 {
				return label16(e[2:2+2*min(int(e[1]), 11)], le.Uint16)
			}
		}
		e := r.at(fat+int64(next)*4, 4)
		if e == nil {
			return ""
		}
		next = le.Uint32(e)
	}
	return ""
}

// probeNTFS finds NTFS. Its label is an attribute of the file $Volume, which
// is the record 3 of the table of files.
func probeNTFS(r *reader) *Content {
	b := r.at(0, 512)
	if b == nil || string(b[3:11]) != "NTFS    " {
		return nil
	}
	sector, perCluster := int64(le.Uint16(b[11:])), int64(b[13])
	if b[13] > 128 {
		// A large cluster is a negative power of two.
		if b[13] < 256-16 {
			return nil
		}
		perCluster = 1 << -int8(b[13])
	}
	if !isPower2(uint64(sector), 256, 4096) || !isPower2(uint64(perCluster), 1, 64<<10) || !allZero(b[14:21]) || !allZero(b[22:24]) || !allZero(b[32:36]) {
		return nil
	}
	cluster := sector * perCluster
	recordSize := int64(int8(b[64]))
	if recordSize > 0 {
		recordSize *= cluster
	} else if recordSize < 0 && recordSize >= -31 {
		recordSize = 1 << -recordSize
	}
	sectors, table, mirror := le.Uint64(b[40:]), le.Uint64(b[48:]), le.Uint64(b[56:])
	last := sectors / uint64(perCluster)
	if !isPower2(uint64(recordSize), 256, 64<<10) || cluster > 2<<20 || table >= last || mirror >= last || sectors > 1<<53 {
		return nil
	}
	off := int64(table) * cluster
	if !r.has(off, "FILE") {
		return nil
	}
	record := r.at(off+3*recordSize, int(recordSize))
	if record == nil || string(record[:4]) != "FILE" {
		return nil
	}
	c := &Content{Type: "ntfs", Usage: FileSystem}
	c.add("LABEL", ntfsLabel(record))
	c.blockSizes(uint64(cluster), uint64(sector))
	c.addUint("FSSIZE", sectors*uint64(sector))
	c.add("UUID", fmt.Sprintf("%016X", le.Uint64(b[72:])))
	return c
}

func ntfsLabel(b []byte) string {
	const volumeName, end = 0x60, 0xffffffff
	for at := uint64(le.Uint16(b[20:])); at+24 <= uint64(len(b)); {
		a := b[at:]
		kind, n := le.Uint32(a), uint64(le.Uint32(a[4:]))
		if kind == end || n < 24 || n > uint64(len(a)) {
			return ""
		}
		if kind == volumeName {
			size, from := uint64(le.Uint32(a[16:])), uint64(le.Uint16(a[20:]))
			if from+size > uint64(len(a)) {
				return ""
			}
			return label16(a[from:from+size], le.Uint16)
		}
		at += n
	}
	return ""
}

// hfsNamespace is the UUID that the UUID of a volume of HFS+ is made from.
const hfsNamespace = "\xb3\xe2\x0f\x39\xf2\x92\x11\xd6\x97\xa4\x00\x30\x65\x43\xec\xac"

// probeHFSPlus finds HFS+ and HFSX, also in a volume of HFS.
func probeHFSPlus(r *reader) *Content {
	b := r.at(1024, 512)
	if b == nil {
		return nil
	}
	var start int64
	if string(b[:2]) == "BD" {
		if s := string(b[124:126]); s != "H+" && s != "HX" {
			return nil
		}
		// The size of a block of HFS, the first block in sectors, and the
		// first block of HFS+ in it.
		start = int64(be.Uint16(b[28:]))*512 + int64(be.Uint16(b[126:]))*int64(be.Uint32(b[20:]))
		if b = r.at(start+1024, 512); b == nil {
			return nil
		}
	}
	if s := string(b[:4]); s != "H+\x00\x04" && s != "HX\x00\x05" {
		return nil
	}
	block := int64(be.Uint32(b[40:]))
	if !isPower2(uint64(block), 512, 1<<20) {
		return nil
	}
	c := &Content{Type: "hfsplus", Usage: FileSystem}
	if id := b[104:112]; !allZero(id) {
		sum := md5.Sum(append([]byte(hfsNamespace), id...))
		sum[6] = sum[6]&0x0f | 0x30
		sum[8] = sum[8]&0x3f | 0x80
		c.add("UUID", FormatUUID(sum[:]))
	}
	c.blockSizes(uint64(block), uint64(block))
	name, ok := hfsLabel(r, start, block, b[272:352])
	if !ok {
		return nil
	}
	c.add("LABEL", name)
	return c
}

// hfsLabel returns the name of the root folder, which is in the first record
// of the first leaf of the catalog. fork holds the place of the catalog. ok is
// false when the data does not hold the catalog.
func hfsLabel(r *reader, start, block int64, fork []byte) (name string, ok bool) {
	inside := false
	at := func(off int64, n int) []byte {
		inside = false
		for e := fork[16:]; len(e) >= 8; e = e[8:] {
			first, size := int64(be.Uint32(e)), int64(be.Uint32(e[4:]))*block
			if off < size {
				inside = true
				return r.at(start+first*block+off, n)
			}
			off -= size
		}
		return nil
	}
	head := at(0, 256)
	if head == nil {
		return "", !inside
	}
	if head[8] != 1 || be.Uint32(head[20:]) == 0 {
		return "", true
	}
	leaf, size := int64(be.Uint32(head[24:])), int(be.Uint16(head[32:]))
	if !isPower2(uint64(size), 512, 32<<10) {
		return "", true
	}
	node := at(leaf*int64(size), size)
	if node == nil || int8(node[8]) != -1 || be.Uint16(node[10:]) == 0 {
		return "", true
	}
	// The key of the root folder has the parent 1.
	key := node[14:]
	n := int(be.Uint16(key[6:])) * 2
	if be.Uint32(key[2:]) != 1 || n > 255*2 || 8+n > len(key) {
		return "", true
	}
	return label16(key[8:8+n], be.Uint16), true
}

// probeAPFS finds a container of APFS.
func probeAPFS(r *reader) *Content {
	b := r.at(0, 88)
	if b == nil || string(b[32:36]) != "NXSB" || le.Uint16(b[24:]) != 1 || le.Uint16(b[26:]) != 0x8000 || le.Uint32(b[28:]) != 0 {
		return nil
	}
	block := le.Uint32(b[36:])
	if !isPower2(uint64(block), 4096, 64<<10) {
		return nil
	}
	if b = r.at(0, int(block)); b == nil {
		return nil
	}
	// The checksum is the one of Fletcher with 64 bits.
	var lo, hi uint64
	const mod = 1<<32 - 1
	for i := 8; i < len(b); i += 4 {
		lo = (lo + uint64(le.Uint32(b[i:]))) % mod
		hi = (hi + lo) % mod
	}
	c1 := mod - (lo+hi)%mod
	c2 := mod - (lo+c1)%mod
	if le.Uint64(b) != c2<<32|c1 {
		return nil
	}
	c := &Content{Type: "apfs", Usage: FileSystem}
	c.add("UUID", uuid(b[72:88]))
	c.blockSizes(uint64(block), uint64(block))
	return c
}
