package interp

// This file finds the characters of the locale of the shell. hail does not
// load locales. It reads the codeset in the name of the locale, as LC_ALL,
// LC_CTYPE and LANG give it, in that order: UTF-8, Big5, or bytes for any
// other. It does not look whether the system has the locale. bash warns
// when it cannot set a locale that the system lacks, and then uses the C
// locale. hail warns of nothing, and uses the codeset of the name.
//
// The signs in a number are another matter. There a locale counts only when
// the system has it, as in bash (D132).

import (
	"cmp"
	"io/fs"
	"slices"
	"strings"

	"github.com/xo/hail/expand"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/hail/pattern"
	"github.com/xo/hail/syntax"
)

// localeName returns the locale of the characters of the shell: the first
// of LC_ALL, LC_CTYPE and LANG that is set and not empty.
func (s *Shell) localeName() string {
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if v, ok := s.vars.get(name); ok && v != "" {
			return v
		}
	}
	return ""
}

// big5Locale reports whether the locale of the shell uses Big5, as
// zh_TW.big5 and zh_TW.BIG5 do. Big5-HKSCS is not Big5.
func (s *Shell) big5Locale() bool {
	name := s.localeName()
	dot := strings.IndexByte(name, '.')
	if dot < 0 {
		return false
	}
	codeset := name[dot+1:]
	if at := strings.IndexByte(codeset, '@'); at >= 0 {
		codeset = codeset[:at]
	}
	// glibc compares codesets in lowercase, without "-" and "_".
	codeset = strings.Map(func(r rune) rune {
		if r == '-' || r == '_' {
			return -1
		}
		return r
	}, strings.ToLower(codeset))
	return codeset == "big5"
}

// charMode returns the mode of package pattern for the characters of the
// locale of the shell: UTF8 in a UTF-8 locale, Big5 in a Big5 locale, and
// 0, for bytes, otherwise.
func (s *Shell) charMode() pattern.Mode {
	switch {
	case s.utf8Locale():
		return pattern.UTF8
	case s.big5Locale():
		return pattern.Big5
	}
	return 0
}

// codeset returns the codeset of the locale for the escapes of ANSI-C
// quotes, echo -e and printf: Big5 in a Big5 locale, and nil, for UTF-8,
// otherwise.
func (s *Shell) codeset() *syntax.Codeset {
	if !s.big5Locale() {
		return nil
	}
	return expand.Big5Codeset
}

// numberState holds the signs of the locale of numbers. bash calls setlocale at
// each change of a variable of the locale, and keeps the locale that it has when
// the call fails. hail notes the changes, and reads the locales of the system
// only when a command needs the signs.
type numberState struct {
	locale numeric.Locale
	// changes are those since locale, the oldest first.
	changes []localeChange
	// env is the name of the locale of numbers in the environment of the
	// process. An empty LC_NUMERIC goes back to it in bash. bash writes that
	// environment again at a change of LC_ALL or LANG, and not at one of
	// LC_NUMERIC.
	env string
}

// localeChange is a change of the variable name. An empty name stands for the
// start of the shell.
type localeChange struct {
	name string
	// all, numbers and lang are the values of LC_ALL, LC_NUMERIC and LANG after
	// the change.
	all, numbers, lang string
	// env holds the values of the exported variables of the locale after the
	// change. The function setlocale of C reads them when bash gives it no name.
	env map[string]string
}

// maxLocaleChanges bounds the changes that the shell keeps. At this count it
// reads the locales, so that a loop cannot fill the memory.
const maxLocaleChanges = 16

// localeVars are the variables that setlocale reads.
var localeVars = append([]string{"LC_ALL", "LC_NUMERIC", "LANG", "LOCPATH"}, numeric.Categories()...)

// isLocaleVar reports whether a change of the variable name can change the
// locale of numbers.
func isLocaleVar(name string) bool {
	return name == "LC_ALL" || name == "LC_NUMERIC" || name == "LANG"
}

// localeStarted notes the locale of the environment.
func (s *Shell) localeStarted() {
	s.localeChanged("")
}

// localeRestored notes that the scope sc, which ends, no longer hides the
// variables of the locale around it.
func (s *Shell) localeRestored(sc *scope) {
	for _, name := range [...]string{"LC_NUMERIC", "LANG", "LC_ALL"} {
		if sc.vars[name] != nil {
			s.localeChanged(name)
		}
	}
}

// localeChanged notes a change of the variable name of the locale.
func (s *Shell) localeChanged(name string) {
	n := &s.numbers
	all, _ := s.vars.get("LC_ALL")
	switch {
	case all != "" && numeric.IsC(all) && (name == "" || name == "LC_ALL"):
		// No earlier change counts now.
		*n = numberState{env: n.env}
		return
	case all != "" && name != "" && name != "LC_ALL":
		return
	}
	c := localeChange{name: name, all: all}
	c.numbers, _ = s.vars.get("LC_NUMERIC")
	c.lang, _ = s.vars.get("LANG")
	if len(n.changes) == 0 && n.locale == (numeric.Locale{}) && numeric.IsC(n.env) &&
		numeric.IsC(all) && numeric.IsC(c.numbers) && numeric.IsC(c.lang) {
		// The locale was C, and stays C.
		return
	}
	c.env = make(map[string]string)
	for _, v := range localeVars {
		if value, _ := s.exportedScalar(v); value != "" {
			c.env[v] = value
		}
	}
	// A subshell can share the array of changes, so append makes a new one.
	n.changes = append(slices.Clip(n.changes), c)
	if len(n.changes) >= maxLocaleChanges {
		s.numberLocale()
	}
}

// numberLocale returns the signs of the locale of LC_NUMERIC, for the builtin
// printf, time, times and EPOCHREALTIME, which follow it as in bash.
func (s *Shell) numberLocale() numeric.Locale {
	n := &s.numbers
	for _, c := range n.changes {
		n.locale = s.changeLocale(n.locale, c)
		if c.name != "LC_NUMERIC" && c.all == "" || c.name == "" {
			n.env = cmp.Or(c.env["LC_ALL"], c.env["LC_NUMERIC"], c.env["LANG"])
		}
	}
	n.changes = nil
	return n.locale
}

// changeLocale returns the locale of numbers after the change c of a shell with
// the locale l, as bash 5.3 sets it.
func (s *Shell) changeLocale(l numeric.Locale, c localeChange) numeric.Locale {
	system := numeric.NewSystem(c.env["LOCPATH"], s.openToRead)
	numbers := cmp.Or(c.numbers, c.lang)
	var next numeric.Locale
	var ok bool
	switch {
	case c.all != "":
		next, ok = system.All(c.all)
	case c.name == "LC_NUMERIC":
		next, ok = system.Numbers(cmp.Or(numbers, s.numbers.env))
	default:
		if c.lang != "" {
			next, ok = system.All(c.lang)
		} else {
			next, ok = system.Environment(func(name string) string { return c.env[name] })
		}
		if ok {
			if n, found := system.Numbers(numbers); found {
				next = n
			}
		}
	}
	if !ok {
		return l
	}
	return next
}

// openToRead opens the file at path, which is absolute or relative to the
// directory of the shell, only to read it.
func (s *Shell) openToRead(path string) (fs.File, error) {
	fsys, name, err := s.resolve(path)
	if err != nil {
		return nil, err
	}
	return fsys.Open(name)
}
