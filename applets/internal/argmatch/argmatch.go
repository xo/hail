// Package argmatch matches the value of a flag against a list of words, as
// the GNU programs match it with argmatch of gnulib: an exact word, or an
// abbreviation of one word, as in tee --output-error=warn-n. The rules come
// from what GNU coreutils 9.12 does. No code of GNU is in it.
package argmatch

import (
	"fmt"
	"strings"

	"github.com/xo/hail/applet"
)

// Match returns the index in words of the word that arg names: the word
// itself, or the only word that starts with arg. Two words with the same
// value in values, such as "never" and "no" of --color, count as one.
// values can be nil when no two words are the same. It returns -1 when no
// word matches and -2 when arg is an abbreviation of more than one.
func Match(arg string, words []string, values []int) int {
	found := -1
	for i, w := range words {
		switch {
		case w == arg:
			return i
		case !strings.HasPrefix(w, arg):
		case found == -1:
			found = i
		case found == -2:
			// Already ambiguous. A third word does not change that.
		case values == nil || values[found] != values[i]:
			found = -2
		}
	}
	return found
}

// Fail writes the error of a value arg of the flag flag that [Match]
// refused with the result res, and the list of the words, as the GNU
// programs write it:
//
//	tee: invalid argument 'x' for '--output-error'
//	Valid arguments are:
//	  - 'warn'
//
// It returns an [applet.Stop] with the status status and the line that
// points to --help.
func Fail(inv *applet.Invocation, status int, flag, arg string, res int, words []string, values []int) error {
	what := "invalid"
	if res == -2 {
		what = "ambiguous"
	}
	inv.Errorf("%s argument %s for %s", what, inv.Quote(arg), inv.Quote(flag))
	var b strings.Builder
	b.WriteString("Valid arguments are:")
	for i, w := range words {
		if i > 0 && values != nil && values[i] == values[i-1] {
			fmt.Fprintf(&b, ", %s", inv.Quote(w))
			continue
		}
		fmt.Fprintf(&b, "\n  - %s", inv.Quote(w))
	}
	b.WriteString("\n")
	_, _ = fmt.Fprint(inv.Stderr, b.String())
	return &applet.Stop{Status: status, Usage: true}
}

// HasValue reports whether args, the arguments after the name of the
// program, give the long flag name with an "=" and a value, which can be
// empty, as in --output-error=. A flag with an optional value gets "" from
// ox both for --output-error and for --output-error=, and GNU tells the
// two apart. Abbreviations of name count.
func HasValue(args []string, name string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}
		flag, _, eq := strings.Cut(a, "=")
		if eq && len(flag) > 2 && strings.HasPrefix("--"+name, flag) {
			return true
		}
	}
	return false
}
