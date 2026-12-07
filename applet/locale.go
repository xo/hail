package applet

import "strings"

// hail gives two locales: C, and a UTF-8 locale. It reads the name of the
// locale of each category from the environment, as setlocale(LC_ALL, "")
// of glibc does, and takes any name that names UTF-8, such as C.UTF-8 or
// en_US.utf8, as the UTF-8 locale, and any other name as C.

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
