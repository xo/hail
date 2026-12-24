package sevenzip

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"path"
	"strings"
	"syscall"
	"time"

	"github.com/ulikunitz/xz"
	"github.com/ulikunitz/xz/lzma"
	"github.com/xo/hail/applets/sevenzip/internal/sz"
)

// crcWriter calculates the CRC32 of data.
type crcWriter struct {
	sum uint32
}

func (c *crcWriter) add(p []byte) {
	c.sum = crc32.Update(c.sum, crc32.IEEETable, p)
}

// infoOf returns the mode of Unix and the time of a new item.
func (u *updater) infoOf(it *item) (mode uint32, mtime time.Time) {
	fi := u.stdinInfo()
	if it.file != nil {
		fi = it.file.info
	}
	if fi == nil {
		return 0o100600, u.z.inv.Now()
	}
	return unixMode(fi), fi.ModTime()
}

// zipWriter writes a zip.
type zipWriter struct{}

// maxBuffer is the largest file that hail packs in memory for a zip. A
// larger one goes to the archive as it is packed, with its sizes after it.
const maxBuffer = 8 << 20

// write implements writer.
func (zipWriter) write(u *updater, w io.Writer) error {
	bw := bufio.NewWriterSize(w, 64<<10)
	zw := zip.NewWriter(bw)
	password, encrypt := "", u.o.askPass || u.z.hasPassword
	if encrypt {
		var err error
		if password, err = u.z.askPassword(); err != nil {
			return err
		}
	}
	for i := range u.items {
		it := &u.items[i]
		if u.z.ctx.Err() != nil {
			return u.z.ctx.Err()
		}
		var err error
		if it.old >= 0 {
			u.reportOld("=", it)
			err = copyZip(zw, u.old.container.(*containerZip).r.File[it.old], it)
		} else {
			err = u.addZip(zw, it, password, encrypt)
		}
		if err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return bw.Flush()
}

// copyZip copies the packed data of a member of the old zip.
func copyZip(zw *zip.Writer, f *zip.File, it *item) error {
	h := f.FileHeader
	if it.renamed {
		h.Name = it.name
		if strings.HasSuffix(f.Name, "/") {
			h.Name += "/"
		}
	}
	r, err := f.OpenRaw()
	if err != nil {
		return err
	}
	w, err := zw.CreateRaw(&h)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return err
}

// zipVersion is the version of the format that hail writes, in the entry of
// a member that Unix made.
const zipVersion = zipHostUnix<<8 | 63

// addZip adds a new item.
func (u *updater) addZip(zw *zip.Writer, it *item, password string, encrypt bool) error {
	mode, mtime := u.infoOf(it)
	h := &zip.FileHeader{Name: it.name, CreatorVersion: zipVersion, ReaderVersion: 10, ExternalAttrs: mode << 16}
	if !u.set.noMTime {
		h.ModifiedDate, h.ModifiedTime = dosTime(mtime.In(u.z.inv.Zone()))
		h.Extra = binary.LittleEndian.AppendUint16(nil, extraNTFS)
		h.Extra = append(h.Extra, 32, 0, 0, 0, 0, 0, 1, 0, 24, 0)
		h.Extra = binary.LittleEndian.AppendUint64(h.Extra, uint64(sz.FileTimeOf(mtime)))
		h.Extra = append(h.Extra, make([]byte, 16)...)
	}
	if h.NonUTF8 = isASCII(it.name); !h.NonUTF8 {
		h.Flags |= zipUTF8
	}
	if it.file != nil && it.file.info.IsDir() {
		h.Name += "/"
		h.ReaderVersion = 20
		h.ExternalAttrs |= sz.AttrDirectory
		_, err := createZip(zw, h)
		return err
	}
	if encrypt {
		h.Flags |= zipEncrypted
		h.ReaderVersion = 20
	}
	u.reportNew(it)
	r := u.open(it)
	if r == nil {
		return nil
	}
	defer r.Close()
	u.read++
	s := &zipStream{zw: zw, h: h, password: password, level: u.set.level}
	if _, err := u.copyItem(it, r, s.write); err != nil {
		return err
	}
	return s.close()
}

// createZip starts the member h. The times of NTFS go only to the list at
// the end of the zip, as 7-Zip writes them. Go reads h again for that list.
func createZip(zw *zip.Writer, h *zip.FileHeader) (io.Writer, error) {
	extra := h.Extra
	h.Extra = nil
	w, err := zw.CreateRaw(h)
	h.Extra = extra
	return w, err
}

// zipStream packs the data of one member of a zip.
type zipStream struct {
	zw       *zip.Writer
	h        *zip.FileHeader
	password string
	level    int
	// head holds the data until it is larger than maxBuffer.
	head bytes.Buffer
	crc  crcWriter
	size uint64
	// out counts the packed bytes, and pack is the end of the chain that
	// packs them, once the stream wrote the header.
	out  *countWriter
	pack io.WriteCloser
}

// countWriter counts the bytes that it writes.
type countWriter struct {
	w io.Writer
	n uint64
}

func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += uint64(n)
	return n, err
}

// write takes data of the member.
func (s *zipStream) write(p []byte) error {
	s.crc.add(p)
	s.size += uint64(len(p))
	if s.pack != nil {
		_, err := s.pack.Write(p)
		return err
	}
	s.head.Write(p)
	if s.head.Len() <= maxBuffer {
		return nil
	}
	// The sizes and the CRC come after the data.
	s.h.Flags |= zipDescriptor
	s.h.Method, s.h.ReaderVersion = zip.Deflate, 20
	if s.level == 0 {
		s.h.Method = zip.Store
	}
	w, err := s.start()
	if err != nil {
		return err
	}
	s.pack = nopCloser{w}
	if s.level > 0 {
		if s.pack, err = flate.NewWriter(w, s.level); err != nil {
			return err
		}
	}
	_, err = s.pack.Write(s.head.Bytes())
	s.head = bytes.Buffer{}
	return err
}

// start writes the header, and returns the writer of the packed data.
func (s *zipStream) start() (io.Writer, error) {
	raw, err := createZip(s.zw, s.h)
	if err != nil {
		return nil, err
	}
	s.out = &countWriter{w: raw}
	if s.h.Flags&zipEncrypted == 0 {
		return s.out, nil
	}
	return newZipEncrypter(s.out, s.password, zipCheck(s.h))
}

// close ends the member. A small one gets its sizes in its header, and is
// stored when it does not get smaller.
func (s *zipStream) close() error {
	h := s.h
	if s.pack != nil {
		if err := s.pack.Close(); err != nil {
			return err
		}
		// Go writes the header h again after the data.
		h.CRC32, h.UncompressedSize64, h.CompressedSize64 = s.crc.sum, s.size, s.out.n
		h.UncompressedSize = uint32(min(h.UncompressedSize64, math.MaxUint32))
		h.CompressedSize = uint32(min(h.CompressedSize64, math.MaxUint32))
		return nil
	}
	data := s.head.Bytes()
	h.CRC32, h.UncompressedSize64 = s.crc.sum, s.size
	if s.level > 0 && len(data) > 0 {
		var packed bytes.Buffer
		if err := deflate(&packed, data, s.level); err != nil {
			return err
		}
		if packed.Len() < len(data) {
			h.Method, h.ReaderVersion, data = zip.Deflate, 20, packed.Bytes()
		}
	}
	h.CompressedSize64 = uint64(len(data))
	if s.h.Flags&zipEncrypted != 0 {
		h.CompressedSize64 += zipCryptoSize
	}
	w, err := s.start()
	if err != nil {
		return err
	}
	_, err = w.Write(data)
	return err
}

// deflate packs data to w.
func deflate(w io.Writer, data []byte, level int) error {
	fw, err := flate.NewWriter(w, level)
	if err != nil {
		return err
	}
	if _, err := fw.Write(data); err != nil {
		return err
	}
	return fw.Close()
}

// dosTime returns the date and the time of MS-DOS of t.
func dosTime(t time.Time) (date, clock uint16) {
	switch {
	case t.Year() < 1980:
		return 1<<5 | 1, 0
	case t.Year() > 2107:
		return 127<<9 | 12<<5 | 31, 23<<11 | 59<<5 | 29
	}
	date = uint16(t.Year()-1980)<<9 | uint16(t.Month())<<5 | uint16(t.Day())
	return date, uint16(t.Hour())<<11 | uint16(t.Minute())<<5 | uint16(t.Second()/2)
}

// tarWriter writes a tar.
type tarWriter struct{}

// write implements writer. The members of the old tar keep their order
// among each other when their names do. For any other order, tarWriter reads
// the old tar again from its start.
func (tarWriter) write(u *updater, w io.Writer) error {
	bw := bufio.NewWriterSize(w, 64<<10)
	tw := tar.NewWriter(bw)
	old := &tarCopier{u: u}
	for i := range u.items {
		it := &u.items[i]
		if u.z.ctx.Err() != nil {
			return u.z.ctx.Err()
		}
		var err error
		if it.old >= 0 {
			err = old.copy(tw, it)
		} else {
			err = u.addTar(tw, it)
		}
		if err != nil {
			return err
		}
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return bw.Flush()
}

// tarCopier copies members of the old tar.
type tarCopier struct {
	u *updater
	// tr reads the member next after the ones it gave.
	tr   *tar.Reader
	next int
}

// copy copies the member that the item it keeps.
func (c *tarCopier) copy(tw *tar.Writer, it *item) error {
	if c.tr == nil || c.next > it.old {
		c.tr, c.next = tar.NewReader(c.u.old.container.(*containerTar).src.reader()), 0
	}
	var h *tar.Header
	for ; c.next <= it.old; c.next++ {
		var err error
		if h, err = nextTar(c.tr); err != nil {
			return err
		}
	}
	if it.renamed {
		h.Name = it.name
		if h.Typeflag == tar.TypeDir {
			h.Name += "/"
		}
		h.PAXRecords = nil
	}
	if h.Typeflag == tar.TypeGNUSparse {
		h.Typeflag = tar.TypeReg
	}
	if err := tw.WriteHeader(h); err != nil {
		if !errors.Is(err, tar.ErrHeader) {
			return err
		}
		// The new name does not fit in the format of the member.
		h.Format = tar.FormatUnknown
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
	}
	_, err := io.Copy(tw, c.tr)
	return err
}

// addTar adds a new item. The size of a member of a tar comes before its
// data, so a file that changes gets the size that the scan found.
func (u *updater) addTar(tw *tar.Writer, it *item) error {
	mode, mtime := u.infoOf(it)
	h := &tar.Header{Name: it.name, Mode: int64(mode & 0o7777), ModTime: mtime.Truncate(time.Second), Typeflag: tar.TypeReg, Format: tar.FormatGNU}
	if it.file == nil {
		b, err := io.ReadAll(io.LimitReader(&ctxReader{u}, memoryLimit+1))
		if err != nil {
			return err
		}
		if len(b) > memoryLimit {
			return errMemory
		}
		u.reportNew(it)
		u.read++
		h.Size = int64(len(b))
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		_, err = tw.Write(b)
		return err
	}
	if u.set.noMTime {
		h.ModTime = time.Unix(0, 0)
	}
	switch m := it.file.info.Mode(); {
	case m.IsDir():
		h.Typeflag = tar.TypeDir
		h.Name += "/"
		u.reportNew(it)
		u.read++
		return tw.WriteHeader(h)
	case m&fs.ModeSymlink != 0:
		h.Typeflag, h.Linkname = tar.TypeSymlink, it.file.target
		u.reportNew(it)
		u.read++
		return tw.WriteHeader(h)
	}
	u.reportNew(it)
	r := u.open(it)
	if r == nil {
		return nil
	}
	defer r.Close()
	u.read++
	h.Size = int64(it.file.size())
	if err := tw.WriteHeader(h); err != nil {
		return err
	}
	left := h.Size
	_, err := u.copyItem(it, io.LimitReader(r, h.Size), func(p []byte) error {
		left -= int64(len(p))
		_, err := tw.Write(p)
		return err
	})
	if err != nil {
		return err
	}
	if left > 0 {
		if len(u.warnings) == 0 || u.warnings[len(u.warnings)-1].path != it.file.path {
			u.warn(it.file.path, io.ErrUnexpectedEOF)
		}
		clear(u.buf)
		for left > 0 {
			n, err := tw.Write(u.buf[:min(left, int64(len(u.buf)))])
			if err != nil {
				return err
			}
			left -= int64(n)
		}
	}
	return nil
}

// ctxReader reads the standard input for an update.
type ctxReader struct {
	u *updater
}

func (c *ctxReader) Read(p []byte) (int, error) { return c.u.z.in.Read(p) }

// streamWriter writes a type that packs one file.
type streamWriter struct {
	// pack packs the data that fill gives, for the item it.
	pack func(u *updater, it *item, w io.Writer, fill func(put func(p []byte) error) error) error
}

// write implements writer.
func (s streamWriter) write(u *updater, w io.Writer) error {
	if len(u.items) != 1 {
		return errInvalid
	}
	it := &u.items[0]
	if it.old >= 0 {
		// The archive keeps its one member. Only gzip holds a name.
		c := u.old.container.(*containerStream)
		data := io.Reader(c.src.reader())
		if u.typ.name == "gzip" && it.renamed {
			head := append([]byte{}, c.src.head[:10]...)
			head[3] = gzipName
			head = append(append(head, gzipText(it.name)...), 0)
			if _, err := w.Write(head); err != nil {
				return err
			}
			data = io.NewSectionReader(c.src, c.start, c.src.size-c.start)
		}
		_, err := io.Copy(w, data)
		return err
	}
	if it.file != nil && !it.file.info.Mode().IsRegular() {
		return errInvalid
	}
	u.reportNew(it)
	r := u.open(it)
	if r == nil {
		return syscall.EPERM
	}
	defer r.Close()
	u.read++
	bw := bufio.NewWriterSize(w, 64<<10)
	err := s.pack(u, it, bw, func(put func(p []byte) error) error {
		_, err := u.copyItem(it, r, put)
		return err
	})
	if err != nil {
		return err
	}
	return bw.Flush()
}

// gzipText returns the name for the header of gzip.
func gzipText(name string) string {
	return strings.ReplaceAll(path.Base(name), "\x00", "")
}

// gzipStream packs data with gzip.
func gzipStream(u *updater, it *item, w io.Writer, fill func(put func(p []byte) error) error) error {
	name := gzipText(it.name)
	_, mtime := u.infoOf(it)
	head := []byte{0x1f, 0x8b, 8, 0, 0, 0, 0, 0, 0, zipHostUnix}
	if name != "" && name != "." {
		head[3] = gzipName
		head = append(append(head, name...), 0)
	}
	if t := mtime.Unix(); t > 0 && t < 1<<32 && !u.set.noMTime {
		binary.LittleEndian.PutUint32(head[4:], uint32(t))
	}
	level := max(u.set.level, 1)
	switch {
	case level >= 7:
		head[8] = 2
	case level == 1:
		head[8] = 4
	}
	if _, err := w.Write(head); err != nil {
		return err
	}
	fw, err := flate.NewWriter(w, level)
	if err != nil {
		return err
	}
	var crc crcWriter
	size := uint32(0)
	err = fill(func(p []byte) error {
		crc.add(p)
		size += uint32(len(p))
		_, err := fw.Write(p)
		return err
	})
	if err != nil {
		return err
	}
	if err := fw.Close(); err != nil {
		return err
	}
	end := binary.LittleEndian.AppendUint32(nil, crc.sum)
	_, err = w.Write(binary.LittleEndian.AppendUint32(end, size))
	return err
}

// xzStream packs data with xz.
func xzStream(u *updater, it *item, w io.Writer, fill func(put func(p []byte) error) error) error {
	dict := levelDict(max(u.set.level, 1))
	if it.file != nil {
		dict = sz.RoundDict(it.file.size(), dict)
	}
	xw, err := xz.WriterConfig{DictCap: max(dict, lzma.MinDictCap), CheckSum: xz.CRC32}.NewWriter(w)
	if err != nil {
		return err
	}
	err = fill(func(p []byte) error {
		_, err := xw.Write(p)
		return err
	})
	if err != nil {
		return err
	}
	return xw.Close()
}
