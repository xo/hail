package sz

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"unicode/utf16"
)

// Signature starts every .7z file.
const Signature = "7z\xbc\xaf\x27\x1c"

// signatureSize is the size of the header at the start of the file.
const signatureSize = 32

// The identifiers of the parts of a header.
const (
	idEnd = iota
	idHeader
	idArchiveProperties
	idAdditionalStreams
	idMainStreams
	idFiles
	idPackInfo
	idUnpackInfo
	idSubStreams
	idSize
	idCRC
	idFolder
	idUnpackSize
	idNumUnpackStream
	idEmptyStream
	idEmptyFile
	idAnti
	idNames
	idCTime
	idATime
	idMTime
	idAttributes
	idComment
	idEncodedHeader
	idStartPos
	idDummy
)

const (
	// maxHeader is the largest header that the package reads, after it is
	// unpacked. A header needs about 100 bytes for a file.
	maxHeader = 256 << 20
	// maxCoders is the most coders of a folder that the package reads. 7-Zip
	// writes at most five.
	maxCoders = 32
	// maxItems is the most files, and the most folders, of an archive that
	// the package reads. It bounds the memory that a small packed header
	// can ask for.
	maxItems = 2 << 20
)

// Password asks for the password of an archive. The reader calls it when a
// stream needs one.
type Password func() (string, error)

// Archive is an open .7z file.
type Archive struct {
	Files   []File
	Folders []Folder
	// HeaderSize is the size of the headers, and Size the size of the
	// archive without the bytes after its end.
	HeaderSize, Size int64
	// HeaderEncrypted is true when the header needed the password.
	HeaderEncrypted bool

	r         io.ReaderAt
	packStart int64
	packSizes []uint64
	// packPos holds the place of each packed stream after packStart.
	packPos []uint64
	keys    keyCache
}

// streams holds what a list of streams of the header says.
type streams struct {
	packPos   uint64
	packSizes []uint64
	folders   []Folder
	// sizes, crcs and hasCRC hold the size and the CRC of the data of
	// each file, one folder after the other.
	sizes  []uint64
	crcs   []uint32
	hasCRC []bool
}

// Open reads the header of the archive r of size bytes. It calls password
// when the header is encrypted.
func Open(r io.ReaderAt, size int64, password Password) (*Archive, error) {
	var head [signatureSize]byte
	if n, err := r.ReadAt(head[:], 0); n < len(head) {
		switch {
		case n >= len(Signature) && string(head[:len(Signature)]) == Signature:
			return nil, ErrTruncated
		case err != nil && !errors.Is(err, io.EOF):
			return nil, err
		}
		return nil, ErrFormat
	}
	if string(head[:len(Signature)]) != Signature {
		return nil, ErrFormat
	}
	if head[6] != 0 || crc32.ChecksumIEEE(head[12:]) != binary.LittleEndian.Uint32(head[8:]) {
		return nil, ErrFormat
	}
	next := binary.LittleEndian.Uint64(head[12:])
	length := binary.LittleEndian.Uint64(head[20:])
	a := &Archive{r: r, packStart: signatureSize, HeaderSize: signatureSize, Size: signatureSize}
	if length == 0 {
		if next != 0 || binary.LittleEndian.Uint32(head[28:]) != 0 {
			return nil, ErrHeader
		}
		return a, nil
	}
	rest := uint64(size) - signatureSize
	if next > rest || length > rest-next {
		return nil, ErrTruncated
	}
	if length > maxHeader {
		return nil, ErrMemory
	}
	a.HeaderSize += int64(length)
	a.Size = int64(signatureSize + next + length)
	buf := make([]byte, length)
	if n, err := r.ReadAt(buf, int64(signatureSize+next)); n < len(buf) {
		if err == nil || errors.Is(err, io.EOF) {
			err = ErrTruncated
		}
		return nil, err
	}
	if crc32.ChecksumIEEE(buf) != binary.LittleEndian.Uint32(head[28:]) {
		return nil, ErrHeaderCRC
	}
	// 7-Zip packs a header once, and the format lets a header be packed
	// again. The bound ends a header that names itself.
	for range 4 {
		p := &parser{buf: buf}
		id, err := p.number()
		if err != nil {
			return nil, err
		}
		switch id {
		case idHeader:
			if err := a.header(p); err != nil {
				return nil, err
			}
			return a, nil
		case idEncodedHeader:
			if buf, err = a.unpackHeader(p, password); err != nil {
				return nil, err
			}
			if len(buf) == 0 {
				return a, nil
			}
		default:
			return nil, ErrHeader
		}
	}
	return nil, ErrHeader
}

// unpackHeader returns the header that the packed header p names.
func (a *Archive) unpackHeader(p *parser, password Password) ([]byte, error) {
	s, err := p.streams()
	if err != nil {
		return nil, err
	}
	if len(s.folders) == 0 {
		return nil, nil
	}
	if len(s.folders) > 1 {
		return nil, ErrHeader
	}
	if err := a.setStreams(s); err != nil {
		return nil, err
	}
	for _, n := range a.packSizes {
		a.HeaderSize += int64(n)
	}
	f := &a.Folders[0]
	a.HeaderEncrypted = a.HeaderEncrypted || f.Encrypted()
	size := f.Size()
	if size > maxHeader {
		return nil, ErrMemory
	}
	bad := func(err error) error {
		if a.HeaderEncrypted && (errors.Is(err, ErrData) || errors.Is(err, ErrDataEnd) || errors.Is(err, ErrHeaderCRC)) {
			return ErrPassword
		}
		return err
	}
	r, err := a.open(0, password)
	if err != nil {
		return nil, bad(err)
	}
	// The buffer grows with the data that arrives, and not with the size
	// that the header claims.
	var buf bytes.Buffer
	n, err := io.Copy(&buf, r)
	if err != nil {
		return nil, bad(err)
	}
	if uint64(n) != size || f.hasCRC && crc32.ChecksumIEEE(buf.Bytes()) != f.crc {
		return nil, bad(ErrHeaderCRC)
	}
	a.Folders = nil
	return buf.Bytes(), nil
}

// setStreams takes the packed streams and the folders of s, and checks that
// they lie in the archive.
func (a *Archive) setStreams(s *streams) error {
	a.packSizes, a.packPos = s.packSizes, make([]uint64, len(s.packSizes))
	pos := s.packPos
	end := uint64(a.Size - signatureSize)
	for i, n := range s.packSizes {
		a.packPos[i] = pos
		if pos > end || n > end-pos {
			return ErrTruncated
		}
		pos += n
	}
	a.Folders = s.folders
	first := 0
	for i := range a.Folders {
		f := &a.Folders[i]
		f.first = first
		first += len(f.Packed)
	}
	if first > len(s.packSizes) {
		return ErrHeader
	}
	return nil
}

// PackedSize returns the size of the packed streams of the folder i.
func (a *Archive) PackedSize(i int) uint64 {
	f := &a.Folders[i]
	var n uint64
	for _, s := range a.packSizes[f.first : f.first+len(f.Packed)] {
		n += s
	}
	return n
}

// header reads the header p after its identifier.
func (a *Archive) header(p *parser) error {
	id, err := p.number()
	if err != nil {
		return err
	}
	if id == idArchiveProperties {
		for {
			t, err := p.number()
			if err != nil {
				return err
			}
			if t == idEnd {
				break
			}
			if _, err := p.block(); err != nil {
				return err
			}
		}
		if id, err = p.number(); err != nil {
			return err
		}
	}
	if id == idAdditionalStreams {
		// Streams that hold parts of the header. No release of 7-Zip
		// writes them.
		return ErrHeader
	}
	s := &streams{}
	if id == idMainStreams {
		if s, err = p.streams(); err != nil {
			return err
		}
		if id, err = p.number(); err != nil {
			return err
		}
	}
	if err := a.setStreams(s); err != nil {
		return err
	}
	if id == idFiles {
		if a.Files, err = p.files(s); err != nil {
			return err
		}
		if id, err = p.number(); err != nil {
			return err
		}
	} else if len(s.sizes) > 0 {
		return ErrHeader
	}
	if id != idEnd {
		return ErrHeader
	}
	return nil
}

// parser reads the parts of a header.
type parser struct {
	buf []byte
}

// byte returns the next byte.
func (p *parser) byte() (byte, error) {
	if len(p.buf) == 0 {
		return 0, ErrHeader
	}
	b := p.buf[0]
	p.buf = p.buf[1:]
	return b, nil
}

// take returns the next n bytes.
func (p *parser) take(n uint64) ([]byte, error) {
	if n > uint64(len(p.buf)) {
		return nil, ErrHeader
	}
	b := p.buf[:n]
	p.buf = p.buf[n:]
	return b, nil
}

// number returns the next number. The bits that are set at the top of its
// first byte count the bytes after it.
func (p *parser) number() (uint64, error) {
	first, err := p.byte()
	if err != nil {
		return 0, err
	}
	var v uint64
	mask := byte(0x80)
	for i := range 8 {
		if first&mask == 0 {
			return v | uint64(first&(mask-1))<<(8*i), nil
		}
		b, err := p.byte()
		if err != nil {
			return 0, err
		}
		v |= uint64(b) << (8 * i)
		mask >>= 1
	}
	return v, nil
}

// count returns the next number, which counts things that each need at
// least one bit, or one byte when bytes is true, of the rest of the header.
func (p *parser) count(bytes bool) (int, error) {
	n, err := p.number()
	if err != nil {
		return 0, err
	}
	limit := uint64(len(p.buf))
	if !bytes {
		limit *= 8
	}
	if n > limit {
		return 0, ErrHeader
	}
	return int(n), nil
}

// block returns a part of the header with its size before it.
func (p *parser) block() ([]byte, error) {
	n, err := p.number()
	if err != nil {
		return nil, err
	}
	return p.take(n)
}

// bits returns n bits, the highest bit of each byte first.
func (p *parser) bits(n int) ([]bool, error) {
	b, err := p.take((uint64(n) + 7) / 8)
	if err != nil {
		return nil, err
	}
	v := make([]bool, n)
	for i := range v {
		v[i] = b[i/8]&(0x80>>(i%8)) != 0
	}
	return v, nil
}

// optionalBits returns n bits, or n times true when the byte before them is
// not 0.
func (p *parser) optionalBits(n int) ([]bool, error) {
	all, err := p.byte()
	if err != nil {
		return nil, err
	}
	if all == 0 {
		return p.bits(n)
	}
	v := make([]bool, n)
	for i := range v {
		v[i] = true
	}
	return v, nil
}

// digests returns n CRCs, and which of them the header holds. The caller
// checked n against the size of the header.
func (p *parser) digests(n int) ([]uint32, []bool, error) {
	has, err := p.optionalBits(n)
	if err != nil {
		return nil, nil, err
	}
	crcs := make([]uint32, n)
	for i := range crcs {
		if !has[i] {
			continue
		}
		b, err := p.take(4)
		if err != nil {
			return nil, nil, err
		}
		crcs[i] = binary.LittleEndian.Uint32(b)
	}
	return crcs, has, nil
}

// streams reads a list of packed streams, folders and files.
func (p *parser) streams() (*streams, error) {
	s := &streams{}
	id, err := p.number()
	if err != nil {
		return nil, err
	}
	if id == idPackInfo {
		if err := p.packInfo(s); err != nil {
			return nil, err
		}
		if id, err = p.number(); err != nil {
			return nil, err
		}
	}
	if id == idUnpackInfo {
		if err := p.unpackInfo(s); err != nil {
			return nil, err
		}
		if id, err = p.number(); err != nil {
			return nil, err
		}
	}
	if id == idSubStreams {
		if err := p.subStreams(s); err != nil {
			return nil, err
		}
		if id, err = p.number(); err != nil {
			return nil, err
		}
	} else {
		for i := range s.folders {
			f := &s.folders[i]
			f.Files = 1
			s.add(f.Size(), f.crc, f.hasCRC)
		}
	}
	if id != idEnd {
		return nil, ErrHeader
	}
	return s, nil
}

// add adds the data of a file.
func (s *streams) add(size uint64, crc uint32, has bool) {
	s.sizes = append(s.sizes, size)
	s.crcs = append(s.crcs, crc)
	s.hasCRC = append(s.hasCRC, has)
}

// packInfo reads the place and the sizes of the packed streams.
func (p *parser) packInfo(s *streams) error {
	var err error
	if s.packPos, err = p.number(); err != nil {
		return err
	}
	n, err := p.count(true)
	if err != nil {
		return err
	}
	for {
		id, err := p.number()
		if err != nil {
			return err
		}
		switch id {
		case idEnd:
			if len(s.packSizes) != n {
				return ErrHeader
			}
			return nil
		case idSize:
			if s.packSizes != nil {
				return ErrHeader
			}
			s.packSizes = make([]uint64, n)
			for i := range s.packSizes {
				if s.packSizes[i], err = p.number(); err != nil {
					return err
				}
			}
		case idCRC:
			if _, _, err := p.digests(n); err != nil {
				return err
			}
		default:
			return ErrHeader
		}
	}
}

// unpackInfo reads the folders.
func (p *parser) unpackInfo(s *streams) error {
	if id, err := p.number(); err != nil || id != idFolder {
		return ErrHeader
	}
	n, err := p.count(true)
	if err != nil {
		return err
	}
	if external, err := p.byte(); err != nil || external != 0 {
		return ErrHeader
	}
	if n > maxItems {
		return ErrMemory
	}
	// A folder needs at least two bytes, so the slice grows with the header.
	for range n {
		f, err := p.folder()
		if err != nil {
			return err
		}
		s.folders = append(s.folders, f)
	}
	if id, err := p.number(); err != nil || id != idUnpackSize {
		return ErrHeader
	}
	for i := range s.folders {
		f := &s.folders[i]
		f.Sizes = make([]uint64, len(f.Coders))
		for j := range f.Sizes {
			if f.Sizes[j], err = p.number(); err != nil {
				return err
			}
			if f.Sizes[j] > 1<<62 {
				return ErrHeader
			}
		}
	}
	for {
		id, err := p.number()
		if err != nil {
			return err
		}
		switch id {
		case idEnd:
			return nil
		case idCRC:
			crcs, has, err := p.digests(n)
			if err != nil {
				return err
			}
			for i := range s.folders {
				s.folders[i].crc, s.folders[i].hasCRC = crcs[i], has[i]
			}
		default:
			return ErrHeader
		}
	}
}

// folder reads one folder.
func (p *parser) folder() (Folder, error) {
	var f Folder
	n, err := p.number()
	if err != nil {
		return f, err
	}
	if n == 0 || n > maxCoders {
		return f, ErrHeader
	}
	in := 0
	for range n {
		c := Coder{NumIn: 1}
		flags, err := p.byte()
		if err != nil {
			return f, err
		}
		if flags&0xc0 != 0 || flags&0x0f > 8 {
			return f, ErrHeader
		}
		id, err := p.take(uint64(flags & 0x0f))
		if err != nil {
			return f, err
		}
		for _, b := range id {
			c.Method = c.Method<<8 | uint64(b)
		}
		if flags&0x10 != 0 {
			numIn, err := p.number()
			if err != nil {
				return f, err
			}
			numOut, err := p.number()
			if err != nil {
				return f, err
			}
			if numIn == 0 || numIn > maxCoders || numOut != 1 {
				return f, ErrHeader
			}
			c.NumIn = int(numIn)
		}
		if flags&0x20 != 0 {
			if c.Props, err = p.block(); err != nil {
				return f, err
			}
		}
		in += c.NumIn
		f.Coders = append(f.Coders, c)
	}
	usedIn, usedOut := make([]bool, in), make([]bool, len(f.Coders))
	for range len(f.Coders) - 1 {
		i, err := p.number()
		if err != nil {
			return f, err
		}
		o, err := p.number()
		if err != nil {
			return f, err
		}
		if i >= uint64(in) || o >= uint64(len(f.Coders)) || usedIn[i] || usedOut[o] {
			return f, ErrHeader
		}
		usedIn[i], usedOut[o] = true, true
		f.Binds = append(f.Binds, Bind{In: int(i), Out: int(o)})
	}
	packed := in - len(f.Binds)
	switch {
	case packed < 1:
		return f, ErrHeader
	case packed == 1:
		for i, used := range usedIn {
			if !used {
				f.Packed = []int{i}
			}
		}
	default:
		for range packed {
			i, err := p.number()
			if err != nil {
				return f, err
			}
			if i >= uint64(in) || usedIn[i] {
				return f, ErrHeader
			}
			usedIn[i] = true
			f.Packed = append(f.Packed, int(i))
		}
	}
	if !f.connected() {
		return f, ErrHeader
	}
	return f, nil
}

// connected reports whether every coder feeds the main coder, so that no
// coders feed one another in a circle.
func (f *Folder) connected() bool {
	seen := 0
	var walk func(coder int)
	walk = func(coder int) {
		seen++
		first := f.firstIn(coder)
		for i := range f.Coders[coder].NumIn {
			for _, b := range f.Binds {
				if b.In == first+i {
					walk(b.Out)
				}
			}
		}
	}
	// Each output feeds one bind at most, so the walk visits a coder once.
	walk(f.main())
	return seen == len(f.Coders)
}

// firstIn returns the index of the first packed stream of the coder.
func (f *Folder) firstIn(coder int) int {
	n := 0
	for _, c := range f.Coders[:coder] {
		n += c.NumIn
	}
	return n
}

// subStreams reads how the data of the folders splits into files.
func (p *parser) subStreams(s *streams) error {
	for i := range s.folders {
		s.folders[i].Files = 1
	}
	id, err := p.number()
	if err != nil {
		return err
	}
	if id == idNumUnpackStream {
		total := uint64(0)
		for i := range s.folders {
			n, err := p.number()
			if err != nil {
				return err
			}
			// Each file but the last of a folder has a size of one
			// byte or more in the rest of the header.
			if total += n; n > uint64(len(p.buf))+1 || total > uint64(len(p.buf)+len(s.folders)) {
				return ErrHeader
			}
			s.folders[i].Files = int(n)
		}
		if id, err = p.number(); err != nil {
			return err
		}
	}
	missing := 0
	for i := range s.folders {
		f := &s.folders[i]
		if f.Files == 0 {
			continue
		}
		rest := f.Size()
		for j := range f.Files {
			size := rest
			if j < f.Files-1 {
				if id != idSize {
					return ErrHeader
				}
				if size, err = p.number(); err != nil {
					return err
				}
				if size > rest {
					return ErrHeader
				}
				rest -= size
			}
			known := f.Files == 1 && f.hasCRC
			s.add(size, f.crc, known)
			if !known {
				missing++
			}
		}
	}
	if id == idSize {
		if id, err = p.number(); err != nil {
			return err
		}
	}
	for ; id != idEnd; id, err = p.number() {
		if err != nil {
			return err
		}
		if id != idCRC {
			return ErrHeader
		}
		crcs, has, err := p.digests(missing)
		if err != nil {
			return err
		}
		// Only the files whose CRC the folder does not give are here.
		k, j := 0, 0
		for i := range s.folders {
			f := &s.folders[i]
			for range f.Files {
				if f.Files != 1 || !f.hasCRC {
					s.crcs[j], s.hasCRC[j] = crcs[k], has[k]
					k++
				}
				j++
			}
		}
	}
	return err
}

// files reads the names and the other values of the files.
func (p *parser) files(s *streams) ([]File, error) {
	// A file has a name of two bytes at least, its end.
	n, err := p.number()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(p.buf))/2 {
		return nil, ErrHeader
	}
	if n > maxItems {
		return nil, ErrMemory
	}
	files := make([]File, n)
	var empty, emptyFile, anti []bool
	numEmpty := 0
	for {
		id, err := p.number()
		if err != nil {
			return nil, err
		}
		if id == idEnd {
			break
		}
		b, err := p.block()
		if err != nil {
			return nil, err
		}
		q := &parser{buf: b}
		switch id {
		case idEmptyStream:
			if empty, err = q.bits(len(files)); err != nil {
				return nil, err
			}
			numEmpty = 0
			for _, e := range empty {
				if e {
					numEmpty++
				}
			}
		case idEmptyFile:
			emptyFile, err = q.bits(numEmpty)
		case idAnti:
			anti, err = q.bits(numEmpty)
		case idNames:
			err = q.names(files)
		case idMTime:
			err = q.times(len(files), func(i int, t FileTime) { files[i].MTime = t })
		case idCTime:
			err = q.times(len(files), func(i int, t FileTime) { files[i].CTime = t })
		case idATime:
			err = q.times(len(files), func(i int, t FileTime) { files[i].ATime = t })
		case idAttributes:
			err = q.attributes(files)
		}
		if err != nil {
			return nil, err
		}
	}
	return assign(files, s, empty, emptyFile, anti)
}

// assign gives each file its data, or its kind when it has no data.
func assign(files []File, s *streams, empty, emptyFile, anti []bool) ([]File, error) {
	folder, inFolder, stream, e := 0, 0, 0, 0
	bit := func(b []bool, i int) bool {
		return i < len(b) && b[i]
	}
	for i := range files {
		f := &files[i]
		f.Folder = -1
		if bit(empty, i) {
			f.Dir = !bit(emptyFile, e)
			f.Anti = bit(anti, e)
			e++
			continue
		}
		for folder < len(s.folders) && inFolder >= s.folders[folder].Files {
			folder, inFolder = folder+1, 0
		}
		if folder >= len(s.folders) {
			return nil, ErrHeader
		}
		f.Folder = folder
		f.Size, f.CRC, f.HasCRC = s.sizes[stream], s.crcs[stream], s.hasCRC[stream]
		stream++
		inFolder++
	}
	if stream != len(s.sizes) {
		return nil, ErrHeader
	}
	return files, nil
}

// external refuses a value that lies in another stream, which no release of
// 7-Zip writes.
func (p *parser) external() error {
	if b, err := p.byte(); err != nil || b != 0 {
		return ErrHeader
	}
	return nil
}

// names reads the names, in UTF-16 with a zero after each.
func (p *parser) names(files []File) error {
	if err := p.external(); err != nil {
		return err
	}
	if len(p.buf)%2 != 0 {
		return ErrHeader
	}
	var units []uint16
	for i := range files {
		units = units[:0]
		for {
			b, err := p.take(2)
			if err != nil {
				return err
			}
			u := binary.LittleEndian.Uint16(b)
			if u == 0 {
				break
			}
			units = append(units, u)
		}
		files[i].Name = decodeName(units)
	}
	if len(p.buf) != 0 {
		return ErrHeader
	}
	return nil
}

// decodeName returns the name of the units of UTF-16. 7-Zip on Linux keeps
// a byte of a name that is not UTF-8 as a unit from 0xef80 to 0xefff.
func decodeName(units []uint16) string {
	var b []byte
	start := 0
	for i, u := range units {
		if u < 0xef80 || u > 0xefff {
			continue
		}
		b = append(b, string(utf16.Decode(units[start:i]))...)
		b = append(b, byte(u))
		start = i + 1
	}
	return string(append(b, string(utf16.Decode(units[start:]))...))
}

// times reads the times of n files.
func (p *parser) times(n int, set func(i int, t FileTime)) error {
	has, err := p.optionalBits(n)
	if err != nil {
		return err
	}
	if err := p.external(); err != nil {
		return err
	}
	for i, ok := range has {
		if !ok {
			continue
		}
		b, err := p.take(8)
		if err != nil {
			return err
		}
		set(i, FileTime(binary.LittleEndian.Uint64(b)))
	}
	return nil
}

// attributes reads the attributes of the files.
func (p *parser) attributes(files []File) error {
	has, err := p.optionalBits(len(files))
	if err != nil {
		return err
	}
	if err := p.external(); err != nil {
		return err
	}
	for i, ok := range has {
		if !ok {
			continue
		}
		b, err := p.take(4)
		if err != nil {
			return err
		}
		files[i].Attr, files[i].HasAttr = binary.LittleEndian.Uint32(b), true
	}
	return nil
}
