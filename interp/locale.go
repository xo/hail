package interp

// This file finds the characters of the locale of the shell. hail does not
// load locales. It reads the codeset in the name of the locale, as LC_ALL,
// LC_CTYPE and LANG give it, in that order: UTF-8, Big5, or bytes for any
// other. It does not look whether the system has the locale. bash warns
// when it cannot set a locale that the system lacks, and then uses the C
// locale. hail warns of nothing, and uses the codeset of the name.

import (
	"strings"

	"github.com/xo/hail/expand"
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
