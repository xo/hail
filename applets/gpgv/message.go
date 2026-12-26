package gpgv

import (
	"bytes"
	"compress/bzip2"
	"compress/flate"
	"compress/zlib"
	"errors"
	"hash"
	"io"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/pgp"
	"github.com/xo/hail/vfs"
)

// The limits of a message.
const (
	// maxSignatures is the largest number of signatures on one text.
	maxSignatures = 1000
	// maxSigBytes is the largest size of all of them.
	maxSigBytes = 4 << 20
	// maxDepth is the largest number of compressed packets inside each other.
	maxDepth = 4
)

// The status lines NODATA of gpgv say what is missing.
const (
	noArmor     = 1
	noPacket    = 2
	badPacket   = 3
	noSignature = 4
)

// verify checks the signatures of the file that operands[0] names, or of the
// standard input. With more operands, they are the data that it signs.
func (g *gpgv) verify(operands []string) error {
	g.openRings()
	name := "-"
	if len(operands) > 0 {
		name = operands[0]
	}
	f, err := g.open(name)
	if err != nil {
		g.errorf("can't open '%s': %s", g.text(name), applet.ErrorText(err))
		g.errorf("verify signatures failed: %s", applet.ErrorText(err))
		return err
	}
	defer func() { _ = f.Close() }()
	m := &message{g: g}
	if len(operands) > 1 {
		m.files = operands[1:]
	}
	src, err := pgp.Open(&input{g: g, r: f})
	if err != nil {
		if err != io.EOF {
			g.errorf("verify signatures failed: %s", g.text(errorText(err)))
			return err
		}
		g.statusf("NODATA %d", noPacket)
		g.errorf("verify signatures failed: the file is empty")
		return err
	}
	return m.read(src)
}

// open opens the file name to read. The name "-" is the standard input, and
// with --enable-special-filenames the name -&N is the descriptor N.
func (g *gpgv) open(name string) (io.ReadCloser, error) {
	if name == "-" {
		return io.NopCloser(g.inv.Stdin), nil
	}
	if fd, ok := g.special(name); ok {
		if f, ok := g.inv.Descriptor(fd); ok {
			if r, ok := f.(io.Reader); ok {
				return io.NopCloser(r), nil
			}
		}
		return nil, syscall.EBADF
	}
	return g.inv.Open(name)
}

// special returns the descriptor that name names, such as -&3.
func (g *gpgv) special(name string) (int, bool) {
	n, ok := strings.CutPrefix(name, "-&")
	if !ok || !g.opts.special {
		return 0, false
	}
	fd, err := strconv.ParseUint(n, 10, 31)
	return int(fd), err == nil
}

// message collects the packets of one text and its signatures.
type message struct {
	g *gpgv
	// files names the data of a signature that is in a file of its own, or
	// is nil.
	files []string

	// ones holds the packets that come before the text and name the hashes.
	ones []onePass
	// clear is true for a cleartext message.
	clear bool
	// data is true after the text, and first is true when a signature came
	// before it.
	data, first bool
	// broken is true for packets in an order that gpgv does not take, and
	// closed is true after a compressed packet, which nothing can follow.
	broken, closed bool
	// sigs holds the signatures.
	sigs    []*pgp.Signature
	size    int
	hashes  hashes
	checked int
	// texts is the number of texts in the whole file.
	texts int
}

// onePass is the packet before a text that says how to hash it.
type onePass struct {
	typ, hash byte
}

// errStructure is the error of a file that gpgv does not read further.
var errStructure = errors.New("bad structure of the message")

// read reads the packets of src, and checks the signatures.
func (m *message) read(src *pgp.Source) error {
	g := m.g
	err := m.packets(func() (*pgp.Packet, *pgp.Cleartext, error) {
		p, c, err := src.Next()
		if h := src.Headers(); g.opts.verbose {
			for _, l := range h {
				g.logf("armor header: %s", g.text(l))
			}
		}
		return p, c, err
	}, 0)
	switch {
	case g.ctx.Err() != nil:
		return g.ctx.Err()
	case errors.Is(err, errStop), errors.Is(err, errStructure):
		return err
	case err != nil && err != io.EOF:
		m.report(err)
		var ver pgp.VersionError
		if m.files == nil || !errors.As(err, &ver) {
			// gpgv still checks the signatures before the fault. hail trusts
			// no signature in a broken file.
			return errStructure
		}
		// A signature of a version that hail does not know can follow one
		// that it knows, so that old and new programs can both check the
		// file.
		if err := src.Check(); err != nil {
			m.report(err)
			return errStructure
		}
	}
	if err := m.flush(); err != nil {
		return err
	}
	if m.checked == 0 {
		g.statusf("NODATA %d", noSignature)
		g.errorf("no signature found")
		m.hint()
	}
	return nil
}

// hint writes that there is no signature.
func (m *message) hint() {
	m.g.errorf("the signature could not be verified.\n" +
		"Please remember that the signature file (.sig or .asc)\n" +
		"should be the first file given on the command line.")
}

// report writes the error err of the reader of the packets.
func (m *message) report(err error) {
	var (
		g      = m.g
		header *pgp.HeaderError
		ver    pgp.VersionError
	)
	switch {
	case errors.As(err, &header):
		g.errorf("[don't know]: %s", header)
		g.statusf("NODATA %d", badPacket)
	case errors.As(err, &ver):
		g.errorf("packet(%d) with unknown version %d", pgp.TagSignature, int(ver))
		g.statusf("NODATA %d", badPacket)
	case errors.Is(err, io.ErrUnexpectedEOF):
		g.errorf("premature eof in a packet")
		g.statusf("NODATA %d", badPacket)
	case errors.Is(err, pgp.ErrNoData):
		g.errorf("no valid OpenPGP data found.")
		g.statusf("NODATA %d", noArmor)
		g.statusf("NODATA %d", noPacket)
		m.hint()
	default:
		var armor *pgp.ArmorError
		if errors.As(err, &armor) {
			g.statusf("BADARMOR")
		}
		g.errorf("%s", g.text(errorText(err)))
		g.errorf("verify signatures failed: the file is broken")
	}
}

// packets reads the packets that next gives. depth is the number of the
// compressed packets around them.
func (m *message) packets(next func() (*pgp.Packet, *pgp.Cleartext, error), depth int) error {
	g := m.g
	for {
		p, clear, err := next()
		if err != nil {
			return err
		}
		if err := g.ctx.Err(); err != nil {
			return err
		}
		if clear != nil {
			if m.files != nil {
				g.errorf("a cleartext message is not allowed in detached signature")
				return errStructure
			}
			if err := m.flush(); err != nil {
				return err
			}
			m.clear = true
			for _, h := range clear.Hashes {
				m.ones = append(m.ones, onePass{typ: pgp.SigText, hash: h})
			}
			if err := m.text(clear, 't', nil, 0, -1); err != nil {
				return err
			}
			continue
		}
		if m.files != nil && p.Tag != pgp.TagSignature && p.Tag != pgp.TagMarker {
			// gpgv skips the packet and goes on. hail stops, because no
			// program puts anything else into such a file.
			g.errorf("Packet type %d not allowed in detached signature", p.Tag)
			return errStructure
		}
		if m.closed && p.Tag != pgp.TagMarker {
			m.broken = true
		}
		switch p.Tag {
		case pgp.TagMarker:
			// The content of a marker is always the same.
			if !p.IsMarker() {
				g.errorf("invalid marker packet")
				return errStructure
			}
		case pgp.TagSignature:
			err = m.signature(p)
		case pgp.TagOnePass:
			err = m.onePass(p)
		case pgp.TagLiteral:
			err = m.literal(p)
		case pgp.TagCompressed:
			err = m.compressed(p, depth)
		default:
			// gpgv skips some of the packets that do not belong into a
			// message, and stops at others. hail stops at each one.
			g.statusf("UNEXPECTED 0")
			g.errorf("verify signatures failed: Unexpected error")
			return errStructure
		}
		if err != nil {
			return err
		}
	}
}

// signature adds the signature p to the message.
func (m *message) signature(p *pgp.Packet) error {
	data, err := p.Bytes(pgp.MaxSignature)
	if err != nil {
		return err
	}
	s, err := pgp.ParseSignature(data)
	if err != nil {
		var ver pgp.VersionError
		if errors.As(err, &ver) {
			return err
		}
		return io.ErrUnexpectedEOF
	}
	if m.size += len(data); m.size > maxSigBytes || len(m.sigs) >= maxSignatures {
		m.g.errorf("too many signatures")
		return errStructure
	}
	if !m.data {
		// Signatures before the text name the hashes themselves.
		m.first = true
	} else if m.first {
		m.broken = true
	}
	m.g.short(s, false)
	m.sigs = append(m.sigs, s)
	return nil
}

// onePass adds the packet p of the kind that comes before the text.
func (m *message) onePass(p *pgp.Packet) error {
	b, err := p.Bytes(64)
	if err != nil {
		return err
	}
	if len(b) != 13 || b[0] != 3 {
		return io.ErrUnexpectedEOF
	}
	if m.data || len(m.sigs) > 0 {
		m.broken = true
	}
	if len(m.ones) >= maxSignatures {
		m.g.errorf("too many signatures")
		return errStructure
	}
	m.ones = append(m.ones, onePass{typ: b[1], hash: b[2]})
	return nil
}

// compressed reads the packets in the compressed packet p. gpgv takes one
// only around a whole message.
func (m *message) compressed(p *pgp.Packet, depth int) error {
	g := m.g
	if depth >= maxDepth {
		g.errorf("too many compressed packets inside each other")
		return errStructure
	}
	if m.data || len(m.ones) > 0 || len(m.sigs) > 0 {
		m.broken = true
	}
	algo, err := p.ReadByte()
	if err != nil {
		return noEOF(err)
	}
	var r io.Reader
	switch algo {
	case 0:
		r = p
	case 1:
		r = flate.NewReader(p)
	case 2:
		if r, err = zlib.NewReader(p); err != nil {
			return noEOF(err)
		}
	case 3:
		r = bzip2.NewReader(p)
	default:
		g.errorf("uncompressing failed: Unknown compression algorithm")
		g.errorf("verify signatures failed: Unknown compression algorithm")
		return errStructure
	}
	inner := pgp.NewReader(r)
	err = m.packets(func() (*pgp.Packet, *pgp.Cleartext, error) {
		p, err := inner.Next()
		return p, nil, err
	}, depth+1)
	switch {
	case g.ctx.Err() != nil:
		return g.ctx.Err()
	case err != io.EOF && !errors.Is(err, errStop) && !errors.Is(err, errStructure):
		// The packet is broken, or its compressed data is. Then nothing in
		// it counts.
		m.report(err)
		return errStructure
	case err != io.EOF:
		return err
	}
	// Data after the end of the compressed data belongs to nothing.
	if _, err := p.ReadByte(); err != io.EOF {
		m.report(io.ErrUnexpectedEOF)
		return errStructure
	}
	m.closed = true
	return nil
}

// noEOF returns err, or io.ErrUnexpectedEOF for io.EOF, because the data had
// to go on.
func noEOF(err error) error {
	if errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// literal reads the text in the packet p.
func (m *message) literal(p *pgp.Packet) error {
	var head [2]byte
	if _, err := io.ReadFull(p, head[:]); err != nil {
		return noEOF(err)
	}
	rest := make([]byte, int(head[1])+4)
	if _, err := io.ReadFull(p, rest); err != nil {
		return noEOF(err)
	}
	name, b := rest[:head[1]], rest[head[1]:]
	created := int64(b[0])<<24 | int64(b[1])<<16 | int64(b[2])<<8 | int64(b[3])
	return m.text(p, head[0], name, created, p.Left())
}

// text reads the text r of the message, hashes it, and writes it to the file
// of --output. left is the size of the text, or -1 when it is not known.
func (m *message) text(r io.Reader, format byte, name []byte, created, left int64) error {
	g := m.g
	if m.texts++; m.texts > 1 {
		// gpgv takes one text in a file, so that nobody can take a second
		// text for signed.
		g.logf("WARNING: multiple plaintexts seen")
		g.statusf("ERROR proc_pkt.plaintext 89_BAD_DATA")
		g.errorf("handle plaintext failed: Unexpected error")
		return errStructure
	}
	if g.opts.verbose {
		g.logf("original file name='%s'", g.text(string(name)))
	}
	m.data = true
	m.hashes = hashes{}
	for _, o := range m.ones {
		if !g.addHash(m.hashes, o.hash) {
			return errStructure
		}
	}
	for _, s := range m.sigs {
		if !g.addHash(m.hashes, s.HashAlgo) {
			return errStructure
		}
	}
	var h io.Writer = m.hashes
	if m.first && len(m.sigs) > 0 && m.sigs[0].Type == pgp.SigText {
		h = &textHash{w: m.hashes}
	}
	w := h
	done := func() error { return nil }
	if g.opts.hasOutput {
		g.statusf("PLAINTEXT %02X %d %s", format, created, field(name, true))
		if left >= 0 {
			g.statusf("PLAINTEXT_LENGTH %d", left)
		}
		f, err := g.create(g.opts.output)
		if err != nil {
			g.errorf("error creating '%s': %s", g.text(g.opts.output), applet.ErrorText(err))
			return errStructure
		}
		done = f.Close
		if format == 't' || format == 'u' {
			f = &withoutCR{f}
		}
		w = io.MultiWriter(h, &outputWriter{w: f})
	}
	_, err := io.CopyBuffer(struct{ io.Writer }{w}, struct{ io.Reader }{r}, make([]byte, 64<<10))
	if cerr := done(); cerr != nil && err == nil {
		err = &outputError{cerr}
	}
	var out *outputError
	if errors.As(err, &out) {
		g.errorf("error writing '%s': %s", g.text(g.opts.output), applet.ErrorText(out.err))
		return errStructure
	}
	if err != nil {
		// A text that is cut has no signature.
		if g.ctx.Err() == nil {
			m.report(err)
		}
		return errStructure
	}
	return nil
}

// create opens the file name of --output to write. The name "-" is the
// standard output.
func (g *gpgv) create(name string) (io.WriteCloser, error) {
	if name == "-" {
		return nopCloser{g.inv.Stdout}, nil
	}
	if fd, ok := g.special(name); ok {
		w, ok := g.writer(fd)
		if !ok {
			return nil, syscall.EBADF
		}
		return nopCloser{w}, nil
	}
	return g.inv.OpenFile(name, vfs.O_WRONLY|vfs.O_CREATE|vfs.O_TRUNC, 0o666)
}

// nopCloser is a writer that Close does not close.
type nopCloser struct{ io.Writer }

// Close does nothing.
func (nopCloser) Close() error { return nil }

// outputError is an error of the file of --output.
type outputError struct{ err error }

// Error returns the text of e.
func (e *outputError) Error() string { return e.err.Error() }

// outputWriter marks each error of w as an *outputError.
type outputWriter struct {
	w io.Writer
}

// Write writes p.
func (o *outputWriter) Write(p []byte) (int, error) {
	if _, err := o.w.Write(p); err != nil {
		return 0, &outputError{err}
	}
	return len(p), nil
}

// withoutCR writes text without its carriage returns, as gpgv writes a text
// to a file.
type withoutCR struct{ io.WriteCloser }

// Write writes p.
func (w *withoutCR) Write(p []byte) (int, error) {
	if _, err := w.WriteCloser.Write(bytes.ReplaceAll(p, []byte("\r"), nil)); err != nil {
		return 0, err
	}
	return len(p), nil
}

// hashes holds the hashes of a text, by their numbers.
type hashes map[byte]hash.Hash

// addHash adds the hash id to h. It returns false for a hash that hail does
// not have. Then gpgv checks no signature on the text, not even one with
// another hash.
func (g *gpgv) addHash(h hashes, id byte) bool {
	if h[id] != nil {
		return true
	}
	n, ok := pgp.NewHash(id)
	if !ok {
		g.errorf("can't hash datafile: Invalid digest algorithm")
		return false
	}
	h[id] = n
	return true
}

// Write adds p to each hash.
func (h hashes) Write(p []byte) (int, error) {
	for _, n := range h {
		_, _ = n.Write(p)
	}
	return len(p), nil
}

// textHash writes a text to w as a text signature covers it: each line ends
// with CR LF, and the carriage returns at the end of a line and at the end of
// the text are gone.
type textHash struct {
	w io.Writer
	// returns is the number of carriage returns that w does not have yet.
	returns int
}

// Write adds p to the text.
func (t *textHash) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexAny(p, "\r\n")
		if i < 0 {
			i = len(p)
		}
		if i > 0 {
			t.flush()
			_, _ = t.w.Write(p[:i])
			p = p[i:]
			continue
		}
		if p[0] == '\r' {
			t.returns++
		} else {
			t.returns = 0
			_, _ = io.WriteString(t.w, "\r\n")
		}
		p = p[1:]
	}
	return n, nil
}

// flush writes the carriage returns that end no line.
func (t *textHash) flush() {
	for ; t.returns > 0; t.returns-- {
		_, _ = io.WriteString(t.w, "\r")
	}
}

// flush checks the signatures of the packets so far, and forgets them. It
// returns errStop after a bad signature.
func (m *message) flush() error {
	g, sigs := m.g, m.sigs
	defer func() {
		m.ones, m.sigs, m.size = nil, nil, 0
		m.clear, m.data, m.first, m.broken, m.closed = false, false, false, false, false
	}()
	if len(sigs) == 0 {
		return nil
	}
	m.checked += len(sigs)
	switch {
	case m.broken, m.data && !m.first && len(m.ones) == 0 && !m.clear, len(m.ones) > 0 && !m.data:
		g.errorf("can't handle this ambiguous signature data")
		return nil
	case !m.data:
		return m.detached()
	case m.first:
		if len(m.ones) > 0 || !sameType(sigs) {
			g.errorf("can't handle this ambiguous signature data")
			return nil
		}
		g.logf("old style (PGP 2.x) signature")
	case !m.clear && len(m.ones) != len(sigs):
		g.errorf("number of one-pass packets does not match number of signature packets")
		g.errorf("can't handle this ambiguous signature data")
		return nil
	}
	for _, s := range sigs {
		// The packets before the text must name the hash and the type of the
		// signature.
		fits, typed := m.first, true
		for _, o := range m.ones {
			fits = fits || o.hash == s.HashAlgo
			typed = typed && (o.typ == s.Type || m.clear && s.Type == pgp.SigBinary)
		}
		if err := g.check(s, m.hashes, !fits, !typed); err != nil {
			return err
		}
	}
	return nil
}

// sameType reports whether all signatures have the same type.
func sameType(sigs []*pgp.Signature) bool {
	for _, s := range sigs {
		if s.Type != sigs[0].Type {
			return false
		}
	}
	return true
}

// detached checks signatures whose data is in other files.
func (m *message) detached() error {
	g, sigs := m.g, m.sigs
	if m.files == nil {
		g.logf("no signed data")
		g.errorf("can't hash datafile: No data")
		return nil
	}
	if !sameType(sigs) {
		// The two types cover other bytes of the data. gpgv reads the data
		// once, and so checks only the first signature.
		g.logf("WARNING: multiple signatures detected.  Only the first will be checked.")
		sigs = sigs[:1]
	}
	h := hashes{}
	for _, s := range sigs {
		if !g.addHash(h, s.HashAlgo) {
			return errStructure
		}
	}
	var w io.Writer = h
	if sigs[0].Type == pgp.SigText {
		w = &textHash{w: h}
	}
	for _, name := range m.files {
		if err := g.hashFile(w, name); err != nil {
			if g.ctx.Err() == nil {
				g.errorf("can't open signed data '%s'", g.text(name))
				g.errorf("can't hash datafile: %s", applet.ErrorText(err))
			}
			return err
		}
	}
	for _, s := range sigs {
		if err := g.check(s, h, false, false); err != nil {
			return err
		}
	}
	return nil
}

// hashFile writes the file name to w.
func (g *gpgv) hashFile(w io.Writer, name string) error {
	f, err := g.open(name)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = io.CopyBuffer(struct{ io.Writer }{w}, &input{g: g, r: f}, make([]byte, 64<<10))
	return err
}
