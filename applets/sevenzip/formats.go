package sevenzip

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/flate"
	"compress/gzip"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ulikunitz/xz"
	"github.com/ulikunitz/xz/lzma"
	"github.com/xo/hail/applets/sevenzip/internal/sz"
)

// maxMembers is the most members of an archive that hail reads.
const maxMembers = 4 << 20

// The names of properties that more than one type has.
const (
	propFolder     = "Folder"
	propSize       = "Size"
	propPacked     = "Packed Size"
	propModified   = "Modified"
	propCreated    = "Created"
	propAccessed   = "Accessed"
	propMethod     = "Method"
	propHostOS     = "Host OS"
	propCRC        = "CRC"
	propHeaders    = "Headers Size"
	propComment    = "Comment"
	propCharacters = "Characteristics"
)

// containerTar reads a tar.
type containerTar struct {
	src *fileSource
}

// tarMagic returns the name of the kind of the header format f.
func tarMagic(f tar.Format) string {
	switch {
	case f&tar.FormatGNU != 0:
		return "GNU"
	case f&(tar.FormatUSTAR|tar.FormatPAX) != 0:
		return "POSIX"
	}
	return ""
}

// openTar opens a tar.
func openTar(z *sevenZip, src *fileSource) (*archive, error) {
	a := &archive{container: &containerTar{src}, typ: "tar"}
	sr := src.reader()
	tr := tar.NewReader(sr)
	var data, pos int64
	magic, highest := "", rune(0)
	records := map[string]bool{}
	for {
		h, err := nextTar(tr)
		if err == io.EOF {
			break
		}
		if err != nil {
			if len(a.members) == 0 {
				return nil, &openError{typ: "tar", reason: notArchive}
			}
			a.broken = true
			break
		}
		if len(a.members) >= maxMembers {
			return nil, &openError{typ: "tar", extra: errMemory}
		}
		pos, _ = sr.Seek(0, io.SeekCurrent)
		m := memberTar(h)
		packed := int64(0)
		if m.hasPacked {
			packed = int64(m.packed)
		}
		if packed > src.size-pos {
			a.broken = true
		}
		data += packed
		pos += packed
		if magic == "" {
			magic = tarMagic(h.Format)
		}
		for k := range h.PAXRecords {
			records[k] = true
		}
		highest = max(highest, highestRune(h))
		if z.o.slt {
			m.props = z.propsTar(h, &m)
		}
		a.members = append(a.members, m)
	}
	if len(a.members) == 0 && !bytes.Equal(src.head, make([]byte, len(src.head))) {
		return nil, &openError{typ: "tar", reason: notArchive}
	}
	a.physical = tarEnd(src, pos)
	if a.broken {
		a.physical = pos
	} else {
		a.tail = src.size - a.physical
	}
	kind := []string{}
	if magic != "" {
		kind = append(kind, magic)
	}
	if len(records) > 0 {
		kind = append(kind, paxText(records))
	}
	kind = append(kind, codeText(highest))
	a.props = [][2]string{
		{propHeaders, strconv.FormatInt(a.physical-data, 10)},
		{"Code Page", "UTF-8"},
		{propCharacters, strings.Join(kind, " ")},
	}
	return a, nil
}

// nextTar returns the next member of tr. It passes over a header for the
// whole tar, whose records archive/tar uses itself.
func nextTar(tr *tar.Reader) (*tar.Header, error) {
	for {
		h, err := tr.Next()
		if err != nil || h.Typeflag != tar.TypeXGlobalHeader {
			return h, err
		}
	}
}

// tarEnd returns the end of the tar whose last data ends at pos: the zeros
// after it are part of the tar.
func tarEnd(src *fileSource, pos int64) int64 {
	buf := make([]byte, 32<<10)
	for pos < src.size {
		n, _ := src.ReadAt(buf[:min(int64(len(buf)), src.size-pos)], pos)
		if n <= 0 {
			break
		}
		for k := 0; k < n; k += tarBlock {
			block := buf[k:min(k+tarBlock, n)]
			if len(block) < tarBlock || len(bytes.Trim(block, "\x00")) > 0 {
				return pos + int64(k)
			}
		}
		pos += int64(n)
	}
	return pos
}

// tarBlock is the size of a block of a tar.
const tarBlock = 512

// highestRune returns the highest character in the names of h.
func highestRune(h *tar.Header) rune {
	highest := rune(0)
	for _, s := range []string{h.Name, h.Linkname, h.Uname, h.Gname} {
		for _, r := range s {
			highest = max(highest, r)
		}
	}
	return highest
}

// codeText names the characters up to highest.
func codeText(highest rune) string {
	if highest < 0x80 {
		return "ASCII"
	}
	return "UTF8 MaxUnicode=" + strconv.Itoa(int(highest))
}

// paxText names the records of pax, in the order in which GNU tar writes
// them.
func paxText(records map[string]bool) string {
	text := "PAX"
	order := []string{"path", "linkpath", "mtime", "atime", "ctime"}
	for _, k := range order {
		if records[k] {
			text += " " + k
		}
	}
	rest := slices.DeleteFunc(slices.Sorted(maps.Keys(records)), func(k string) bool { return slices.Contains(order, k) })
	for _, k := range rest {
		text += " " + k
	}
	return text
}

// isASCII reports whether s holds only ASCII.
func isASCII(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r >= 0x80 }) < 0
}

// memberTar returns the member of the header h.
func memberTar(h *tar.Header) member {
	m := member{
		name: strings.TrimRight(h.Name, "/"), dir: h.Typeflag == tar.TypeDir, mtime: h.ModTime, hasTime: true,
		mode: fs.FileMode(h.Mode & 0o777), hasMode: true, hasSize: true, hasPacked: true,
	}
	switch h.Typeflag {
	case tar.TypeReg, tar.TypeCont, tar.TypeGNUSparse:
		m.size = uint64(h.Size)
		m.packed = (m.size + tarBlock - 1) / tarBlock * tarBlock
	case tar.TypeSymlink:
		m.link, m.target, m.size = true, h.Linkname, uint64(len(h.Linkname))
	case tar.TypeLink:
		m.hard = strings.TrimRight(h.Linkname, "/")
	case tar.TypeDir:
	default:
		m.skip = true
	}
	return m
}

// propsTar returns the lines of a member of a tar for -slt.
func (z *sevenZip) propsTar(h *tar.Header, m *member) [][2]string {
	timeOf := func(t time.Time) string {
		switch {
		case t.IsZero():
			return ""
		case t.Nanosecond() != 0:
			return z.timeText(t, 9)
		}
		return z.timeText(t, 0)
	}
	symbolic, hard := "", ""
	if m.link {
		symbolic = h.Linkname
	}
	if h.Typeflag == tar.TypeLink {
		hard = h.Linkname
	}
	kind := string(rune(h.Typeflag))
	if s := tarMagic(h.Format); s != "" {
		kind += " " + s
	}
	kind += " " + codeText(highestRune(h))
	if len(h.PAXRecords) > 0 {
		records := map[string]bool{}
		for k := range h.PAXRecords {
			records[k] = true
		}
		kind += " " + paxText(records)
	}
	return [][2]string{
		{propFolder, sign(m.dir)},
		{propSize, strconv.FormatUint(m.size, 10)},
		{propPacked, strconv.FormatUint(m.packed, 10)},
		{propModified, timeOf(h.ModTime)},
		{propCreated, timeOf(h.ChangeTime)},
		{propAccessed, timeOf(h.AccessTime)},
		{"Mode", modeText(m.mode, m.dir, m.link)},
		{"User", h.Uname},
		{"Group", h.Gname},
		{"User ID", strconv.Itoa(h.Uid)},
		{"Group ID", strconv.Itoa(h.Gid)},
		{"Symbolic Link", symbolic},
		{"Hard Link", hard},
		{propCharacters, kind},
		{propComment, ""},
		{"Device Major", ""},
		{"Device Minor", ""},
	}
}

// read implements container.
func (c *containerTar) read(ctx context.Context, want func(i int) bool, visit visitor) error {
	tr := tar.NewReader(&countSource{c.src.reader()})
	for i := 0; ; i++ {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		h, err := nextTar(tr)
		if err != nil {
			return nil
		}
		if !want(i) {
			continue
		}
		var r io.Reader
		switch h.Typeflag {
		case tar.TypeReg, tar.TypeCont, tar.TypeGNUSparse:
			r = &mapReader{tr, func(err error) error {
				if errors.Is(err, io.ErrUnexpectedEOF) {
					return sz.ErrData
				}
				return err
			}}
		case tar.TypeSymlink:
			r = strings.NewReader(h.Linkname)
		}
		if err := visit(i, true, r); err != nil {
			return err
		}
	}
}

// countSource hides every method of a reader but Read and Seek.
type countSource struct {
	r io.ReadSeeker
}

func (c *countSource) Read(p []byte) (int, error) { return c.r.Read(p) }

func (c *countSource) Seek(off int64, whence int) (int64, error) { return c.r.Seek(off, whence) }

// mapReader changes the errors of r, except the end.
type mapReader struct {
	r   io.Reader
	fix func(err error) error
}

func (m *mapReader) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	if err != nil && err != io.EOF {
		err = m.fix(err)
	}
	return n, err
}

// packError returns the error of the package sz for the error err of a
// decoder of Go.
func packError(err error) error {
	switch {
	case errors.Is(err, io.ErrUnexpectedEOF):
		return sz.ErrDataEnd
	case errors.Is(err, zip.ErrAlgorithm):
		return sz.ErrMethod
	case errors.Is(err, zip.ErrChecksum), errors.Is(err, gzip.ErrChecksum):
		return errCRC
	case errors.As(err, new(flate.CorruptInputError)), errors.As(err, new(bzip2.StructuralError)), errors.Is(err, zip.ErrFormat):
		return sz.ErrData
	}
	return err
}

// containerZip reads a zip.
type containerZip struct {
	z *sevenZip
	r *zip.Reader
}

// The IDs of the extra fields of a zip that hold times.
const (
	extraNTFS = 0x000a
	extraUnix = 0x5455
	// extraOwner holds the owner and the group.
	extraOwner = 0x7875
)

// maxZipExtra is the most bytes before the data of a member that hail
// searches for its header.
const maxZipExtra = 4 << 10

// The flags of a member of a zip.
const (
	zipEncrypted  = 1 << 0
	zipDescriptor = 1 << 3
	zipStrong     = 1 << 6
	zipUTF8       = 1 << 11
)

// The systems that write a zip.
const (
	zipHostFAT  = 0
	zipHostUnix = 3
)

// openZip opens a zip.
func openZip(z *sevenZip, src *fileSource) (*archive, error) {
	r, err := zip.NewReader(src, src.size)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		if errors.Is(err, zip.ErrFormat) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
			return nil, &openError{typ: "zip", reason: notArchive}
		}
		return nil, err
	}
	a := &archive{container: &containerZip{z, r}, typ: "zip", physical: src.size}
	if len(r.File) > maxMembers {
		return nil, &openError{typ: "zip", extra: errMemory}
	}
	if r.Comment != "" {
		a.props = append(a.props, [2]string{propComment, r.Comment})
	}
	if isZip64(src, int64(len(r.Comment))) {
		a.props = append(a.props, [2]string{"64-bit", "+"}, [2]string{propCharacters, "Zip64"})
	}
	loc := z.inv.Zone()
	for _, f := range r.File {
		m := member{
			name: strings.TrimRight(f.Name, "/"), dir: strings.HasSuffix(f.Name, "/"),
			size: f.UncompressedSize64, packed: f.CompressedSize64, hasSize: true, hasPacked: true,
			crc: f.CRC32, encrypted: f.Flags&zipEncrypted != 0,
		}
		m.hasCRC = !m.dir
		mode := f.ExternalAttrs >> 16
		unix := f.CreatorVersion>>8 == zipHostUnix && mode != 0
		if unix {
			m.mode, m.hasMode = fs.FileMode(mode&0o777), true
			m.link = mode&0o170000 == 0o120000
			m.dir = m.dir || mode&0o170000 == 0o040000
		} else {
			m.readOnly = f.ExternalAttrs&sz.AttrReadOnly != 0
			m.archive = f.ExternalAttrs&sz.AttrArchive != 0
			m.dir = m.dir || f.ExternalAttrs&sz.AttrDirectory != 0
		}
		times := readZipTimes(&f.FileHeader, loc)
		m.mtime, m.hasTime = times.modified, true
		if z.o.slt {
			m.props = z.propsZip(src, f, &m, times)
		}
		a.members = append(a.members, m)
	}
	return a, nil
}

// isZip64 reports whether the zip src with a comment of the size comment has
// the end of a zip of 64 bits.
func isZip64(src *fileSource, comment int64) bool {
	const end, locator = 22, 20
	var b [4]byte
	at := src.size - comment - end - locator
	if at < 0 {
		return false
	}
	n, _ := src.ReadAt(b[:], at)
	return n == len(b) && string(b[:]) == "PK\x06\x07"
}

// zipTimes holds the times of a member of a zip.
type zipTimes struct {
	modified, created, accessed time.Time
	// digits is the number of digits after the second of modified.
	digits int
	// fields names the fields that hold the times.
	fields string
}

// readZipTimes returns the times of the member f. A field of extra data
// holds them better than the header of MS-DOS.
func readZipTimes(f *zip.FileHeader, loc *time.Location) zipTimes {
	var t zipTimes
	var fields []string
	ntfs := false
	for e := f.Extra; len(e) >= 4; {
		id, n := binary.LittleEndian.Uint16(e), int(binary.LittleEndian.Uint16(e[2:]))
		e = e[4:]
		if n > len(e) {
			break
		}
		v := e[:n]
		e = e[n:]
		switch id {
		case extraNTFS:
			if len(v) < 32 || binary.LittleEndian.Uint16(v[4:]) != 1 || binary.LittleEndian.Uint16(v[6:]) < 24 {
				continue
			}
			get := func(at int) time.Time {
				n := sz.FileTime(binary.LittleEndian.Uint64(v[at:]))
				if n == 0 {
					return time.Time{}
				}
				return n.Time()
			}
			ntfs = true
			t.modified, t.accessed, t.created, t.digits = get(8), get(16), get(24), 7
			fields = append(fields, "NTFS")
		case extraUnix:
			if len(v) < 1 {
				continue
			}
			s := ""
			for i, c := range "MAC" {
				if v[0]&(1<<i) != 0 {
					s += string(c)
				}
			}
			fields = append(fields, "UT:"+s+":1")
			if len(v) >= 5 && v[0]&1 != 0 && !ntfs {
				t.modified = time.Unix(int64(int32(binary.LittleEndian.Uint32(v[1:]))), 0)
			}
		case extraOwner:
			fields = append(fields, "ux")
		}
	}
	t.fields = strings.Join(fields, " ")
	if t.modified.IsZero() {
		d, c := f.ModifiedDate, f.ModifiedTime
		t.modified = time.Date(int(d>>9)+1980, time.Month(d>>5&0xf), int(d&0x1f), int(c>>11), int(c>>5&0x3f), int(c&0x1f)*2, 0, loc)
	}
	return t
}

// zipStart returns the place of the header of the member f in src. Go gives
// only the place of the data after it.
func zipStart(src *fileSource, f *zip.File) (int64, bool) {
	at, err := f.DataOffset()
	if err != nil {
		return 0, false
	}
	size := int64(30 + len(f.Name))
	buf := make([]byte, min(at, size+maxZipExtra))
	if n, _ := src.ReadAt(buf, at-int64(len(buf))); n < len(buf) {
		return 0, false
	}
	for extra := 0; int64(len(buf)) >= size+int64(extra); extra++ {
		h := buf[int64(len(buf))-size-int64(extra):]
		if string(h[:4]) == "PK\x03\x04" && int(binary.LittleEndian.Uint16(h[26:])) == len(f.Name) && int(binary.LittleEndian.Uint16(h[28:])) == extra {
			return at - size - int64(extra), true
		}
	}
	return 0, false
}

// zipMethod returns the name of the method n of a zip.
func zipMethod(n uint16) string {
	switch n {
	case zip.Store:
		return "Store"
	case zip.Deflate:
		return "Deflate"
	case 9:
		return "Deflate64"
	case 12:
		return "BZip2"
	case 14:
		return "LZMA"
	case 93:
		return "ZSTD"
	case 95:
		return "xz"
	case 98:
		return "PPMd"
	}
	return strconv.Itoa(int(n))
}

// propsZip returns the lines of a member of a zip for -slt.
func (z *sevenZip) propsZip(src *fileSource, f *zip.File, m *member, times zipTimes) [][2]string {
	crc, method := "", zipMethod(f.Method)
	if m.hasCRC {
		crc = fmt.Sprintf("%08X", m.crc)
	}
	if m.encrypted {
		method = "ZipCrypto " + method
	}
	host := "Unix"
	if h := f.CreatorVersion >> 8; h == zipHostFAT {
		host = "FAT"
	} else if h != zipHostUnix {
		host = strconv.Itoa(int(h))
	}
	timeOf := func(t time.Time) string {
		if t.IsZero() {
			return ""
		}
		return z.timeText(t, times.digits)
	}
	fields := []string{}
	if times.fields != "" {
		fields = append(fields, times.fields)
	}
	flags := []string{}
	for _, b := range []struct {
		bit  uint16
		name string
	}{{zipEncrypted, "Encrypt"}, {zipDescriptor, "Descriptor"}, {zipStrong, "StrongEncrypt"}, {zipUTF8, "UTF8"}} {
		if f.Flags&b.bit != 0 {
			flags = append(flags, b.name)
		}
	}
	if len(flags) > 0 {
		fields = append(fields, strings.Join(flags, " "))
	}
	start := ""
	if at, ok := zipStart(src, f); ok {
		start = strconv.FormatInt(at, 10)
	}
	return [][2]string{
		{propFolder, sign(m.dir)},
		{propSize, strconv.FormatUint(m.size, 10)},
		{propPacked, strconv.FormatUint(m.packed, 10)},
		{propModified, timeOf(m.mtime)},
		{propCreated, timeOf(times.created)},
		{propAccessed, timeOf(times.accessed)},
		{"Attributes", m.longAttributes()},
		{"Encrypted", sign(m.encrypted)},
		{propComment, f.Comment},
		{propCRC, crc},
		{propMethod, method},
		{propCharacters, strings.Join(fields, " : ")},
		{propHostOS, host},
		{"Version", strconv.Itoa(int(f.ReaderVersion & 0xff))},
		{"Volume Index", "0"},
		{"Offset", start},
	}
}

// read implements container.
func (c *containerZip) read(ctx context.Context, want func(i int) bool, visit visitor) error {
	for i, f := range c.r.File {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !want(i) {
			continue
		}
		if err := c.visit(i, f, visit); err != nil {
			return err
		}
	}
	return nil
}

// openData returns the data of the member f.
func (c *containerZip) openData(f *zip.File) (io.Reader, error) {
	if f.Flags&zipEncrypted == 0 {
		r, err := f.Open()
		if err != nil {
			return nil, packError(err)
		}
		return &mapReader{r, packError}, nil
	}
	if f.Flags&zipStrong != 0 || f.Method != zip.Store && f.Method != zip.Deflate {
		return nil, sz.ErrMethod
	}
	password, err := c.z.askPassword()
	if err != nil {
		return nil, err
	}
	raw, err := f.OpenRaw()
	if err != nil {
		return nil, packError(err)
	}
	r, err := newZipDecrypter(raw, password, zipCheck(&f.FileHeader))
	if err != nil {
		return nil, err
	}
	if f.Method == zip.Store {
		return r, nil
	}
	return &mapReader{flate.NewReader(r), packError}, nil
}

// zipCheck returns the byte that ends the header of the encrypted data of
// the member f: the highest byte of its CRC, or of its time when the CRC
// comes after the data.
func zipCheck(f *zip.FileHeader) byte {
	if f.Flags&zipDescriptor != 0 {
		return byte(f.ModifiedTime >> 8)
	}
	return byte(f.CRC32 >> 24)
}

// visit passes the member f to visit.
func (c *containerZip) visit(i int, f *zip.File, visit visitor) error {
	if strings.HasSuffix(f.Name, "/") {
		return visit(i, true, nil)
	}
	r, err := c.openData(f)
	if errors.Is(err, errBreak) {
		fmt.Fprintln(c.z.out)
		return err
	}
	if err != nil {
		r = failed{err}
	}
	return visit(i, true, r)
}

// containerStream reads a type that packs one file and has no list of
// members.
type containerStream struct {
	src *fileSource
	// start is the place of the packed data in src, after the header.
	start int64
	open  func() io.Reader
}

// read implements container.
func (c *containerStream) read(_ context.Context, want func(i int) bool, visit visitor) error {
	if !want(0) {
		return nil
	}
	return visit(0, true, c.open())
}

// The flags of the header of gzip.
const (
	gzipHeaderCRC = 1 << 1
	gzipExtra     = 1 << 2
	gzipName      = 1 << 3
	gzipComment   = 1 << 4
)

// maxGzipText is the longest name or comment of gzip that hail reads.
const maxGzipText = 1 << 16

// openGzip opens a file of gzip.
func openGzip(z *sevenZip, src *fileSource) (*archive, error) {
	bad := &openError{typ: "gzip", reason: notArchive}
	if len(src.head) < 18 || string(src.head[:3]) != "\x1f\x8b\x08" || src.head[3]&0xe0 != 0 {
		return nil, bad
	}
	flags := src.head[3]
	br := bufio.NewReader(io.NewSectionReader(src, 10, src.size-10))
	n := 10
	if flags&gzipExtra != 0 {
		var size [2]byte
		if _, err := io.ReadFull(br, size[:]); err != nil {
			return nil, bad
		}
		k, err := br.Discard(int(binary.LittleEndian.Uint16(size[:])))
		if err != nil {
			return nil, bad
		}
		n += 2 + k
	}
	texts := map[byte]string{}
	for _, f := range []byte{gzipName, gzipComment} {
		if flags&f == 0 {
			continue
		}
		var b []byte
		for {
			c, err := br.ReadByte()
			if err != nil || len(b) > maxGzipText {
				return nil, bad
			}
			n++
			if c == 0 {
				break
			}
			b = append(b, c)
		}
		texts[f] = string(b)
	}
	if flags&gzipHeaderCRC != 0 {
		n += 2
	}
	m := member{name: path.Base(texts[gzipName]), size: 0, packed: uint64(src.size), hasSize: true, hasPacked: true}
	if texts[gzipName] == "" || m.name == "." || m.name == "/" {
		m.name = src.base("gzip")
	}
	var end [8]byte
	if _, err := src.ReadAt(end[:], src.size-8); err != nil && err != io.EOF {
		return nil, err
	}
	m.size = uint64(binary.LittleEndian.Uint32(end[4:]))
	modified := ""
	if t := binary.LittleEndian.Uint32(src.head[4:]); t != 0 {
		m.mtime, m.hasTime = time.Unix(int64(t), 0), true
		modified = z.timeText(m.mtime, 0)
	}
	if z.o.slt {
		host := strconv.Itoa(int(src.head[9]))
		switch src.head[9] {
		case zipHostFAT:
			host = "FAT"
		case zipHostUnix:
			host = "Unix"
		case 255:
			host = "Unknown"
		}
		m.props = [][2]string{
			{propSize, strconv.FormatUint(m.size, 10)},
			{propPacked, strconv.FormatUint(m.packed, 10)},
			{propModified, modified},
			{propHostOS, host},
			{propCRC, fmt.Sprintf("%08X", binary.LittleEndian.Uint32(end[:]))},
		}
		if c, ok := texts[gzipComment]; ok {
			m.props = append(m.props, [2]string{propComment, c})
		}
	}
	open := func() io.Reader { return &gzipReader{br: bufio.NewReaderSize(src.reader(), 64<<10)} }
	return &archive{
		container: &containerStream{src, int64(n), open}, typ: "gzip", members: []member{m},
		props: [][2]string{{propHeaders, strconv.Itoa(n)}},
	}, nil
}

// gzipReader reads the streams of a file of gzip, one after the other.
type gzipReader struct {
	br *bufio.Reader
	zr *gzip.Reader
}

func (g *gzipReader) Read(p []byte) (int, error) {
	if g.zr == nil {
		zr, err := gzip.NewReader(g.br)
		if err != nil {
			return 0, packError(err)
		}
		zr.Multistream(false)
		g.zr = zr
	}
	for {
		n, err := g.zr.Read(p)
		if err != io.EOF {
			if err != nil {
				err = packError(err)
			}
			return n, err
		}
		if n > 0 {
			return n, nil
		}
		head, err := g.br.Peek(2)
		if len(head) == 0 && err == io.EOF {
			return 0, io.EOF
		}
		if string(head) != "\x1f\x8b" {
			return 0, errAfterEnd
		}
		if err := g.zr.Reset(g.br); err != nil {
			return 0, packError(err)
		}
		g.zr.Multistream(false)
	}
}

// openBzip2 opens a file of bzip2.
func openBzip2(z *sevenZip, src *fileSource) (*archive, error) {
	h := src.head
	if len(h) < 14 || string(h[:3]) != "BZh" || h[3] < '1' || h[3] > '9' ||
		string(h[4:10]) != "1AY&SY" && string(h[4:10]) != "\x17\x72\x45\x38\x50\x90" {
		return nil, &openError{typ: "bzip2", reason: notArchive}
	}
	m := member{name: src.base("bzip2")}
	if z.o.slt {
		m.props = [][2]string{{propSize, ""}, {propPacked, ""}}
	}
	open := func() io.Reader {
		return &mapReader{bzip2.NewReader(bufio.NewReaderSize(src.reader(), 64<<10)), func(err error) error {
			var se bzip2.StructuralError
			switch {
			case errors.As(err, &se) && strings.Contains(string(se), "continuation"):
				return errAfterEnd
			case errors.As(err, &se) && strings.Contains(string(se), "checksum"):
				return errCRC
			}
			return packError(err)
		}}
	}
	return &archive{container: &containerStream{src, 0, open}, typ: "bzip2", members: []member{m}}, nil
}

// The parts of a file of xz.
const (
	xzMagic      = "\xfd7zXZ\x00"
	xzHeaderSize = 12
	// maxIndex is the largest index of xz that hail reads.
	maxIndex = 64 << 20
	// maxXzDict is the largest dictionary of xz that hail makes, and
	// minXzDict the size that it makes for a file of any size.
	maxXzDict = 1 << 30
	minXzDict = 64 << 20
	// maxXzRatio is more bytes than LZMA gives for one packed byte.
	maxXzRatio = 8192
)

// xzInfo holds what the header and the indexes of a file of xz say.
type xzInfo struct {
	size            uint64
	streams, blocks int
	largest         uint64
	check           byte
}

// openXz opens a file of xz.
func openXz(z *sevenZip, src *fileSource) (*archive, error) {
	if len(src.head) < xzHeaderSize || string(src.head[:6]) != xzMagic {
		return nil, &openError{typ: "xz", reason: notArchive}
	}
	a := &archive{typ: "xz"}
	method, sizes := xzMethod(src.head)
	m := member{name: src.base("xz")}
	info, ok := readXzInfo(src)
	if ok {
		check := map[byte]string{0: "NoCheck", 1: "CRC32", 4: "CRC64", 10: "SHA256"}[info.check]
		if check == "" {
			check = "Check-" + strconv.Itoa(int(info.check))
		}
		method = strings.TrimSpace(method + " " + check)
		m.size, m.packed, m.hasSize, m.hasPacked = info.size, uint64(src.size), true, true
		a.physical = src.size
	}
	a.props = [][2]string{{propMethod, method}}
	if ok {
		a.props = append(a.props, [2]string{"Streams", strconv.Itoa(info.streams)}, [2]string{"Blocks", strconv.Itoa(info.blocks)})
		if info.blocks > 1 {
			a.props = append(a.props, [2]string{"Cluster Size", strconv.FormatUint(info.largest, 10)})
		}
	}
	if sizes != "" {
		a.props = append(a.props, [2]string{propCharacters, sizes})
	}
	if z.o.slt {
		size, packed := "", ""
		if ok {
			size, packed = strconv.FormatUint(m.size, 10), strconv.FormatUint(m.packed, 10)
		}
		m.props = [][2]string{{propSize, size}, {propPacked, packed}, {propMethod, method}}
	}
	a.members = []member{m}
	a.container = &containerStream{src, 0, func() io.Reader { return newXzReader(src) }}
	return a, nil
}

// xzMethod returns the filters of the first block of a file of xz, whose
// first bytes are head, and the sizes that the header of the block holds.
func xzMethod(head []byte) (method, sizes string) {
	b := head[xzHeaderSize:]
	if len(b) < 2 || b[0] == 0 || (int(b[0])+1)*4 > len(b) {
		return "", ""
	}
	flags := b[1]
	b = b[2 : (int(b[0])+1)*4-4]
	next := func() uint64 {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			b = nil
			return 0
		}
		b = b[n:]
		return v
	}
	var held []string
	if flags&0x40 != 0 {
		next()
		held = append(held, "BlockPackSize")
	}
	if flags&0x80 != 0 {
		next()
		held = append(held, "BlockUnpackSize")
	}
	var filters []string
	for range flags&3 + 1 {
		id, n := next(), next()
		if n > uint64(len(b)) {
			break
		}
		c := sz.Coder{Method: id, Props: b[:n]}
		if id == sz.MethodLZMA2 && (n != 1 || b[0] > 40) {
			break
		}
		filters = append(filters, coderText(&c))
		b = b[n:]
	}
	return strings.Join(filters, " "), strings.Join(held, " ")
}

// readXzInfo reads the indexes of a file of xz, from its end. ok is false
// for a file that is damaged or cut.
func readXzInfo(src *fileSource) (info xzInfo, ok bool) {
	for end := src.size; end > 0; {
		var foot [xzHeaderSize]byte
		if end < 2*xzHeaderSize || end%4 != 0 {
			return info, false
		}
		if n, _ := src.ReadAt(foot[:], end-xzHeaderSize); n < len(foot) {
			return info, false
		}
		if info.streams > 0 && string(foot[8:]) == "\x00\x00\x00\x00" {
			end -= 4
			continue
		}
		if string(foot[10:]) != "YZ" {
			return info, false
		}
		size := (int64(binary.LittleEndian.Uint32(foot[4:])) + 1) * 4
		if size > maxIndex || size > end-2*xzHeaderSize {
			return info, false
		}
		index := make([]byte, size)
		if n, _ := src.ReadAt(index, end-xzHeaderSize-size); n < len(index) || index[0] != 0 {
			return info, false
		}
		packed, ok := info.addIndex(index[1:])
		if !ok || packed > uint64(end-2*xzHeaderSize-size) {
			return info, false
		}
		info.streams++
		info.check = foot[9] & 0xf
		end -= 2*xzHeaderSize + size + int64(packed)
	}
	return info, info.streams > 0
}

// addIndex adds the records of the index b, and returns the size of the
// blocks.
func (x *xzInfo) addIndex(b []byte) (packed uint64, ok bool) {
	count, n := binary.Uvarint(b)
	if n <= 0 || count > uint64(len(b)) {
		return 0, false
	}
	b = b[n:]
	for range count {
		unpadded, n := binary.Uvarint(b)
		if n <= 0 {
			return 0, false
		}
		b = b[n:]
		size, n := binary.Uvarint(b)
		if n <= 0 || unpadded > 1<<62 || size > 1<<62 {
			return 0, false
		}
		b = b[n:]
		packed += (unpadded + 3) &^ 3
		x.size += size
		x.largest = max(x.largest, size)
		if packed > 1<<62 || x.size > 1<<62 {
			return 0, false
		}
		x.blocks++
	}
	return packed, true
}

// xzReader reads the streams of a file of xz, one after the other.
type xzReader struct {
	br *bufio.Reader
	r  *xz.Reader
	// dict is the largest dictionary that a block can ask for.
	dict int
}

// newXzReader returns a reader of the data of src. A small file cannot ask
// for a dictionary that its data never fills.
func newXzReader(src *fileSource) *xzReader {
	dict := min(max(min(src.size, maxXzDict/maxXzRatio)*maxXzRatio, minXzDict), maxXzDict)
	return &xzReader{br: bufio.NewReaderSize(src.reader(), 64<<10), dict: int(dict)}
}

func (x *xzReader) Read(p []byte) (int, error) {
	for {
		if x.r == nil {
			r, err := xz.ReaderConfig{DictCap: x.dict, SingleStream: true}.NewReader(x.br)
			if err != nil {
				return 0, xzError(err)
			}
			x.r = r
		}
		n, err := x.r.Read(p)
		switch {
		case err == nil, n > 0 && err == io.EOF:
			return n, nil
		case err == io.EOF:
			return 0, io.EOF
		case err.Error() != errXzMore:
			return n, xzError(err)
		}
		// The reader took one byte after the stream.
		if n > 0 {
			return n, x.more()
		}
		if err := x.more(); err != nil {
			return 0, err
		}
	}
}

// errXzMore is the text of the error of github.com/ulikunitz/xz for data
// after the first stream. The package does not export the error.
const errXzMore = "xz: unexpected data after stream"

// more finds the next stream after the end of one. Zeros in groups of four
// can lie between them.
func (x *xzReader) more() error {
	x.r = nil
	if err := x.br.UnreadByte(); err != nil {
		return err
	}
	for {
		head, _ := x.br.Peek(6)
		switch {
		case len(head) == 0:
			x.br = bufio.NewReader(strings.NewReader(""))
			return io.EOF
		case string(head) == xzMagic:
			return nil
		case len(head) < 4 || string(head[:4]) != "\x00\x00\x00\x00":
			return errAfterEnd
		}
		_, _ = x.br.Discard(4)
	}
}

// xzError returns the error of the package sz for the error err of a
// decoder of xz.
func xzError(err error) error {
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return sz.ErrDataEnd
	case errors.As(err, new(*lzma.ErrDictSize)):
		return sz.ErrMemory
	case strings.Contains(err.Error(), "filter"):
		return sz.ErrMethod
	case strings.Contains(err.Error(), "checksum error for block"), strings.Contains(err.Error(), "hash"):
		return errCRC
	case strings.HasPrefix(err.Error(), "xz:"), strings.HasPrefix(err.Error(), "lzma:"):
		return sz.ErrData
	}
	return err
}
