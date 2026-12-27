package superblock

import (
	"fmt"
	"hash/crc32"
)

// Table is a table of partitions.
type Table struct {
	// Type is dos, gpt, or PMBR for a disk that a GPT must describe and that
	// has none.
	Type, UUID string
	Partitions []Partition
}

// Partition is one partition of a table. Start and Size count sectors of 512
// bytes.
type Partition struct {
	Number      int
	Start, Size uint64
	// Type is a number such as 0x83, or a GUID.
	Type       string
	UUID, Name string
	Flags      uint64
}

// partitionType is the type of the whole disk in the first sector of a disk
// with a GPT.
const partitionType = 0xee

// readTable reads the table of partitions, or returns nil.
func readTable(r *reader) *Table {
	b := r.at(0, 512)
	if b == nil || b[bootEnd] != 0x55 || b[bootEnd+1] != 0xaa || be.Uint32(b) == 0xc9c2d4c1 {
		return nil
	}
	protected, valid := false, true
	for e := b[bootEntries:bootEnd]; len(e) > 0; e = e[16:] {
		protected = protected || e[4] == partitionType
		valid = valid && e[0]&0x7f == 0
	}
	if protected {
		if t := readGPT(r); t != nil {
			return t
		}
		return &Table{Type: "PMBR"}
	}
	if !valid {
		return nil
	}
	// The first sector of a file system of Windows has the same end.
	if _, ok := readFAT(b); ok || probeNTFS(r) != nil || probeExFAT(r) != nil {
		return nil
	}
	return readDOS(r, b)
}

// maxPartitions is the most partitions of a table that the package reads.
const maxPartitions = 256

func isExtended(kind byte) bool {
	return kind == 0x05 || kind == 0x0f || kind == 0x85
}

func readDOS(r *reader, b []byte) *Table {
	t := &Table{Type: "dos"}
	id := le.Uint32(b[440:])
	if id != 0 {
		t.UUID = fmt.Sprintf("%08x", id)
	}
	scale := uint64(r.sector / 512)
	add := func(n int, e []byte, base uint64) {
		p := Partition{
			Number: n, Type: fmt.Sprintf("0x%x", e[4]), Flags: uint64(e[0]),
			Start: (base + uint64(le.Uint32(e[8:]))) * scale, Size: uint64(le.Uint32(e[12:])) * scale,
		}
		if id != 0 {
			p.UUID = fmt.Sprintf("%08x-%02x", id, n)
		}
		t.Partitions = append(t.Partitions, p)
	}
	entries := b[bootEntries:bootEnd]
	for i := range 4 {
		if e := entries[i*16:][:16]; le.Uint32(e[12:]) != 0 {
			add(i+1, e, 0)
		}
	}
	// The logical partitions are in a chain of sectors. Each names itself
	// and the next one.
	for i := range 4 {
		e := entries[i*16:][:16]
		if !isExtended(e[4]) || le.Uint32(e[12:]) == 0 {
			continue
		}
		start := uint64(le.Uint32(e[8:]))
		next := start
		for n := 5; n < maxPartitions; {
			b := r.at(int64(next)*r.sector, 512)
			if b == nil || b[bootEnd] != 0x55 || b[bootEnd+1] != 0xaa {
				break
			}
			links := b[bootEntries:bootEnd]
			following := uint64(0)
			for i := range 4 {
				e := links[i*16:][:16]
				switch {
				case le.Uint32(e[12:]) == 0:
				case isExtended(e[4]):
					if following == 0 {
						following = start + uint64(le.Uint32(e[8:]))
					}
				default:
					add(n, e, next)
					n++
				}
			}
			if following <= next {
				// A chain that does not go forward has no end.
				break
			}
			next = following
		}
		break
	}
	return t
}

// readGPT reads the first GPT that is correct, of the two of a disk.
func readGPT(r *reader) *Table {
	if t := gptAt(r, 1); t != nil {
		return t
	}
	if last := r.size/r.sector - 1; last > 1 {
		return gptAt(r, last)
	}
	return nil
}

func gptAt(r *reader, n int64) *Table {
	b := r.at(n*r.sector, 512)
	if b == nil || string(b[:8]) != "EFI PART" || le.Uint64(b[24:]) != uint64(n) {
		return nil
	}
	size := int(le.Uint32(b[12:]))
	if size < 92 || int64(size) > r.sector {
		return nil
	}
	if b = r.at(n*r.sector, size); b == nil {
		return nil
	}
	crc := crc32.Update(0, crc32.IEEETable, b[:16])
	crc = crc32.Update(crc, crc32.IEEETable, make([]byte, 4))
	if crc32.Update(crc, crc32.IEEETable, b[20:]) != le.Uint32(b[16:]) {
		return nil
	}
	first, last := le.Uint64(b[40:]), le.Uint64(b[48:])
	at, count, each := le.Uint64(b[72:]), uint64(le.Uint32(b[80:])), uint64(le.Uint32(b[84:]))
	if last < first || each < 128 || each > maxRead || count == 0 || count*each > maxRead || at > 1<<50 {
		return nil
	}
	entries := r.at(int64(at)*r.sector, int(count*each))
	if entries == nil || crc32.ChecksumIEEE(entries) != le.Uint32(b[88:]) {
		return nil
	}
	t := &Table{Type: "gpt", UUID: guid(b[56:72])}
	scale := uint64(r.sector / 512)
	for i := range int(count) {
		e := entries[uint64(i)*each:]
		if allZero(e[:16]) || len(t.Partitions) == maxPartitions {
			continue
		}
		start, end := le.Uint64(e[32:]), le.Uint64(e[40:])
		if start < first || end > last || end < start {
			continue
		}
		t.Partitions = append(t.Partitions, Partition{
			Number: i + 1, Start: start * scale, Size: (end - start + 1) * scale,
			Type: guid(e[:16]), UUID: guid(e[16:32]), Name: label16(e[56:128], le.Uint16), Flags: le.Uint64(e[48:]),
		})
	}
	return t
}

// inPartition reports whether the n bytes at off belong to a partition of the
// data. What is at the end of the last partition is also at the end of the
// disk.
func (r *reader) inPartition(off, n int64) bool {
	t := readTable(r)
	if t == nil {
		return false
	}
	first, last := uint64(off)/512, uint64(off+n-1)/512
	for _, p := range t.Partitions {
		if first >= p.Start && last < p.Start+p.Size {
			return true
		}
	}
	return false
}
