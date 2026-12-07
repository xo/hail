package sort

import (
	"errors"
	"math"
	"strings"

	"github.com/xo/hail/applet"
)

// key is one key of -k, or the whole line when no -k is given.
type key struct {
	// sword and schar are the field and the character where the key
	// starts, from 0.
	sword, schar int
	// eword is the field where the key ends, from 0, or -1 for the end of
	// the line. echar is the character in that field where it ends, or 0
	// for the end of the field.
	eword, echar int
	// skipsblanks and skipeblanks skip the blanks at the start of the
	// field where the key starts, and where it ends.
	skipsblanks, skipeblanks bool

	translate               bool // f
	dictionary, printable   bool // d and i
	numeric, general, human bool // n, g and h
	month, random, version  bool // M, R and V
	reverse                 bool // r
}

// hasOptions reports whether k has an option of order of its own, so that
// it takes none of the global options.
func (k *key) hasOptions() bool {
	return k.skipsblanks || k.skipeblanks || k.translate || k.dictionary || k.printable ||
		k.numeric || k.general || k.human || k.month || k.random || k.version || k.reverse
}

// inherit gives k the global options g.
func (k *key) inherit(g *key) {
	k.skipsblanks, k.skipeblanks = g.skipsblanks, g.skipeblanks
	k.translate, k.dictionary, k.printable = g.translate, g.dictionary, g.printable
	k.numeric, k.general, k.human = g.numeric, g.general, g.human
	k.month, k.random, k.version, k.reverse = g.month, g.random, g.version, g.reverse
}

// wholeLine reports whether the key k is the whole line, as the key that
// sort makes when no -k is given. The number of a key of -g is not a whole
// line, as sortBatch reads it once for each line before the sort.
func (k *key) wholeLine() bool {
	return k.sword == 0 && k.schar == 0 && k.eword < 0 && !k.skipsblanks && !(k.general && !k.random)
}

// letters returns the options of order of k, without b and r, in the
// order that GNU sort names them in a message, such as "gn".
func (k *key) letters() string {
	var b strings.Builder
	for _, o := range []struct {
		set bool
		c   byte
	}{
		{k.dictionary, 'd'}, {k.translate, 'f'},
		{k.general, 'g'}, {k.human, 'h'}, {k.printable, 'i'}, {k.month, 'M'},
		{k.numeric, 'n'}, {k.random, 'R'}, {k.version, 'V'},
	} {
		if o.set {
			b.WriteByte(o.c)
		}
	}
	return b.String()
}

// incompatible reports whether k has options that do not go together.
func (k *key) incompatible() bool {
	kinds := 0
	for _, b := range []bool{k.numeric, k.general, k.human, k.month, k.random || k.version} {
		if b {
			kinds++
		}
	}
	return kinds > 1 || (k.dictionary || k.printable) && (k.numeric || k.general || k.human || k.month)
}

// setOption sets the option of the letter c on k. b sets the blanks of the
// start when start is true, and of the end otherwise. It returns false
// for a letter that is not an option.
func (k *key) setOption(c byte, start bool) bool {
	switch c {
	case 'b':
		if start {
			k.skipsblanks = true
		} else {
			k.skipeblanks = true
		}
	case 'd':
		k.dictionary = true
	case 'f':
		k.translate = true
	case 'g':
		k.general = true
	case 'h':
		k.human = true
	case 'i':
		k.printable = true
	case 'M':
		k.month = true
	case 'n':
		k.numeric = true
	case 'R':
		k.random = true
	case 'r':
		k.reverse = true
	case 'V':
		k.version = true
	default:
		return false
	}
	return true
}

// keyError is an error in the value of -k: the text why and the value
// that it quotes.
type keyError struct {
	why, value string
}

func (e *keyError) Error() string {
	return e.text(false)
}

// text returns the message, with the value in the quotes of the locale.
// utf8 is true in a locale of UTF-8.
func (e *keyError) text(utf8 bool) string {
	return e.why + " " + applet.Quote(e.value, utf8)
}

// errorText returns the message of the error err, in the quotes of the
// locale of inv when it is an error of -k.
func errorText(inv *applet.Invocation, err error) string {
	var ke *keyError
	if errors.As(err, &ke) {
		return ke.text(inv.UTF8())
	}
	return err.Error()
}

// count reads the number at the start of s, as GNU sort reads a field or a
// character, and returns it with the rest of s. A number too large is the
// largest. It fails when s does not start with a digit.
func count(s, what string) (int, string, error) {
	i := 0
	v := 0
	for i < len(s) && '0' <= s[i] && s[i] <= '9' {
		d := int(s[i] - '0')
		if v > (math.MaxInt32-d)/10 {
			v = math.MaxInt32
		} else {
			v = v*10 + d
		}
		i++
	}
	if i == 0 {
		return 0, s, &keyError{what + ": invalid count at start of", s}
	}
	return v, s[i:], nil
}

// errSpec is the start of the message of a bad field.
func errSpec(why, spec string) error {
	return &keyError{why + ": invalid field specification", spec}
}

// parseKey reads the value spec of -k: F[.C][OPTS][,F[.C][OPTS]].
func parseKey(spec string) (*key, error) {
	k := &key{eword: -1}
	f, s, err := count(spec, "invalid number at field start")
	if err != nil {
		return nil, err
	}
	if f == 0 {
		return nil, errSpec("field number is zero", spec)
	}
	k.sword = f - 1
	if strings.HasPrefix(s, ".") {
		var c int
		c, s, err = count(s[1:], "invalid number after '.'")
		if err != nil {
			return nil, err
		}
		if c == 0 {
			return nil, errSpec("character offset is zero", spec)
		}
		k.schar = c - 1
	}
	for s != "" && s[0] != ',' {
		if !k.setOption(s[0], true) {
			return nil, errSpec("stray character in field spec", spec)
		}
		s = s[1:]
	}
	if s == "" {
		return k, nil
	}
	f, s, err = count(s[1:], "invalid number after ','")
	if err != nil {
		return nil, err
	}
	if f == 0 {
		return nil, errSpec("field number is zero", spec)
	}
	k.eword = f - 1
	if strings.HasPrefix(s, ".") {
		k.echar, s, err = count(s[1:], "invalid number after '.'")
		if err != nil {
			return nil, err
		}
	}
	for s != "" {
		if !k.setOption(s[0], false) {
			return nil, errSpec("stray character in field spec", spec)
		}
		s = s[1:]
	}
	return k, nil
}

// errNotOld is the error of an argument that is not an old key.
var errNotOld = errors.New("not an old key")

// isBlank reports whether c is a blank in the C locale.
func isBlank(c byte) bool {
	return c == ' ' || c == '\t'
}

// begin returns where the key k starts in line.
func (k *key) begin(line []byte, tab int) int {
	lim := len(line)
	p := 0
	if tab >= 0 {
		for n := k.sword; p < lim && n > 0; n-- {
			for p < lim && int(line[p]) != tab {
				p++
			}
			if p < lim {
				p++
			}
		}
	} else {
		for n := k.sword; p < lim && n > 0; n-- {
			for p < lim && isBlank(line[p]) {
				p++
			}
			for p < lim && !isBlank(line[p]) {
				p++
			}
		}
	}
	if k.skipsblanks {
		for p < lim && isBlank(line[p]) {
			p++
		}
	}
	return min(p+k.schar, lim)
}

// field returns the key k of line, which is empty when it ends before it
// starts.
func (k *key) field(line []byte, tab int) []byte {
	b, e := k.begin(line, tab), k.end(line, tab)
	return line[b:max(b, e)]
}

// end returns where the key k ends in line.
func (k *key) end(line []byte, tab int) int {
	lim := len(line)
	if k.eword < 0 {
		return lim
	}
	p := 0
	n := k.eword
	if k.echar == 0 {
		n++
	}
	if tab >= 0 {
		for ; p < lim && n > 0; n-- {
			for p < lim && int(line[p]) != tab {
				p++
			}
			if p < lim && (n > 1 || k.echar != 0) {
				p++
			}
		}
	} else {
		for ; p < lim && n > 0; n-- {
			for p < lim && isBlank(line[p]) {
				p++
			}
			for p < lim && !isBlank(line[p]) {
				p++
			}
		}
	}
	if k.echar != 0 {
		if k.skipeblanks {
			for p < lim && isBlank(line[p]) {
				p++
			}
		}
		p = min(p+k.echar, lim)
	}
	return p
}

// oldKey reads the old form +POS1 [-POS2] of a key at args[i], and returns
// the key and the number of arguments that it takes.
func oldKey(args []string, i int) (*key, int, error) {
	a := args[i]
	if len(a) < 2 || a[0] != '+' || a[1] < '0' || a[1] > '9' {
		return nil, 0, errNotOld
	}
	k := &key{eword: -1}
	f, s, _ := count(a[1:], "")
	k.sword = f
	if strings.HasPrefix(s, ".") {
		var c int
		var err error
		if c, s, err = count(s[1:], "invalid number after '.'"); err != nil {
			return nil, 0, err
		}
		k.schar = c
	}
	for ; s != ""; s = s[1:] {
		if !k.setOption(s[0], true) {
			return nil, 0, errSpec("stray character in field spec", a)
		}
	}
	used := 1
	if i+1 < len(args) {
		b := args[i+1]
		if len(b) >= 2 && b[0] == '-' && b[1] >= '0' && b[1] <= '9' {
			used = 2
			f, s, _ := count(b[1:], "")
			k.eword = f
			if strings.HasPrefix(s, ".") {
				var err error
				if k.echar, s, err = count(s[1:], "invalid number after '.'"); err != nil {
					return nil, 0, err
				}
			}
			// -F is the end of field F, from 1, and -F.C with C > 0 is
			// C characters into field F+1.
			if k.echar == 0 {
				k.eword--
			}
			for ; s != ""; s = s[1:] {
				if !k.setOption(s[0], false) {
					return nil, 0, errSpec("stray character in field spec", b)
				}
			}
		}
	}
	return k, used, nil
}
