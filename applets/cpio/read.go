package cpio

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/mode"
)

// The errors of an archive that ends too early. errNoArchive is the error when
// no header was found.
var (
	errCut       = errors.New("premature end of file")
	errNoArchive = errors.New("premature end of archive")
	// errEnd is the error after the last file of an archive.
	errEnd = errors.New("end of archive")
)

// nameLimit is the longest name, and the longest text of a symbolic link, that
// cpio takes from an archive. Linux takes 4096 bytes.
const nameLimit = 64 * 1024

// archive reads the headers and the data of an archive.
type archive struct {
	ctx context.Context
	r   *bufio.Reader
	// n is the number of bytes that were read, and start the offset of the
	// last header.
	n, start int64
	format   format
	// note writes a message about the archive.
	note func(format string, args ...any)
	// fail writes a message about a file that a limit of cpio leaves out,
	// which gives the status 2.
	fail func(format string, args ...any)
	// owner returns the numbers of the names of an owner and a group in a
	// header of tar.
	owner func(h *header)
	// swapped is true for an archive of bin with the bytes of its numbers
	// in the other order.
	swapped bool
}

// newArchive returns an archive that reads r.
func (c *copier) newArchive(r io.Reader) *archive {
	return &archive{ctx: c.ctx, r: bufio.NewReaderSize(r, 64*1024), format: c.o.format.base(), note: c.inv.Errorf, fail: c.warn, owner: c.findOwner}
}

// findOwner sets the numbers of the owner and the group of h from their names,
// when this system has the names.
func (c *copier) findOwner(h *header) {
	users := c.inv.Host.Users
	if users == nil {
		return
	}
	if h.uname != "" {
		if u, err := users.LookupUser(h.uname, 0, false); err == nil {
			h.uid = uint32(u.UID)
		}
	}
	if h.gname != "" {
		if g, err := users.LookupGroup(h.gname, 0, false); err == nil {
			h.gid = uint32(g.GID)
		}
	}
}

// full reads the next n bytes, which are not more than the caller has a limit
// for.
func (a *archive) full(n int) ([]byte, error) {
	b := make([]byte, n)
	m, err := io.ReadFull(a.r, b)
	a.n += int64(m)
	return b, readError(err)
}

// skip reads n bytes and drops them.
func (a *archive) skip(n int64) error {
	for n > 0 {
		if err := a.ctx.Err(); err != nil {
			return err
		}
		m, err := a.r.Discard(int(min(n, 1<<20)))
		a.n += int64(m)
		n -= int64(m)
		if err != nil {
			return readError(err)
		}
	}
	return nil
}

// readError returns the error of an archive for the error err of a read.
func readError(err error) error {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errCut
	}
	return err
}

// match returns the format of the header that b starts with, or formatNone. It
// takes only the format of the archive, when it is known.
func (a *archive) match(b []byte) format {
	if len(b) < 6 {
		return formatNone
	}
	var f format
	switch {
	case string(b[:6]) == "070701":
		f = formatNewc
	case string(b[:6]) == "070702":
		f = formatCRC
	case string(b[:6]) == "070707":
		f = formatODC
	case binary.LittleEndian.Uint16(b) == binMagic, binary.BigEndian.Uint16(b) == binMagic:
		f = formatBin
	default:
		f = formatUstar
	}
	switch {
	case a.format != formatNone && a.format != f:
		return formatNone
	case f == formatUstar && !isTarHeader(b):
		return formatNone
	}
	return f
}

// find goes to the next header, and skips what is not one.
func (a *archive) find() error {
	var junk int64
	for {
		b, err := a.r.Peek(tarBlock)
		if f := a.match(b); f != formatNone {
			a.format = f
			break
		}
		if len(b) < tarBlock && (len(b) < 6 || err != nil && !errors.Is(err, io.EOF)) {
			a.n += int64(len(b))
			switch {
			case err != nil && !errors.Is(err, io.EOF):
				return err
			case a.format == formatNone:
				return errNoArchive
			}
			return errCut
		}
		if a.format == formatUstar && junk == 0 && len(b) == tarBlock {
			if bytes.Count(b, []byte{0}) == tarBlock {
				a.n += tarBlock
				return errEnd
			}
			a.note("invalid header: checksum error")
		}
		if junk&0xffff == 0 && a.ctx.Err() != nil {
			return a.ctx.Err()
		}
		_, _ = a.r.Discard(1)
		a.n++
		junk++
	}
	switch {
	case junk == 1:
		a.note("warning: skipped 1 byte of junk")
	case junk > 1:
		a.note("warning: skipped %d bytes of junk", junk)
	}
	return nil
}

// next reads the next header, and the text of a symbolic link. The data of
// another file is next in a. It returns errEnd after the last file.
func (a *archive) next() (*header, error) {
	for {
		if err := a.find(); err != nil {
			return nil, err
		}
		a.start = a.n
		if a.format == formatUstar {
			return a.nextTar()
		}
		h, nameSize, err := a.numbers()
		if err != nil {
			return nil, err
		}
		ok, err := a.readName(h, nameSize)
		if err != nil {
			return nil, err
		}
		if ok && h.name == trailer {
			return nil, errEnd
		}
		if ok && h.kind() == typeLink {
			if ok, err = a.readLink(h); err != nil {
				return nil, err
			}
			if ok {
				return h, nil
			}
			continue
		}
		if ok {
			return h, nil
		}
		if err := a.skipData(h); err != nil {
			return nil, err
		}
	}
}

// skipData skips the data of h and the bytes after it.
func (a *archive) skipData(h *header) error {
	if err := a.skip(h.size); err != nil {
		return err
	}
	return a.skip(pad(h.size, a.format.align()))
}

// number reads the number of the field b in the base 1<<shift, and writes a
// message when it has a character that is not a digit.
func (a *archive) number(b []byte, shift int) uint64 {
	n, bad := parseField(b, shift)
	if bad {
		a.note("Malformed number %s", cString(b))
	}
	return n
}

// numbers reads the numbers of a header of cpio, and returns the size of the
// name that follows them.
func (a *archive) numbers() (*header, int64, error) {
	switch a.format {
	case formatBin:
		return a.binNumbers()
	case formatODC:
		return a.odcNumbers()
	}
	b, err := a.full(6 + 13*8)
	if err != nil {
		return nil, 0, err
	}
	var v [13]uint32
	for i := range v {
		v[i] = uint32(a.number(b[6+8*i:14+8*i], 4))
	}
	h := &header{
		ino: uint64(v[0]), mode: v[1], uid: v[2], gid: v[3], nlink: v[4], mtime: int64(v[5]), size: int64(v[6]),
		devMajor: v[7], devMinor: v[8], rdevMajor: v[9], rdevMinor: v[10], check: v[12],
	}
	return h, int64(v[11]), nil
}

// setOld sets the numbers that the formats bin and odc hold in 16 bits, and
// takes the device of a special file from the size, where HP-UX stores it.
func (h *header) setOld(dev, rdev uint32) {
	h.devMajor, h.devMinor = dev>>8, dev&0xff
	if h.special() && h.size != 0 && rdev == 1 {
		rdev, h.size = uint32(h.size), 0
	}
	h.rdevMajor, h.rdevMinor = rdev>>8, rdev&0xff
}

// odcNumbers reads the numbers of a header of odc.
func (a *archive) odcNumbers() (*header, int64, error) {
	b, err := a.full(76)
	if err != nil {
		return nil, 0, err
	}
	six := func(i int) uint32 { return uint32(a.number(b[i:i+6], 3)) }
	h := &header{}
	dev := six(6)
	h.ino, h.mode, h.uid, h.gid, h.nlink = uint64(six(12)), six(18), six(24), six(30), six(36)
	rdev := six(42)
	h.mtime = int64(a.number(b[48:59], 3))
	nameSize := six(59)
	h.size = int64(a.number(b[65:76], 3))
	h.setOld(dev, rdev)
	return h, int64(nameSize), nil
}

// binNumbers reads the numbers of a header of bin.
func (a *archive) binNumbers() (*header, int64, error) {
	b, err := a.full(26)
	if err != nil {
		return nil, 0, err
	}
	var order binary.ByteOrder = binary.LittleEndian
	if order.Uint16(b) != binMagic {
		order = binary.BigEndian
		if !a.swapped {
			a.swapped = true
			a.note("warning: archive header has reverse byte-order")
		}
	}
	v := func(i int) uint32 { return uint32(order.Uint16(b[2*i:])) }
	h := &header{
		ino: uint64(v(2)), mode: v(3), uid: v(4), gid: v(5), nlink: v(6),
		mtime: int64(v(8)<<16 | v(9)), size: int64(v(11)<<16 | v(12)),
	}
	h.setOld(v(1), v(7))
	return h, int64(v(10)), nil
}

// headerAlign returns the number of bytes that the name of a header ends at a
// multiple of, from the start of the header.
func (a *archive) headerAlign() int64 {
	return a.format.align()
}

// readName reads the name of h, which has size bytes with its NUL. It returns
// false, after a message, for a name that cpio does not take.
func (a *archive) readName(h *header, size int64) (bool, error) {
	padding := pad(a.n-a.start+size, a.headerAlign())
	switch {
	case size == 0:
		a.note("malformed header: file name of zero length")
		return false, a.skip(padding)
	case size > nameLimit:
		if err := a.skip(size + padding); err != nil {
			return false, err
		}
		a.fail("malformed header: file name of %d bytes is too long", size)
		return false, nil
	}
	b, err := a.full(int(size))
	if err != nil {
		return false, err
	}
	if err := a.skip(padding); err != nil {
		return false, err
	}
	if b[size-1] != 0 {
		a.note("malformed header: file name is not nul-terminated")
		return false, nil
	}
	h.name = cString(b)
	if h.name == "" {
		a.note("Substituting `.' for empty member name")
		h.name = "."
	}
	return true, nil
}

// readLink reads the text of the symbolic link h, which is its data. It
// returns false, after a message, for a text that cpio does not take.
func (a *archive) readLink(h *header) (bool, error) {
	if h.size > nameLimit {
		if err := a.skipData(h); err != nil {
			return false, err
		}
		a.fail("%s: %s", h.name, errLinkLong)
		return false, nil
	}
	b, err := a.full(int(h.size))
	if err != nil {
		return false, err
	}
	h.link = cString(b)
	return true, a.skip(pad(h.size, a.format.align()))
}

// nextTar reads a header of tar.
func (a *archive) nextTar() (*header, error) {
	b, err := a.full(tarBlock)
	if err != nil {
		return nil, err
	}
	num := func(off, size int) uint64 { return a.number(b[off:off+size], 3) }
	h := &header{
		name:  cString(b[tarName : tarName+tarNameSize]),
		mode:  uint32(num(tarMode, 8)) & mode.All,
		uid:   uint32(num(tarUID, 8)),
		gid:   uint32(num(tarGID, 8)),
		nlink: 1,
		size:  int64(num(tarSize, 12)),
		mtime: int64(num(tarMtime, 12)),
		link:  cString(b[tarLink : tarLink+tarNameSize]),
		uname: cString(b[tarUname : tarUname+tarOwnerSize]),
		gname: cString(b[tarGname : tarGname+tarOwnerSize]),
	}
	if bytes.HasPrefix(b[tarMagic:], []byte("ustar\x00")) {
		if prefix := cString(b[tarPrefix : tarPrefix+tarPrefixSize]); prefix != "" {
			h.name = prefix + "/" + h.name
		}
	}
	a.owner(h)
	switch b[tarType] {
	case '1':
		h.mode |= typeFile
		h.hard, h.size = true, 0
	case '2':
		h.mode |= typeLink
		h.size = 0
	case '3', '4':
		h.mode |= typeChar
		if b[tarType] == '4' {
			h.mode = h.mode&^typeMask | typeBlock
		}
		h.rdevMajor, h.rdevMinor = uint32(num(tarDevMajor, 8)), uint32(num(tarDevMinor, 8))
		h.size = 0
	case '5':
		h.mode |= typeDir
		h.size = 0
	case '6':
		h.mode |= typeFifo
		h.size = 0
	default:
		h.mode |= typeFile
	}
	return h, nil
}

// fileData reads the data of the file h and the bytes after it.
type fileData struct {
	a    *archive
	left int64
	pad  int64
}

// data returns the data of h. It ends with errCut when the archive is cut. The
// text of a symbolic link was read with its header.
func (a *archive) data(h *header) *fileData {
	if h.kind() == typeLink {
		return &fileData{a: a}
	}
	return &fileData{a: a, left: h.size, pad: pad(h.size, a.format.align())}
}

// Read reads the data of the file.
func (d *fileData) Read(p []byte) (int, error) {
	if d.left == 0 {
		err := d.a.skip(d.pad)
		d.pad = 0
		if err == nil {
			err = io.EOF
		}
		return 0, err
	}
	if err := d.a.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := d.a.r.Read(p[:min(int64(len(p)), d.left)])
	d.a.n += int64(n)
	d.left -= int64(n)
	if err != nil && n == 0 {
		return 0, readError(err)
	}
	return n, nil
}

// drain reads the rest of the data.
func (d *fileData) drain() error {
	if err := d.a.skip(d.left); err != nil {
		return err
	}
	d.left = 0
	err := d.a.skip(d.pad)
	d.pad = 0
	return err
}

// readResult returns the result of a run that the error err of an archive
// ended.
func (c *copier) readResult(err error) applet.Result {
	switch {
	case c.ctx.Err() != nil:
		return applet.Canceled(c.ctx)
	case errors.Is(err, errCut), errors.Is(err, errNoArchive):
		return c.fatal("%v", err)
	}
	return c.fatal("read error: %s", applet.ErrorText(err))
}
