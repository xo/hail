package xz

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/width"
	"github.com/xo/hail/vfs"
)

// decode returns the character at the start of s, its length, and whether
// it is a valid character of the locale. In the C locale a character is
// one byte below 0x80.
func decode(s string, isUTF8 bool) (rune, int, bool) {
	if !isUTF8 {
		return rune(s[0]), 1, s[0] < 0x80
	}
	r, n := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError && n <= 1 {
		return rune(s[0]), 1, false
	}
	return r, n, true
}

// printable reports whether r prints, as iswprint of glibc says.
func printable(r rune) bool {
	return width.Rune(r) >= 0
}

// suffixes maps the suffixes of compressed files to those of the
// decompressed files, in the order in which xz tries them.
var suffixes = []struct{ compressed, plain string }{
	{".xz", ""},
	{".txz", ".tar"},
	{".lzma", ""},
	{".tlz", ".tar"},
	{".lz", ""},
}

// testSuffix returns the length of name without suffix, or 0 when name
// does not end with suffix after at least one character of its last
// element.
func testSuffix(suffix, name string) int {
	n := len(name) - len(suffix)
	if n <= 0 || name[n-1] == '/' || name[n:] != suffix {
		return 0
	}
	return n
}

// destName returns the name of the decompressed file for the compressed
// file name, or "" after a warning when name has no known suffix.
func (x *xzer) destName(name string) string {
	for _, s := range suffixes {
		if n := testSuffix(s.compressed, name); n != 0 && x.o.format != formatRaw {
			return name[:n] + s.plain
		}
	}
	if x.o.suffix != "" {
		if n := testSuffix(x.o.suffix, name); n != 0 {
			return name[:n]
		}
	}
	x.warnf("%s: Filename has an unknown suffix, skipping", x.mask(name))
	return ""
}

// compressedName returns the name of the compressed file for the file
// name, as compressed_name of xz does, or "" after a warning when name
// has a suffix of the format already.
func (x *xzer) compressedName(name string) string {
	var known []string
	switch x.o.format {
	case formatXZ:
		known = []string{".xz", ".txz"}
	case formatLZMA:
		known = []string{".lzma", ".tlz"}
	}
	if x.o.suffix != "" {
		known = append(known, x.o.suffix)
	}
	for _, s := range known {
		if testSuffix(s, name) != 0 {
			x.warnf("%s: File already has '%s' suffix, skipping", x.mask(name), x.mask(s))
			return ""
		}
	}
	if x.o.suffix != "" {
		return name + x.o.suffix
	}
	return name + known[0]
}

// errText returns the text of strerror of glibc for err.
func errText(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return applet.ErrorText(err)
}

// file decompresses or tests the file name, or the standard input for
// stdinName, as coder_run of xz does.
func (x *xzer) file(ctx context.Context, name string) {
	x.filesPos++
	if name == "" {
		x.errorf("Empty filename, skipping")
		return
	}
	o := &x.o
	if o.mode == modeList {
		x.list(name)
		return
	}
	var in io.Reader
	var srcInfo fs.FileInfo
	if name == stdinName {
		in = x.inv.Stdin
	} else {
		follow := o.stdout || o.force || o.keep
		if !follow {
			fi, err := x.inv.Lstat(name)
			if err != nil {
				x.errorf("%s: %s", x.mask(name), errText(err))
				return
			}
			if fi.Mode()&fs.ModeSymlink != 0 {
				x.warnf("%s: Is a symbolic link, skipping", x.mask(name))
				return
			}
		}
		f, err := x.inv.OpenFile(name, vfs.O_RDONLY|vfs.O_NONBLOCK, 0)
		if err != nil {
			x.errorf("%s: %s", x.mask(name), errText(err))
			return
		}
		defer func() { _ = f.Close() }()
		fi, err := f.Stat()
		if err != nil {
			x.errorf("%s: %s", x.mask(name), errText(err))
			return
		}
		if !x.srcOK(name, fi) {
			return
		}
		in, srcInfo = f, fi
	}
	src := &source{r: bufio.NewReaderSize(in, 64<<10)}
	compress := o.mode == modeCompress
	f, head := o.format, []byte(nil)
	if !compress {
		var err error
		if f, head, err = x.detect(src); err != nil {
			x.decodeError(name, "", err)
			return
		}
	}
	var dest vfs.File
	var done func()
	var err error
	destName := ""
	var w io.Writer = x.out
	switch {
	case o.mode == modeTest:
		w = io.Discard
	case o.stdout || name == stdinName:
		destName = stdoutName
	case compress:
		destName = x.compressedName(name)
		if destName == "" {
			return
		}
		if dest, done, err = x.openDest(destName); err != nil {
			return
		}
		w = bufio.NewWriterSize(dest, 64<<10)
	default:
		destName = x.destName(name)
		if destName == "" {
			return
		}
		if dest, done, err = x.openDest(destName); err != nil {
			return
		}
		w = bufio.NewWriterSize(dest, 64<<10)
	}
	start := x.inv.Now()
	dst := &sink{w: w, ignoreCheck: o.ignoreCheck, warn: func(e codeError) {
		x.warnf("%s: %s", x.mask(name), e)
	}}
	switch {
	case compress:
		err = encode(ctx, src, dst, encoding{format: f, preset: o.preset, check: o.check, blockSize: int64(o.blockSize)})
	case f == formatAuto:
		// Copy data in an unknown format, for -dcf.
		err = dst.write(head)
		if err == nil {
			_, _ = src.r.Discard(len(head))
			src.n += int64(len(head))
			buf := make([]byte, 64<<10)
			for err == nil && ctx.Err() == nil {
				n, rerr := src.Read(buf)
				err = dst.write(buf[:n])
				if rerr != nil {
					if src.err != nil && err == nil {
						err = &readError{src.err}
					}
					break
				}
			}
		}
	case f == formatXZ:
		err = decodeXZ(src, dst, o.single)
	case f == formatLZMA:
		err = decodeLZMA(src, dst)
	case f == formatLzip:
		err = decodeLzip(src, dst, o.single)
	case f == formatRaw:
		err = decodeRaw(src, dst, o.preset)
	}
	if bw, ok := w.(*bufio.Writer); ok && err == nil {
		// xz writes the standard output as it codes, so its errors
		// belong to the file.
		if ferr := bw.Flush(); ferr != nil {
			err = &writeError{ferr}
		}
	}
	size := int64(0)
	if srcInfo != nil && srcInfo.Mode().IsRegular() {
		size = srcInfo.Size()
	}
	// The line of -v gives the compressed size first.
	comp, plain := src.n, dst.n
	if compress {
		comp, plain = dst.n, src.n
	}
	if err != nil {
		x.progress(name, comp, plain, src.n, size, start, false)
		x.decodeError(name, destName, err)
		x.progress(name, comp, plain, src.n, size, start, false)
	} else {
		x.progress(name, comp, plain, src.n, size, start, true)
	}
	if dest != nil {
		// Windows refuses to remove a file that is open.
		if c, ok := in.(io.Closer); ok && name != stdinName {
			_ = c.Close()
		}
		x.closeDest(name, destName, dest, done, srcInfo, err == nil)
	}
}

// srcOK reports whether xz takes the input file name with the information
// fi, and writes the warning when it does not.
func (x *xzer) srcOK(name string, fi fs.FileInfo) bool {
	o := &x.o
	m := fi.Mode()
	switch {
	case m.IsDir():
		x.warnf("%s: Is a directory, skipping", x.mask(name))
		return false
	case !o.stdout && !m.IsRegular():
		x.warnf("%s: Not a regular file, skipping", x.mask(name))
		return false
	case o.stdout || o.force || o.keep:
		return true
	case m&(fs.ModeSetuid|fs.ModeSetgid) != 0:
		x.warnf("%s: File has setuid or setgid bit set, skipping", x.mask(name))
		return false
	case m&fs.ModeSticky != 0:
		x.warnf("%s: File has sticky bit set, skipping", x.mask(name))
		return false
	}
	if st, ok := vfs.StatOf(fi); ok && st.Nlink > 1 {
		x.warnf("%s: Input file has more than one hard link, skipping", x.mask(name))
		return false
	}
	return true
}

// detect finds the format of the input, as coder_init of xz does, and
// returns the first bytes. It returns formatAuto for data that -dcf
// copies as it is.
func (x *xzer) detect(src *source) (format, []byte, error) {
	head, err := src.r.Peek(13)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return 0, nil, &readError{err}
	}
	f := formatAuto
	switch x.o.format {
	case formatAuto:
		switch {
		case isXZ(head):
			f = formatXZ
		case isLzip(head):
			f = formatLzip
		case isLZMA(head):
			f = formatLZMA
		}
	case formatXZ:
		if isXZ(head) {
			f = formatXZ
		}
	case formatLZMA:
		if isLZMA(head) {
			f = formatLZMA
		}
	case formatLzip:
		if isLzip(head) {
			f = formatLzip
		}
	case formatRaw:
		// Raw data has no header to find.
		return formatRaw, head, nil
	}
	if f == formatAuto {
		if x.o.mode == modeDecompress && x.o.stdout && x.o.force {
			return formatAuto, head, nil
		}
		return 0, nil, errFormat
	}
	// liblzma reads the stream header before xz opens the output file.
	if f == formatXZ {
		if len(head) < 12 {
			return 0, nil, errBuf
		}
		if crc32.ChecksumIEEE(head[6:8]) != le32(head[8:12]) {
			return 0, nil, errData
		}
		if _, err := streamFlags(head[6:8]); err != nil {
			return 0, nil, err
		}
	}
	return f, head, nil
}

// decodeError reports the error err of the input name. dest names the
// output for an error of a write.
func (x *xzer) decodeError(name, dest string, err error) {
	var ce codeError
	var re *readError
	var we *writeError
	switch {
	case errors.As(err, &we):
		if dest == stdoutName && applet.IsPipe(we.err) && !x.inv.PipeIgnored {
			x.killed = true
			return
		}
		if dest == stdoutName {
			x.outFailed = true
		}
		x.errorf("%s: Write error: %s", x.mask(dest), errText(we.err))
	case errors.As(err, &re):
		x.errorf("%s: Read error: %s", x.mask(name), errText(re.err))
	case errors.As(err, &ce):
		x.errorf("%s: %s", x.mask(name), ce)
	default:
		x.errorf("%s: %s", x.mask(name), err)
	}
}

// openDest creates the output file name, as io_open_dest of xz does. done is
// that of [applet.Invocation.OpenUnfinished].
func (x *xzer) openDest(name string) (f vfs.File, done func(), err error) {
	if x.o.force {
		fsys, rel, err := x.inv.Resolve(name)
		if err == nil {
			// unlink(2) does not remove a directory.
			if fi, serr := fs.Lstat(fsys, rel); serr == nil && fi.IsDir() {
				err = &fs.PathError{Op: "unlink", Path: name, Err: syscall.EISDIR}
			} else {
				err = vfs.Remove(fsys, rel)
			}
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			x.errorf("%s: Cannot remove: %s", x.mask(name), errText(err))
			return nil, nil, err
		}
	}
	f, done, err = x.inv.OpenUnfinished(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_EXCL|vfs.O_NONBLOCK, 0o600)
	if err != nil {
		x.errorf("%s: %s", x.mask(name), errText(err))
		return nil, nil, err
	}
	return f, done, nil
}

// closeDest closes the output file dest of the input src, as io_close of
// xz does: it copies the owner, the mode and the times of the input to
// the output and removes the input after a success, and removes the
// output after a failure. It calls done before it removes the input.
func (x *xzer) closeDest(src, name string, dest vfs.File, done func(), fi fs.FileInfo, ok bool) {
	defer done()
	fsys, rel, rerr := x.inv.Resolve(name)
	if ok && rerr == nil {
		x.copyAttrs(fsys, rel, name, fi)
	}
	if err := dest.Close(); err != nil && ok {
		x.errorf("%s: Closing the file failed: %s", x.mask(name), errText(err))
		ok = false
	}
	if !ok {
		if rerr == nil {
			_ = vfs.Remove(fsys, rel)
		}
		return
	}
	done()
	if x.o.keep {
		return
	}
	sfs, srel, err := x.inv.Resolve(src)
	if err == nil {
		err = vfs.Remove(sfs, srel)
	}
	if err != nil {
		x.warnf("%s: Cannot remove: %s", x.mask(src), errText(err))
	}
}

// copyAttrs gives the output file the owner, the group, the mode and the
// times of the input, as io_copy_attrs of xz does.
func (x *xzer) copyAttrs(fsys fs.FS, rel, name string, fi fs.FileInfo) {
	mode := fi.Mode() & 0o777
	atime := fi.ModTime()
	if st, ok := vfs.StatOf(fi); ok {
		atime = st.Atime
		// xz warns of a failure to set the owner only as root.
		_ = vfs.Chown(fsys, rel, st.UID, -1)
		dgid := -1
		if dfi, err := fs.Stat(fsys, rel); err == nil {
			if dst, ok := vfs.StatOf(dfi); ok {
				dgid = dst.GID
			}
		}
		if dgid != st.GID {
			if err := vfs.Chown(fsys, rel, -1, st.GID); err != nil {
				x.warnf("%s: Cannot set the file group: %s", x.mask(name), errText(err))
				m := fi.Mode()
				g := (m & 0o070 >> 3) & (m & 0o007)
				mode = m&0o700 | g<<3 | g
			}
		}
	}
	if err := vfs.Chmod(fsys, rel, mode); err != nil {
		x.warnf("%s: Cannot set the file permissions: %s", x.mask(name), errText(err))
	}
	// xz gives no message when it cannot set the times.
	_ = vfs.Chtimes(fsys, rel, atime, fi.ModTime(), true)
}

// names reads the names of --files or --files0 and decompresses each, as
// read_name of xz does.
func (x *xzer) names(ctx context.Context) {
	o := &x.o
	var r io.Reader
	if o.files == "-" {
		r = x.inv.Stdin
	} else {
		f, err := x.inv.Open(o.files)
		if err != nil {
			x.errorf("%s: %s", x.mask(o.files), errText(err))
			return
		}
		defer func() { _ = f.Close() }()
		r = f
	}
	br := bufio.NewReader(r)
	var name []byte
	for ctx.Err() == nil && !x.killed {
		c, err := br.ReadByte()
		switch {
		case errors.Is(err, io.EOF):
			if len(name) != 0 {
				x.errorf("%s: Unexpected end of input when reading filenames", x.mask(o.files))
			}
			return
		case err != nil:
			x.errorf("%s: Error reading filenames: %s", x.mask(o.files), errText(err))
			return
		case c == o.filesDelim:
			if len(name) > 0 {
				x.file(ctx, string(name))
				name = name[:0]
			}
		case c == 0:
			x.errorf("%s: Null character found when reading filenames; maybe you meant to use '--files0' instead of '--files'?", x.mask(o.files))
			return
		default:
			name = append(name, c)
		}
	}
}

// progress writes the line of -v for the input name when the standard
// error is not a terminal, as progress_flush of xz does. in and out are
// the compressed and the uncompressed sizes, and pos the bytes read of the
// input file of the size size.
func (x *xzer) progress(name string, in, out, pos, size int64, start time.Time, finished bool) {
	if x.verbosity < vVerbose {
		return
	}
	if !finished && (in == 0 || out == 0) {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: ", x.mask(name))
	if !finished && size > 0 && pos <= size {
		b.WriteString(x.signs().Fixed(float64(pos)/float64(size)*99.9, 1) + " %, ")
	}
	ratio := 16.0
	if out > 0 {
		ratio = float64(in) / float64(out)
	}
	fmt.Fprintf(&b, "%s / %s", x.niceSize(in), x.niceSize(out))
	if ratio > 9.999 {
		b.WriteString(" > " + x.signs().Swap("9.999"))
	} else {
		b.WriteString(" = " + x.signs().Fixed(ratio, 3))
	}
	elapsed := x.inv.Now().Sub(start)
	if s := x.speed(out, elapsed); s != "" {
		b.WriteString(", " + s)
	}
	if t := elapsedText(elapsed); t != "" {
		b.WriteString(", " + t)
	}
	_, _ = fmt.Fprintln(x.inv.Stderr, b.String())
}

// niceSize writes a number of bytes as uint64_to_nicestr of xz does with
// the smallest unit B.
func (x *xzer) niceSize(v int64) string {
	if v < 10000 {
		return x.group(v) + " B"
	}
	units := []string{"B", "KiB", "MiB", "GiB", "TiB"}
	d := float64(v)
	u := 0
	for {
		d /= 1024
		u++
		if d <= 9999.9 || u == len(units)-1 {
			break
		}
	}
	whole, frac, _ := strings.Cut(strconv.FormatFloat(d, 'f', 1, 64), ".")
	l := x.signs()
	return l.Group(whole) + l.Decimal() + frac + " " + units[u]
}

// speed writes the speed of decompression, after three seconds.
func (x *xzer) speed(out int64, elapsed time.Duration) string {
	ms := elapsed.Milliseconds()
	if ms < 3000 {
		return ""
	}
	units := "KMG"
	s := float64(out) / (float64(ms) * (1024.0 / 1000.0))
	u := 0
	for s > 999 {
		s /= 1024
		u++
		if u == len(units) {
			return ""
		}
	}
	prec := 1
	if s > 9.9 {
		prec = 0
	}
	return x.signs().Fixed(s, prec) + " " + units[u:u+1] + "iB/s"
}

// elapsedText writes the time since the start, from one second, as
// progress_time of xz does.
func elapsedText(elapsed time.Duration) string {
	sec := int64(elapsed / time.Second)
	if sec == 0 || sec > (9999*60+59)*60+59 {
		return ""
	}
	m, s := sec/60, sec%60
	if m >= 60 {
		return fmt.Sprintf("%d:%02d:%02d", m/60, m%60, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

// le32 reads a little-endian number of 32 bits.
func le32(b []byte) uint32 {
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
}
