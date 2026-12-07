package hexdump

import (
	"fmt"
	"strconv"
	"strings"
)

// The kinds of a print unit, after the format of FreeBSD hexdump, which
// util-linux also follows.
const (
	kText    = iota // text alone
	kAddress        // %_a: the offset of the next byte
	kChar           // %c
	kC              // %_c: a character or an escape
	kP              // %_p: a printable character or a dot
	kU              // %_u: a character or the name of a control character
	kInt            // %d and %i
	kUint           // %o, %u, %x and %X
	kFloat          // %e, %E, %f, %g and %G
	kStr            // %s
)

// pr is a print unit: some text with at most one conversion.
type pr struct {
	kind int
	// pre and post are the text before and after the conversion.
	pre, post string
	// flags, width, prec and verb are the parts of the conversion, as
	// "%-08.3x" gives "-0", "8", "3" and 'x'. prec is -1 when not given.
	flags string
	width int
	prec  int
	verb  byte
	// bcnt is the number of bytes that the conversion reads.
	bcnt int
	// radix is d, o or x for an address.
	radix byte
	// nospace cuts the last space of post on the last iteration.
	nospace bool
}

// fu is a format unit: an iteration count, a byte count and a format.
type fu struct {
	reps    int
	repsSet bool
	bcnt    int
	fmt     string
	prs     []*pr
	// end is true for a unit with %_A, which prints once at the end.
	end bool
}

// fstr is the format string of one -e: a list of format units.
type fstr struct {
	fus []*fu
}

// parseFormat parses the format string s of -e. It returns the message
// of a bad format.
func parseFormat(s string) (*fstr, string) {
	f := &fstr{}
	p := s
	for {
		p = strings.TrimLeft(p, " \t\n")
		if p == "" {
			break
		}
		u := &fu{reps: 1, bcnt: 0}
		start := p
		if p[0] >= '0' && p[0] <= '9' {
			i := 0
			for i < len(p) && p[i] >= '0' && p[i] <= '9' {
				i++
			}
			u.reps, _ = strconv.Atoi(p[:i])
			u.repsSet = true
			p = strings.TrimLeft(p[i:], " \t")
			if p == "" || p[0] != '/' && p[0] != '"' {
				return nil, fmt.Sprintf("bad format {%s}", s)
			}
		}
		if p != "" && p[0] == '/' {
			p = strings.TrimLeft(p[1:], " \t")
			i := 0
			for i < len(p) && p[i] >= '0' && p[i] <= '9' {
				i++
			}
			if i == 0 {
				return nil, fmt.Sprintf("bad format {%s}", s)
			}
			u.bcnt, _ = strconv.Atoi(p[:i])
			p = strings.TrimLeft(p[i:], " \t")
		}
		if p == "" || p[0] != '"' {
			return nil, fmt.Sprintf("bad format {%s}", s)
		}
		end := strings.IndexByte(p[1:], '"')
		if end < 0 {
			return nil, fmt.Sprintf("bad format {%s}", s)
		}
		u.fmt = unescape(p[1 : 1+end])
		p = p[end+2:]
		_ = start
		f.fus = append(f.fus, u)
	}
	return f, ""
}

// unescape replaces the escapes of C in a format with their characters.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' || i+1 == len(s) {
			b.WriteByte(c)
			continue
		}
		i++
		switch s[i] {
		case '0':
			b.WriteByte(0)
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'v':
			b.WriteByte('\v')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// size returns the number of bytes that the format string f reads.
func (f *fstr) size() int {
	n := 0
	for _, u := range f.fus {
		if u.bcnt > 0 {
			n += u.reps * u.bcnt
			continue
		}
		for _, p := range u.prs {
			n += u.reps * p.bcnt
		}
	}
	return n
}

// rewrite splits each format unit of f into print units. It returns the
// message of a bad conversion.
func (f *fstr) rewrite() string {
	for _, u := range f.fus {
		rest := u.fmt
		convs := 0
		for {
			p := &pr{prec: -1}
			i := strings.IndexByte(rest, '%')
			for i >= 0 && i+1 < len(rest) && rest[i+1] == '%' {
				j := strings.IndexByte(rest[i+2:], '%')
				if j < 0 {
					i = -1
				} else {
					i = i + 2 + j
				}
			}
			if i < 0 || i+1 >= len(rest) {
				p.kind, p.pre = kText, strings.ReplaceAll(rest, "%%", "%")
				if rest != "" || len(u.prs) == 0 {
					u.prs = append(u.prs, p)
				}
				break
			}
			p.pre = strings.ReplaceAll(rest[:i], "%%", "%")
			j := i + 1
			for j < len(rest) && strings.IndexByte("-+ #0", rest[j]) >= 0 {
				j++
			}
			p.flags = rest[i+1 : j]
			k := j
			for k < len(rest) && rest[k] >= '0' && rest[k] <= '9' {
				k++
			}
			p.width, _ = strconv.Atoi(rest[j:k])
			if k < len(rest) && rest[k] == '.' {
				k++
				m := k
				for k < len(rest) && rest[k] >= '0' && rest[k] <= '9' {
					k++
				}
				p.prec, _ = strconv.Atoi(rest[m:k])
			}
			if k >= len(rest) {
				return "bad conversion character %" + rest[i+1:]
			}
			conv := rest[k]
			k++
			convs++
			if convs > 1 && u.bcnt > 0 {
				return "byte count with multiple conversion characters"
			}
			switch conv {
			case 'c':
				p.kind, p.bcnt, p.verb = kChar, 1, 'c'
				if u.bcnt > 1 {
					return "bad byte count for conversion character c"
				}
			case 'd', 'i':
				p.kind, p.verb = kInt, 'd'
				p.bcnt = intCount(u.bcnt)
				if p.bcnt == 0 {
					return fmt.Sprintf("bad byte count for conversion character %c", conv)
				}
			case 'o', 'u', 'x', 'X':
				p.kind, p.verb = kUint, conv
				p.bcnt = intCount(u.bcnt)
				if p.bcnt == 0 {
					return fmt.Sprintf("bad byte count for conversion character %c", conv)
				}
			case 'e', 'E', 'f', 'g', 'G':
				p.kind, p.verb = kFloat, conv
				switch u.bcnt {
				case 0:
					p.bcnt = 8
				case 4, 8:
					p.bcnt = u.bcnt
				default:
					return fmt.Sprintf("bad byte count for conversion character %c", conv)
				}
			case 's':
				p.kind, p.verb = kStr, 's'
				switch {
				case u.bcnt > 0:
					p.bcnt = u.bcnt
				case p.prec >= 0:
					p.bcnt = p.prec
				default:
					return "%s requires a precision or a byte count"
				}
			case '_':
				if k >= len(rest) {
					return "bad conversion character %_"
				}
				c2 := rest[k]
				k++
				switch c2 {
				case 'a', 'A':
					if k >= len(rest) || strings.IndexByte("dox", rest[k]) < 0 {
						return "bad conversion character %_" + string(c2)
					}
					p.kind, p.radix = kAddress, rest[k]
					k++
					if c2 == 'A' {
						u.end = true
					}
				case 'c', 'p', 'u':
					if u.bcnt > 1 {
						return "bad byte count for conversion character _" + string(c2)
					}
					p.bcnt = 1
					p.kind = map[byte]int{'c': kC, 'p': kP, 'u': kU}[c2]
				default:
					return "bad conversion character %_" + string(c2)
				}
			default:
				return "bad conversion character %" + string(conv)
			}
			// The text after the conversion, up to the next conversion,
			// belongs to this unit.
			next := strings.IndexByte(rest[k:], '%')
			for next >= 0 && k+next+1 < len(rest) && rest[k+next+1] == '%' {
				j := strings.IndexByte(rest[k+next+2:], '%')
				if j < 0 {
					next = -1
				} else {
					next = next + 2 + j
				}
			}
			if next < 0 {
				p.post = strings.ReplaceAll(rest[k:], "%%", "%")
				rest = ""
			} else {
				p.post = strings.ReplaceAll(rest[k:k+next], "%%", "%")
				rest = rest[k+next:]
			}
			u.prs = append(u.prs, p)
			if rest == "" {
				break
			}
		}
	}
	return ""
}

// intCount returns the byte count of an integer conversion for the byte
// count bcnt of its unit, or 0 when bcnt does not fit.
func intCount(bcnt int) int {
	switch bcnt {
	case 0:
		return 4
	case 1, 2, 4, 8:
		return bcnt
	}
	return 0
}

// finish fixes the iterations of the format strings for the block size
// block, as FreeBSD hexdump does: the last unit of a string that reads
// data and has no iteration count repeats to fill the block, and the last
// iteration of a unit drops the last space of its text.
func finish(all []*fstr, block int) {
	for _, f := range all {
		total := f.size()
		if total == 0 {
			continue
		}
		var last *fu
		for _, u := range f.fus {
			if unitSize(u) > 0 {
				last = u
			}
		}
		if total != block && last != nil && !last.repsSet {
			per := unitSize(last) / last.reps
			last.reps += (block - total) / per
		}
		for _, u := range f.fus {
			if u.reps > 1 && len(u.prs) > 0 {
				p := u.prs[len(u.prs)-1]
				text := p.post
				if p.kind == kText {
					text = p.pre
				}
				if strings.HasSuffix(text, " ") || strings.HasSuffix(text, "\t") || strings.HasSuffix(text, "\n") {
					p.nospace = true
				}
			}
		}
	}
}

// unitSize returns the number of bytes that the unit u reads.
func unitSize(u *fu) int {
	if u.bcnt > 0 {
		return u.reps * u.bcnt
	}
	n := 0
	for _, p := range u.prs {
		n += p.bcnt
	}
	return u.reps * n
}
