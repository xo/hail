package zip

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"unicode/utf8"
)

// This file reads the central directory of an archive as zipinfo shows it.
// archive/zip does not give the fields that zipinfo -v prints, such as the
// offsets of the records and the internal attributes, and it refuses an
// archive with an error that zipinfo lists.

// The lengths of the records of an archive, with their signatures.
const (
	endLen       = 22
	locator64Len = 20
	end64Len     = 56
	entryLen     = 46
	localLen     = 30
)

// The signatures of the records.
var (
	endSig       = []byte("PK\x05\x06")
	locator64Sig = []byte("PK\x06\x07")
	end64Sig     = []byte("PK\x06\x06")
	entrySig     = []byte("PK\x01\x02")
	localSig     = []byte("PK\x03\x04")
)

// errNoEnd is the error of a file without a record of the end of the
// central directory.
var errNoEnd = errors.New("no end of the central directory")

// endRecord is the record at the end of the central directory.
type endRecord struct {
	// at is the offset of the record in the file, or of the record of
	// zip64 when the archive has one.
	at int64
	// disk is the number of this disk, and dirDisk the number of the disk
	// where the directory starts.
	disk, dirDisk uint32
	// here counts the entries on this disk, and total all entries.
	here, total uint64
	dirSize     uint64
	dirOff      uint64
	comment     []byte
	// cut is true when the file ends before the end of the comment.
	cut bool
	// zip64 is true when the archive has the record of zip64, and needed
	// when a field of the record needs it.
	zip64, needed bool
}

// findEnd returns the offset of the last record of the end of the central
// directory in the file r of the size size. It reads the whole file when it
// must, as zipinfo does.
func findEnd(r io.ReaderAt, size int64) (int64, error) {
	const block = 64 << 10
	buf := make([]byte, block+len(endSig)-1)
	// end is the offset after the last place where the signature can end.
	end := size - endLen + int64(len(endSig))
	for end >= int64(len(endSig)) {
		start := max(end-int64(len(buf)), 0)
		b := buf[:end-start]
		if _, err := r.ReadAt(b, start); err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		if i := bytes.LastIndex(b, endSig); i >= 0 {
			return start + int64(i), nil
		}
		if start == 0 {
			break
		}
		end = start + int64(len(endSig)) - 1
	}
	return 0, errNoEnd
}

// readEnd reads the record of the end of the central directory, without the
// fields of zip64, which [endRecord.read64] reads.
func readEnd(r io.ReaderAt, size int64) (*endRecord, error) {
	at, err := findEnd(r, size)
	if err != nil {
		return nil, err
	}
	var b [endLen]byte
	if _, err := r.ReadAt(b[:], at); err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	le := binary.LittleEndian
	e := &endRecord{
		at:      at,
		disk:    uint32(le.Uint16(b[4:])),
		dirDisk: uint32(le.Uint16(b[6:])),
		here:    uint64(le.Uint16(b[8:])),
		total:   uint64(le.Uint16(b[10:])),
		dirSize: uint64(le.Uint32(b[12:])),
		dirOff:  uint64(le.Uint32(b[16:])),
	}
	e.comment = make([]byte, le.Uint16(b[20:]))
	n, err := r.ReadAt(e.comment, at+endLen)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	e.cut = n < len(e.comment)
	return e, nil
}

// The results of [endRecord.read64].
const (
	// zip64OK says that the archive has no record of zip64, or that the
	// record is read.
	zip64OK = iota
	// zip64Moved says that the record is read, and that it was not where
	// its locator said.
	zip64Moved
	// zip64Bad says that the record is missing.
	zip64Bad
)

// read64 reads the record of zip64, when the archive has one, and puts its
// values in the fields that the short record leaves open.
func (e *endRecord) read64(r io.ReaderAt) int {
	loc := e.at - locator64Len
	var l [locator64Len]byte
	if loc < 0 || readFull(r, l[:], loc) != nil || !bytes.HasPrefix(l[:], locator64Sig) {
		return zip64OK
	}
	le := binary.LittleEndian
	startDisk, off, disks := le.Uint32(l[4:]), le.Uint64(l[8:]), le.Uint32(l[16:])
	if e.disk != 0xffff && e.disk != disks-1 {
		return zip64OK
	}
	if off > uint64(loc) {
		return zip64Bad
	}
	var b [end64Len]byte
	at, res := int64(off), zip64OK
	if readFull(r, b[:], at) != nil {
		return zip64Bad
	}
	if !bytes.HasPrefix(b[:], end64Sig) {
		// Bytes before the archive move the record.
		at, res = loc-end64Len, zip64Moved
		if at < 0 || readFull(r, b[:], at) != nil || !bytes.HasPrefix(b[:], end64Sig) {
			return zip64Bad
		}
	}
	dirDisk := le.Uint32(b[20:])
	here, total, dirSize, dirOff := le.Uint64(b[24:]), le.Uint64(b[32:]), le.Uint64(b[40:]), le.Uint64(b[48:])
	if le.Uint32(b[16:]) != startDisk ||
		e.dirDisk != 0xffff && e.dirDisk != dirDisk ||
		e.here != 0xffff && e.here != here ||
		e.total != 0xffff && e.total != total ||
		e.dirSize != 0xffffffff && e.dirSize != dirSize ||
		e.dirOff != 0xffffffff && e.dirOff != dirOff {
		return res
	}
	e.zip64, e.at = true, at
	e.needed = e.disk == 0xffff && startDisk != 0xffff || e.dirDisk == 0xffff && dirDisk != 0xffff ||
		e.here == 0xffff && here != 0xffff || e.total == 0xffff && total != 0xffff ||
		e.dirSize == 0xffffffff && dirSize != 0xffffffff || e.dirOff == 0xffffffff && dirOff != 0xffffffff
	if e.disk == 0xffff {
		e.disk = startDisk
	}
	e.dirDisk, e.here, e.total, e.dirSize, e.dirOff = dirDisk, here, total, dirSize, dirOff
	return res
}

// readFull fills b from the offset off of r.
func readFull(r io.ReaderAt, b []byte, off int64) error {
	n, err := r.ReadAt(b, off)
	if n == len(b) {
		return nil
	}
	if err == nil {
		err = io.ErrUnexpectedEOF
	}
	return err
}

// dirEntry is an entry of the central directory.
type dirEntry struct {
	// madeVer and madeHost are the version and the system that made the
	// entry, and needVer and needHost those that a reader needs.
	madeVer, madeHost byte
	needVer, needHost byte
	flags, method     uint16
	// dos holds the time in its low half and the date in its high half.
	dos         uint32
	crc         uint32
	csize, size uint64
	disk        uint32
	internal    uint16
	external    uint32
	offset      uint64
	// rawName is the name as the archive holds it, which the names of the
	// command line match, and name the name that zipinfo shows.
	rawName, name string
	// nameLen is the length that the entry gives for the name.
	nameLen int
	extra   []byte
	comment []byte
	// badZip64 is true when the field of zip64 is too short.
	badZip64 bool
	// warning says what is wrong with the name in UTF-8.
	warning string
}

// encrypted reports whether the data of e is encrypted.
func (e *dirEntry) encrypted() bool {
	return e.flags&1 != 0
}

// The errors of readEntry.
var (
	// errNoEntry says that the next record is not an entry.
	errNoEntry = errors.New("no entry of the central directory")
	// errCut says that the file ends inside the directory.
	errCut = errors.New("the central directory is cut")
)

// readEntry reads the next entry of the central directory from r. When the next record is not an entry, it
// returns errNoEntry and leaves the record in r.
func readEntry(r *bufio.Reader) (*dirEntry, error) {
	sig, _ := r.Peek(4)
	if len(sig) < 4 {
		return nil, errCut
	}
	if !bytes.Equal(sig, entrySig) {
		return nil, errNoEntry
	}
	var b [entryLen]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return nil, errCut
	}
	le := binary.LittleEndian
	e := &dirEntry{
		madeVer: b[4], madeHost: b[5], needVer: b[6], needHost: b[7],
		flags: le.Uint16(b[8:]), method: le.Uint16(b[10:]),
		dos: le.Uint32(b[12:]), crc: le.Uint32(b[16:]),
		csize: uint64(le.Uint32(b[20:])), size: uint64(le.Uint32(b[24:])),
		disk: uint32(le.Uint16(b[34:])), internal: le.Uint16(b[36:]),
		external: le.Uint32(b[38:]), offset: uint64(le.Uint32(b[42:])),
	}
	// Each length has 16 bits, so an entry never takes more than 192 kB.
	name := make([]byte, le.Uint16(b[28:]))
	e.extra = make([]byte, le.Uint16(b[30:]))
	e.comment = make([]byte, le.Uint16(b[32:]))
	for _, p := range [][]byte{name, e.extra, e.comment} {
		if _, err := io.ReadFull(r, p); err != nil {
			return nil, errCut
		}
	}
	e.nameLen = len(name)
	if i := bytes.IndexByte(name, 0); i >= 0 {
		name = name[:i]
	}
	e.rawName = string(name)
	e.name = e.rawName
	e.read64()
	return e, nil
}

// field is a field of the extra data of an entry.
type field struct {
	id   uint16
	data []byte
	// size is the size that the header of the field gives. It is more
	// than the length of data when the field is cut.
	size int
}

// fields returns the fields of the extra data extra. The last can be cut.
func fields(extra []byte) []field {
	var out []field
	for len(extra) >= 4 {
		f := field{id: binary.LittleEndian.Uint16(extra), size: int(binary.LittleEndian.Uint16(extra[2:]))}
		extra = extra[4:]
		n := min(f.size, len(extra))
		f.data, extra = extra[:n], extra[n:]
		out = append(out, f)
	}
	return out
}

// The IDs of the fields of the extra data that change what zipinfo shows.
const (
	extraZip64    = 0x0001
	extraPKUnix   = 0x000d
	extraUnicode  = 0x7075
	extraUnixOld  = 0x5855
	extraUnix2    = 0x7855
	extraUnix3    = 0x7875
	flagUTF8      = 1 << 11
	flagExtended  = 1 << 3
	dosMin        = 0x00210000
	dos2038       = 0x74320000
	encryptHeader = 12
)

// read64 puts the values of the field of zip64 in the fields of e that the
// entry leaves open.
func (e *dirEntry) read64() {
	at := 0
	for _, f := range fields(e.extra) {
		at += 4
		if f.size > len(f.data) {
			return
		}
		// Info-ZIP looks for the values up to the end of the extra data.
		d := e.extra[at:]
		at += f.size
		if f.id != extraZip64 {
			continue
		}
		for _, v := range []*uint64{&e.size, &e.csize, &e.offset} {
			if *v != 0xffffffff {
				continue
			}
			if len(d) < 8 {
				e.badZip64 = true
				return
			}
			*v, d = binary.LittleEndian.Uint64(d), d[8:]
		}
		if e.disk == 0xffff {
			if len(d) < 4 {
				e.badZip64 = true
				return
			}
			e.disk = binary.LittleEndian.Uint32(d)
		}
	}
}

// unicodeName returns the name of e in UTF-8, and false when e has none. A
// field that does not fit the name sets the warning of e.
func (e *dirEntry) unicodeName() (string, bool) {
	if e.flags&flagUTF8 != 0 {
		return e.rawName, true
	}
	name, ok := "", false
	for _, f := range fields(e.extra) {
		if f.size > len(f.data) {
			break
		}
		if f.id != extraUnicode {
			continue
		}
		if len(f.data) > 0 && f.data[0] > 1 {
			e.warning = "Unicode Path version > 1"
			break
		}
		if len(f.data) < 5 || binary.LittleEndian.Uint32(f.data[1:]) != crc32.ChecksumIEEE([]byte(e.rawName)) {
			e.warning = "Unicode Path checksum invalid"
			break
		}
		if name, ok = cString(f.data[5:]), true; name == "" {
			name = e.rawName
		}
	}
	return name, ok
}

// escapeName returns the name s with each character that is not ASCII as
// #U and four digits, or as #L and six.
func escapeName(s string) string {
	const digits = "0123456789abcdef"
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); {
		if s[i] < utf8.RuneSelf {
			b = append(b, s[i])
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		shift := 12
		b = append(b, '#', 'U')
		if r > 0xffff {
			shift = 20
			b[len(b)-1] = 'L'
		}
		for ; shift >= 0; shift -= 4 {
			b = append(b, digits[r>>shift&15])
		}
	}
	return string(b)
}

// unixTime returns the time of the last change of e that its extra data
// holds, in seconds since 1970, and false when it holds none. The field of
// the extended time stamp comes before the old fields of Unix.
func (e *dirEntry) unixTime() (int64, bool) {
	var t int64
	ok, newer := false, false
	// set takes the time v. A time after 2038 counts only when the date of
	// MS-DOS says the same.
	set := func(v uint32) {
		t, ok = int64(v), v&0x80000000 == 0 || e.dos >= dos2038
	}
	for _, f := range fields(e.extra) {
		if f.size > len(f.data) {
			break
		}
		d := f.data
		switch f.id {
		case extTimeID:
			ok, newer = false, true
			if len(d) >= 5 && d[0]&1 != 0 {
				set(binary.LittleEndian.Uint32(d[1:]))
			}
		case extraUnix2, extraUnix3:
			newer = true
		case extraUnixOld, extraPKUnix:
			if !newer && len(d) >= 8 {
				set(binary.LittleEndian.Uint32(d[4:]))
			}
		}
	}
	return t, ok
}
