// Package mode reads the modes of chmod, such as "u+x,go-w" and "0644",
// and applies them to the mode of a file. chmod, mkdir -m, mkfifo -m,
// mknod -m and install -m share it. It follows the rules that GNU coreutils
// documents for a mode, and holds no code of GNU (D51).
//
// A mode is a list of clauses separated by commas. A clause is a set of
// users (u, g, o, a), and one or more operations (+, - or =), each with
// permissions (r, w, x, X, s, t) or the permissions of one class (u, g, o).
// A clause without users applies to all of them, less the bits of the
// umask. A mode can also be a number in octal of up to four digits.
//
// The bits of this package are the bits of chmod(2): 0o7777, with 0o4000
// for set-user-ID, 0o2000 for set-group-ID and 0o1000 for the sticky bit.
package mode

import (
	"errors"
	"io/fs"
)

// The bits of a mode.
const (
	SetUID = 0o4000
	SetGID = 0o2000
	Sticky = 0o1000

	// All holds every bit that chmod sets.
	All = 0o7777

	read  = 0o444
	write = 0o222
	exec  = 0o111
	user  = SetUID | 0o700
	group = SetGID | 0o070
	other = Sticky | 0o007
)

// ErrInvalid is the error of a mode that does not parse.
var ErrInvalid = errors.New("invalid mode")

// kind is the kind of the permissions of an operation.
type kind byte

// The kinds of permissions.
const (
	// fixed permissions, such as rwx.
	fixed kind = iota
	// fixedX holds X: execute when the file is a directory or some
	// execute bit is set.
	fixedX
	// copyUser, copyGroup and copyOther copy the permissions of a class.
	copyUser
	copyGroup
	copyOther
)

// change is one operation of a clause.
type change struct {
	op   byte
	kind kind
	// who holds the bits of the users of the clause, or 0 when the clause
	// names none.
	who uint32
	// value holds the bits of the permissions.
	value uint32
	// mentioned holds the bits that the operation names. A directory keeps
	// its set-user-ID and set-group-ID bits unless they are mentioned.
	mentioned uint32
}

// Mode is a mode that parsed.
type Mode struct {
	changes []change
	// octal is true for a mode in octal.
	octal bool
}

// IsOctal reports whether m was a number in octal.
func (m *Mode) IsOctal() bool {
	return m.octal
}

// Parse reads the mode s. It fails with ErrInvalid.
func Parse(s string) (*Mode, error) {
	if s == "" {
		return nil, ErrInvalid
	}
	if s[0] >= '0' && s[0] <= '7' {
		return parseOctal(s)
	}
	m := &Mode{}
	for i := 0; ; {
		var who uint32
	users:
		for ; i < len(s); i++ {
			switch s[i] {
			case 'u':
				who |= user
			case 'g':
				who |= group
			case 'o':
				who |= other
			case 'a':
				who |= All
			default:
				break users
			}
		}
		if i == len(s) || s[i] != '+' && s[i] != '-' && s[i] != '=' {
			return nil, ErrInvalid
		}
		for i < len(s) && (s[i] == '+' || s[i] == '-' || s[i] == '=') {
			c := change{op: s[i], who: who}
			i++
			if i < len(s) && s[i] >= '0' && s[i] <= '7' {
				// An operator with a number, as in =755, names every bit.
				if who != 0 {
					return nil, ErrInvalid
				}
				j := i
				for i < len(s) && s[i] != ',' {
					i++
				}
				v, err := octal(s[j:i])
				if err != nil {
					return nil, err
				}
				c.who, c.value, c.mentioned = All, v, All
				m.changes = append(m.changes, c)
				break
			}
			if i < len(s) && (s[i] == 'u' || s[i] == 'g' || s[i] == 'o') {
				c.kind = map[byte]kind{'u': copyUser, 'g': copyGroup, 'o': copyOther}[s[i]]
				i++
			} else {
			perms:
				for ; i < len(s); i++ {
					switch s[i] {
					case 'r':
						c.value |= read
					case 'w':
						c.value |= write
					case 'x':
						c.value |= exec
					case 'X':
						c.kind = fixedX
					case 's':
						c.value |= SetUID | SetGID
					case 't':
						c.value |= Sticky
					default:
						break perms
					}
				}
			}
			affected := uint32(All)
			if who != 0 {
				affected = who
			}
			c.mentioned = affected & c.value
			m.changes = append(m.changes, c)
		}
		switch {
		case i == len(s):
			return m, nil
		case s[i] != ',':
			return nil, ErrInvalid
		}
		i++
	}
}

// octal reads the number s in octal.
func octal(s string) (uint32, error) {
	var v uint32
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '7' {
			return 0, ErrInvalid
		}
		v = v<<3 | uint32(s[i]-'0')
		if v > All {
			return 0, ErrInvalid
		}
	}
	return v, nil
}

// parseOctal reads the mode s in octal.
func parseOctal(s string) (*Mode, error) {
	v, err := octal(s)
	if err != nil {
		return nil, err
	}
	c := change{op: '=', who: All, value: v, mentioned: All}
	if len(s) < 5 {
		// A short number keeps the set-user-ID and set-group-ID bits of a
		// directory unless it sets them.
		c.mentioned = 0o1777 | v&(SetUID|SetGID)
	}
	return &Mode{changes: []change{c}, octal: true}, nil
}

// Apply returns the mode old after the changes of m, for a directory when
// dir is true. umask holds the bits that a clause without users leaves
// alone.
func (m *Mode) Apply(old uint32, dir bool, umask uint32) uint32 {
	mode := old & All
	for _, c := range m.changes {
		value := c.value
		switch c.kind {
		case fixedX:
			if dir || mode&exec != 0 {
				value |= exec
			}
		case copyUser:
			value = spread(mode >> 6 & 7)
		case copyGroup:
			value = spread(mode >> 3 & 7)
		case copyOther:
			value = spread(mode & 7)
		}
		affected := uint32(All)
		if c.who != 0 {
			affected = c.who
		}
		var keep uint32
		if dir {
			keep = (SetUID | SetGID) &^ c.mentioned
		}
		value &= affected &^ keep
		if c.who == 0 {
			value &^= umask
		}
		switch c.op {
		case '=':
			cleared := affected &^ keep
			if c.who == 0 {
				cleared = All &^ keep
			}
			mode = mode&^cleared | value
		case '+':
			mode |= value
		case '-':
			mode &^= value
		}
	}
	return mode
}

// spread returns the three bits rwx of one class in each class.
func spread(rwx uint32) uint32 {
	return rwx<<6 | rwx<<3 | rwx
}

// ToFileMode returns the bits mode of chmod(2) as the bits of an
// [fs.FileMode], without the type.
func ToFileMode(mode uint32) fs.FileMode {
	m := fs.FileMode(mode & 0o777)
	if mode&SetUID != 0 {
		m |= fs.ModeSetuid
	}
	if mode&SetGID != 0 {
		m |= fs.ModeSetgid
	}
	if mode&Sticky != 0 {
		m |= fs.ModeSticky
	}
	return m
}

// FromFileMode returns the permission and special bits of m as the bits of
// chmod(2).
func FromFileMode(m fs.FileMode) uint32 {
	mode := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		mode |= SetUID
	}
	if m&fs.ModeSetgid != 0 {
		mode |= SetGID
	}
	if m&fs.ModeSticky != 0 {
		mode |= Sticky
	}
	return mode
}

// String returns the bits mode as ls -l shows them, such as "rwsr-xr-t".
func String(mode uint32) string {
	b := []byte("rwxrwxrwx")
	for i := range 9 {
		if mode&(1<<(8-i)) == 0 {
			b[i] = '-'
		}
	}
	special := func(i int, bit uint32, set, unset byte) {
		if mode&bit == 0 {
			return
		}
		if b[i] == 'x' {
			b[i] = set
		} else {
			b[i] = unset
		}
	}
	special(2, SetUID, 's', 'S')
	special(5, SetGID, 's', 'S')
	special(8, Sticky, 't', 'T')
	return string(b)
}
