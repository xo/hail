package sevenzip

import (
	"cmp"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/applets/sevenzip/internal/sz"
)

// container7z reads an archive of the type 7z.
type container7z struct {
	z *sevenZip
	a *sz.Archive
}

// open7z opens an archive of the type 7z.
func open7z(z *sevenZip, src *fileSource) (*archive, error) {
	a, err := sz.Open(src, src.size, z.askPassword)
	if err != nil {
		oe := &openError{typ: "7z"}
		switch {
		case errors.Is(err, errBreak):
			return nil, err
		case errors.Is(err, sz.ErrPassword):
			oe.password = true
		case errors.Is(err, sz.ErrFormat):
			oe.reason = notArchive
		case errors.Is(err, sz.ErrTruncated):
			oe.reason = truncated
		case errors.Is(err, sz.ErrHeaderCRC):
		case errors.Is(err, sz.ErrHeader), errors.Is(err, sz.ErrData), errors.Is(err, sz.ErrDataEnd):
			oe.reason = "Headers Error"
		case errors.Is(err, sz.ErrMethod):
			oe.reason = "Unsupported Method"
		case errors.Is(err, sz.ErrMemory):
			oe.extra = errMemory
		default:
			return nil, err
		}
		return nil, oe
	}
	out := &archive{container: &container7z{z, a}, typ: "7z", physical: a.Size, tail: src.size - a.Size}
	out.props = append(out.props, [2]string{"Headers Size", strconv.FormatInt(a.HeaderSize, 10)})
	if len(a.Folders) > 0 {
		out.props = append(out.props, [2]string{"Method", methodSummary(a.Folders)})
	}
	solid := slices.ContainsFunc(a.Folders, func(f sz.Folder) bool { return f.Files > 1 })
	out.props = append(out.props, [2]string{"Solid", sign(solid)}, [2]string{"Blocks", strconv.Itoa(len(a.Folders))})
	created := slices.ContainsFunc(a.Files, func(f sz.File) bool { return f.CTime != 0 })
	accessed := slices.ContainsFunc(a.Files, func(f sz.File) bool { return f.ATime != 0 })
	methods := make([]string, len(a.Folders))
	for i := range a.Folders {
		methods[i] = folderMethod(&a.Folders[i])
	}
	last := -1
	for i := range a.Files {
		f := &a.Files[i]
		m := member7z(f)
		if m.name == "" {
			m.name = src.base("7z")
		}
		if f.Folder != last {
			if f.Folder >= 0 {
				m.packed, m.hasPacked = a.PackedSize(f.Folder), true
			}
			last = f.Folder
		}
		if f.Folder < 0 {
			m.hasPacked = true
		}
		if f.Folder >= 0 {
			m.encrypted = a.Folders[f.Folder].Encrypted()
		}
		if z.o.slt {
			m.props = z.props7z(f, &m, methods, created, accessed)
		}
		out.members = append(out.members, m)
	}
	return out, nil
}

// member7z returns the member of the file f.
func member7z(f *sz.File) member {
	m := member{name: strings.TrimRight(f.Name, "/"), dir: f.Dir, size: f.Size, hasSize: true, crc: f.CRC, hasCRC: f.HasCRC && f.Folder >= 0, skip: f.Anti}
	if f.MTime != 0 {
		m.mtime, m.hasTime = f.MTime.Time(), true
	}
	if f.HasAttr {
		m.readOnly = f.Attr&sz.AttrReadOnly != 0
		m.archive = f.Attr&sz.AttrArchive != 0
		if f.Attr&sz.AttrUnix != 0 {
			mode := f.Attr >> 16
			m.mode, m.hasMode = fs.FileMode(mode&0o777), true
			m.link = mode&0o170000 == 0o120000 && !f.Dir
		}
	}
	return m
}

// props7z returns the lines of the file f for -slt.
func (z *sevenZip) props7z(f *sz.File, m *member, methods []string, created, accessed bool) [][2]string {
	timeOf := func(t sz.FileTime) string {
		if t == 0 {
			return ""
		}
		return z.timeText(t.Time(), 7)
	}
	packed, crc, method, block := "", "", "", ""
	if m.hasPacked {
		packed = strconv.FormatUint(m.packed, 10)
	}
	if m.hasCRC {
		crc = fmt.Sprintf("%08X", m.crc)
	}
	if f.Folder >= 0 {
		method, block = methods[f.Folder], strconv.Itoa(f.Folder)
	}
	p := [][2]string{
		{"Size", strconv.FormatUint(f.Size, 10)},
		{"Packed Size", packed},
		{"Modified", timeOf(f.MTime)},
	}
	if created {
		p = append(p, [2]string{"Created", timeOf(f.CTime)})
	}
	if accessed {
		p = append(p, [2]string{"Accessed", timeOf(f.ATime)})
	}
	return append(p,
		[2]string{"Attributes", m.longAttributes()},
		[2]string{"CRC", crc},
		[2]string{"Encrypted", sign(m.encrypted)},
		[2]string{"Method", method},
		[2]string{"Block", block})
}

// longAttributes returns the attributes for -slt: the letters of Windows
// and then the mode of Unix.
func (m *member) longAttributes() string {
	s := strings.ReplaceAll(m.attributes(), ".", "")
	if m.hasMode {
		s += " " + modeText(m.mode, m.dir, m.link)
	}
	return s
}

// methodName returns the name of the method id.
func methodName(id uint64) string {
	switch id {
	case sz.MethodCopy:
		return "Copy"
	case sz.MethodDelta:
		return "Delta"
	case sz.MethodBCJ, sz.MethodBCJ7z:
		return "BCJ"
	case sz.MethodPPC, sz.MethodPPC7z:
		return "PPC"
	case sz.MethodIA64, sz.MethodIA647z:
		return "IA64"
	case sz.MethodARM, sz.MethodARM7z:
		return "ARM"
	case sz.MethodARMT, sz.MethodARMT7z:
		return "ARMT"
	case sz.MethodSPARC, sz.MethodSPARC7z:
		return "SPARC"
	case sz.MethodARM64:
		return "ARM64"
	case sz.MethodRISCV:
		return "RISCV"
	case sz.MethodLZMA2:
		return "LZMA2"
	case sz.MethodSwap2:
		return "Swap2"
	case sz.MethodSwap4:
		return "Swap4"
	case sz.MethodLZMA:
		return "LZMA"
	case sz.MethodBCJ2:
		return "BCJ2"
	case sz.MethodPPMd:
		return "PPMD"
	case sz.MethodDeflate:
		return "Deflate"
	case sz.MethodDefl64:
		return "Deflate64"
	case sz.MethodBZip2:
		return "BZip2"
	case sz.MethodAES:
		return "7zAES"
	}
	return fmt.Sprintf("%X", id)
}

// dictText returns the size of a dictionary: the power of two, or the
// number of bytes with a unit.
func dictText(n uint64) string {
	switch {
	case n != 0 && n&(n-1) == 0:
		p := 0
		for ; n > 1; n >>= 1 {
			p++
		}
		return strconv.Itoa(p)
	case n&(1<<20-1) == 0:
		return strconv.FormatUint(n>>20, 10) + "m"
	case n&(1<<10-1) == 0:
		return strconv.FormatUint(n>>10, 10) + "k"
	}
	return strconv.FormatUint(n, 10) + "b"
}

// coderDict returns the size of the dictionary of the coder c of LZMA or
// LZMA2, or 0.
func coderDict(c *sz.Coder) uint64 {
	switch {
	case c.Method == sz.MethodLZMA && len(c.Props) == 5:
		return uint64(binary.LittleEndian.Uint32(c.Props[1:]))
	case c.Method == sz.MethodLZMA2 && len(c.Props) == 1:
		return sz.DictLZMA2(c.Props[0])
	}
	return 0
}

// coderText returns the method and the settings of the coder c.
func coderText(c *sz.Coder) string {
	s := methodName(c.Method)
	switch c.Method {
	case sz.MethodLZMA:
		if len(c.Props) != 5 {
			break
		}
		s += ":" + dictText(coderDict(c))
		p := int(c.Props[0])
		if lc := p % 9; lc != 3 {
			s += ":lc" + strconv.Itoa(lc)
		}
		if lp := p / 9 % 5; lp != 0 {
			s += ":lp" + strconv.Itoa(lp)
		}
		if pb := p / 45; pb != 2 {
			s += ":pb" + strconv.Itoa(pb)
		}
	case sz.MethodLZMA2:
		s += ":" + dictText(coderDict(c))
	case sz.MethodDelta:
		if len(c.Props) == 1 {
			s += ":" + strconv.Itoa(int(c.Props[0])+1)
		}
	case sz.MethodPPMd:
		if len(c.Props) == 5 {
			s += fmt.Sprintf(":o%d:mem%s", c.Props[0], dictText(uint64(binary.LittleEndian.Uint32(c.Props[1:]))))
		}
	case sz.MethodAES:
		if len(c.Props) > 0 {
			s += ":" + strconv.Itoa(int(c.Props[0]&0x3f))
		}
	}
	return s
}

// folderMethod returns the methods of the folder f, in the order in which
// the encoder used them.
func folderMethod(f *sz.Folder) string {
	parts := make([]string, 0, len(f.Coders))
	for i := len(f.Coders) - 1; i >= 0; i-- {
		parts = append(parts, coderText(&f.Coders[i]))
	}
	return strings.Join(parts, " ")
}

// methodSummary returns each method of the folders once, in the order of
// their numbers, with the largest dictionary.
func methodSummary(folders []sz.Folder) string {
	dicts := map[uint64]uint64{}
	for i := range folders {
		for k := range folders[i].Coders {
			c := &folders[i].Coders[k]
			dicts[c.Method] = max(dicts[c.Method], coderDict(c))
		}
	}
	ids := make([]uint64, 0, len(dicts))
	for id := range dicts {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uint64) int { return cmp.Compare(a, b) })
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = methodName(id)
		if d := dicts[id]; d > 0 {
			parts[i] += ":" + dictText(d)
		}
	}
	return strings.Join(parts, " ")
}

// read implements container. A folder gives its files in order, so read
// passes each file before the last one that want takes to visit.
func (c *container7z) read(ctx context.Context, want func(i int) bool, visit visitor) error {
	files := c.a.Files
	for i := 0; i < len(files); {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		folder := files[i].Folder
		if folder < 0 {
			if want(i) {
				if err := visit(i, true, nil); err != nil {
					return err
				}
			}
			i++
			continue
		}
		end, last := i, -1
		for ; end < len(files) && files[end].Folder == folder; end++ {
			if want(end) {
				last = end
			}
		}
		if last >= 0 {
			if err := c.folder(folder, i, last, want, visit); err != nil {
				return err
			}
		}
		i = end
	}
	return nil
}

// folder passes the files first to last of a folder to visit.
func (c *container7z) folder(folder, first, last int, want func(i int) bool, visit visitor) error {
	r, err := c.a.OpenFolder(folder, c.z.askPassword)
	if errors.Is(err, errBreak) {
		fmt.Fprintln(c.z.out)
		return err
	}
	if err != nil {
		r = failed{err}
	}
	for i := first; i <= last; i++ {
		fr := &fileReader{r: r, left: c.a.Files[i].Size}
		if err := visit(i, want(i), fr); err != nil {
			return err
		}
		// The next file starts after the data of this one.
		if _, err := io.Copy(io.Discard, fr); err != nil {
			r = failed{err}
		}
	}
	return nil
}

// failed is a reader that gives an error.
type failed struct {
	err error
}

func (f failed) Read([]byte) (int, error) {
	return 0, f.err
}

// fileReader gives the left bytes of one file of a folder.
type fileReader struct {
	r    io.Reader
	left uint64
	err  error
}

func (f *fileReader) Read(p []byte) (int, error) {
	if f.err != nil {
		return 0, f.err
	}
	if f.left == 0 {
		return 0, io.EOF
	}
	n, err := f.r.Read(p[:min(uint64(len(p)), f.left)])
	f.left -= uint64(n)
	if err == io.EOF {
		err = nil
		if f.left > 0 {
			err = sz.ErrDataEnd
		}
	}
	f.err = err
	return n, err
}
