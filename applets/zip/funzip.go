package zip

import (
	"bufio"
	"compress/flate"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"io"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// The statuses of funzip.
const (
	funzipNoPassword = 1
	funzipNoFile     = 2
	funzipFormat     = 3
	funzipData       = 4
	funzipFull       = 9
)

// The flags of a gzip header.
const (
	gzipPart      = 1 << 1
	gzipExtra     = 1 << 2
	gzipName      = 1 << 3
	gzipComment   = 1 << 4
	gzipEncrypted = 1 << 5
)

// funzipError is an error of funzip with its status.
type funzipError struct {
	status int
	text   string
}

// Error satisfies the error interface.
func (e *funzipError) Error() string {
	return e.text
}

// errStdout wraps an error of the standard output.
var errStdout = errors.New("cannot write the output")

// funzipSpec returns the flags of funzip, for its help.
func funzipSpec() applet.Spec {
	return applet.Spec{
		Usage:    "write the first member of a zip archive, or the data of a gzip file, to the standard output",
		Operands: "[-PASSWORD] [FILE]",
		Status:   funzipFormat,
		Flags:    ox.Flags(),
	}
}

// runFunzip runs funzip. A first argument with "-" is the password of the
// member, so that only --help and --version alone are not a password.
func runFunzip(ctx context.Context, inv *applet.Invocation) applet.Result {
	args := inv.Args[1:]
	if len(args) == 1 {
		switch args[0] {
		case "--help":
			help(inv, inv.Stdout, funzipSpec())
			return applet.Exit(0)
		case "--version":
			inv.WriteVersion()
			return applet.Exit(0)
		}
	}
	password, given := "", false
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] == '-' {
		password, given, args = args[0][1:], true, args[1:]
	}
	if len(args) == 0 && inv.IsTerminal(0) {
		help(inv, inv.Stderr, funzipSpec())
		return applet.Exit(funzipFormat)
	}
	in := inv.Stdin
	if len(args) > 0 {
		f, err := inv.Open(args[0])
		if err != nil {
			fmt.Fprintln(inv.Stderr, "funzip error: cannot find input file")
			return applet.Exit(funzipNoFile)
		}
		defer f.Close()
		in = f
	}
	f := &funzipper{ctx: ctx, in: bufio.NewReaderSize(in, 32*1024), out: inv.Stdout, errw: inv.Stderr, crc: crc32.NewIEEE()}
	more, err := f.run(password, given)
	var fe *funzipError
	switch {
	case ctx.Err() != nil:
		return applet.Canceled(ctx)
	case applet.IsPipe(err):
		return inv.WriteError(err)
	case errors.Is(err, errStdout):
		fmt.Fprintln(inv.Stderr, "funzip error: out of space on stdout")
		return applet.Exit(funzipFull)
	case errors.As(err, &fe):
		fmt.Fprintf(inv.Stderr, "funzip error: %s\n", fe.text)
		return applet.Exit(fe.status)
	case err != nil:
		fmt.Fprintf(inv.Stderr, "funzip error: %s\n", applet.ErrorText(err))
		return applet.Exit(funzipFormat)
	}
	if more {
		fmt.Fprintln(inv.Stderr, "funzip warning: zipfile has more than one entry--rest ignored")
	}
	return applet.Exit(0)
}

// funzipper reads one member.
type funzipper struct {
	ctx context.Context
	in  *bufio.Reader
	out io.Writer
	// errw is the standard error.
	errw io.Writer
	crc  hash.Hash32
	n    uint64
}

// Write writes p to the output, and counts it and adds it to the CRC.
func (f *funzipper) Write(p []byte) (int, error) {
	if err := f.ctx.Err(); err != nil {
		return 0, err
	}
	_, _ = f.crc.Write(p)
	f.n += uint64(len(p))
	n, err := f.out.Write(p)
	if err != nil {
		return n, fmt.Errorf("%w: %w", errStdout, err)
	}
	return n, nil
}

// fail returns an error of funzip.
func fail(status int, text string) error {
	return &funzipError{status: status, text: text}
}

// run writes the first member of the input. It returns true when another
// member comes after it.
func (f *funzipper) run(password string, given bool) (bool, error) {
	var magic [2]byte
	if _, err := io.ReadFull(f.in, magic[:]); err != nil {
		return false, fail(funzipFormat, "input not a zip or gzip file")
	}
	switch string(magic[:]) {
	case "PK":
		return f.zip(password, given)
	case "\x1f\x8b":
		return false, f.gzip()
	}
	return false, fail(funzipFormat, "input not a zip or gzip file")
}

// gzip writes the data of a gzip file after its first 2 bytes.
func (f *funzipper) gzip() error {
	var h [8]byte
	if _, err := io.ReadFull(f.in, h[:]); err != nil {
		return fail(funzipFormat, "invalid gzip file")
	}
	flags := h[1]
	switch {
	case h[0] != methodDeflate:
		return fail(funzipFormat, "gzip file not deflated")
	case flags&gzipPart != 0:
		return fail(funzipFormat, "cannot handle multi-part gzip files")
	case flags&gzipEncrypted != 0:
		return fail(funzipFormat, "incorrect password for first entry")
	}
	if flags&gzipExtra != 0 {
		var n [2]byte
		_, _ = io.ReadFull(f.in, n[:])
		_, _ = f.in.Discard(int(binary.LittleEndian.Uint16(n[:])))
	}
	for _, flag := range []byte{gzipName, gzipComment} {
		if flags&flag == 0 {
			continue
		}
		for c, err := f.in.ReadByte(); c != 0 && err == nil; c, err = f.in.ReadByte() {
		}
	}
	if err := f.inflate(f.in); err != nil {
		return err
	}
	var end [8]byte
	if _, err := io.ReadFull(f.in, end[:]); err != nil {
		return fail(funzipFormat, "gzip file ended prematurely")
	}
	return f.check(binary.LittleEndian.Uint32(end[:]), binary.LittleEndian.Uint32(end[4:]))
}

// zip writes the first member of a zip archive after the first 2 bytes.
func (f *funzipper) zip(password string, given bool) (bool, error) {
	var h [localLen - 2]byte
	if _, err := io.ReadFull(f.in, h[:]); err != nil || h[0] != 3 || h[1] != 4 {
		return false, fail(funzipFormat, "invalid zipfile")
	}
	le := binary.LittleEndian
	flags, method, clock := le.Uint16(h[4:]), le.Uint16(h[6:]), le.Uint16(h[8:])
	crc, csize, size := le.Uint32(h[12:]), le.Uint32(h[16:]), le.Uint32(h[20:])
	if method != 0 && method != methodDeflate {
		return false, fail(funzipFormat, "first entry not deflated or stored--cannot unpack")
	}
	_, _ = f.in.Discard(int(le.Uint16(h[24:])) + int(le.Uint16(h[26:])))
	extended := flags&flagExtended != 0
	in := byteReader(f.in)
	if flags&1 != 0 {
		if !given {
			return false, fail(funzipNoPassword, "no tty to prompt for password")
		}
		want := byte(crc >> 24)
		if extended {
			want = byte(clock >> 8)
		}
		c := newCipher(f.in, password)
		var last byte
		for range encryptHeader {
			last, _ = c.ReadByte()
		}
		if last != want {
			return false, fail(funzipFormat, "incorrect password for first entry")
		}
		in = c
		csize -= encryptHeader
	}
	if method == 0 {
		if size != csize {
			fmt.Fprintf(f.errw, "len %d, siz %d\n", size, le.Uint32(h[16:]))
			return false, fail(funzipData, "invalid compressed data--length mismatch")
		}
		if _, err := io.CopyN(f, in, int64(size)); err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
	} else if err := f.inflate(in); err != nil {
		return false, err
	}
	if extended {
		var d [16]byte
		if _, err := io.ReadFull(f.in, d[:]); err != nil {
			return false, fail(funzipFormat, "zipfile ended prematurely")
		}
		crc, size = le.Uint32(d[4:]), le.Uint32(d[12:])
	}
	if err := f.check(crc, size); err != nil {
		return false, err
	}
	sig, _ := f.in.Peek(len(localSig))
	return string(sig) == string(localSig), nil
}

// inflate writes the data of deflate of in. It leaves in after the last
// byte of the data.
func (f *funzipper) inflate(in byteReader) error {
	r := flate.NewReader(in)
	defer r.Close()
	_, err := io.Copy(f, r)
	if err == nil || errors.Is(err, errStdout) || f.ctx.Err() != nil {
		return err
	}
	return fail(funzipData, "invalid compressed data--format violated")
}

// check compares the CRC and the length of the output with those of the
// member.
func (f *funzipper) check(crc, size uint32) error {
	switch {
	case crc != f.crc.Sum32():
		return fail(funzipData, "invalid compressed data--crc error")
	case size != uint32(f.n):
		return fail(funzipData, "invalid compressed data--length error")
	}
	return nil
}

// byteReader is a reader that flate does not read past the end of its data.
type byteReader interface {
	io.Reader
	io.ByteReader
}

// cipher decrypts data with the old encryption of PKZIP.
type cipher struct {
	in   byteReader
	keys [3]uint32
}

// newCipher returns a reader of the data of in, which the password password
// encrypts.
func newCipher(in byteReader, password string) *cipher {
	c := &cipher{in: in, keys: [3]uint32{0x12345678, 0x23456789, 0x34567890}}
	for k := range len(password) {
		c.update(password[k])
	}
	return c
}

// update moves the keys on by the plain byte b.
func (c *cipher) update(b byte) {
	k := &c.keys
	k[0] = crc32.IEEETable[byte(k[0])^b] ^ k[0]>>8
	k[1] = (k[1]+k[0]&0xff)*134775813 + 1
	k[2] = crc32.IEEETable[byte(k[2])^byte(k[1]>>24)] ^ k[2]>>8
}

// ReadByte returns the next plain byte.
func (c *cipher) ReadByte() (byte, error) {
	b, err := c.in.ReadByte()
	if err != nil {
		return 0, err
	}
	t := c.keys[2] | 2
	b ^= byte(t * (t ^ 1) >> 8)
	c.update(b)
	return b, nil
}

// Read reads plain bytes into p.
func (c *cipher) Read(p []byte) (int, error) {
	for k := range p {
		b, err := c.ReadByte()
		if err != nil {
			return k, err
		}
		p[k] = b
	}
	return len(p), nil
}
