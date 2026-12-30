package sevenzip

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"strings"
	"time"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/sevenzip/internal/sz"
	"github.com/xo/hail/vfs"
)

// member is one file, folder or link of an archive.
type member struct {
	// name is the path with "/" between its parts, and none at its end.
	name string
	dir  bool
	// size is the size of the data, and packed the size in the archive.
	// hasSize and hasPacked are false where the archive does not say.
	size, packed       uint64
	hasSize, hasPacked bool
	mtime              time.Time
	hasTime            bool
	readOnly           bool
	// archive is the attribute A of Windows.
	archive bool
	// mode is the mode of Unix, when hasMode is true.
	mode    fs.FileMode
	hasMode bool
	// link is true for a symbolic link, whose data is its target.
	link bool
	// target is the target of a link that the header holds.
	target string
	// hard is the name of the member that a hard link names.
	hard   string
	crc    uint32
	hasCRC bool
	// encrypted is true for data that needs a password.
	encrypted bool
	// skip is true for an item without a file, such as an anti-item.
	skip bool
	// props holds the lines of the member for -slt after its path.
	props [][2]string
}

// attributes returns the column of the attributes.
func (m *member) attributes() string {
	b := []byte(".....")
	if m.dir {
		b[0] = 'D'
	}
	if m.readOnly {
		b[1] = 'R'
	}
	if m.archive {
		b[4] = 'A'
	}
	return string(b)
}

// visitor gets the data of the member i. wanted is false for a member that
// the reader passes only to reach another. r is nil for a member without
// data. An error of the data comes from r.
type visitor func(i int, wanted bool, r io.Reader) error

// container is an open archive of one format.
type container interface {
	// read calls visit for each member that want takes, in the order of
	// the archive.
	read(ctx context.Context, want func(i int) bool, visit visitor) error
}

// archive is an open archive.
type archive struct {
	container
	path string
	typ  string
	// size is the size of the file. physical is the size of the archive
	// in it.
	size     int64
	tail     int64
	members  []member
	props    [][2]string
	physical int64
	// wrongType is the type of the extension, when the file has another.
	wrongType string
	// broken is true for an archive that ends too soon, whose first
	// members can be read.
	broken bool
	close  func()
}

// openError is the error of a file that is not an archive that 7z reads.
type openError struct {
	// typ is the type that the extension or -t names, or "".
	typ string
	// reason is what is wrong with an archive of that type.
	reason string
	// password is true for an archive whose header needs another password.
	password bool
	// extra is an error of the system.
	extra error
}

func (e *openError) Error() string {
	switch {
	case e.password:
		return "Cannot open encrypted archive. Wrong password?"
	case e.typ != "":
		return "Cannot open the file as [" + e.typ + "] archive"
	}
	return "Cannot open the file as archive"
}

// format describes a type of archive.
type format struct {
	name string
	// aliases holds the other names that -t takes.
	aliases []string
	// exts holds the extensions, the first of which a new archive gets. An
	// extension in tarExts holds a tar.
	exts, tarExts []string
	open          func(z *sevenZip, src *fileSource) (*archive, error)
	// create is true for a type that 7z writes.
	create bool
	// signature holds the first bytes, at the offset offset.
	signature string
	offset    int
}

// formats returns the types of archives, in the order of the list of i.
func formats() []format {
	return []format{
		{name: "7z", exts: []string{"7z"}, open: open7z, create: true, signature: sz.Signature},
		{name: "bzip2", aliases: []string{"bz2"}, exts: []string{"bz2", "bzip2"}, tarExts: []string{"tbz2", "tbz"}, open: openBzip2, signature: "BZh"},
		{name: "gzip", aliases: []string{"gz"}, exts: []string{"gz", "gzip"}, tarExts: []string{"tgz", "tpz", "apk"}, open: openGzip, create: true, signature: "\x1f\x8b\x08"},
		{name: "tar", exts: []string{"tar", "ova"}, open: openTar, create: true, signature: "ustar", offset: 257},
		{name: "xz", exts: []string{"xz"}, tarExts: []string{"txz"}, open: openXz, create: true, signature: "\xfd7zXZ\x00"},
		{name: "zip", exts: []string{"zip", "z01", "zipx", "jar", "xpi", "odt", "ods", "docx", "xlsx", "epub", "ipa", "apk", "appx"}, open: openZip, create: true, signature: "PK"},
	}
}

// formatOf returns the format that the text t of -t names.
func formatOf(t string) (format, bool) {
	for _, f := range formats() {
		if t == f.name {
			return f, true
		}
		for _, a := range append(f.aliases, append(f.exts, f.tarExts...)...) {
			if t == a {
				return f, true
			}
		}
	}
	return format{}, false
}

// knownType reports whether hail has the type t of -t. "*" and "#" ask for
// a search by the first bytes.
func knownType(t string) bool {
	_, ok := formatOf(t)
	return ok || t == "*" || t == "#"
}

// extension returns the extension of the file name, in lower case and
// without its dot.
func extension(name string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(path.Base(name)), "."))
}

// fileSource is a file that can be an archive.
type fileSource struct {
	io.ReaderAt
	path string
	size int64
	// head holds the first bytes.
	head []byte
}

// reader returns a reader of the whole file.
func (s *fileSource) reader() *io.SectionReader {
	return io.NewSectionReader(s.ReaderAt, 0, s.size)
}

// base returns the name of the data of the archive when the archive holds
// none: the name of the file without its extension. An extension such as
// tgz gives the name of a tar.
func (s *fileSource) base(f string) string {
	name := path.Base(s.path)
	ext := extension(name)
	form, _ := formatOf(f)
	for _, e := range form.tarExts {
		if ext == e {
			return name[:len(name)-len(e)] + "tar"
		}
	}
	if i := strings.LastIndexByte(name, '.'); i > 0 {
		return name[:i]
	}
	return name + "~"
}

// memoryLimit is the size of the largest archive that hail reads from a
// file system that cannot read at a place.
const memoryLimit = 1 << 30

// openSource opens the file p.
func (z *sevenZip) openSource(p string) (*fileSource, func(), error) {
	// The new archive replaces this one while it is open, which Windows allows
	// only with this flag.
	f, err := z.inv.OpenFile(p, vfs.O_RDONLY|vfs.O_SHARE_DELETE, 0)
	if err != nil {
		return nil, nil, err
	}
	closeIt := func() { _ = f.Close() }
	fi, err := f.Stat()
	if err != nil {
		closeIt()
		return nil, nil, err
	}
	s := &fileSource{path: p, size: fi.Size()}
	if ra, ok := f.(io.ReaderAt); ok {
		s.ReaderAt = ra
	} else {
		b, err := io.ReadAll(io.LimitReader(f, memoryLimit+1))
		closeIt()
		closeIt = func() {}
		if err == nil && len(b) > memoryLimit {
			err = errMemory
		}
		if err != nil {
			return nil, nil, err
		}
		s.ReaderAt, s.size = strings.NewReader(string(b)), int64(len(b))
	}
	s.head = make([]byte, min(s.size, 512))
	if n, err := s.ReadAt(s.head, 0); n < len(s.head) {
		closeIt()
		if err == nil || errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
		return nil, nil, err
	}
	return s, closeIt, nil
}

// isFormat reports whether the first bytes of s are those of f.
func (s *fileSource) isFormat(f format) bool {
	return len(s.head) >= f.offset+len(f.signature) && string(s.head[f.offset:f.offset+len(f.signature)]) == f.signature
}

// openArchive opens the archive p. It tries the type of -t, or the type of
// the extension and then the type of the first bytes.
func (z *sevenZip) openArchive(p string) (*archive, error) {
	if len(z.o.props) > 0 && !readProps(z.o.props) {
		return nil, &openError{extra: errInvalid}
	}
	src, closeIt, err := z.openSource(p)
	if err != nil {
		return nil, err
	}
	a, err := z.openFormat(src)
	if err != nil {
		closeIt()
		return nil, err
	}
	a.path, a.size, a.close = p, src.size, closeIt
	return a, nil
}

// readProps reports whether the values of -m are values that a command
// that reads takes, such as the number of threads.
func readProps(props []property) bool {
	for _, p := range props {
		switch p.name {
		case "mt", "memuse", "mtf", "crc", "cp", "cl", "cu":
		default:
			return false
		}
	}
	return true
}

// openFormat finds the type of src and opens it.
func (z *sevenZip) openFormat(src *fileSource) (*archive, error) {
	want, given := formatOf(z.o.typ)
	switch {
	case src.size == 0 && given:
		return nil, &openError{typ: want.name, reason: notArchive}
	case src.size == 0:
		return nil, &openError{}
	}
	ext := extension(src.path)
	if !given && z.o.typ == "" {
		want, given = formatOf(ext)
		if ext == "apk" {
			want, _ = formatOf("zip")
			if src.isFormat(formats()[2]) {
				want = formats()[2]
			}
		}
	}
	var first error
	if given && !z.isExcluded(want.name) {
		a, err := want.open(z, src)
		if err == nil || !errors.As(err, new(*openError)) {
			return a, err
		}
		first = err
		var oe *openError
		if z.o.typ != "" || errors.As(err, &oe) && (oe.password || oe.reason != notArchive) {
			return nil, err
		}
	}
	for _, f := range formats() {
		if given && f.name == want.name || z.isExcluded(f.name) || !src.isFormat(f) {
			continue
		}
		a, err := f.open(z, src)
		if err == nil {
			if given {
				a.wrongType = want.name
			}
			return a, nil
		}
		if !errors.As(err, new(*openError)) {
			return nil, err
		}
		if first == nil {
			first = err
		}
	}
	if first == nil {
		first = &openError{}
	}
	return nil, first
}

// isExcluded reports whether -stx leaves out the type t.
func (z *sevenZip) isExcluded(t string) bool {
	for _, e := range z.o.excluded {
		if f, ok := formatOf(e); ok && f.name == t {
			return true
		}
	}
	return false
}

// notArchive is the reason of a file that is not of its type.
const notArchive = "Is not archive"

// writeProps writes the lines that describe the archive a.
func (z *sevenZip) writeProps(a *archive) {
	fmt.Fprintf(z.out, "--\nPath = %s\n", a.path)
	if a.wrongType != "" {
		fmt.Fprintf(z.out, "Open WARNING: Cannot open the file as [%s] archive\n", a.wrongType)
	}
	fmt.Fprintf(z.out, "Type = %s\n", a.typ)
	if a.broken {
		fmt.Fprintf(z.out, "ERRORS:\n%s\n", truncated)
	}
	if a.tail > 0 {
		fmt.Fprintf(z.out, "WARNINGS:\n%s\n", dataAfterEnd)
	}
	if a.physical > 0 {
		fmt.Fprintf(z.out, "Physical Size = %d\n", a.physical)
	}
	if a.tail > 0 {
		fmt.Fprintf(z.out, "Tail Size = %d\n", a.tail)
	}
	for _, p := range a.props {
		fmt.Fprintf(z.out, "%s = %s\n", p[0], p[1])
	}
}

// The states of an archive that 7z can read in part.
const (
	truncated    = "Unexpected end of archive"
	dataAfterEnd = "There are data after the end of archive"
)

// zone returns the time t in the time zone of the user.
func (z *sevenZip) zone(t time.Time) time.Time {
	return t.In(z.inv.Zone())
}

// timeText returns the time t with digits digits after the second.
func (z *sevenZip) timeText(t time.Time, digits int) string {
	s := z.zone(t).Format(time.DateTime)
	if digits > 0 {
		s += "." + fmt.Sprintf("%09d", t.Nanosecond())[:digits]
	}
	return s
}

// modeText returns the mode m as ls shows it.
func modeText(m fs.FileMode, dir, link bool) string {
	b := []byte("-rwxrwxrwx")
	switch {
	case dir:
		b[0] = 'd'
	case link:
		b[0] = 'l'
	}
	for i := range 9 {
		if m&(1<<(8-i)) == 0 {
			b[1+i] = '-'
		}
	}
	return string(b)
}

// sign returns "+" for true and "-" for false.
func sign(b bool) string {
	if b {
		return "+"
	}
	return "-"
}

// dataText returns the text of the error err that the data of a member
// gave.
func dataText(err error, encrypted bool) string {
	var re *sz.ReadError
	switch {
	case errors.Is(err, sz.ErrMethod):
		return "Unsupported Method"
	case errors.Is(err, sz.ErrMemory):
		return errMemory.Error()
	case errors.Is(err, errPassword):
		return "Wrong password"
	case errors.Is(err, errCRC) && encrypted:
		return "CRC Failed in encrypted file. Wrong password?"
	case errors.Is(err, errCRC):
		return "CRC Failed"
	case errors.Is(err, errAfterEnd):
		return "There are some data after the end of the payload data"
	case errors.As(err, &re):
		return errText(re.Unwrap())
	case encrypted && (errors.Is(err, sz.ErrData) || errors.Is(err, sz.ErrDataEnd)):
		return "Data Error in encrypted file. Wrong password?"
	case errors.Is(err, sz.ErrDataEnd):
		return "Unexpected end of data"
	case errors.Is(err, sz.ErrData):
		return "Data Error"
	}
	return applet.ErrorText(err)
}

// The errors of the data of a member.
var (
	errCRC      = errors.New("CRC failed")
	errAfterEnd = errors.New("data after the end")
	errPassword = errors.New("wrong password")
)
