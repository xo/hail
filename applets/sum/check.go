package sum

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"syscall"
)

// The forms of an untagged line. The first untagged line of a file of
// checksums sets the form of the rest: "DIGEST  NAME" or "DIGEST *NAME",
// or the reversed form of BSD, "DIGEST NAME".
const (
	formUnknown = iota
	formMode
	formReversed
)

// tally counts what a check of one file of checksums found.
type tally struct {
	valid, improper, readFail, mismatch, verified int
}

// line is one parsed line of checksums.
type line struct {
	d    digest
	sum  []byte
	name string
}

// checkFile checks the checksums that the file name lists.
func (s *summer) checkFile(ctx context.Context, name string) error {
	o := s.o
	r := s.stdin
	shown := s.quote(name)
	if name == "-" {
		shown = s.quote("standard input")
	}
	if name != "-" {
		f, err := s.inv.Open(name)
		if err != nil {
			s.error(err)
			if o.perl {
				return &statusError{perlStatus(err)}
			}
			return err
		}
		defer f.Close()
		r = f
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			if !o.perl {
				s.inv.Errorf("%s: read error", shown)
				return errFailed
			}
			// Perl opens a directory, and reads no line from it.
			r = strings.NewReader("")
		}
	}
	br := bufio.NewReaderSize(r, 64*1024)
	if o.perl && name == "-" {
		s.stdin = br
	}
	var t tally
	form := formUnknown
	failed := false
	for n := 1; ; n++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, rerr := br.ReadBytes('\n')
		if len(raw) == 0 && rerr != nil {
			// Perl reads no line from a directory, and gives no error.
			if rerr != io.EOF && (!o.perl || !errors.Is(rerr, syscall.EISDIR)) {
				s.inv.Errorf("%s: read error", shown)
				failed = true
			}
			break
		}
		l, skip, ok := s.parse(raw, &form)
		if ok && !o.perl && name == "-" && l.name == "-" {
			// The standard input holds the list already. Perl reads on
			// after the line.
			ok = false
		}
		switch {
		case skip:
			continue
		case !ok:
			t.improper++
			if o.warn {
				s.inv.Errorf("%s: %d: improperly formatted %s checksum line", shown, n, s.display())
			}
			continue
		}
		t.valid++
		if !o.algoSet {
			s.shown = l.d.concrete().a.display
		}
		if err := s.verify(ctx, l, &t); err != nil {
			return err
		}
	}
	if t.valid == 0 {
		if o.perl {
			s.inv.Errorf("%s: no properly formatted SHA checksum lines found", shown)
		} else {
			s.inv.Errorf("%s: no properly formatted checksum lines found", shown)
		}
		return errFailed
	}
	if !o.statusOnly {
		if err := s.out.Flush(); err != nil {
			return &writeError{err}
		}
		if t.improper > 0 {
			s.inv.Errorf("WARNING: %s improperly formatted", plural(t.improper, "line is", "lines are"))
		}
		if t.readFail > 0 {
			s.inv.Errorf("WARNING: %s could not be read", plural(t.readFail, "listed file", "listed files"))
		}
		if t.mismatch > 0 {
			s.inv.Errorf("WARNING: %s did NOT match", plural(t.mismatch, "computed checksum", "computed checksums"))
		}
		if o.ignoreMissing && t.verified == 0 {
			s.inv.Errorf("%s: no file was verified", shown)
		}
	}
	if failed || t.mismatch > 0 || t.readFail > 0 || o.strict && t.improper > 0 || o.ignoreMissing && t.verified == 0 {
		return errFailed
	}
	return nil
}

// errFailed is the error of a check that failed after it wrote its
// messages.
var errFailed = errors.New("check failed")

// plural returns the count n and the word one or many.
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// display names the algorithm in the message of a line that is not a
// checksum.
func (s *summer) display() string {
	if s.o.perl {
		return "SHA"
	}
	if s.shown != "" {
		return s.shown
	}
	return s.o.d.a.display
}

// verify computes the checksum of the file of the line l and compares it.
func (s *summer) verify(ctx context.Context, l *line, t *tally) error {
	o := s.o
	if o.perl && o.ignoreMissing {
		// shasum skips a name that a file test does not find. This
		// includes "-", unless a file has that name.
		if _, err := s.inv.Stat(l.name); err != nil {
			return nil
		}
	}
	got, _, err := s.hashFile(ctx, l.name, l.d)
	shown := s.quote(l.name)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if o.ignoreMissing && errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if ferr := s.out.Flush(); ferr != nil {
			return &writeError{ferr}
		}
		s.error(err)
		t.readFail++
		if !o.statusOnly {
			if _, err := s.out.WriteString(shown + ": FAILED open or read\n"); err != nil {
				return &writeError{err}
			}
		}
		return nil
	}
	var msg string
	if bytes.Equal(got, l.sum) {
		t.verified++
		if !o.statusOnly && !o.quiet {
			msg = ": OK\n"
		}
	} else {
		if !o.perl {
			// shasum counts only a file that matches as verified.
			t.verified++
		}
		t.mismatch++
		if !o.statusOnly {
			msg = ": FAILED\n"
		}
	}
	if msg != "" {
		if _, err := s.out.WriteString(shown + msg); err != nil {
			return &writeError{err}
		}
	}
	return nil
}

// parse parses the line raw of a file of checksums. skip is true for an
// empty line and a comment. ok is false for a line that is not a checksum.
func (s *summer) parse(raw []byte, form *int) (l *line, skip, ok bool) {
	if s.o.perl {
		return s.parsePerl(string(raw))
	}
	text := string(raw)
	text = strings.TrimSuffix(text, "\n")
	if i := strings.IndexByte(text, 0); i >= 0 {
		text = text[:i]
	}
	text = strings.TrimSuffix(text, "\r")
	text = strings.TrimLeft(text, " \t")
	if text == "" || text[0] == '#' {
		return nil, true, false
	}
	escaped := text[0] == '\\'
	if escaped {
		text = text[1:]
	}
	l, ok = s.parseTagged(text)
	if !ok {
		l, ok = s.parseUntagged(text, form)
	}
	if !ok {
		return nil, false, false
	}
	if escaped {
		name, ok := unescape(l.name)
		if !ok {
			return nil, false, false
		}
		l.name = name
	}
	return l, false, true
}

// unescape undoes [escape].
func unescape(s string) (string, bool) {
	if !strings.Contains(s, "\\") {
		return s, true
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i == len(s) {
			return "", false
		}
		switch s[i] {
		case '\\':
			b.WriteByte('\\')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		default:
			return "", false
		}
	}
	return b.String(), true
}

// tagDigest returns the digest that the tag of a tagged line names, such
// as "SHA256" or "BLAKE2b-128".
func tagDigest(tag string) (digest, bool) {
	for _, a := range []*algo{algoMD5, algoSHA1, algoSHA224, algoSHA256, algoSHA384, algoSHA512, algoSM3} {
		if tag == a.display {
			return digest{a: a, bits: a.size}, true
		}
	}
	if tag == "BLAKE2b" {
		return digest{a: algoBLAKE2b, bits: 512}, true
	}
	if n, ok := strings.CutPrefix(tag, "BLAKE2b-"); ok {
		bits, err := strconv.Atoi(n)
		if err != nil || bits <= 0 || bits > 512 || bits%8 != 0 || n[0] == '+' {
			return digest{}, false
		}
		return digest{a: algoBLAKE2b, bits: bits}, true
	}
	if n, ok := strings.CutPrefix(tag, "SHA3-"); ok {
		switch n {
		case "224", "256", "384", "512":
			bits, _ := strconv.Atoi(n)
			return digest{a: algoSHA3, bits: bits}, true
		}
	}
	return digest{}, false
}

// allows reports whether the check takes a line of the digest d.
func (s *summer) allows(d digest) bool {
	o := s.o
	want := o.d.a
	if o.cksum && !o.algoSet {
		return true
	}
	if want == algoSHA2 {
		return d.a == algoSHA224 || d.a == algoSHA256 || d.a == algoSHA384 || d.a == algoSHA512
	}
	return d.a == want
}

// parseTagged parses a line in the style of BSD: "TAG (NAME) = DIGEST".
func (s *summer) parseTagged(text string) (*line, bool) {
	i := strings.IndexAny(text, " (")
	if i <= 0 {
		return nil, false
	}
	d, ok := tagDigest(text[:i])
	if !ok || !s.allows(d) {
		return nil, false
	}
	rest := strings.TrimLeft(text[i:], " ")
	if !strings.HasPrefix(rest, "(") {
		return nil, false
	}
	rest = rest[1:]
	j := strings.LastIndexByte(rest, ')')
	if j < 0 {
		return nil, false
	}
	name := rest[:j]
	after := strings.TrimLeft(rest[j+1:], " ")
	if !strings.HasPrefix(after, "=") {
		return nil, false
	}
	after = strings.TrimLeft(after[1:], " ")
	sum, ok := s.decodeSum(after, d.bits)
	if !ok {
		return nil, false
	}
	return &line{d: d, sum: sum, name: name}, true
}

// decodeSum decodes the digest text of bits bits, in hexadecimal, or in
// base64 for cksum.
func (s *summer) decodeSum(text string, bits int) ([]byte, bool) {
	n := bits / 8
	if len(text) == 2*n {
		if sum, err := hex.DecodeString(text); err == nil {
			return sum, true
		}
	}
	if s.o.cksum && len(text) == base64.StdEncoding.EncodedLen(n) {
		if sum, err := base64.StdEncoding.DecodeString(text); err == nil && len(sum) == n {
			return sum, true
		}
	}
	return nil, false
}

// untaggedDigest returns the digest of an untagged line whose digest is
// text.
func (s *summer) untaggedDigest(text string) (digest, []byte, bool) {
	o := s.o
	if o.cksum && !o.algoSet {
		return digest{}, nil, false
	}
	var sizes []digest
	switch a := o.d.a; a {
	case algoSHA2:
		for _, c := range []*algo{algoSHA224, algoSHA256, algoSHA384, algoSHA512} {
			sizes = append(sizes, digest{a: c, bits: c.size})
		}
	case algoSHA3:
		for _, b := range a.bits {
			sizes = append(sizes, digest{a: a, bits: b})
		}
	case algoBLAKE2b:
		for b := 8; b <= 512; b += 8 {
			sizes = append(sizes, digest{a: a, bits: b})
		}
	default:
		sizes = append(sizes, digest{a: a, bits: a.size})
	}
	for _, d := range sizes {
		if sum, ok := s.decodeSum(text, d.bits); ok {
			return d, sum, true
		}
	}
	return digest{}, nil, false
}

// parseUntagged parses a line "DIGEST  NAME", "DIGEST *NAME", or
// "DIGEST NAME" when the first untagged line of the file had that form.
func (s *summer) parseUntagged(text string, form *int) (*line, bool) {
	i := strings.IndexAny(text, " \t")
	if i <= 0 {
		return nil, false
	}
	d, sum, ok := s.untaggedDigest(text[:i])
	if !ok {
		return nil, false
	}
	rest := text[i+1:]
	var name string
	switch {
	case rest == "":
		return nil, false
	case *form != formReversed && (rest[0] == ' ' || rest[0] == '*') && len(rest) > 1:
		*form = formMode
		name = rest[1:]
	case *form != formMode:
		*form = formReversed
		name = rest
	default:
		return nil, false
	}
	return &line{d: d, sum: sum, name: name}, true
}
