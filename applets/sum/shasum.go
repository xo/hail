package sum

import (
	"context"
	"encoding"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"strconv"
	"strings"
	"syscall"

	"github.com/xo/hail/applet"
	"github.com/xo/ox"
)

// Shasum is the applet shasum, which follows the program of the Perl module
// Digest::SHA.
var Shasum = &applet.Command{Name: "shasum", Run: runShasum}

// The modes of shasum that change what the digest reads. Each value is also
// the character before the name in a line.
const (
	// modeUniversal turns the ends of lines of DOS and of old Mac OS in a
	// text into newlines.
	modeUniversal = 'U'
	// modeBits reads each 0 and 1 of the file as one bit.
	modeBits = '^'
)

// perlAlgos holds the algorithms of shasum by their number, as -a and a
// line in the style of BSD give it.
func perlAlgos() map[string]*algo {
	return map[string]*algo{
		"1": algoSHA1, "224": algoSHA224, "256": algoSHA256, "384": algoSHA384, "512": algoSHA512,
		"512224": algoSHA512x224, "512256": algoSHA512x256,
	}
}

// perlEscaper escapes a name in a line of shasum, and perlUnescaper undoes
// it. shasum does not escape a carriage return.
var (
	perlEscaper   = strings.NewReplacer(`\`, `\\`, "\n", `\n`)
	perlUnescaper = strings.NewReplacer(`\\`, `\`, `\n`, "\n")
)

// runShasum runs shasum.
func runShasum(ctx context.Context, inv *applet.Invocation) applet.Result {
	o := &options{binary: -1, perl: true}
	number := int64(1)
	var text, universal, bits, help, version bool
	var binary bool
	set := func(b *bool) func(int64) {
		return func(int64) { *b = true }
	}
	_, posix := inv.Env.Lookup("POSIXLY_CORRECT")
	files, problems := parsePerlArgs(inv.Args[1:], posix, []perlFlag{
		{names: []string{"algorithm", "a"}, number: true, set: func(n int64) { number = n }},
		{names: []string{"binary", "b"}, set: set(&binary)},
		{names: []string{"check", "c"}, set: set(&o.check)},
		{names: []string{"tag"}, set: set(&o.tagged)},
		{names: []string{"text", "t"}, set: set(&text)},
		{names: []string{"UNIVERSAL", "U"}, set: set(&universal)},
		{names: []string{"01", "0"}, set: set(&bits)},
		{names: []string{"ignore-missing"}, set: set(&o.ignoreMissing)},
		{names: []string{"quiet", "q"}, set: set(&o.quiet)},
		{names: []string{"status", "s"}, set: set(&o.statusOnly)},
		{names: []string{"strict"}, set: set(&o.strict)},
		{names: []string{"warn", "w"}, set: set(&o.warn)},
		{names: []string{"help", "h"}, set: set(&help)},
		{names: []string{"version", "v"}, set: set(&version)},
	})
	for _, p := range problems {
		fmt.Fprintln(inv.Stderr, p)
	}
	modes := 0
	for _, m := range []bool{binary, text, universal, bits} {
		if m {
			modes++
		}
	}
	a := perlAlgos()[strconv.FormatInt(number, 10)]
	switch {
	case len(problems) > 0:
		return shasumHint(inv)
	case help:
		return shasumText(inv, "--help")
	case modes > 1:
		return shasumUsage(inv, "Ambiguous file mode")
	case !o.check && o.warn:
		return shasumUsage(inv, "--warn option used only when verifying checksums")
	case !o.check && o.statusOnly:
		return shasumUsage(inv, "--status option used only when verifying checksums")
	case !o.check && o.quiet:
		return shasumUsage(inv, "--quiet option used only when verifying checksums")
	case !o.check && o.ignoreMissing:
		return shasumUsage(inv, "--ignore-missing option used only when verifying checksums")
	case !o.check && o.strict:
		return shasumUsage(inv, "--strict option used only when verifying checksums")
	case o.tagged && bits:
		return shasumUsage(inv, "--tag does not support BITS mode")
	case o.tagged && universal:
		return shasumUsage(inv, "--tag does not support Universal Newlines mode")
	case o.tagged && text:
		return shasumUsage(inv, "--tag does not support --text mode")
	case a == nil:
		return shasumUsage(inv, "Unrecognized algorithm")
	case version:
		return shasumText(inv, "--version")
	}
	o.d = digest{a: a, bits: a.size}
	switch {
	case binary:
		o.binary = 1
	case universal:
		o.d.mode = modeUniversal
	case bits:
		o.d.mode = modeBits
	}
	return runFiles(ctx, inv, o, files)
}

// shasumUsage writes the usage error msg.
func shasumUsage(inv *applet.Invocation, msg string) applet.Result {
	inv.Errorf("%s", msg)
	return shasumHint(inv)
}

// shasumHint writes the line that points to -h, after a usage error.
func shasumHint(inv *applet.Invocation) applet.Result {
	fmt.Fprintln(inv.Stderr, "Type shasum -h for help")
	return applet.Exit(1)
}

// shasumText writes the help or the version, which are texts of hail
// (D53), as flag asks.
func shasumText(inv *applet.Invocation, flag string) applet.Result {
	c := *inv
	c.Args = []string{inv.Name(), flag}
	_, res, _ := c.Parse(applet.Spec{
		Usage:    "print or check SHA checksums",
		Operands: "[FILE]...",
		Flags: ox.Flags().
			Int("algorithm", "the algorithm: 1, the default, 224, 256, 384, 512, 512224 or 512256", ox.Short("a"), ox.Spec("N")).
			Bool("binary", "read in binary mode", ox.Short("b")).
			Bool("check", "read checksums from the FILEs and check them", ox.Short("c")).
			Bool("tag", "print a checksum in the style of BSD").
			Bool("text", "read in text mode, the default", ox.Short("t")).
			Bool("UNIVERSAL", "read the ends of lines of Windows and of old Mac OS in a text as newlines", ox.Short("U")).
			Bool("01", "read each 0 and 1 as one bit, and skip the rest", ox.Short("0")).
			Bool("ignore-missing", "with -c, do not fail or report for a missing file").
			Bool("quiet", "with -c, do not print OK for each file that matches", ox.Short("q")).
			Bool("status", "with -c, give the result in the status only", ox.Short("s")).
			Bool("strict", "with -c, fail on a line that is not a checksum").
			Bool("warn", "with -c, warn about each line that is not a checksum", ox.Short("w")),
		HelpShort:    "h",
		VersionShort: "v",
	})
	return res
}

// perlStatus returns the status with which die of Perl ends a program after
// the error err of a system call: the number of the error on Linux.
func perlStatus(err error) int {
	var errno syscall.Errno
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return 2
	case errors.Is(err, fs.ErrPermission):
		return 13
	case errors.As(applet.Unwrap(err), &errno) && errno > 0 && errno < 256:
		return int(errno)
	}
	return 255
}

// parsePerl parses the line text of a file of checksums as shasum does. The
// length of the digest gives the algorithm of an untagged line, and the
// character before the name gives the mode. skip is true for a comment.
func (s *summer) parsePerl(text string) (l *line, skip, ok bool) {
	text = strings.TrimSuffix(text, "\n")
	if strings.HasPrefix(text, "#") {
		return nil, true, false
	}
	text, escaped := strings.CutPrefix(strings.TrimLeft(text, " \t"), `\`)
	if l = s.parsePerlUntagged(text); l == nil {
		l = parsePerlTagged(text)
	}
	if l == nil {
		return nil, false, false
	}
	if escaped {
		l.name = perlUnescaper.Replace(l.name)
	}
	return l, false, true
}

// parsePerlUntagged parses a line "DIGEST  NAME", or returns nil. The
// second of the two characters before the name is the mode.
func (s *summer) parsePerlUntagged(text string) *line {
	n := hexLen(text)
	var a *algo
	for _, c := range []*algo{algoSHA1, algoSHA224, algoSHA256, algoSHA384, algoSHA512} {
		if c.size == 4*n {
			a = c
		}
	}
	if a == nil || len(text) < n+3 || text[n] != ' ' && text[n] != '\t' {
		return nil
	}
	// SHA-512/224 and SHA-512/256 have the lengths of SHA-224 and SHA-256,
	// so -a chooses them.
	if d := s.o.d.a; (d == algoSHA512x224 || d == algoSHA512x256) && d.size == a.size {
		a = d
	}
	d := digest{a: a, bits: a.size}
	switch c := text[n+1]; c {
	case ' ', '*':
	case modeUniversal, modeBits:
		d.mode = c
	default:
		return nil
	}
	return &line{d: d, sum: perlSum(text[:n]), name: text[n+2:]}
}

// parsePerlTagged parses a line "SHA256 (NAME) = DIGEST", or returns nil.
// Text after the digest does not matter.
func parsePerlTagged(text string) *line {
	rest, ok := strings.CutPrefix(text, "SHA")
	if !ok {
		return nil
	}
	number, rest, ok := strings.Cut(rest, " (")
	if !ok {
		return nil
	}
	a := perlAlgos()[strings.ReplaceAll(number, "/", "")]
	if a == nil {
		return nil
	}
	const sep = ") = "
	for i := strings.LastIndex(rest, sep); i > 0; i = strings.LastIndex(rest[:i], sep) {
		if sum := rest[i+len(sep):]; hexLen(sum) > 0 {
			return &line{d: digest{a: a, bits: a.size}, sum: perlSum(sum[:hexLen(sum)]), name: rest[:i]}
		}
	}
	return nil
}

// hexLen returns the number of hexadecimal digits at the start of s.
func hexLen(s string) int {
	return len(s) - len(strings.TrimLeft(s, "0123456789abcdefABCDEF"))
}

// perlSum decodes the hexadecimal digits s. A tagged line can have a count
// of digits that no digest has. Its sum is nil, or too short or too long,
// and matches no file.
func perlSum(s string) []byte {
	sum, err := hex.DecodeString(s)
	if err != nil {
		return nil
	}
	return sum
}

// textBlock is the number of bytes from the start of a file that Perl reads
// to tell a text from other data.
const textBlock = 512

// universalHash is a hash of a file with the ends of lines "\r\n" and "\r"
// turned into "\n", when the file is a text for Perl.
type universalHash struct {
	hash.Hash

	// head holds the start of the file until there are textBlock bytes of
	// it, and decided is true after that.
	head    []byte
	decided bool
	text    bool
	// cr is true after a carriage return.
	cr  bool
	buf []byte
}

func (h *universalHash) Write(p []byte) (int, error) {
	n := len(p)
	if !h.decided {
		h.head = append(h.head, p...)
		if len(h.head) < textBlock {
			return n, nil
		}
		p = h.head
		h.decide()
	}
	h.write(p)
	return n, nil
}

// decide sets text from the start of the file.
func (h *universalHash) decide() {
	h.decided, h.text = true, perlText(h.head[:min(len(h.head), textBlock)])
}

// write hashes p, after decide.
func (h *universalHash) write(p []byte) {
	if !h.text {
		h.Hash.Write(p)
		return
	}
	h.buf = h.buf[:0]
	for _, c := range p {
		switch {
		case c == '\r':
			h.buf = append(h.buf, '\n')
		case c == '\n' && h.cr:
		default:
			h.buf = append(h.buf, c)
		}
		h.cr = c == '\r'
	}
	h.Hash.Write(h.buf)
}

// Sum hashes the rest of a short file, so no Write can come after it.
func (h *universalHash) Sum(b []byte) []byte {
	if !h.decided {
		h.decide()
		h.write(h.head)
	}
	return h.Hash.Sum(b)
}

// perlText reports whether head, the start of a file, is a text for the
// file test -T of Perl: it has no NUL, and it is UTF-8 with a character
// outside ASCII, or at most a third of its bytes are odd.
func perlText(head []byte) bool {
	odd, ascii := 0, true
	for _, c := range head {
		switch {
		case c == 0:
			return false
		case c >= 0x80:
			ascii = false
			odd++
		case c == 0x7f, c < ' ' && !strings.ContainsRune("\b\t\n\f\r\x1b", rune(c)):
			odd++
		}
	}
	return !ascii && perlUTF8(head) || odd*3 <= len(head)
}

// perlUTF8 reports whether b is UTF-8 as Perl extends it, which also holds
// surrogates and code points above U+10FFFF. The last character can be cut.
func perlUTF8(b []byte) bool {
	for len(b) > 0 {
		c := b[0]
		// n counts the bytes of the character. least is the smallest second
		// byte that does not make the form too long.
		n, least := 1, byte(0x80)
		switch {
		case c < 0x80:
		case c < 0xc2:
			return false
		case c < 0xe0:
			n = 2
		case c < 0xf0:
			n = 3
		case c < 0xf8:
			n = 4
		case c < 0xfc:
			n = 5
		case c < 0xfe:
			n = 6
		default:
			return false
		}
		switch c {
		case 0xe0:
			least = 0xa0
		case 0xf0:
			least = 0x90
		case 0xf8:
			least = 0x88
		case 0xfc:
			least = 0x84
		}
		n = min(n, len(b))
		for i, d := range b[1:n] {
			if d&0xc0 != 0x80 || i == 0 && d < least {
				return false
			}
		}
		b = b[n:]
	}
	return true
}

// bitsHash is a hash of the bits that a file writes as 0 and 1. The other
// bytes of the file do not count.
type bitsHash struct {
	hash.Hash

	// n counts the bits, and last holds those after the last whole byte,
	// from the most significant bit down.
	n    uint64
	last byte
	buf  []byte
}

func (h *bitsHash) Write(p []byte) (int, error) {
	h.buf = h.buf[:0]
	for _, c := range p {
		if c != '0' && c != '1' {
			continue
		}
		h.last |= (c - '0') << (7 - h.n%8)
		h.n++
		if h.n%8 == 0 {
			h.buf = append(h.buf, h.last)
			h.last = 0
		}
	}
	h.Hash.Write(h.buf)
	return len(p), nil
}

// Sum returns the digest of the bits. A hash of Go takes whole bytes only.
// So Sum writes the end of FIPS 180-4 itself: a 1 bit, 0 bits, and the
// count of bits at the end of a block. The state of the hash is then the
// digest. No Write can come after Sum.
func (h *bitsHash) Sum(b []byte) []byte {
	if h.n%8 == 0 {
		return h.Hash.Sum(b)
	}
	block := h.BlockSize()
	// The count takes 8 bytes of a block of 64, and 16 of a block of 128.
	at := int(h.n / 8 % uint64(block))
	size := block - at
	if at+1+block/8 > block {
		size += block
	}
	end := make([]byte, size)
	end[0] = h.last | 0x80>>(h.n%8)
	binary.BigEndian.PutUint64(end[size-8:], h.n)
	h.Hash.Write(end)
	// The state starts with 4 bytes that name the algorithm.
	const magic = 4
	m, ok := h.Hash.(encoding.BinaryMarshaler)
	if !ok {
		return nil
	}
	state, err := m.MarshalBinary()
	if err != nil || len(state) < magic+h.Size() {
		return nil
	}
	return append(b, state[magic:magic+h.Size()]...)
}
