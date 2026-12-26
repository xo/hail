package gosed

// This file has the functionality for substitution and translation.
// They are the most complicated functions, so I didn't want
// to mix them in with the other instructions in instructions.go.

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xo/hail/regex"
)

// ------------------------------------------------------------------
// -  SUBSTITUTION  -------------------------------------------------
// ------------------------------------------------------------------
type substitute struct {
	pattern     *regex.Regexp // the pattern to match, or nil for the last one used
	replacement []part        // the template for replacements
	which       int           // which pattern to replace
	pflag       bool          // do we print upon replacement?
	gflag       bool          // do we replace every match after 'which'?
	write       instruction   // the flag w, or nil
	eflag       bool          // do we run the pattern space as a command?
	pfirst      bool          // does p come before e, to print before it runs?
}

func (s *substitute) run(svm *vm) (err error) {
	svm.ip++

	re := svm.e.use(s.pattern)
	if re == nil {
		return svm.e.noRegex()
	}
	if s.pattern == nil {
		if re, err = svm.e.withGroups(re); err != nil {
			return err
		}
	}

	// perform the search
	n := -1
	if !s.gflag {
		n = s.which + 1
	}
	matches, err := re.FindAll(svm.pat, n)
	if err != nil {
		return err
	}
	if svm.e.debug && len(matches) > 0 {
		debugRegisters(svm, svm.pat, matches[0])
	}

	// filter to the matches we want to replace
	var end int = len(matches)
	if s.which < end {
		if !s.gflag {
			end = s.which + 1
		}
	} else {
		// the matches we want weren't found
		return
	}
	matches = matches[s.which:end]

	// perform the replacement
	svm.pat = subst_replaceAll(svm.pat, s, matches)
	svm.modified = true

	// print before the command runs, for p before e
	if s.pflag && s.eflag && s.pfirst {
		if err = cmd_print(svm); err != nil {
			return err
		}
		svm.ip--
	}

	// run the pattern space as a command
	if s.eflag {
		if err = execPattern(svm); err != nil {
			return err
		}
	}

	// print if requested
	if s.pflag && !(s.eflag && s.pfirst) {
		err = cmd_print(svm)
		svm.ip-- // roll back ip from the print command
		if err != nil {
			return err
		}
	}

	// write to the file of the flag w
	if s.write != nil {
		err = s.write(svm)
		svm.ip-- // roll back ip from the write command
	}

	return
}

func subst_replaceAll(src string, subst *substitute, indexes [][]int) string {
	var b strings.Builder
	endpt := 0 // where we left off in the src string
	for _, idx := range indexes {
		b.WriteString(src[endpt:idx[0]])
		expand(&b, subst.replacement, src, idx)
		endpt = idx[1]
	}
	b.WriteString(src[endpt:])
	return b.String()
}

// The kinds of a part of a replacement.
const (
	partText  = iota // the text of the part
	partGroup        // the group n of the match, or the whole match for 0
	partCase         // a change of case: one of \L, \U, \l, \u and \E in text
)

// part is one part of a replacement.
type part struct {
	kind int
	text string
	n    int
}

// parseReplacement reads the replacement s of the command s, as GNU sed
// reads it: & is the match, \1 to \9 are its groups, \L and \U turn what
// follows into lower and upper case up to \E, and \l and \u turn the next
// character. A backslash before a newline, the delimiter delim, & or a
// backslash gives that character. \n, \t and the like give their control
// characters, and \cX, \dNNN, \oNNN and \xHH give their characters, which
// stand for themselves. groups is the number of groups of the expression,
// or -1 when it is not known. Without cases, as under --posix, \L, \U, \l,
// \u and \E stand for their letters.
func parseReplacement(s string, delim rune, groups int, cases bool) ([]part, error) {
	var parts []part
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			parts = append(parts, part{kind: partText, text: text.String()})
			text.Reset()
		}
	}
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case c == '&':
			flush()
			parts = append(parts, part{kind: partGroup})
		case c != '\\' || i+1 == len(rs):
			text.WriteRune(c)
		default:
			i++
			next := rs[i]
			switch {
			case next >= '0' && next <= '9':
				n := int(next - '0')
				if groups >= 0 && n > groups {
					return nil, fmt.Errorf("invalid reference \\%d on 's' command's RHS", n)
				}
				flush()
				parts = append(parts, part{kind: partGroup, n: n})
			case cases && (next == 'L' || next == 'U' || next == 'l' || next == 'u' || next == 'E'):
				flush()
				parts = append(parts, part{kind: partCase, text: string(next)})
			case next == delim || next == '\n' || next == '&' || next == '\\':
				text.WriteRune(next)
			case next == 'c':
				// \c gives a control character, and a backslash at the
				// end. A backslash before the delimiter or a backslash
				// after it stands for that character.
				if i+1 == len(rs) {
					text.WriteByte('\\')
					break
				}
				i++
				c := rs[i]
				if c == '\\' && i+1 < len(rs) && (rs[i+1] == delim || rs[i+1] == '\\') {
					i++
					c = rs[i]
				}
				v, _ := escapeValue("c" + string(c))
				text.WriteByte(v)
			default:
				// a character from \d, \o or \x stands for itself,
				// even when it is & or a backslash
				if v, n := escapeValue(string(rs[i:min(i+4, len(rs))])); n > 0 {
					text.WriteByte(v)
					i += n - 1
					break
				}
				text.WriteRune(unescape(next))
			}
		}
	}
	flush()
	return parts, nil
}

// expand writes the replacement parts for the match idx in src to b.
func expand(b *strings.Builder, parts []part, src string, idx []int) {
	// mode is 'L', 'U' or 0, and once is 'l', 'u' or 0
	var mode, once rune
	write := func(s string) {
		if mode == 0 && once == 0 {
			b.WriteString(s)
			return
		}
		for _, r := range s {
			switch {
			case once == 'l':
				r = unicode.ToLower(r)
			case once == 'u':
				r = unicode.ToUpper(r)
			case mode == 'L':
				r = unicode.ToLower(r)
			case mode == 'U':
				r = unicode.ToUpper(r)
			}
			once = 0
			b.WriteRune(r)
		}
	}
	for _, p := range parts {
		switch p.kind {
		case partText:
			write(p.text)
		case partGroup:
			if 2*p.n+1 < len(idx) && idx[2*p.n] >= 0 {
				write(src[idx[2*p.n]:idx[2*p.n+1]])
			}
		case partCase:
			switch c := rune(p.text[0]); c {
			case 'L', 'U':
				mode, once = c, 0
			case 'E':
				mode, once = 0, 0
			default:
				once = c
			}
		}
	}
}

// newSubstitution returns the command s of the token tok, with the
// delimiter delim.
func newSubstitution(e *Engine, tok *token, delim rune) (instruction, error) {
	pattern, replacement, mods, wfile := tok.args[0], tok.args[1], tok.args[2], tok.args[4]
	var flags []rune
	var err error

	command := &substitute{}
	var numbers []rune

	for _, char := range mods {
		switch char {
		case 'p':
			command.pflag = true
			command.pfirst = !command.eflag
		case 'e':
			command.eflag = true
		case 'g':
			command.gflag = true
		case 'I', 'i', 'M', 'm':
			flags = append(flags, char)
		case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
			numbers = append(numbers, char)
		default:
			err = fmt.Errorf("Bad regexp modifier <%v>", char)
		}
		if err != nil {
			return nil, err
		}
	}

	if len(numbers) > 0 {
		command.which, _ = strconv.Atoi(string(numbers))
		if command.which > 0 {
			command.which--
		} else {
			return nil, fmt.Errorf("Bad number %d on substitution", command.which)
		}
	}

	if wfile != "" {
		if command.write, err = cmd_newWriter(e, wfile, false); err != nil {
			return nil, err
		}
	}

	command.pattern, err = e.compile(pattern, delim, string(flags), tok.ext, tok.mode)
	if err != nil {
		return nil, err
	}
	groups := -1
	if command.pattern != nil {
		groups = command.pattern.NumSubexp()
	}
	command.replacement, err = parseReplacement(replacement, delim, groups, tok.mode != modeBasic)
	if err != nil {
		return nil, err
	}

	return command.run, nil
}

// ------------------------------------------------------------------
// -  TRANSLATION  --------------------------------------------------
// ------------------------------------------------------------------
func newTranslation(pattern string, replacement string) (instruction, error) {
	rc1 := utf8.RuneCountInString(pattern)
	rc2 := utf8.RuneCountInString(replacement)
	if rc1 != rc2 {
		return nil, fmt.Errorf("Translation 'y' pattern and replacement must be equal length")
	}

	// fill out repls array with alternating patterns and their replacements
	var repls = make([]string, rc1+rc2)
	idx := 0
	for _, ch := range pattern {
		repls[idx] = string(ch)
		idx += 2
	}
	idx = 1
	for _, ch := range replacement {
		repls[idx] = string(ch)
		idx += 2
	}

	stringReplacer := strings.NewReplacer(repls...)

	// now return a custom-made instruction for this translation:
	return func(svm *vm) error {
		svm.pat = stringReplacer.Replace(svm.pat)
		svm.ip++
		return nil
	}, nil
}
