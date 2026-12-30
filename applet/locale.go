package applet

import (
	"io/fs"
	"strings"

	"github.com/xo/hail/internal/numeric"
)

// hail gives two locales: C, and a UTF-8 locale. It reads the name of the
// locale of each category from the environment, as setlocale(LC_ALL, "")
// of glibc does, and takes any name that names UTF-8, such as C.UTF-8 or
// en_US.utf8, as the UTF-8 locale, and any other name as C.
//
// The signs in a number are the exception. There hail follows the language and
// the country of the locale too, when the system has it. See Numbers.

// The categories of a locale, as the names of their variables.
const (
	LCCtype    = "LC_CTYPE"
	LCCollate  = "LC_COLLATE"
	LCMessages = "LC_MESSAGES"
	LCMonetary = "LC_MONETARY"
	LCNumeric  = "LC_NUMERIC"
	LCTime     = "LC_TIME"
)

// Locale returns the name of the locale of the category category, such as
// LCCtype, from the environment of inv: LC_ALL, then the variable of the
// category, then LANG. An empty variable counts as unset. It returns ""
// for the C locale, when none of them is set.
func (inv *Invocation) Locale(category string) string {
	for _, name := range []string{"LC_ALL", category, "LANG"} {
		if v := inv.Env.Get(name); v != "" {
			return v
		}
	}
	return ""
}

// LocaleUTF8 reports whether the locale of the category category is the
// UTF-8 locale: whether its name names the character set UTF-8.
func (inv *Invocation) LocaleUTF8(category string) bool {
	v := strings.ToLower(inv.Locale(category))
	return strings.Contains(v, "utf-8") || strings.Contains(v, "utf8")
}

// Numbers returns the signs that the locale of LC_NUMERIC writes in a number
// (D132). An applet asks it once, and only where its reference follows
// LC_NUMERIC.
func (inv *Invocation) Numbers() numeric.Locale {
	return numeric.Find(inv.Env.Get, func(name string) (fs.File, error) { return inv.Open(name) })
}
