// Package objcli holds what the programs of binutils share in hail: the
// options in a file (@FILE), the members of an archive, and the messages about
// a file. The applets nm, size and readelf use it.
package objcli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/arfile"
	"github.com/xo/hail/applets/internal/objfile"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/vfs"
)

// The limits of the files of @FILE.
const (
	maxOptionFile = 1 << 20
	maxOptionNest = 16
)

// Expand returns the arguments args with the words of each file FILE in place
// of @FILE. An @FILE that cannot be read stays as it is.
func Expand(inv *applet.Invocation, args []string) []string {
	return expand(inv, args, 0)
}

// expand is Expand inside depth files.
func expand(inv *applet.Invocation, args []string, depth int) []string {
	var out []string
	for i, a := range args {
		name, ok := strings.CutPrefix(a, "@")
		if !ok || i == 0 && depth == 0 || depth >= maxOptionNest {
			out = append(out, a)
			continue
		}
		b, err := readAll(inv, name)
		if err != nil {
			out = append(out, a)
			continue
		}
		out = append(out, expand(inv, words(string(b)), depth+1)...)
	}
	return out
}

// readAll reads the file of options name.
func readAll(inv *applet.Invocation, name string) ([]byte, error) {
	if fi, err := inv.Stat(name); err != nil || !fi.Mode().IsRegular() {
		return nil, fs.ErrInvalid
	}
	f, err := inv.Open(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxOptionFile+1))
	if err == nil && len(b) > maxOptionFile {
		err = fs.ErrInvalid
	}
	return b, err
}

// words splits s at white space. Quotes hold a word together, and a backslash
// keeps the next character.
func words(s string) []string {
	var out []string
	var b strings.Builder
	in, quote := false, byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\\' && i+1 < len(s):
			i++
			b.WriteByte(s[i])
			in = true
		case quote != 0:
			if c == quote {
				quote = 0
				continue
			}
			b.WriteByte(c)
		case c == '\'' || c == '"':
			quote, in = c, true
		case strings.IndexByte(" \t\n\v\f\r", c) >= 0:
			if in {
				out = append(out, b.String())
				b.Reset()
				in = false
			}
		default:
			b.WriteByte(c)
			in = true
		}
	}
	if in {
		out = append(out, b.String())
	}
	return out
}

// The errors of Open.
var (
	ErrDirectory = errors.New("is a directory")
	ErrSpecial   = errors.New("is not an ordinary file")
)

// Open opens the file name. The caller closes it.
func Open(inv *applet.Invocation, name string) (objfile.Source, vfs.File, error) {
	fi, err := inv.Stat(name)
	switch {
	case err != nil:
		return objfile.Source{}, nil, err
	case fi.IsDir():
		return objfile.Source{}, nil, ErrDirectory
	case !fi.Mode().IsRegular():
		// A device or a pipe can have no end.
		return objfile.Source{}, nil, ErrSpecial
	}
	f, err := inv.Open(name)
	if err != nil {
		return objfile.Source{}, nil, err
	}
	r, ok := f.(io.ReaderAt)
	if !ok {
		_ = f.Close()
		return objfile.Source{}, nil, errors.ErrUnsupported
	}
	return objfile.NewSource(r, fi.Size()), f, nil
}

// Messagef writes a message as nm and size write it, after the name of the
// program.
func Messagef(inv *applet.Invocation, format string, args ...any) {
	_, _ = fmt.Fprintf(inv.Stderr, "%s: %s\n", inv.Name(), quotestyle.Message(inv, format, args...))
}

// OpenError writes the message of nm and size about the file name, which Open
// did not open.
func OpenError(inv *applet.Invocation, name string, err error) {
	switch {
	case errors.Is(err, ErrDirectory):
		Messagef(inv, "Warning: '%s' is a directory", name)
	case errors.Is(err, ErrSpecial):
		Messagef(inv, "Warning: '%s' is not an ordinary file", name)
	case errors.Is(err, fs.ErrNotExist):
		Messagef(inv, "'%s': No such file", name)
	default:
		Messagef(inv, "%s: %s", name, applet.ErrorText(err))
	}
}

// Path returns the name of the member m of the archive name. The names in a
// thin archive are paths from the folder of the archive.
func Path(name string, a *arfile.Archive, m *arfile.Member) string {
	i := strings.LastIndexByte(name, '/')
	if !a.Thin || i < 0 || strings.HasPrefix(m.Name, "/") {
		return m.Name
	}
	return name[:i+1] + m.Name
}

// Member returns the source of the member m of the archive name with the
// source src. For a thin archive, it opens the file that the member names, and
// returns its path. done closes that file.
func Member(inv *applet.Invocation, name string, src objfile.Source, a *arfile.Archive, m *arfile.Member) (part objfile.Source, file string, done func(), err error) {
	if !a.Thin {
		n := uint64(max(m.Size, 0))
		off := uint64(m.Off)
		if off > src.Size() {
			return part, m.Name, nil, objfile.ErrCut
		}
		return src.Part(off, min(n, src.Size()-off)), m.Name, func() {}, nil
	}
	file = Path(name, a, m)
	part, f, err := Open(inv, file)
	if err != nil {
		return part, file, nil, err
	}
	return part, file, func() { _ = f.Close() }, nil
}

// Unicode says how a program shows the characters of a name that are not
// ASCII.
type Unicode byte

// The words of --unicode.
const (
	UnicodeDefault   Unicode = 0
	UnicodeLocale    Unicode = 'l'
	UnicodeEscape    Unicode = 'e'
	UnicodeHex       Unicode = 'x'
	UnicodeHighlight Unicode = 'h'
	UnicodeInvalid   Unicode = 'i'
)

// ParseUnicode returns the value of --unicode.
func ParseUnicode(s string) (Unicode, bool) {
	switch s {
	case "default", "d", "show", "s":
		return UnicodeDefault, true
	case "locale", "l":
		return UnicodeLocale, true
	case "escape", "e":
		return UnicodeEscape, true
	case "hex", "x":
		return UnicodeHex, true
	case "highlight", "h":
		return UnicodeHighlight, true
	case "invalid", "i":
		return UnicodeInvalid, true
	}
	return 0, false
}

// Printer writes the names of a file, which can hold any byte.
type Printer struct {
	Unicode Unicode
	// Carets is true for a program that always writes a control character as
	// a caret and a letter, such as ^A.
	Carets bool
	// Braces is true for a program that writes a byte outside UTF-8 as its
	// number in braces, when Unicode is not the default.
	Braces bool

	terminal bool
	quote    quotestyle.Quoter
}

// NewPrinter returns a printer for the standard output of inv.
func NewPrinter(inv *applet.Invocation) *Printer {
	return &Printer{
		terminal: inv.IsTerminal(1),
		quote:    quotestyle.Quoter{Style: quotestyle.Escape, UTF8: inv.UTF8()},
	}
}

// Name returns the name s as the program writes it. On a terminal, it holds no
// control character (D82).
func (p *Printer) Name(s string) string {
	plain := true
	for i := range len(s) {
		if s[i] < ' ' || s[i] >= 0x7f {
			plain = false
			break
		}
	}
	if plain {
		return s
	}
	shown := p.Unicode != UnicodeDefault && p.Unicode != UnicodeLocale
	if !shown && !p.Carets {
		return p.safe(s)
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c < ' ' || c == 0x7f:
			b.WriteByte('^')
			b.WriteByte(c ^ 0x40)
			i++
			continue
		case c < utf8.RuneSelf || !shown:
			b.WriteByte(c)
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		ch := s[i : i+n]
		i += n
		bad := r == utf8.RuneError && n == 1
		switch {
		case bad && !p.Braces:
			b.WriteString(p.safe(ch))
		case bad || p.Unicode == UnicodeInvalid:
			fmt.Fprintf(&b, "{0x%x}", ch)
		case p.Unicode == UnicodeHex:
			fmt.Fprintf(&b, "<0x%x>", ch)
		case p.Unicode == UnicodeHighlight && p.terminal:
			fmt.Fprintf(&b, "\x1b[31;47m\\u%s\x1b[0m", digits(r))
		default:
			fmt.Fprintf(&b, "\\u%s", digits(r))
		}
	}
	if shown {
		return b.String()
	}
	return p.safe(b.String())
}

// digits returns the number of the character r with 4 or 6 digits.
func digits(r rune) string {
	if r > 0xffff {
		return fmt.Sprintf("%06x", r)
	}
	return fmt.Sprintf("%04x", r)
}

// safe returns s for the standard output. On a terminal, each byte that does
// not print becomes an escape.
func (p *Printer) safe(s string) string {
	if !p.terminal {
		return s
	}
	return p.quote.Name(s)
}
