package rar

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"strings"
	"time"

	"github.com/xo/magic/compress/rar"
)

// service is a block of an archive that is no file, such as the comment
// (CMT) or the recovery record (RR). The library does not list them, and
// the command lt does.
type service struct {
	rar.FileHeader
	// before is the number of files before the block.
	before int
	// percent is the size of a recovery record in percent, or 0.
	percent uint64
	// coder is the version of RAR that can read a block of RAR 1.5 to 4, or
	// 0.
	coder byte
}

// maxHeader is the size of the largest header that services reads.
const maxHeader = 2 << 20

// fileFacts holds what the library does not say of a file: the size of the
// dictionary of a file that is only stored, and the version of RAR that can
// extract a file of RAR 1.5 to 4.
type fileFacts struct {
	dictionary int64
	version    byte
	// after is true for a file that goes on in the next volume.
	after bool
}

// services returns the service blocks of the volume, and the facts of each
// file. It returns nil when the headers are encrypted, and what it
// has at the first fault.
func (v *volume) services() ([]service, []fileFacts) {
	if v.arc.Encrypted {
		return nil, nil
	}
	pos := v.arc.SFXSize
	switch {
	case v.arc.Format >= rar.RAR50:
		return v.services50(pos + 8)
	case v.arc.Format >= rar.RAR15:
		return v.services15(pos + 7)
	}
	return nil, nil
}

// read returns n bytes at the place at, or nil.
func (v *volume) read(at, n int64) []byte {
	if n < 0 || n > maxHeader || at < 0 || at > v.size-n {
		return nil
	}
	b := make([]byte, n)
	if k, _ := v.r.ReadAt(b, at); int64(k) < n {
		return nil
	}
	return b
}

// numbers reads the numbers of variable size in a header of RAR 5.
type numbers struct {
	b   []byte
	bad bool
}

// next returns the next number.
func (n *numbers) next() uint64 {
	v, k := binary.Uvarint(n.b)
	if k <= 0 {
		n.b, n.bad = nil, true
		return 0
	}
	n.b = n.b[k:]
	return v
}

// take returns the next k bytes.
func (n *numbers) take(k uint64) []byte {
	if k > uint64(len(n.b)) {
		n.b, n.bad = nil, true
		return make([]byte, min(k, 8))
	}
	b := n.b[:k]
	n.b = n.b[k:]
	return b
}

// services50 reads the blocks of RAR 5 from the place pos.
func (v *volume) services50(pos int64) ([]service, []fileFacts) {
	var list []service
	var files []fileFacts
	for pos < v.size {
		head := v.read(pos, min(v.size-pos, 14))
		if len(head) < 7 {
			return list, files
		}
		size, k := binary.Uvarint(head[4:])
		if k <= 0 || size > maxHeader {
			return list, files
		}
		body := v.read(pos+4+int64(k), int64(size))
		if body == nil {
			return list, files
		}
		pos += 4 + int64(k) + int64(size)
		n := &numbers{b: body}
		kind, flags := n.next(), n.next()
		var extra, data uint64
		if flags&1 != 0 {
			extra = n.next()
		}
		if flags&2 != 0 {
			data = n.next()
		}
		if n.bad || data > uint64(v.size) || extra > uint64(len(body)) {
			return list, files
		}
		pos += int64(data)
		switch kind {
		case 2:
			var s service
			s.parse50(n)
			files = append(files, fileFacts{dictionary: s.Dictionary})
		case 3:
			s := service{before: len(files)}
			s.PackedSize, s.Version = int64(data), 0
			s.parse50(n)
			if n.bad {
				return list, files
			}
			if s.Name == "RR" {
				s.percent = recoveryPercent(body[len(body)-int(extra):])
			}
			list = append(list, s)
		case 5:
			return list, files
		}
	}
	return list, files
}

// parse50 reads the fields of a service of RAR 5.
func (s *service) parse50(n *numbers) {
	flags := n.next()
	s.UnpackedSize = int64(n.next())
	s.Attributes = n.next()
	if flags&2 != 0 {
		s.Modified = time.Unix(int64(binary.LittleEndian.Uint32(n.take(4))), 0)
	}
	if flags&4 != 0 {
		s.CRC32, s.HasCRC32 = binary.LittleEndian.Uint32(n.take(4)), true
	}
	info := n.next()
	s.Method = rar.Method(info >> 7 & 7)
	s.Dictionary = 128 << 10 << (info >> 10 & 15)
	if info&0x3f == 1 {
		// RAR 7 has more sizes, and adds parts of a 32nd to each.
		s.Dictionary = 128 << 10 << min(info>>10&31, 23)
		s.Dictionary += s.Dictionary / 32 * int64(info>>15&31)
	}
	s.HostOS = rar.HostWindows
	if n.next() == 1 {
		s.HostOS = rar.HostUnix
	}
	s.Name = string(n.take(n.next()))
}

// recoveryPercent returns the size of the recovery record from the extra
// area of its header, whose record 7 holds the data of the service.
func recoveryPercent(extra []byte) uint64 {
	n := &numbers{b: extra}
	for len(n.b) > 0 && !n.bad {
		r := &numbers{b: n.take(n.next())}
		if r.next() == 7 {
			return r.next()
		}
	}
	return 0
}

// services15 reads the blocks of RAR 1.5 to 4 from the place pos.
func (v *volume) services15(pos int64) ([]service, []fileFacts) {
	var list []service
	var files []fileFacts
	for {
		h := v.read(pos, 7)
		if h == nil {
			return list, files
		}
		kind, flags, size := h[2], binary.LittleEndian.Uint16(h[3:]), int64(binary.LittleEndian.Uint16(h[5:]))
		if h = v.read(pos, size); size < 7 || h == nil {
			return list, files
		}
		next := pos + size
		if flags&0x8000 != 0 && size >= 11 {
			next += int64(binary.LittleEndian.Uint32(h[7:]))
		}
		if (kind == 0x74 || kind == 0x7a) && size >= 32 {
			var high int64
			if flags&0x100 != 0 && size >= 40 {
				high = int64(binary.LittleEndian.Uint32(h[32:]))
				next += high << 32
			}
			if kind == 0x7a {
				list = append(list, service15(h, flags, len(files), high))
			}
		}
		if kind == 0x74 {
			files = append(files, fileFacts{64 << 10 << (flags >> 5 & 7), h[24], flags&2 != 0})
		}
		if kind == 0x7b || next <= pos || next > v.size {
			return list, files
		}
		pos = next
	}
}

// service15 reads the header h of a service of RAR 3 and 4.
func service15(h []byte, flags uint16, files int, high int64) service {
	s := service{before: files}
	le := binary.LittleEndian
	s.PackedSize = high<<32 | int64(le.Uint32(h[7:]))
	s.UnpackedSize = int64(le.Uint32(h[11:]))
	s.HostOS = rar.HostMSDOS
	if h[15] == 3 {
		s.HostOS = rar.HostUnix
	}
	s.CRC32, s.HasCRC32 = le.Uint32(h[16:]), true
	s.Modified = dosTime(le.Uint32(h[20:]))
	s.coder, s.Method = h[24], rar.Method(h[25]-0x30)
	s.Dictionary = 64 << 10 << (flags >> 5 & 7)
	size, at := int(le.Uint16(h[26:])), 32
	if flags&0x100 != 0 {
		at += 8
	}
	if at+size <= len(h) {
		s.Name = string(h[at : at+size])
	}
	return s
}

// dosTime returns the time t of DOS, whose parts can be 0.
func dosTime(t uint32) time.Time {
	return time.Date(int(t>>25)+1980, time.Month(t>>21&15), int(t>>16&31), int(t>>11&31), int(t>>5&63), int(t&31)*2, 0, time.UTC)
}

// locked50 returns the main header of RAR 5 at the place pos with the mark
// that locks the archive.
func locked50(v *volume, pos int64) ([]byte, int64, error) {
	head := v.read(pos, min(v.size-pos, 14))
	if len(head) < 7 {
		return nil, 0, errHeader
	}
	size, k := binary.Uvarint(head[4:])
	if k <= 0 || size > maxHeader {
		return nil, 0, errHeader
	}
	b := v.read(pos, 4+int64(k)+int64(size))
	if b == nil {
		return nil, 0, errHeader
	}
	n := &numbers{b: b[4+k:]}
	kind, flags := n.next(), n.next()
	if flags&1 != 0 {
		n.next()
	}
	at := len(b) - len(n.b)
	n.next()
	if kind != 1 || n.bad || b[at]&0x10 != 0 {
		return nil, 0, errHeader
	}
	b[at] |= 0x10
	binary.LittleEndian.PutUint32(b, crc32.ChecksumIEEE(b[4:]))
	return b, pos, nil
}

// locked15 returns the main header of RAR 1.5 to 4 at the place pos with
// the mark that locks the archive.
func locked15(v *volume, pos int64) ([]byte, int64, error) {
	b := v.read(pos, 13)
	if b == nil || b[2] != 0x73 || binary.LittleEndian.Uint16(b[5:]) < 13 {
		return nil, 0, errHeader
	}
	b[3] |= 4
	binary.LittleEndian.PutUint16(b, uint16(crc32.ChecksumIEEE(b[2:])))
	return b, pos, nil
}

// cutArchive is an archive that is cut: what is there, then a gap that no
// read can start in, and then an end block.
type cutArchive struct {
	r io.ReaderAt
	// have is the size of what is there, and at the place of the end block.
	have, at int64
	end      string
}

// size returns the size with the end block.
func (c *cutArchive) size() int64 { return c.at + int64(len(c.end)) }

// ReadAt implements io.ReaderAt.
func (c *cutArchive) ReadAt(b []byte, off int64) (int, error) {
	switch {
	case off >= c.at:
		return strings.NewReader(c.end).ReadAt(b, off-c.at)
	case off >= c.have:
		return 0, io.EOF
	}
	n, err := c.r.ReadAt(b[:min(int64(len(b)), c.have-off)], off)
	if n == len(b) || err != nil && err != io.EOF {
		return n, err
	}
	// The library reads more than one header at a time, so a read that starts
	// before the gap gets zeros there. The checksum of the file finds them.
	clear(b[n:])
	if rest := b[min(int64(len(b)), c.at-off):]; len(rest) > 0 {
		if k := copy(rest, c.end); k < len(rest) {
			return len(b) - len(rest) + k, io.EOF
		}
	}
	return len(b), nil
}

// cutReader finds the first block of the volume v that is not whole, and
// returns a reader with an end block after it.
func cutReader(v *volume, format rar.Format) (*cutArchive, error) {
	pos := signature(v)
	if pos < 0 {
		return nil, errHeader
	}
	c := &cutArchive{r: v.r, end: "\xc4\x3d\x7b\x00\x40\x07\x00"}
	next := next15
	if pos += 7; format >= rar.RAR50 {
		pos++
		c.end, next = "\x1d\x77\x56\x51\x03\x05\x04\x00", next50
	}
	for n := 0; pos < v.size; n++ {
		at := next(v, pos)
		if at <= pos {
			if n == 0 {
				return nil, errHeader
			}
			// The header itself is cut.
			break
		}
		pos = at
	}
	c.at, c.have = pos, min(pos, v.size)
	return c, nil
}

// signature returns the place of the mark of RAR 1.5 to 7, or -1.
func signature(v *volume) int64 {
	b := v.read(0, min(v.size, maxHeader))
	return int64(bytes.Index(b, []byte("Rar!\x1a\x07")))
}

// next50 returns the place after the block of RAR 5 at pos and its data, or
// 0 when the header is not whole.
func next50(v *volume, pos int64) int64 {
	head := v.read(pos, min(v.size-pos, 14))
	if len(head) < 7 {
		return 0
	}
	size, k := binary.Uvarint(head[4:])
	if k <= 0 || size > maxHeader {
		return 0
	}
	b := v.read(pos, 4+int64(k)+int64(size))
	if b == nil || binary.LittleEndian.Uint32(b) != crc32.ChecksumIEEE(b[4:]) {
		return 0
	}
	n := &numbers{b: b[4+k:]}
	n.next()
	flags := n.next()
	if flags&1 != 0 {
		n.next()
	}
	pos += int64(len(b))
	if flags&2 != 0 {
		data := n.next()
		if n.bad || data > 1<<60 {
			return 0
		}
		pos += int64(data)
	}
	return pos
}

// next15 returns the place after the block of RAR 1.5 to 4 at pos and its
// data, or 0 when the header is not whole.
func next15(v *volume, pos int64) int64 {
	h := v.read(pos, 7)
	if h == nil {
		return 0
	}
	flags, size := binary.LittleEndian.Uint16(h[3:]), int64(binary.LittleEndian.Uint16(h[5:]))
	if h = v.read(pos, size); size < 7 || h == nil {
		return 0
	}
	pos += size
	if flags&0x8000 != 0 && size >= 11 {
		pos += int64(binary.LittleEndian.Uint32(h[7:]))
	}
	if h[2] == 0x74 && flags&0x100 != 0 && size >= 40 {
		pos += int64(binary.LittleEndian.Uint32(h[32:])&(1<<28-1)) << 32
	}
	return pos
}

// more reports whether a volume follows v. The volumes of RAR 1.5 to 2.x have
// no end block that says so, but the last file does.
func (v *volume) more() bool {
	if v.arc.More || !v.arc.Volume || v.arc.Format >= rar.RAR50 {
		return v.arc.More
	}
	_, facts := v.services()
	return len(facts) > 0 && facts[len(facts)-1].after
}
