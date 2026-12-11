package icdiff

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// colorCodes holds the codes of the colors that --color-map names.
var colorCodes = map[string]string{
	"black":        "0;30",
	"black_bold":   "1;30",
	"blue":         "0;34",
	"blue_bold":    "1;34",
	"cyan":         "0;36",
	"cyan_bold":    "1;36",
	"green":        "0;32",
	"green_bold":   "1;32",
	"magenta":      "0;35",
	"magenta_bold": "1;35",
	"none":         "",
	"red":          "0;31",
	"red_bold":     "1;31",
	"white":        "0;37",
	"white_bold":   "1;37",
	"yellow":       "0;33",
	"yellow_bold":  "1;33",
}

// categories holds the parts of the output that --color-map colors, in
// order.
var categories = []string{"add", "change", "description", "line-numbers", "meta", "permissions", "separator", "subtract"}

// palette holds the code of the color of each category.
type palette map[string]string

// defaultPalette returns the colors of icdiff, without bold for add,
// change and subtract when noBold is true.
func defaultPalette(noBold bool) palette {
	p := palette{
		"add":          "green_bold",
		"change":       "yellow_bold",
		"description":  "blue",
		"line-numbers": "white",
		"meta":         "magenta",
		"permissions":  "yellow",
		"separator":    "blue",
		"subtract":     "red_bold",
	}
	if noBold {
		p["add"], p["change"], p["subtract"] = "green", "yellow", "red"
	}
	for k, v := range p {
		p[k] = colorCodes[v]
	}
	return p
}

// errMap is a color map that has an item with no colon.
type errMap struct {
	item string
}

func (e *errMap) Error() string {
	return fmt.Sprintf("--color-map: %q has no colon", e.item)
}

// applyMap sets the colors of the color map m, as in
// "add:red,separator:blue". It returns the message of icdiff for a
// category or a color that it does not know, or an *errMap.
func (p palette) applyMap(m string) (string, error) {
	if m == "" {
		return "", nil
	}
	for item := range strings.SplitSeq(m, ",") {
		cat, color, ok := strings.Cut(item, ":")
		if !ok {
			return "", &errMap{item: item}
		}
		if !slices.Contains(categories, cat) {
			return fmt.Sprintf("Invalid category '%s' in '--color-map=\"%s\"'.  Valid categories are: %s.", cat, m, strings.Join(categories, ", ")), nil
		}
		code, ok := colorCodes[color]
		if !ok {
			var names []string
			for _, n := range slices.Sorted(mapsKeys(colorCodes)) {
				names = append(names, paint(colorCodes[n], n))
			}
			return fmt.Sprintf("Invalid color '%s' in '--color-map=\"%s\"'.  Valid colors are: %s.", color, m, strings.Join(names, ", ")), nil
		}
		p[cat] = code
	}
	return "", nil
}

// mapsKeys returns the keys of m.
func mapsKeys(m map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// paint returns s in the color of the code code.
func paint(code, s string) string {
	return "\x1b[" + code + "m" + s + "\x1b[m"
}

// renderer writes the rows of one pair of files.
type renderer struct {
	colors palette
	// width is the width of each side, without the space between them.
	width int
	// wrap is the most columns of text on a row, or 0 for no limit.
	wrap      int
	truncate  bool
	numbers   bool
	highlight bool
	allSpaces bool
	noSpaces  bool
}

// columns returns the width of the text r on a terminal, as icdiff counts
// it to break a line: a mark takes no column, a carriage return two, and
// a wide character two.
func columns(r rune) int {
	switch {
	case r == markStart || r == markEnd:
		return 0
	case r == '\r' || isWide(r):
		return 2
	}
	return 1
}

// split breaks the side text into rows of at most r.wrap columns. A mark
// that a break cuts ends on the first row and starts again on the next.
// With -t, only the first row is kept.
func (r *renderer) split(text []rune) [][]rune {
	var rows [][]rune
	// A width below 0 never ends without -t, and the caller refuses it.
	for n := 0; n < 1<<20; n++ {
		// icdiff counts a change as three marks, and so counts a byte
		// 0x01 of the input as one column here (W133).
		total := 0
		for _, c := range text {
			switch c {
			case markStart:
				total -= 2
			case markEnd:
				total++
			default:
				total += columns(c)
			}
		}
		if r.wrap == 0 || total <= r.wrap {
			return append(rows, text)
		}
		var mark rune
		i, w := 0, 0
		for w < r.wrap && i < len(text) {
			switch text[i] {
			case markStart:
				if i+1 < len(text) {
					mark = text[i+1]
				}
				i += 2
			case markEnd:
				mark = 0
				i++
			default:
				w += columns(text[i])
				i++
			}
		}
		i = min(i, len(text))
		first := slices.Clone(text[:i])
		rest := text[i:]
		if mark != 0 {
			first = append(first, markEnd)
			rest = append([]rune{markStart, mark}, rest...)
		}
		rows = append(rows, first)
		if r.truncate {
			return rows
		}
		text = rest
	}
	return rows
}

// keyColor returns the color of the mark key.
func (r *renderer) keyColor(key rune) string {
	switch key {
	case keyAdd:
		return r.colors["add"]
	case keySub:
		return r.colors["subtract"]
	}
	return r.colors["change"]
}

// codes returns the start of a change of the key key, and the start of
// the same color in reverse video, without bold and with it. The start of
// the color none is a reset.
func (r *renderer) codes(key rune) (start, reverse, reverseBold, fg string) {
	code := r.keyColor(key)
	if code == "" {
		return "\x1b[m", "", "", ""
	}
	bold, fg, _ := strings.Cut(code, ";")
	reverse = "\x1b[7;" + fg + "m"
	reverseBold = reverse
	if bold == "1" {
		reverseBold = "\x1b[7;1;" + fg + "m"
	}
	return "\x1b[" + code + "m", reverse, reverseBold, fg
}

// render returns the row text of a side in color, and the same text
// without its colors, from which sideRows counts its width.
//
// icdiff colors a row in steps, and the applet takes the same steps
// (W133). The marks of a change become the color codes, and a byte 0x01
// of the input also ends a change. A tab becomes a space. A carriage
// return at the end of a change shows as \r, and elsewhere it goes. With
// --show-all-spaces, each space from the start of a change to the next
// reset shows in reverse video. Otherwise a change that starts with white
// space up to the next escape sequence shows in reverse video, or in the
// plain color with --show-no-spaces. With -H, each change shows in
// reverse video as it is.
func (r *renderer) render(text []rune) (string, string) {
	var b, plain strings.Builder
	// starts holds the places in b of the starts of changes, and keys
	// their keys.
	var starts []int
	var keys []rune
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == markStart && i+1 < len(text):
			i++
			start, _, reverseBold, _ := r.codes(text[i])
			if r.highlight && reverseBold != "" {
				start = reverseBold
			}
			starts = append(starts, b.Len())
			keys = append(keys, text[i])
			b.WriteString(start)
		case c == markStart:
		case c == markEnd:
			b.WriteString("\x1b[m")
		case c == '\r':
			if i+1 < len(text) && text[i+1] == markEnd {
				b.WriteString(`\r`)
				plain.WriteString(`\r`)
			}
		case c == '\t':
			b.WriteByte(' ')
			plain.WriteByte(' ')
		default:
			b.WriteRune(c)
			plain.WriteRune(c)
		}
	}
	s := b.String()
	if r.highlight || len(starts) == 0 {
		return s, plain.String()
	}
	var out strings.Builder
	at := 0
	for k, p := range starts {
		start, reverse, reverseBold, fg := r.codes(keys[k])
		if reverse == "" {
			continue
		}
		out.WriteString(s[at:p])
		at = p + len(start)
		rest := s[at:]
		if r.allSpaces {
			end := strings.Index(rest, "\x1b[m")
			if end < 0 {
				end = len(rest)
			}
			if k+1 < len(starts) {
				end = min(end, starts[k+1]-at)
			}
			out.WriteString(start)
			out.WriteString(strings.ReplaceAll(rest[:end], " ", "\x1b[m"+reverseBold+" \x1b[m"+start))
			at += end
			continue
		}
		n := 0
		for n < len(rest) {
			c, size := utf8.DecodeRuneInString(rest[n:])
			if !isSpace(c) {
				break
			}
			n += size
		}
		switch {
		case n == 0 || !strings.HasPrefix(rest[n:], "\x1b["):
			out.WriteString(start)
		case r.noSpaces:
			out.WriteString("\x1b[0;" + fg + "m")
		default:
			out.WriteString(reverse)
		}
	}
	out.WriteString(s[at:])
	return out.String(), plain.String()
}

// visible returns the columns of the text s on a terminal, without its
// escape sequences. A sequence runs from ESC [ to the next m, or to the
// end of s.
func visible(s string) int {
	n := 0
	for i := 0; i < len(s); {
		if strings.HasPrefix(s[i:], "\x1b[") {
			k := strings.IndexByte(s[i:], 'm')
			if k < 0 {
				return n
			}
			i += k + 1
			continue
		}
		c, size := utf8.DecodeRuneInString(s[i:])
		if isWide(c) {
			n += 2
		} else {
			n++
		}
		i += size
	}
	return n
}

// pad returns s with spaces after it, to the width r.width+1, when its
// width is w.
func (r *renderer) pad(s string, w int) string {
	if n := r.width + 1 - w; n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

// number returns the number n of a line, right aligned in 8 columns, and
// a space, and the width of that text.
func (r *renderer) number(n int) (string, int) {
	s := strconv.Itoa(n)
	lead := max(8-len(s), 0)
	return strings.Repeat(" ", lead) + paint(r.colors["line-numbers"], s) + " ", lead + len(s) + 1
}

// sideRows returns the rows of a side, each colored and padded.
func (r *renderer) sideRows(s side) []string {
	if s.num == 0 {
		return []string{r.pad("", 0)}
	}
	var out []string
	for k, t := range r.split(s.text) {
		text, plain := r.render(t)
		// icdiff drops the white space at the end of the text, but not
		// the space after the number of the line, and then counts the
		// width of the text without its escape sequences (W133).
		for text != "" {
			c, size := utf8.DecodeLastRuneInString(text)
			if !isSpace(c) {
				break
			}
			text = text[:len(text)-size]
			_, size = utf8.DecodeLastRuneInString(plain)
			plain = plain[:len(plain)-size]
		}
		w := visible(plain)
		if r.numbers && k == 0 {
			num, nw := r.number(s.num)
			text, w = num+text, w+nw
		}
		out = append(out, r.pad(text, w))
	}
	return out
}

// write writes the rows rows to b.
func (r *renderer) write(b *strings.Builder, rows []row) {
	for _, x := range rows {
		if x.sep {
			sep := r.pad(paint(r.colors["separator"], "---"), 3)
			b.WriteString(sep + " " + sep + "\n")
			continue
		}
		left, right := r.sideRows(x.from), r.sideRows(x.to)
		for k := range max(len(left), len(right)) {
			l, rt := r.pad("", 0), r.pad("", 0)
			if k < len(left) {
				l = left[k]
			}
			if k < len(right) {
				rt = right[k]
			}
			b.WriteString(l + " " + rt + "\n")
		}
	}
}

// header returns the row of the labels.
func (r *renderer) header(a, b string) string {
	return r.pad(paint(r.colors["description"], a), visible(a)) + " " + r.pad(paint(r.colors["description"], b), visible(b)) + "\n"
}
