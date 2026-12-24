package sz

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"io"
	"unicode/utf16"
	"unicode/utf8"
)

// Writer writes a new archive.
type Writer struct {
	// Encrypt encrypts each new folder with Password. An empty password
	// encrypts too, as for 7-Zip.
	Encrypt  bool
	Password string
	// EncryptHeader also encrypts the header.
	EncryptHeader bool
	// PlainHeader keeps the header as it is, and does not pack it.
	PlainHeader bool

	w         io.WriteSeeker
	pos       uint64
	packSizes []uint64
	folders   []Folder
	files     []File
	keys      keyCache
}

// NewWriter returns a writer of an archive to w, which starts at the start
// of the file.
func NewWriter(w io.WriteSeeker) (*Writer, error) {
	if _, err := w.Write(make([]byte, signatureSize)); err != nil {
		return nil, err
	}
	return &Writer{w: w}, nil
}

// Write writes packed data. It makes the Writer the output of the coders.
func (w *Writer) Write(p []byte) (int, error) {
	n, err := w.w.Write(p)
	w.pos += uint64(n)
	return n, err
}

// FolderWriter writes the data of the files of a new folder.
type FolderWriter struct {
	w      *Writer
	first  io.WriteCloser
	folder Folder
	// counts holds the counter before each coder of the folder, whose
	// count is the size of its plain data.
	counts []*counter
	start  uint64
	// stops holds the coders that run tasks.
	stops []*blockWriter
}

// NewFolder starts a folder with the methods, the first of which gets the
// data of the files.
func (w *Writer) NewFolder(methods []Method) (*FolderWriter, error) {
	fw := &FolderWriter{w: w, start: w.pos}
	var out io.WriteCloser = nopCloser{w}
	add := func(e io.WriteCloser, c Coder) {
		if n := len(fw.folder.Coders); n > 0 {
			fw.folder.Binds = append(fw.folder.Binds, Bind{In: n, Out: n - 1})
		}
		fw.folder.Coders = append(fw.folder.Coders, c)
		cw := &counter{w: e}
		fw.counts = append(fw.counts, cw)
		if s, ok := e.(*blockWriter); ok {
			fw.stops = append(fw.stops, s)
		}
		out = cw
	}
	if w.Encrypt {
		e, props, err := newAESWriter(out, w.keys.get(aesPower, "", w.Password))
		if err != nil {
			return nil, err
		}
		add(e, Coder{Method: MethodAES, Props: props, NumIn: 1})
	}
	for i := len(methods) - 1; i >= 0; i-- {
		e, c, err := encoder(out, methods[i])
		if err != nil {
			return nil, err
		}
		add(e, c)
	}
	fw.folder.Packed = []int{0}
	fw.first = out
	return fw, nil
}

// Write adds data to the folder.
func (f *FolderWriter) Write(p []byte) (int, error) {
	return f.first.Write(p)
}

// Stop ends the tasks of the folder, after an error. The archive is then of
// no use.
func (f *FolderWriter) Stop() {
	for _, s := range f.stops {
		s.Stop()
	}
}

// Close ends the folder, which holds the data of files. Close sets the
// index of the folder in each one.
func (f *FolderWriter) Close(files []File) error {
	if err := f.first.Close(); err != nil {
		return err
	}
	for _, c := range f.counts {
		f.folder.Sizes = append(f.folder.Sizes, c.n)
	}
	f.w.packSizes = append(f.w.packSizes, f.w.pos-f.start)
	f.w.add(f.folder, files)
	return nil
}

// add adds a folder and its files.
func (w *Writer) add(f Folder, files []File) {
	f.Files = len(files)
	w.folders = append(w.folders, f)
	for i := range files {
		files[i].Folder = len(w.folders) - 1
	}
	w.files = append(w.files, files...)
}

// CopyFolder copies the packed data of the folder i of a. The folder holds
// the data of files.
func (w *Writer) CopyFolder(a *Archive, i int, files []File) error {
	f := a.Folders[i]
	for k := range f.Packed {
		n := a.packSizes[f.first+k]
		r := &source{io.NewSectionReader(a.r, a.packStart+int64(a.packPos[f.first+k]), int64(n))}
		m, err := io.Copy(w, r)
		if err != nil {
			return err
		}
		if uint64(m) != n {
			return ErrDataEnd
		}
		w.packSizes = append(w.packSizes, n)
	}
	w.add(f, files)
	return nil
}

// Close writes the header. The files of empty, which have no data, come
// before the others.
func (w *Writer) Close(empty []File) error {
	files := make([]File, 0, len(empty)+len(w.files))
	for _, f := range empty {
		f.Folder = -1
		files = append(files, f)
	}
	files = append(files, w.files...)
	var header []byte
	if len(files) > 0 {
		header = w.header(files)
		if w.EncryptHeader && w.Encrypt || !w.PlainHeader {
			var err error
			if header, err = w.packHeader(header); err != nil {
				return err
			}
		}
	}
	head := make([]byte, signatureSize)
	copy(head, Signature)
	head[7] = 4
	next := w.pos
	if len(header) == 0 {
		next = 0
	}
	binary.LittleEndian.PutUint64(head[12:], next)
	binary.LittleEndian.PutUint64(head[20:], uint64(len(header)))
	binary.LittleEndian.PutUint32(head[28:], crc32.ChecksumIEEE(header))
	binary.LittleEndian.PutUint32(head[8:], crc32.ChecksumIEEE(head[12:]))
	if _, err := w.w.Write(header); err != nil {
		return err
	}
	if _, err := w.w.Seek(0, io.SeekStart); err != nil {
		return err
	}
	_, err := w.w.Write(head)
	return err
}

// packHeader writes the packed header and returns the header that names it.
// It returns the header as it is when it does not get shorter.
func (w *Writer) packHeader(header []byte) ([]byte, error) {
	m := Method{ID: MethodLZMA, Dict: roundDict(uint64(len(header))), LC: 3, PB: 2}
	sub := &Writer{w: w.w, pos: w.pos, keys: w.keys}
	if w.EncryptHeader && w.Encrypt {
		sub.Encrypt, sub.Password = true, w.Password
		if w.PlainHeader {
			m = Method{ID: MethodCopy}
		}
		fw, err := sub.NewFolder([]Method{m})
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(header); err != nil {
			return nil, err
		}
		if err := fw.Close(nil); err != nil {
			return nil, err
		}
	} else {
		var buf bytes.Buffer
		e, c, err := encoder(nopCloser{&buf}, m)
		if err != nil {
			return nil, err
		}
		if _, err := e.Write(header); err != nil {
			return nil, err
		}
		if err := e.Close(); err != nil {
			return nil, err
		}
		if buf.Len()+32 >= len(header) {
			return header, nil
		}
		if _, err := sub.Write(buf.Bytes()); err != nil {
			return nil, err
		}
		sub.packSizes = []uint64{uint64(buf.Len())}
		sub.folders = []Folder{{Coders: []Coder{c}, Packed: []int{0}, Sizes: []uint64{uint64(len(header))}}}
	}
	f := &sub.folders[0]
	f.crc, f.hasCRC = crc32.ChecksumIEEE(header), true
	e := &builder{}
	e.byte(idEncodedHeader)
	e.packInfo(w.pos, sub.packSizes)
	e.unpackInfo(sub.folders)
	e.byte(idEnd)
	w.pos = sub.pos
	return e.buf, nil
}

// roundDict returns the smallest size of a dictionary that holds n bytes: a
// power of two, or three times one.
func roundDict(n uint64) int {
	for b := byte(0); b < 40; b++ {
		if d := DictLZMA2(b); d >= n {
			return int(d)
		}
	}
	return 1 << 30
}

// RoundDict returns the size of the dictionary for n bytes of data, at most
// limit.
func RoundDict(n uint64, limit int) int {
	if n >= uint64(limit) {
		return limit
	}
	return min(roundDict(n), limit)
}

// header returns the header of the archive that holds files.
func (w *Writer) header(files []File) []byte {
	e := &builder{}
	e.byte(idHeader)
	if len(w.folders) > 0 {
		e.byte(idMainStreams)
		e.packInfo(0, w.packSizes)
		e.unpackInfo(w.folders)
		e.subStreams(w.folders, w.files)
		e.byte(idEnd)
	}
	e.files(files)
	e.byte(idEnd)
	return e.buf
}

// builder makes a header.
type builder struct {
	buf []byte
}

func (b *builder) byte(v byte) {
	b.buf = append(b.buf, v)
}

// number adds a number in the variable form of the format.
func (b *builder) number(v uint64) {
	first := byte(0)
	mask := byte(0x80)
	n := 0
	for ; n < 8; n++ {
		if v < 1<<(7*(n+1)) {
			first |= byte(v >> (8 * n))
			break
		}
		first |= mask
		mask >>= 1
	}
	b.byte(first)
	for range n {
		b.byte(byte(v))
		v >>= 8
	}
}

// numberSize returns the size of a number.
func numberSize(v uint64) int {
	e := &builder{}
	e.number(v)
	return len(e.buf)
}

// bits adds bits, the highest bit of each byte first.
func (b *builder) bits(v []bool) {
	n := len(b.buf)
	b.buf = append(b.buf, make([]byte, (len(v)+7)/8)...)
	for i, set := range v {
		if set {
			b.buf[n+i/8] |= 0x80 >> (i % 8)
		}
	}
}

// optionalBits adds one byte when every bit is set, and the bits after a
// zero when one is not.
func (b *builder) optionalBits(v []bool) {
	for _, set := range v {
		if !set {
			b.byte(0)
			b.bits(v)
			return
		}
	}
	b.byte(1)
}

// allSet reports whether every bit is set.
func allSet(v []bool) bool {
	for _, set := range v {
		if !set {
			return false
		}
	}
	return true
}

// digests adds the CRCs that has marks.
func (b *builder) digests(crcs []uint32, has []bool) {
	any := false
	for _, h := range has {
		any = any || h
	}
	if !any {
		return
	}
	b.byte(idCRC)
	b.optionalBits(has)
	for i, c := range crcs {
		if has[i] {
			b.buf = binary.LittleEndian.AppendUint32(b.buf, c)
		}
	}
}

func (b *builder) packInfo(pos uint64, sizes []uint64) {
	b.byte(idPackInfo)
	b.number(pos)
	b.number(uint64(len(sizes)))
	b.byte(idSize)
	for _, n := range sizes {
		b.number(n)
	}
	b.byte(idEnd)
}

func (b *builder) unpackInfo(folders []Folder) {
	b.byte(idUnpackInfo)
	b.byte(idFolder)
	b.number(uint64(len(folders)))
	b.byte(0)
	for i := range folders {
		b.folder(&folders[i])
	}
	b.byte(idUnpackSize)
	crcs, has := make([]uint32, len(folders)), make([]bool, len(folders))
	for i, f := range folders {
		for _, n := range f.Sizes {
			b.number(n)
		}
		// The CRCs of the files are with the files, and only a packed
		// header has the CRC of its folder.
		if f.Files == 0 {
			crcs[i], has[i] = f.crc, f.hasCRC
		}
	}
	b.digests(crcs, has)
	b.byte(idEnd)
}

func (b *builder) folder(f *Folder) {
	b.number(uint64(len(f.Coders)))
	in := 0
	for _, c := range f.Coders {
		var id []byte
		for v := c.Method; v > 0; v >>= 8 {
			id = append([]byte{byte(v)}, id...)
		}
		if len(id) == 0 {
			id = []byte{0}
		}
		flags := byte(len(id))
		if c.NumIn != 1 {
			flags |= 0x10
		}
		if len(c.Props) > 0 {
			flags |= 0x20
		}
		b.byte(flags)
		b.buf = append(b.buf, id...)
		if c.NumIn != 1 {
			b.number(uint64(c.NumIn))
			b.number(1)
		}
		if len(c.Props) > 0 {
			b.number(uint64(len(c.Props)))
			b.buf = append(b.buf, c.Props...)
		}
		in += c.NumIn
	}
	for _, d := range f.Binds {
		b.number(uint64(d.In))
		b.number(uint64(d.Out))
	}
	if in-len(f.Binds) > 1 {
		for _, p := range f.Packed {
			b.number(uint64(p))
		}
	}
}

// subStreams adds how the folders split into the files, which hold data and
// lie in the order of the folders.
func (b *builder) subStreams(folders []Folder, files []File) {
	b.byte(idSubStreams)
	for _, f := range folders {
		if f.Files != 1 {
			b.byte(idNumUnpackStream)
			for _, f := range folders {
				b.number(uint64(f.Files))
			}
			break
		}
	}
	split := false
	i := 0
	for _, f := range folders {
		for k := range f.Files {
			if k < f.Files-1 {
				if !split {
					split = true
					b.byte(idSize)
				}
				b.number(files[i].Size)
			}
			i++
		}
	}
	crcs, has := make([]uint32, len(files)), make([]bool, len(files))
	for i, f := range files {
		crcs[i], has[i] = f.CRC, f.HasCRC
	}
	b.digests(crcs, has)
	b.byte(idEnd)
}

// align adds zeros in a part without meaning, so that the byte after the
// next n bytes lies at a multiple of size.
func (b *builder) align(n, size int) {
	pad := size - (len(b.buf)+n)%size
	if pad == size {
		return
	}
	if pad < 2 {
		pad += size
	}
	b.byte(idDummy)
	b.byte(byte(pad - 2))
	b.buf = append(b.buf, make([]byte, pad-2)...)
}

// values adds a value of size bytes for each file that has one.
func (b *builder) values(id byte, size int, has []bool, add func(i int)) {
	n, head := 0, 2
	for _, h := range has {
		if h {
			n++
		}
	}
	if n == 0 {
		return
	}
	if !allSet(has) {
		head += (len(has) + 7) / 8
	}
	total := uint64(n*size + head)
	b.align(1+numberSize(total)+head, size)
	b.byte(id)
	b.number(total)
	b.optionalBits(has)
	b.byte(0)
	for i, h := range has {
		if h {
			add(i)
		}
	}
}

// files adds the names and the other values of the files.
func (b *builder) files(files []File) {
	b.byte(idFiles)
	b.number(uint64(len(files)))
	empty := make([]bool, len(files))
	var emptyFile, anti []bool
	anyFile, anyAnti := false, false
	var names []byte
	for i, f := range files {
		if f.Folder < 0 {
			empty[i] = true
			emptyFile, anti = append(emptyFile, !f.Dir), append(anti, f.Anti)
			anyFile, anyAnti = anyFile || !f.Dir, anyAnti || f.Anti
		}
		names = append(encodeName(names, f.Name), 0, 0)
	}
	flags := func(id byte, v []bool) {
		b.byte(id)
		b.number(uint64(len(v)+7) / 8)
		b.bits(v)
	}
	if len(emptyFile) > 0 {
		flags(idEmptyStream, empty)
		if anyFile {
			flags(idEmptyFile, emptyFile)
		}
		if anyAnti {
			flags(idAnti, anti)
		}
	}
	total := uint64(len(names) + 1)
	b.align(1+numberSize(total)+1, 16)
	b.byte(idNames)
	b.number(total)
	b.byte(0)
	b.buf = append(b.buf, names...)
	has := make([]bool, len(files))
	times := func(id byte, t func(f *File) FileTime) {
		for i := range files {
			has[i] = t(&files[i]) != 0
		}
		b.values(id, 8, has, func(i int) {
			b.buf = binary.LittleEndian.AppendUint64(b.buf, uint64(t(&files[i])))
		})
	}
	times(idCTime, func(f *File) FileTime { return f.CTime })
	times(idATime, func(f *File) FileTime { return f.ATime })
	times(idMTime, func(f *File) FileTime { return f.MTime })
	for i, f := range files {
		has[i] = f.HasAttr
	}
	b.values(idAttributes, 4, has, func(i int) {
		b.buf = binary.LittleEndian.AppendUint32(b.buf, files[i].Attr)
	})
	b.byte(idEnd)
}

// encodeName adds the name to b in UTF-16. A byte that is not UTF-8 becomes
// a unit from 0xef80 to 0xefff, as 7-Zip on Linux writes it.
func encodeName(b []byte, name string) []byte {
	for len(name) > 0 {
		r, n := utf8.DecodeRuneInString(name)
		switch {
		case r == utf8.RuneError && n == 1:
			b = binary.LittleEndian.AppendUint16(b, 0xef00|uint16(name[0]))
		case r == 0:
			// A name on a disk holds no zero, which would end it here.
		default:
			for _, u := range utf16.AppendRune(nil, r) {
				b = binary.LittleEndian.AppendUint16(b, u)
			}
		}
		name = name[n:]
	}
	return b
}
