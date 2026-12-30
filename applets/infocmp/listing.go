package infocmp

import "github.com/xo/terminfo"

// Listing prints the entries of a source file for the applet tic, as infocmp
// prints an entry of the database.
type Listing struct {
	f format
	// on is true after a flag that asks for a listing.
	on bool
}

// NewListing returns a listing in the source form.
func NewListing() *Listing {
	return &Listing{f: format{width: 60, names: terminfoNames, sort: sortShort}}
}

// On reports whether a flag asked for a listing.
func (l *Listing) On() bool { return l.on }

// Termcap reports whether the listing is in the form of termcap.
func (l *Listing) Termcap() bool { return l.f.names == termcapNames }

// Set sets the flag flag of tic. It reports false for a flag that is not about
// a listing.
func (l *Listing) Set(flag byte) bool {
	f := &l.f
	switch flag {
	case '0':
		f.width, f.single = widest, true
	case '1':
		f.width = 0
	case 'C':
		l.on, f.names, f.sort = true, termcapNames, sortTermcap
	case 'I':
		l.on, f.names, f.sort = true, terminfoNames, sortShort
	case 'L':
		l.on, f.names, f.sort = true, variableNames, sortLong
	case 'K':
		f.strict = true
	case 'G':
		f.numbers = 1
	case 'T':
		f.noLimit = true
	case 'W':
		f.wrap = true
	case 'f':
		f.pretty = true
	case 'g':
		f.numbers = -1
	case 't':
		f.noComments = true
	case 'x':
		f.extended = true
	default:
		return false
	}
	return true
}

// SetWidth wraps the lines at n columns.
func (l *Listing) SetWidth(n int) { l.f.width = n }

// SetVersion shows only the capabilities of the version of terminfo name.
func (l *Listing) SetVersion(name string) { l.f.version = versionOf(name) }

// Entry returns the listing of ti. uses holds the names of the entries that it
// uses. notes are comments about what the listing leaves out, and warning is a
// message about an entry that is too long for termcap. Each can be "".
func (l *Listing) Entry(ti *terminfo.Terminfo, uses []string) (notes, listing, warning string) {
	f := l.f
	e := newEntry(ti, f.extended)
	return f.dump(e, e.itself, uses)
}

// maxCompiled is the longest compiled entry that every program can read.
const maxCompiled = 4096

// TooLong returns the length of ti when it is too long for old programs, or 0.
// It is the length of the listing in the form of termcap, and that of the
// compiled entry in another form.
func (l *Listing) TooLong(ti *terminfo.Terminfo) int {
	f := l.f
	e := newEntry(ti, f.extended)
	n, limit := 0, maxTermcap
	if f.names == termcapNames {
		n = len(f.build(e, e.itself, true).b)
	} else {
		n, limit = f.compiledLength(e), maxCompiled
	}
	if f.noLimit || n <= limit {
		return 0
	}
	return n
}

// compiledLength returns the length of the compiled entry e, as ncurses counts
// it for the capabilities that a listing shows.
func (f *format) compiledLength(e *entry) int {
	const header = 12
	size := [...]int{boolean: 1, number: 2, text: 2}
	n := header + len(e.names) + 1
	for _, k := range []kind{boolean, number, text} {
		last := 0
		for i := range e.count(k) {
			if !f.version.keep(k, i) || f.hidden(e.name(k, i, f.names)) {
				continue
			}
			switch k {
			case boolean:
				if e.bools[i] > 0 {
					last = i + 1
				}
			case number:
				if e.nums[i] >= 0 {
					last = i + 1
				}
			case text:
				if e.strs[i].ok() {
					last = i + 1
					n += len(e.strs[i].s) + 1
				}
			}
		}
		n += last * size[k]
		if k == number {
			n += n & 1
		}
	}
	return n
}

// TermcapName returns the name of termcap of the capability with the name name
// in terminfo, or "" when termcap does not have it.
func TermcapName(name string) string {
	for _, k := range []kind{boolean, number, text} {
		e := &entry{}
		for i := range standard(k) {
			if e.name(k, i, terminfoNames) == name {
				if !inTermcap(k, i) {
					return ""
				}
				return e.name(k, i, termcapNames)
			}
		}
	}
	return ""
}
