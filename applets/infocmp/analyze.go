package infocmp

import (
	"strconv"
	"strings"

	"github.com/xo/terminfo"
)

// sequence is a control sequence, or a parameter of one, and its name.
type sequence struct{ from, to string }

// sequences holds the control sequences that many terminals know.
var sequences = [...]sequence{
	{"\x1bc", "RIS"},
	{"\x1b7", "SC"},
	{"\x1b8", "RC"},
	{"\x1b[r", "RSR"},
	{"\x1b[m", "SGR0"},
	{"\x1b[2J", "ED2"},
	{"\x1b(0", "ISO DEC G0"},
	{"\x1b(A", "ISO UK G0"},
	{"\x1b(B", "ISO US G0"},
	{"\x1b)0", "ISO DEC G1"},
	{"\x1b)A", "ISO UK G1"},
	{"\x1b)B", "ISO US G1"},
	{"\x1b=", "DECPAM"},
	{"\x1b>", "DECPNM"},
	{"\x1b<", "DECANSI"},
	{"\x1b[!p", "DECSTR"},
	{"\x1b F", "S7C1T"},
}

// modes holds the modes of ECMA-48, and private those of DEC.
var (
	modes   = [...]sequence{{"2", "AM"}, {"4", "IRM"}, {"12", "SRM"}, {"20", "LNM"}}
	private = [...]sequence{
		{"1", "CKM"}, {"2", "ANM"}, {"3", "COLM"}, {"4", "SCLM"}, {"5", "SCNM"}, {"6", "OM"}, {"7", "AWM"}, {"8", "ARM"},
	}
)

// highlights holds the attributes of text.
var highlights = [...]sequence{
	{"0", "NORMAL"}, {"1", "+BOLD"}, {"2", "+DIM"}, {"3", "+ITALIC"}, {"4", "+UNDERLINE"}, {"5", "+BLINK"},
	{"6", "+FASTBLINK"}, {"7", "+REVERSE"}, {"8", "+INVISIBLE"}, {"9", "+DELETED"}, {"10", "MAIN-FONT"},
	{"11", "ALT-FONT-1"}, {"12", "ALT-FONT-2"}, {"13", "ALT-FONT-3"}, {"14", "ALT-FONT-4"}, {"15", "ALT-FONT-5"},
	{"16", "ALT-FONT-6"}, {"17", "ALT-FONT-7"}, {"18", "ALT-FONT-1"}, {"19", "ALT-FONT-1"}, {"20", "FRAKTUR"},
	{"21", "DOUBLEUNDER"}, {"22", "-DIM"}, {"23", "-ITALIC"}, {"24", "-UNDERLINE"}, {"25", "-BLINK"},
	{"26", "-FASTBLINK"}, {"27", "-REVERSE"}, {"28", "-INVISIBLE"}, {"29", "-DELETED"},
}

// analyzed holds the strings that -i shows.
var analyzed = [...]int{
	terminfo.Init1string, terminfo.Init2string, terminfo.Init3string,
	terminfo.Reset1string, terminfo.Reset2string, terminfo.Reset3string,
	terminfo.EnterCaMode, terminfo.ExitCaMode, terminfo.KeypadXmit, terminfo.KeypadLocal,
}

// analyze returns the strings of e that start and reset the terminal, with the
// names of the sequences in them.
func (f *format) analyze(e *entry) string {
	var b strings.Builder
	for _, i := range analyzed {
		if !e.strs[i].ok() {
			continue
		}
		b.WriteString(terminfo.StringCapNameShort(i) + ": ")
		for s := e.strs[i].s; s != ""; {
			name, used := e.recognize(i, s)
			if name == "" {
				b.WriteString(f.expand(s[:1]))
				s = s[1:]
				continue
			}
			b.WriteString("{" + name + "}")
			s = s[min(max(used, 1), len(s)):]
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// recognize returns the name of the sequence at the start of s, which is a part
// of the string capability own, and the number of its bytes.
func (e *entry) recognize(own int, s string) (string, int) {
	if name, used := e.other(own, s); name != "" {
		return name, used
	}
	csi := 0
	switch {
	case strings.HasPrefix(s, "\x1b["):
		csi = 2
	case s[0] == 0x9b:
		csi = 1
	}
	for _, q := range sequences {
		if csi == 0 && strings.HasPrefix(s, q.from) {
			return q.to, len(q.from)
		}
		if rest, ok := strings.CutPrefix(q.from, "\x1b["); ok && csi == 2 && strings.HasPrefix(s[csi:], rest) {
			return q.to, csi + len(rest)
		}
	}
	if csi == 0 {
		return "", 0
	}
	body := s[csi:]
	mark, table, prefix := "", modes[:], "ECMA"
	if strings.HasPrefix(body, "?") {
		mark, table, prefix = "?", private[:], "DEC"
	}
	params := body[len(mark):]
	params = params[:len(params)-len(strings.TrimLeft(params, "0123456789;"))]
	next := byte(0)
	if n := len(mark) + len(params); n < len(body) {
		next = body[n]
	}
	used := csi + len(mark) + len(params) + 1
	switch {
	case params != "" && (next == 'h' || next == 'l'):
		sign := "+"
		if next == 'l' {
			sign = "-"
		}
		if names := lookup(table, params); names != "" {
			return prefix + sign + names, used
		}
	case mark == "" && next == 'm':
		if params == "" {
			return "SGR:" + highlights[0].to, used
		}
		if names := lookup(highlights[:], params); names != "" {
			return "SGR:" + names, used
		}
	}
	lines := strconv.Itoa(e.nums[terminfo.Lines])
	for _, q := range []sequence{{"r", "RSR"}, {"1;" + lines + "r", "RSR"}, {lines + ";1H", "LL"}, {lines + "H", "LL"}} {
		if strings.HasPrefix(body, q.from) {
			return q.to, csi + len(q.from)
		}
	}
	return "", 0
}

// other returns the name of another string of e at the start of s, which is a
// part of the string own.
func (e *entry) other(own int, s string) (string, int) {
	starts := func(name string) bool { return strings.HasPrefix(name, "is") || strings.HasPrefix(name, "rs") }
	for i, v := range e.strs[:terminfo.CapCountString] {
		name := terminfo.StringCapNameShort(i)
		if strings.HasPrefix(name, "kf") || !v.ok() || v.s == "" || i == own {
			continue
		}
		if stripPads(v.s) != stripPads(s[:min(len(v.s), len(s))]) {
			continue
		}
		// Two equal strings would each stand for the other one.
		if own < i && (starts(name) || starts(terminfo.StringCapNameShort(own))) {
			continue
		}
		return name, len(v.s)
	}
	return "", 0
}

// lookup returns the names of the parameters params, which have ";" between
// them.
func lookup(table []sequence, params string) string {
	var names []string
	for p := range strings.SplitSeq(params, ";") {
		if p == "" {
			continue
		}
		for _, q := range table {
			if q.from == p {
				p = q.to
				break
			}
		}
		names = append(names, p)
	}
	return strings.Join(names, ";")
}
