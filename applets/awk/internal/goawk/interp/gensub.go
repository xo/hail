package interp

// hail: this file is not part of GoAWK. It holds gensub of GNU awk.

import (
	"fmt"
	"math"
	"strings"
)

// gensub returns target with the matches of regex replaced by repl, as
// gensub of GNU awk does. how is "g" or "G" for every match, or the number
// of the one match to replace. In repl, & and \0 are the match, \1 to \9 are
// its groups, and a backslash before any other character gives that
// character.
func (p *interp) gensub(regex, repl string, how value, target string) (string, error) {
	re, err := p.compileRegex(regex)
	if err != nil {
		return "", err
	}
	nth := 0 // every match
	if s := p.toString(how); s == "" || (s[0] != 'g' && s[0] != 'G') {
		// A number too large for an int is past every match.
		switch n := how.num(); {
		case n >= math.MaxInt32:
			nth = math.MaxInt32
		case n >= 1:
			nth = int(n)
		default:
			p.warn(fmt.Sprintf("gensub: third argument `%s' treated as 1", s))
			nth = 1
		}
	}
	matches := re.FindAllStringSubmatchIndex(target, -1)
	if nth > len(matches) {
		return target, nil
	}
	if nth > 0 {
		matches = matches[nth-1 : nth]
	}
	var b strings.Builder
	last := 0
	for _, m := range matches {
		b.WriteString(target[last:m[0]])
		expand(&b, repl, target, m)
		last = m[1]
	}
	b.WriteString(target[last:])
	return b.String(), nil
}

// expand writes repl for the match m of s to b.
func expand(b *strings.Builder, repl, s string, m []int) {
	group := func(n int) {
		if 2*n+1 < len(m) && m[2*n] >= 0 {
			b.WriteString(s[m[2*n]:m[2*n+1]])
		}
	}
	for i := 0; i < len(repl); i++ {
		switch c := repl[i]; {
		case c == '&':
			group(0)
		case c == '\\' && i+1 < len(repl):
			i++
			switch d := repl[i]; {
			case d >= '0' && d <= '9':
				group(int(d - '0'))
			default:
				b.WriteByte(d)
			}
		default:
			b.WriteByte(c)
		}
	}
}

// warn writes the warning message of a builtin function of GNU awk, through
// Config.Warning, with the line of the call.
func (p *interp) warn(message string) {
	if p.warning == nil {
		fmt.Fprintf(p.errorOutput, "warning: %s\n", message)
		return
	}
	p.warning(p.program.Compiled.Line(p.warnCode, p.warnIP), message)
}
