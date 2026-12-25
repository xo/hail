package sftp

import (
	"errors"
	"io/fs"
	"slices"
	"strings"

	"github.com/xo/hail/internal/ptrsort"
)

// GlobFlags say how [Client.Glob] and [Files.Glob] expand a pattern.
type GlobFlags int

const (
	// GlobNoCheck gives the pattern itself when nothing matches it.
	GlobNoCheck GlobFlags = 1 << iota
	// GlobMark puts a "/" after the name of each directory.
	GlobMark
	// GlobBrace expands {a,b}.
	GlobBrace
	// GlobNoSort keeps the order of the directory.
	GlobNoSort
	// GlobLimit stops with [ErrGlobSpace] after many files.
	GlobLimit
)

// The errors of a glob.
var (
	// ErrGlobNoMatch says that nothing matches the pattern.
	ErrGlobNoMatch = errors.New("no match")
	// ErrGlobSpace says that too much matches the pattern.
	ErrGlobSpace = errors.New("no space")
)

// The limits of [GlobLimit], as OpenBSD sets them.
const (
	globMemory  = 65536
	globStats   = 2048
	globReaddir = 16384
)

// Match is a name that a pattern matches.
type Match struct {
	Path string
	// Attr holds the attributes of the file, or is nil for the pattern
	// itself.
	Attr *Attr
	// Found is true when the last element of Path comes from a directory
	// listing. It is false when the pattern gives that element without a
	// special character, or when nothing matched.
	Found bool
}

// Base returns the last element of the path of m, without a "/" after it.
func (m *Match) Base() string {
	return base(strings.TrimRight(m.Path, "/"))
}

// Glob expands the pattern pat into the names of files of the server, as
// sftp_glob of OpenSSH does. A name from the server is one that the pattern
// matches, and never "." or "..", so that a copy to the last element of a
// match stays in its target.
func (c *Client) Glob(pat string, flags GlobFlags) ([]Match, error) {
	g := &globber{
		flags: flags,
		list: func(dir string) ([]string, bool) {
			ents, err := c.ReadDir(dir)
			names := make([]string, len(ents))
			for i, e := range ents {
				names[i] = e.Name
			}
			return names, err == nil
		},
		stat: func(p string, follow bool) (Attr, bool) {
			do := c.Lstat
			if follow {
				do = c.Stat
			}
			a, err := do(p, true)
			return a, err == nil
		},
	}
	m, err := g.glob(pat)
	if c.fatal != nil {
		return nil, c.fatal
	}
	return m, err
}

// Glob expands the pattern pat into the names of local files.
func (f *Files) Glob(pat string, flags GlobFlags) ([]Match, error) {
	g := &globber{
		flags: flags,
		list: func(dir string) ([]string, bool) {
			fsys, name, err := f.Resolve(dir)
			if err != nil {
				return nil, false
			}
			ents, err := fs.ReadDir(fsys, name)
			names := make([]string, len(ents))
			for i, e := range ents {
				names[i] = e.Name()
			}
			return names, err == nil
		},
		stat: func(p string, follow bool) (Attr, bool) {
			do := f.Lstat
			if follow {
				do = f.Stat
			}
			fi, err := do(p)
			if err != nil {
				return Attr{}, false
			}
			return AttrOf(fi), true
		},
	}
	return g.glob(pat)
}

// globber is a run of a glob, as glob(3) of OpenBSD does it.
type globber struct {
	flags GlobFlags
	list  func(dir string) ([]string, bool)
	stat  func(p string, follow bool) (Attr, bool)

	out             []Match
	matched         int
	memory          int
	stats, readdirs int
}

// char is a byte of a pattern. A backslash quotes the byte after it.
type char struct {
	c      byte
	quoted bool
}

// is reports whether c is the special character b.
func (c char) is(b byte) bool { return !c.quoted && c.c == b }

// chars splits the pattern pat into its bytes.
func chars(pat string) []char {
	var out []char
	for i := 0; i < len(pat); i++ {
		c := char{c: pat[i]}
		if c.c == '\\' {
			c.quoted = true
			if i+1 < len(pat) {
				i++
				c.c = pat[i]
			}
		}
		out = append(out, c)
	}
	return out
}

// text returns the bytes of pat without the quotes.
func text(pat []char) string {
	b := make([]byte, len(pat))
	for i, c := range pat {
		b[i] = c.c
	}
	return string(b)
}

func (g *globber) glob(pat string) ([]Match, error) {
	if len(pat) >= maxPath {
		return nil, ErrGlobNoMatch
	}
	var err error
	if p := chars(pat); g.flags&GlobBrace != 0 {
		err = g.brace(p)
	} else {
		err = g.one(p)
	}
	if err != nil {
		return g.out, err
	}
	const both = GlobNoCheck | GlobMark
	if g.flags&both == both && g.matched == 0 && len(g.out) == 1 {
		m := &g.out[0]
		if m.Path != "" && !strings.HasSuffix(m.Path, "/") {
			if a, ok := g.stat(m.Path, true); ok && a.IsDir() {
				m.Path += "/"
			}
		}
	}
	return g.out, nil
}

// index returns the index of the special character b in p, or -1.
func index(p []char, b byte) int {
	return slices.IndexFunc(p, func(c char) bool { return c.is(b) })
}

// skipSet returns the index of the "]" that ends the set that starts at i,
// or i when nothing ends it.
func skipSet(p []char, i int) int {
	if j := index(p[i+1:], ']'); j >= 0 {
		return i + 1 + j
	}
	return i
}

// brace expands the first {a,b} of p, and globs each result.
func (g *globber) brace(p []char) error {
	open := index(p, '{')
	if open < 0 || len(p) == 2 && p[1].is('}') {
		return g.one(p)
	}
	depth, end := 0, -1
	commas := []int{open}
loop:
	for i := open + 1; i < len(p); i++ {
		switch {
		case p[i].is('['):
			i = skipSet(p, i)
		case p[i].is('{'):
			depth++
		case p[i].is('}') && depth == 0:
			end = i
			break loop
		case p[i].is('}'):
			depth--
		case p[i].is(',') && depth == 0:
			commas = append(commas, i)
		}
	}
	if end < 0 {
		// OpenBSD globs only what comes before a brace that nothing ends
		return g.one(p[:open])
	}
	commas = append(commas, end)
	for i := range len(commas) - 1 {
		next := slices.Concat(p[:open], p[commas[i]+1:commas[i+1]], p[end+1:])
		if len(next) >= maxPath {
			return ErrGlobSpace
		}
		if err := g.brace(next); err != nil && !errors.Is(err, ErrGlobNoMatch) {
			return err
		}
	}
	return nil
}

// kind is the kind of a [part].
type kind int

const (
	literal kind = iota
	anyChar
	anyText
	oneOf
)

// part is a part of a pattern.
type part struct {
	kind kind
	c    byte
	// not is true for a set with "!", and in holds its bytes.
	not bool
	in  *[256]bool
}

// compile returns the parts of the pattern p.
func compile(p []char) []part {
	var out []part
	for i := 0; i < len(p); i++ {
		switch c := p[i]; {
		case c.is('?'):
			out = append(out, part{kind: anyChar})
		case c.is('*'):
			if n := len(out); n == 0 || out[n-1].kind != anyText {
				out = append(out, part{kind: anyText})
			}
		case c.is('['):
			set, end := compileSet(p, i)
			if end < 0 {
				out = append(out, part{c: '['})
				continue
			}
			out = append(out, set)
			i = end
		default:
			out = append(out, part{c: c.c})
		}
	}
	return out
}

// compileSet returns the set that starts at p[i], and the index of its end,
// or -1 when nothing ends it.
func compileSet(p []char, i int) (part, int) {
	i++
	s := part{kind: oneOf, in: new([256]bool)}
	if i < len(p) && p[i].is('!') {
		s.not = true
		i++
	}
	// the first byte of a set can be a "]"
	if i >= len(p) || index(p[i+1:], ']') < 0 {
		return part{}, -1
	}
	for first := true; i < len(p) && (first || !p[i].is(']')); first = false {
		if p[i].is('[') && i+1 < len(p) && p[i+1].is(':') {
			if n := index(p[i+2:], ':'); n >= 0 && i+3+n < len(p) && p[i+3+n].is(']') {
				if class := class(text(p[i+2 : i+2+n])); class != nil {
					for b := range 128 {
						s.in[b] = s.in[b] || class(byte(b))
					}
					i += n + 4
					continue
				}
			}
		}
		lo := p[i].c
		if i+2 < len(p) && p[i+1].is('-') && !p[i+2].is(']') {
			for b := int(lo); b <= int(p[i+2].c); b++ {
				s.in[b] = true
			}
			i += 3
			continue
		}
		s.in[lo] = true
		i++
	}
	if i >= len(p) {
		return part{}, -1
	}
	return s, i
}

// class returns the function of the character class name, or nil.
func class(name string) func(b byte) bool {
	in := func(lo, hi byte) func(b byte) bool {
		return func(b byte) bool { return lo <= b && b <= hi }
	}
	lower, upper, digit, graph := in('a', 'z'), in('A', 'Z'), in('0', '9'), in('!', '~')
	alnum := func(b byte) bool { return lower(b) || upper(b) || digit(b) }
	switch name {
	case "alnum":
		return alnum
	case "alpha":
		return func(b byte) bool { return lower(b) || upper(b) }
	case "blank":
		return func(b byte) bool { return b == ' ' || b == '\t' }
	case "cntrl":
		return func(b byte) bool { return b < ' ' || b == 0x7f }
	case "digit":
		return digit
	case "graph":
		return graph
	case "lower":
		return lower
	case "print":
		return in(' ', '~')
	case "punct":
		return func(b byte) bool { return graph(b) && !alnum(b) }
	case "space":
		return func(b byte) bool { return b == ' ' || '\t' <= b && b <= '\r' }
	case "upper":
		return upper
	case "xdigit":
		return func(b byte) bool { return digit(b) || 'a' <= b && b <= 'f' || 'A' <= b && b <= 'F' }
	}
	return nil
}

// match reports whether the pattern p matches name. It goes back only to
// the last "*", so its time is at most the product of the two lengths.
func match(p []part, name string) bool {
	i, j := 0, 0
	star, next := -1, 0
	for i < len(p) || j < len(name) {
		if i < len(p) {
			switch c := p[i]; {
			case c.kind == anyText:
				star, next = i, j+1
				i++
				continue
			case j < len(name) && (c.kind == anyChar || c.kind == literal && c.c == name[j] ||
				c.kind == oneOf && c.in[name[j]] != c.not):
				i++
				j++
				continue
			}
		}
		if star < 0 || next > len(name) {
			return false
		}
		i, j = star, next
	}
	return true
}

// MatchPattern reports whether the pattern pat, which can hold braces,
// matches the name name. scp uses it to check the names that a server gives
// in the old protocol.
func MatchPattern(pat, name string) bool { return match(compile(chars(pat)), name) }

// EscapePattern puts a backslash before each character of the path s that is
// special in a pattern.
func EscapePattern(s string) string {
	var b strings.Builder
	for i := range len(s) {
		if strings.IndexByte(`[]?*\`, s[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// one globs the pattern p, which holds no brace to expand.
func (g *globber) one(p []char) error {
	before := len(g.out)
	if len(p) > 0 {
		if err := g.walk("", p, false); err != nil {
			return err
		}
	}
	if len(g.out) == before {
		if g.flags&GlobNoCheck == 0 {
			return ErrGlobNoMatch
		}
		return g.add(Match{Path: text(p)})
	}
	if g.flags&GlobNoSort == 0 {
		ptrsort.StableFunc(g.out[before:], func(a, b *Match) int { return strings.Compare(a.Path, b.Path) })
	}
	return nil
}

// add adds the match m.
func (g *globber) add(m Match) error {
	g.memory += len(m.Path) + 1
	if m.Attr != nil {
		// OpenBSD counts the struct stat, which has 144 bytes on Linux.
		g.memory += 144
	}
	g.out = append(g.out, m)
	if g.memory > maxEntryBytes {
		return ErrGlobSpace
	}
	if g.flags&GlobLimit != 0 && g.memory+8*(len(g.out)+1) > globMemory {
		return ErrGlobSpace
	}
	return nil
}

// walk globs the rest p of a pattern after the path done. found says
// whether the last element of done comes from a listing.
func (g *globber) walk(done string, p []char, found bool) error {
	for len(p) > 0 {
		end := index2(p, '/')
		parts := compile(p[:end])
		if slices.ContainsFunc(parts, func(c part) bool { return c.kind != literal }) {
			return g.search(done, parts, p[:end], p[end:])
		}
		found = found && end == 0
		done += text(p[:end])
		for p = p[end:]; len(p) > 0 && p[0].c == '/'; p = p[1:] {
			done += "/"
		}
	}
	if g.stats++; g.flags&GlobLimit != 0 && g.stats > globStats {
		return ErrGlobSpace
	}
	if len(done) >= maxPath {
		return ErrGlobSpace
	}
	a, ok := g.stat(done, false)
	if !ok {
		return nil
	}
	if g.flags&GlobMark != 0 && !strings.HasSuffix(done, "/") {
		dir := a.IsDir()
		if a.IsLink() {
			if to, ok := g.stat(done, true); ok {
				a, dir = to, to.IsDir()
			}
		}
		if dir {
			done += "/"
		}
	}
	g.matched++
	return g.add(Match{Path: done, Attr: &a, Found: found})
}

// index2 returns the index of the byte b in p, quoted or not, or the length
// of p.
func index2(p []char, b byte) int {
	if i := slices.IndexFunc(p, func(c char) bool { return c.c == b }); i >= 0 {
		return i
	}
	return len(p)
}

// search matches the entries of the directory dir with parts, which the
// text elem of the pattern gave, and globs rest after each one.
func (g *globber) search(dir string, parts []part, elem, rest []char) error {
	name := dir
	if name == "" {
		name = "."
	}
	names, ok := g.list(name)
	if !ok {
		return nil
	}
	for _, n := range names {
		if g.readdirs++; g.flags&GlobLimit != 0 && g.readdirs > globReaddir {
			return ErrGlobSpace
		}
		if n == "." || n == ".." || strings.HasPrefix(n, ".") && elem[0].c != '.' || !match(parts, n) {
			continue
		}
		if len(dir)+len(n) >= maxPath {
			return ErrGlobSpace
		}
		if err := g.walk(dir+n, rest, true); err != nil {
			return err
		}
	}
	return nil
}
