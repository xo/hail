package icdiff

import (
	"strings"
	"unicode"

	"github.com/xo/hail/applet"
)

// usageLine is the first line of the help and of an error of the options.
const usageLine = "Usage: icdiff [options] left_file right_file\n"

// description is the text of the help under the usage line.
const description = "Show differences between files in a two column view."

// helpEntry is one option in the help: its names, as the help shows them,
// and its text.
type helpEntry struct {
	names, text string
}

// helpEntries holds the options in the order of the help of icdiff 2.0.10,
// without --encoding and --output-encoding (W133).
var helpEntries = []helpEntry{
	{"--version", "show program's version number and exit"},
	{"-h, --help", "show this help message and exit"},
	{"--cols=COLS", "specify the width of the screen. Autodetection is Unix only"},
	{"-E MATCHER, --exclude-lines=MATCHER", "Do not diff lines that match this regex. Not compatible with the 'line-numbers' option"},
	{"--head=HEAD", "consider only the first N lines of each file"},
	{"-H, --highlight", "color by changing the background color instead of the foreground color.  Very fast, ugly, displays all changes"},
	{"-L LABELS, --label=LABELS", "override file labels with arbitrary tags. Use twice, one for each file. You may include the formatting strings '{path}' and '{basename}'"},
	{"-N, --line-numbers", "generate output with line numbers. Not compatible with the 'exclude-lines' option."},
	{"--no-bold", "use non-bold colors; recommended for solarized"},
	{"--no-headers", "don't label the left and right sides with their file names"},
	{"-r, --recursive", "recursively compare subdirectories"},
	{"-s, --report-identical-files", "report when two files are the same"},
	{"--show-all-spaces", "color all non-matching whitespace including that which is not needed for drawing the eye to changes.  Slow, ugly, displays all changes"},
	{"--show-no-spaces", "don't color whitespace-only changes"},
	{"--tabsize=TABSIZE", "tab stop spacing"},
	{"-t, --truncate", "truncate long lines instead of wrapping them"},
	{"-u, --patch", "generate patch. This is always true, and only exists for compatibility"},
	{"-U NUM, --unified=NUM, --numlines=NUM", "how many lines of context to print; can't be combined with --whole-file"},
	{"-W, --whole-file", "show the whole file instead of just changed lines and context"},
	{"-P, --permissions", "compare the file permissions as well as the content of the file"},
	{"--strip-trailing-cr", "strip any trailing carriage return at the end of an input line"},
	{"--color-map=COLOR_MAP", "choose which colors are used for which items. Default is --color-map='add:green_bold,change:yellow_bold,description:blue,line-numbers:white,meta:magenta,permissions:yellow,separator:blue,subtract:red_bold'.  You don't have to override all of them: '--color-map=separator:white,description:cyan"},
	{"--is-git-diff", "Show the real file name when displaying git-diff result"},
	{"-x PAT, --exclude=PAT", "exclude files that match PAT"},
}

// helpText returns the help, wrapped to the width that the variable
// COLUMNS gives, or else the width of the terminal on the standard output,
// or else 80. The help keeps 2 columns free at the right.
func helpText(cols int) string {
	width := cols - 2
	position := min(24, max(width-20, 4))
	longest := 0
	for _, e := range helpEntries {
		longest = max(longest, len(e.names)+2)
	}
	position = min(position, longest+2)
	textWidth := max(width-position, 11)
	var b strings.Builder
	b.WriteString(usageLine)
	b.WriteString("\n")
	for _, l := range wrap(description, max(width, 11)) {
		b.WriteString(l + "\n")
	}
	b.WriteString("\nOptions:\n")
	for _, e := range helpEntries {
		names := "  " + e.names
		first := 0
		if len(names) > position-2 {
			b.WriteString(names + "\n")
			first = position
		} else {
			b.WriteString(names + strings.Repeat(" ", position-len(names)))
		}
		for i, l := range wrap(e.text, textWidth) {
			if i > 0 || first > 0 {
				b.WriteString(strings.Repeat(" ", position))
			}
			b.WriteString(l + "\n")
		}
	}
	return b.String()
}

// helpColumns returns the width of the help: the number in COLUMNS, or 80
// when COLUMNS is not a number. icdiff does not ask the terminal, and it
// takes a number of 0 or less (W133).
func helpColumns(inv *applet.Invocation) int {
	if n, err := parseInt(inv.Env.Get("COLUMNS")); err == nil {
		return max(n, -1<<20)
	}
	return 80
}

// wrap breaks the text s into lines of at most width characters, on
// spaces and after the hyphens of compound words. A word longer than a
// line is cut, after a hyphen where one fits, as the help of icdiff is
// wrapped (W133).
func wrap(s string, width int) []string {
	chunks := split(s)
	var lines []string
	for len(chunks) > 0 {
		if len(lines) > 0 && isBlank(chunks[0]) {
			chunks = chunks[1:]
		}
		var line []string
		n := 0
		for len(chunks) > 0 && n+len(chunks[0]) <= width {
			line = append(line, chunks[0])
			n += len(chunks[0])
			chunks = chunks[1:]
		}
		if len(chunks) > 0 && len(chunks[0]) > width {
			left := width - n
			if width < 1 {
				left = 1
			}
			c := chunks[0]
			end := left
			if k := strings.LastIndex(c[:left], "-"); k > 0 && strings.Trim(c[:k], "-") != "" {
				end = k + 1
			}
			line = append(line, c[:end])
			chunks[0] = c[end:]
		}
		if k := len(line) - 1; k >= 0 && isBlank(line[k]) {
			line = line[:k]
		}
		if len(line) > 0 {
			lines = append(lines, strings.Join(line, ""))
		}
	}
	return lines
}

// isBlank reports whether the chunk c is a run of spaces.
func isBlank(c string) bool {
	return strings.Trim(c, " ") == ""
}

// split cuts the text s into chunks: runs of spaces, and words. A word
// breaks after a hyphen between two letters of a compound word, and
// before a run of two hyphens or more after a letter or a mark.
func split(s string) []string {
	var chunks []string
	r := []rune(s)
	start := 0
	letter := func(k int) bool {
		return k >= 0 && k < len(r) && (unicode.IsLetter(r[k]) || r[k] == '_')
	}
	word := func(k int) bool {
		return k >= 0 && k < len(r) && (unicode.IsLetter(r[k]) || unicode.IsDigit(r[k]) || r[k] == '_')
	}
	mark := func(k int) bool {
		return word(k) || (k >= 0 && k < len(r) && strings.ContainsRune("!\"'&.,?", r[k]))
	}
	dashes := func(k int) int {
		n := 0
		for k+n < len(r) && r[k+n] == '-' {
			n++
		}
		return n
	}
	for k := 0; k < len(r); {
		if r[k] == ' ' {
			for k < len(r) && r[k] == ' ' {
				k++
			}
			chunks = append(chunks, string(r[start:k]))
			start = k
			continue
		}
		// A run of two hyphens or more, after a mark and before a
		// letter, is a chunk of its own.
		if n := dashes(k); n >= 2 && mark(k-1) && word(k+n) {
			if k > start {
				chunks = append(chunks, string(r[start:k]))
			}
			chunks = append(chunks, string(r[k:k+n]))
			k += n
			start = k
			continue
		}
		k++
		if k == len(r) || r[k] == ' ' {
			chunks = append(chunks, string(r[start:k]))
			start = k
			continue
		}
		if r[k-1] == '-' && k-1 > start {
			before := letter(k-3) && letter(k-2) || letter(k-4) && k-3 >= start && r[k-3] == '-' && letter(k-2)
			after := letter(k) && (letter(k+1) || k+2 < len(r) && r[k+1] == '-' && letter(k+2))
			if before && after {
				chunks = append(chunks, string(r[start:k]))
				start = k
			}
		}
	}
	return chunks
}
