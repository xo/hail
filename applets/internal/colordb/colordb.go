// Package colordb holds the database of colors of dircolors, which ls also
// reads to decide whether a terminal takes colors (D47). database.go holds
// the text, from GNU coreutils 9.12, under the notice at its top.
package colordb

import (
	"strings"

	"github.com/xo/hail/pattern"
)

// TermColors reports whether the terminal type term matches one of the
// TERM lines of [Database], as ls checks before it colors without
// LS_COLORS.
func TermColors(term string) bool {
	for line := range strings.Lines(Database) {
		pat, ok := strings.CutPrefix(strings.TrimSpace(line), "TERM ")
		if !ok {
			continue
		}
		if pattern.Match(strings.TrimSpace(pat), term, 0) {
			return true
		}
	}
	return false
}
