package interp

// This file follows help.def of bash: help, and --help of a builtin, with
// the texts of GNU bash (D38). The texts are under the GPL. git does not
// keep them, and only a build with the tag gnubash holds them, in
// gnu_texts.go, which internal/cmd/gnutexts writes. A shell gives them
// when Config.BashHelp is true and the build holds them. Otherwise help
// gives the short texts of hail, in builtin_help.go.

import (
	"slices"
	"strconv"
	"strings"

	"github.com/xo/hail/pattern"
)

// gnuTopic is the help of one builtin or keyword of bash, as the table of
// bash holds it: the synopsis, which bash calls the short doc, and the
// lines of the long text.
type gnuTopic struct {
	name, synopsis string
	doc            []string
}

// gnuHelpSet holds the texts of the help of GNU bash.
type gnuHelpSet struct {
	// header is what help with no argument prints between the line of the
	// version and the list of the topics.
	header string
	// matching is what help prints before patterns of a glob, for one
	// pattern and for more.
	matching [2]string
	// copyright and license are the lines at the end of help -m.
	copyright, license string
	// topics are the topics in the order of the table of bash.
	topics []gnuTopic
}

// gnuHelp holds the texts of GNU bash, in a build with the tag gnubash, and
// is nil in any other build.
var gnuHelp *gnuHelpSet

// gnuIndent is BASE_INDENT of help.def, the indent of the long text.
const gnuIndent = "    "

// gnuTexts returns the texts of GNU bash when the shell gives them, and
// nil otherwise.
func (s *Shell) gnuTexts() *gnuHelpSet {
	if !s.bashHelp || gnuHelp == nil {
		return nil
	}
	if names := s.loadedNames(); len(names) > 0 {
		return gnuHelp.withLoaded(names)
	}
	return gnuHelp
}

// withLoaded returns a copy of g that holds the topics of the loadable
// builtins names too, in the order of the names, as bash sorts the table
// of the builtins when it loads one.
func (g *gnuHelpSet) withLoaded(names []string) *gnuHelpSet {
	c := *g
	c.topics = slices.Clone(g.topics)
	for _, name := range names {
		l := loadables[name]
		t := gnuTopic{name: name, synopsis: l.synopsis, doc: l.doc}
		i, _ := slices.BinarySearchFunc(c.topics, name, func(t gnuTopic, name string) int {
			return strings.Compare(t.name, name)
		})
		c.topics = slices.Insert(c.topics, i, t)
	}
	return &c
}

// topic returns the topic of the builtin name, or nil.
func (g *gnuHelpSet) topic(name string) *gnuTopic {
	for i := range g.topics {
		if g.topics[i].name == name {
			return &g.topics[i]
		}
	}
	return nil
}

// builtinHelp returns what --help of the builtin name writes, as
// builtin_help of bash does: the synopsis, then the long text.
func (g *gnuHelpSet) builtinHelp(name string) string {
	t := g.topic(name)
	if t == nil {
		return ""
	}
	return name + ": " + t.synopsis + "\n" + longDoc(t)
}

// longDoc returns the long text of t, as show_longdoc of bash prints it.
func longDoc(t *gnuTopic) string {
	var b strings.Builder
	for _, line := range t.doc {
		b.WriteString(gnuIndent + line + "\n")
	}
	return b.String()
}

// gnuHelpBuiltin is help with the texts of GNU bash, as help_builtin of
// bash is.
func (s *Shell) gnuHelpBuiltin(g *gnuHelpSet, flags map[byte]bool, patterns []string) (int, error) {
	var b strings.Builder
	if len(patterns) == 0 {
		b.WriteString(ShellVersion())
		b.WriteString(g.header)
		s.gnuList(&b, g)
		return s.writeOutUnchecked("help", b.String())
	}
	if gnuGlob(patterns[0]) {
		lead := g.matching[0]
		if len(patterns) > 1 {
			lead = g.matching[1]
		}
		b.WriteString(lead + strings.Join(patterns, ", ") + "'\n\n")
	}
	found := false
	last := ""
	for _, pat := range patterns {
		last = pat
		for pass := 1; pass < 3; pass++ {
			this := false
			for i := range g.topics {
				t := &g.topics[i]
				var m bool
				if pass == 1 {
					m = pat == t.name || pattern.Match(pat, t.name, pattern.ExtGlob)
				} else {
					m = strings.HasPrefix(t.name, pat)
				}
				if !m {
					continue
				}
				this, found = true, true
				switch {
				case flags['d']:
					first := ""
					if len(t.doc) > 0 {
						first = t.doc[0]
					}
					b.WriteString(t.name + " - " + first + "\n")
				case flags['m']:
					b.WriteString(gnuManPage(g, t))
				default:
					b.WriteString(t.name + ": " + t.synopsis + "\n")
					if !flags['s'] {
						b.WriteString(longDoc(t))
					}
				}
			}
			if pass == 1 && this {
				break
			}
		}
	}
	if !found {
		if st, err := s.writeOut("help", b.String()); st != 0 || err != nil {
			return st, err
		}
		s.errorf("help: no help topics match `%s'.  Try `help help' or `man -k %s' or `info %s'.", last, last, last)
		return 1, nil
	}
	return s.writeOut("help", b.String())
}

// gnuGlob reports whether pat holds a special character of a glob, as
// glob_pattern_p of bash does. bash reads the forms of extglob here
// whether extglob is on or not.
func gnuGlob(pat string) bool {
	open := false
	for i := 0; i < len(pat); i++ {
		switch pat[i] {
		case '?', '*':
			return true
		case '[':
			open = true
		case ']':
			if open {
				return true
			}
		case '+', '@', '!':
			if i+1 < len(pat) && pat[i+1] == '(' {
				return true
			}
		case '\\':
			if i+1 == len(pat) {
				return false
			}
			i++
		}
	}
	return false
}

// gnuManPage returns the help of t in the form of a manual page, as
// show_manpage of bash does for help -m.
func gnuManPage(g *gnuHelpSet, t *gnuTopic) string {
	var b strings.Builder
	first := ""
	if len(t.doc) > 0 {
		first = t.doc[0]
	}
	b.WriteString("NAME\n" + gnuIndent + t.name + " - " + first + "\n\n")
	b.WriteString("SYNOPSIS\n" + gnuIndent + t.synopsis + "\n\n")
	b.WriteString("DESCRIPTION\n" + longDoc(t) + "\n")
	b.WriteString("SEE ALSO\n" + gnuIndent + "bash(1)\n\n")
	b.WriteString("IMPLEMENTATION\n" + gnuIndent + ShellVersion())
	b.WriteString(gnuIndent + g.copyright + "\n" + gnuIndent + g.license + "\n")
	return b.String()
}

// gnuColumns returns the width of the terminal for help, as
// default_columns of bash does: $COLUMNS, or 80.
func (s *Shell) gnuColumns() int {
	if v, ok := s.vars.get("COLUMNS"); ok {
		if n := leadingInt(v); n > 0 {
			return n
		}
	}
	return 80
}

// leadingInt reads the number at the start of v, as atoi does, and returns
// 0 when there is none.
func leadingInt(v string) int {
	v = strings.TrimLeft(v, " \t\n")
	end := 0
	if end < len(v) && (v[end] == '-' || v[end] == '+') {
		end++
	}
	for end < len(v) && v[end] >= '0' && v[end] <= '9' {
		end++
	}
	n, _ := strconv.Atoi(v[:end])
	return n
}

// gnuList writes the synopses of the topics in two columns, as
// show_builtin_command_help of bash does. A "*" marks a builtin that
// enable -n turned off.
func (s *Shell) gnuList(b *strings.Builder, g *gnuHelpSet) {
	width := s.gnuColumns() / 2
	width = min(width, 128)
	if width <= 3 {
		width = 40
	}
	n := len(g.topics)
	height := (n + 1) / 2
	wide := s.utf8Locale()
	mark := func(i int) string {
		if s.disabled[g.topics[i].name] {
			return "*"
		}
		return " "
	}
	for i := range height {
		last := i<<1 >= n || i+height >= n
		first := g.topics[i].synopsis
		if wide {
			text, cols := wideCell(first, width, 0)
			b.WriteString(mark(i) + text)
			if last {
				b.WriteString("\n")
				continue
			}
			b.WriteString(strings.Repeat(" ", max(0, width-cols)))
			text, _ = wideCell(g.topics[i+height].synopsis, width, 1)
			b.WriteString(mark(i+height) + text + "\n")
			continue
		}
		text := narrowCell(first, width-3)
		b.WriteString(mark(i) + text)
		if last {
			b.WriteString("\n")
			continue
		}
		b.WriteString(strings.Repeat(" ", max(0, width-1-len(text))))
		b.WriteString(mark(i+height) + narrowCell(g.topics[i+height].synopsis, width-4) + "\n")
	}
}

// narrowCell returns doc as dispcolumn of bash shows it in a column: when
// it holds keep characters or more, its first keep characters and ">".
func narrowCell(doc string, keep int) string {
	if keep < 0 {
		keep = 0
	}
	if len(doc) >= keep {
		return doc[:keep] + ">"
	}
	return doc
}

// wideCell returns doc as wdispcolumn of bash shows it in a column of
// width, in a locale of multibyte characters, and the number of columns
// that bash counts for it with its mark. second is 1 for the second
// column, where bash cuts one character more.
func wideCell(doc string, width, second int) (string, int) {
	r := []rune(doc)
	slen := len(r)
	if slen >= width {
		slen = width - 2
	}
	n := min(len(r), slen+1)
	cell := make([]rune, n)
	for j, c := range r[:n] {
		if c == '\n' || c == '\t' {
			c = ' '
		}
		cell[j] = c
	}
	chars := min(slen, width-2)
	cols := chars + 1
	if cols >= width-2 {
		keep := max(0, chars-1-second)
		return string(cell[:min(keep, len(cell))]) + ">", cols
	}
	return string(cell), cols
}
