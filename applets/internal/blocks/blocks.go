// Package blocks reads the block sizes of du, df and ls, and writes sizes in
// them, as the GNU programs do with --block-size, -h and --si. The rules
// come from what GNU coreutils 9.13 does in the C locale. No code of GNU is
// in it.
package blocks

import (
	"errors"
	"math"
	"math/big"
	"strconv"
	"strings"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/argmatch"
	"github.com/xo/hail/internal/numeric"
)

// Size is a block size: the unit that a program writes sizes in.
type Size struct {
	// Block is the number of bytes of a block. It is 1 for a human size.
	Block uint64
	// Human writes a size with a suffix of a power of Base, such as 1.5K.
	Human bool
	// Base is 1024, or 1000 for --si and a suffix such as KB.
	Base uint64
	// Suffix follows each size, as "K" does for --block-size=K.
	Suffix string
	// Group puts the digits of a size in groups, as --block-size="'1" asks.
	Group bool
	// Numbers holds the signs of the locale of numbers. See [Size.Localize].
	Numbers numeric.Locale
}

// Localize returns s with the signs of the locale of inv, for a program that
// writes sizes.
func (s Size) Localize(inv *applet.Invocation) Size {
	s.Numbers = inv.Numbers()
	return s
}

// ErrInvalid, ErrSuffix and ErrTooLarge are the errors of [Parse]. A
// program writes them as "invalid -B argument", "invalid suffix in -B
// argument" and "-B argument ... too large".
var (
	ErrInvalid  = errors.New("invalid block size")
	ErrSuffix   = errors.New("invalid suffix in block size")
	ErrTooLarge = errors.New("block size too large")
)

// prefixes are the letters of the powers of the base, from the first, as a
// size of Human writes them.
const prefixes = "KMGTPEZYRQ"

// letters are the letters of the powers of 1024 that a block size takes,
// from the first. A letter in lower case is also taken where lower holds
// it.
const (
	letters = "KMGTPEZY"
	lower   = "kmgt"
	// odd are the letters that GNU takes as the start of a suffix and
	// then refuses, so that e and 1e are the size 1 with a bad suffix.
	odd = "epyz"
)

// spaces are the bytes that isspace(3) takes in the C locale.
const spaces = " \t\n\v\f\r"

// Parse reads the block size s: "human-readable", "si", an abbreviation of
// one of them such as "h" or "s", or a number with an optional suffix, such
// as 1K, 1KiB or 1KB, with K, M, G, T, P, E, Z or Y. The number is read as
// strtoumax(3) reads it in base 0: after spaces and a +, as hexadecimal
// after 0x and octal after 0. A suffix without a number, such as K or MB,
// also follows each size. A leading ' asks to group the digits, as the locale
// does.
func Parse(s string) (Size, error) {
	sz, _, err := parse(s)
	return sz, err
}

// ParseEnv reads the block size s of a variable, such as DU_BLOCK_SIZE, as
// GNU reads it there. It differs from [Parse] where s is not valid: a
// number that is too large is the largest block size, and a number before
// a suffix that is not valid is the size, as 1 for 1x and 1024 for 1kx. It
// returns false when s gives no size, as for x, 0 and the empty string,
// and the program then takes its default size.
func ParseEnv(s string) (Size, bool) {
	sz, n, err := parse(s)
	switch {
	case err == nil:
		return sz, true
	case n != 0:
		return Size{Block: n, Base: 1024}, true
	}
	return Size{}, false
}

// parse reads the block size s, as [Parse] does. When s is not valid, it
// also returns the number that strtoumax and the suffix gave before the
// error, or 0 for none.
func parse(s string) (sz Size, n uint64, err error) {
	s, group := strings.CutPrefix(s, "'")
	if group {
		sz, n, err = parse(s)
		sz.Group = true
		return sz, n, err
	}
	if s == "" {
		return Size{}, 0, ErrInvalid
	}
	switch argmatch.Match(s, []string{"human-readable", "si"}, nil) {
	case 0:
		return Size{Block: 1, Human: true, Base: 1024}, 0, nil
	case 1:
		return Size{Block: 1, Human: true, Base: 1000}, 0, nil
	}
	if strings.HasPrefix(strings.TrimLeft(s, spaces), "-") {
		return Size{}, 0, ErrInvalid
	}
	v, suffix, over, digits := strtoumax(s)
	switch {
	case !digits:
		v = 1
	case v == 0 && !over:
		return Size{}, 0, ErrInvalid
	}
	if over {
		v = math.MaxUint64
	}
	base := uint64(1024)
	if suffix != "" {
		c := suffix[0]
		p := strings.IndexByte(letters, c)
		if p < 0 && strings.IndexByte(lower, c) >= 0 {
			p = strings.IndexByte(letters, upper(c))
		}
		if p < 0 {
			if !digits && strings.IndexByte(odd, c) < 0 {
				return Size{}, 0, ErrInvalid
			}
			return Size{}, v, ErrSuffix
		}
		rest := suffix[1:]
		switch {
		case strings.HasPrefix(rest, "iB"):
			rest = rest[2:]
		case strings.HasPrefix(rest, "B"):
			base, rest = 1000, rest[1:]
		}
		for range p + 1 {
			if v > math.MaxUint64/base {
				over, v = true, math.MaxUint64
				break
			}
			v *= base
		}
		if rest != "" {
			return Size{}, v, ErrSuffix
		}
	}
	switch {
	case over:
		return Size{}, math.MaxUint64, ErrTooLarge
	case v == 0:
		return Size{}, 0, ErrInvalid
	}
	sz = Size{Block: v, Base: base}
	if !digits && suffix != "" {
		sz.Suffix = suffix
		if base == 1000 && suffix[0] == 'K' {
			sz.Suffix = "k" + suffix[1:]
		}
	}
	return sz, v, nil
}

// strtoumax reads a number at the start of s as strtoumax(3) reads it in
// base 0. It returns the number, the rest of s after it, whether the
// number overflows, and whether s held a number. Without a number, rest is
// s.
func strtoumax(s string) (v uint64, rest string, over, ok bool) {
	i := 0
	for i < len(s) && strings.IndexByte(spaces, s[i]) >= 0 {
		i++
	}
	if i < len(s) && s[i] == '+' {
		i++
	}
	base := uint64(10)
	switch {
	case i+2 < len(s) && s[i] == '0' && (s[i+1] == 'x' || s[i+1] == 'X') && digit(s[i+2], 16) >= 0:
		base, i = 16, i+2
	case i < len(s) && s[i] == '0':
		base = 8
	}
	start := i
	for i < len(s) {
		d := digit(s[i], base)
		if d < 0 {
			break
		}
		if v > (math.MaxUint64-uint64(d))/base {
			over = true
		} else {
			v = v*base + uint64(d)
		}
		i++
	}
	if i == start {
		return 0, s, false, false
	}
	return v, s[i:], over, true
}

// digit returns the value of the digit c in base base, or -1.
func digit(c byte, base uint64) int {
	var d int
	switch {
	case c >= '0' && c <= '9':
		d = int(c - '0')
	case c >= 'a' && c <= 'f':
		d = int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		d = int(c-'A') + 10
	default:
		return -1
	}
	if uint64(d) >= base {
		return -1
	}
	return d
}

// upper returns the letter c in upper case.
func upper(c byte) byte {
	if c >= 'a' && c <= 'z' {
		return c - 'a' + 'A'
	}
	return c
}

// FromEnv returns the block size of the environment of inv for a program
// whose variable is name, such as DU_BLOCK_SIZE. The first of name,
// BLOCK_SIZE and BLOCKSIZE that is set gives the size, even when it is
// empty, and [ParseEnv] reads it. When none is set or the value gives no
// size, the size is 512 under POSIXLY_CORRECT and def otherwise.
func FromEnv(inv *applet.Invocation, name string, def uint64) Size {
	for _, v := range []string{name, "BLOCK_SIZE", "BLOCKSIZE"} {
		if s, ok := inv.Env.Lookup(v); ok {
			if sz, ok := ParseEnv(s); ok {
				return sz
			}
			break
		}
	}
	return Default(inv, def)
}

// Default returns the block size without a variable: 512 under
// POSIXLY_CORRECT and def otherwise.
func Default(inv *applet.Invocation, def uint64) Size {
	if _, ok := inv.Env.Lookup("POSIXLY_CORRECT"); ok {
		return Size{Block: 512, Base: 1024}
	}
	return Size{Block: def, Base: 1024}
}

// Format returns the size n, in bytes, in the block size s: the number of
// blocks that n fills, rounded up, or the human size.
func (s Size) Format(n uint64) string {
	if s.Human {
		return s.Numbers.Swap(Human(n, s.Base))
	}
	block := s.Block
	if block == 0 {
		block = 1
	}
	q := n / block
	if n%block != 0 {
		q++
	}
	text := strconv.FormatUint(q, 10)
	if s.Group {
		text = s.Numbers.Group(text)
	}
	return text + s.Suffix
}

// Human returns the size n, in bytes, with the suffix of a power of base,
// rounded up: one decimal below 10, as 1.5K, and none above, as 15K. A
// size below base has no suffix.
func Human(n, base uint64) string {
	if n < base {
		return strconv.FormatUint(n, 10)
	}
	p := -1
	// tenths is the size in tenths of the unit, rounded up.
	var whole, tenths uint64
	v := new(big.Int).SetUint64(n)
	unit := big.NewInt(1)
	b := new(big.Int).SetUint64(base)
	for {
		p++
		unit.Mul(unit, b)
		next := new(big.Int).Mul(unit, b)
		if v.Cmp(next) < 0 || p == len(prefixes)-1 {
			break
		}
	}
	for {
		q, r := new(big.Int).QuoRem(new(big.Int).Mul(v, big.NewInt(10)), unit, new(big.Int))
		tenths = q.Uint64()
		if r.Sign() != 0 {
			tenths++
		}
		whole = tenths / 10
		if tenths%10 != 0 {
			whole++
		}
		if tenths < 100 {
			break
		}
		if whole < base || p == len(prefixes)-1 {
			break
		}
		// The size rounds up to the next unit.
		p++
		unit.Mul(unit, b)
	}
	letter := string(prefixes[p])
	if base == 1000 && letter == "K" {
		letter = "k"
	}
	if tenths < 100 {
		return strconv.FormatUint(tenths/10, 10) + "." + strconv.FormatUint(tenths%10, 10) + letter
	}
	return strconv.FormatUint(whole, 10) + letter
}
