// Package locale tells the C locale from every other one, for the programs
// whose texts change with it.
package locale

import "github.com/xo/hail/applet"

// Hard reports whether the locale of the category category is not the C
// locale, as hard_locale of gnulib does. C.UTF-8 is not the C locale. The
// name of a locale that the system does not have counts too, because hail
// has no list of them.
func Hard(inv *applet.Invocation, category string) bool {
	switch inv.Locale(category) {
	case "", "C", "POSIX":
		return false
	}
	return true
}
