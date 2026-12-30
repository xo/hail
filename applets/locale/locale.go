// Package locale is the applet locale, which follows locale of the GNU C
// library 2.44 (D47, D51, W327). It writes the variables of the locale, and the
// values of its keywords.
//
// hail has two locales: C, and a UTF-8 locale that differs from C only in its
// character set. Each name that names UTF-8, such as de_DE.UTF-8, is the UTF-8
// locale, and each other name is C. Only the signs in a number come from the
// locale of the system (D132). The applet answers for what the applets and the
// builtins of hail do:
//
//   - -a lists C, C.utf8 and POSIX, and not the other locales of the system.
//   - A keyword has the value of the locale C, also for en_US.UTF-8, except for
//     the signs of LC_NUMERIC.
//   - A name that the system does not know gives no warning.
//   - The keywords that describe the tables of glibc, such as ctype-width, are
//     not there.
package locale

import (
	"bufio"
	"context"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/xo/hail/applet"
	"github.com/xo/hail/applets/internal/quotestyle"
	"github.com/xo/hail/internal/numeric"
	"github.com/xo/ox"
)

// Locale is the applet locale.
var Locale = &applet.Command{Name: "locale", Run: run}

// tryHelp is the line after a usage error.
const tryHelp = "Try `locale --help' or `locale --usage' for more information."

// The names of the character sets.
const (
	ascii   = "ANSI_X3.4-1968"
	utf8Set = "UTF-8"
)

// charmaps holds the character sets that -m lists.
const charmaps = ascii + "\n" + utf8Set + "\n"

// locales holds the locales that -a lists, in the order of their names.
const locales = "C\nC.utf8\nPOSIX\n"

// run runs locale.
func run(_ context.Context, inv *applet.Invocation) applet.Result {
	var all, maps, category, keyword bool
	args, res, ok := inv.Parse(applet.Spec{
		Usage:    "write the locale and the values of its keywords",
		Operands: "[NAME]...",
		Argp:     true,
		Hint:     tryHelp,
		Flags: ox.Flags().
			Bool("all-locales", "write the names of the locales", ox.Short("a"), ox.Bind(&all)).
			Bool("charmaps", "write the names of the character sets", ox.Short("m"), ox.Bind(&maps)).
			Bool("category-name", "write the category of each name", ox.Short("c"), ox.Bind(&category)).
			Bool("keyword-name", "write the name of each keyword", ox.Short("k"), ox.Bind(&keyword)).
			Bool("verbose", "do nothing, because hail knows no more about its locales", ox.Short("v")),
	})
	if !ok {
		return res
	}
	var err error
	switch {
	case all:
		_, err = io.WriteString(inv.Stdout, locales)
	case maps:
		_, err = io.WriteString(inv.Stdout, charmaps)
	case len(args) == 0:
		_, err = io.WriteString(inv.Stdout, variables(inv))
	default:
		return values(inv, args, category, keyword)
	}
	if err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// variables returns the lines of the variables, for a command line without a
// name. A value in double quotes comes from LC_ALL or from LANG.
func variables(inv *applet.Invocation) string {
	get := func(name string) string { return quotestyle.Terminal(inv, 1, inv.Env.Get(name)) }
	all, lang := get("LC_ALL"), get("LANG")
	var b strings.Builder
	b.WriteString("LANG=" + quoteWord(lang) + "\n")
	for _, c := range categories {
		if v := get(c.name); all == "" && v != "" {
			b.WriteString(c.name + "=" + quoteWord(v) + "\n")
			continue
		}
		v := all
		if v == "" {
			v = lang
		}
		if v == "" {
			v = "POSIX"
		}
		b.WriteString(c.name + `="` + escape(v, "\"$`\\") + "\"\n")
	}
	b.WriteString("LC_ALL=" + quoteWord(all) + "\n")
	return b.String()
}

// quoteWord returns s as a word of the shell.
func quoteWord(s string) string {
	return escape(s, "|&;<>()$`\\\"' \t\n*?[#~=%")
}

// escape puts a backslash before each character of s that is in special.
func escape(s, special string) string {
	var b strings.Builder
	for i := range len(s) {
		if strings.IndexByte(special, s[i]) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// values writes the values of the keywords and the categories names, up to the
// first name that is not known.
func values(inv *applet.Invocation, names []string, category, keyword bool) applet.Result {
	out := bufio.NewWriter(inv.Stdout)
	for _, name := range names {
		found := false
		for _, c := range categories {
			codeset := ascii
			if inv.LocaleUTF8(c.name) {
				codeset = utf8Set
			}
			for i, line := range c.keywords {
				k, value, _ := strings.Cut(line, "=")
				if c.name == "LC_NUMERIC" {
					value = numberValue(inv.Numbers(), k, value)
				}
				if name != c.name && name != k {
					continue
				}
				if category && (name == k || i == 0) {
					_, _ = out.WriteString(c.name + "\n")
				}
				found = true
				_, _ = out.WriteString(text(k, value, codeset, keyword) + "\n")
			}
		}
		if !found {
			if err := out.Flush(); err != nil {
				return inv.WriteError(err)
			}
			_, _ = io.WriteString(inv.Stderr, inv.Name()+": "+quotestyle.Message(inv, "unknown name \"%s\"", name)+"\n")
			return applet.Exit(1)
		}
	}
	if err := out.Flush(); err != nil {
		return inv.WriteError(err)
	}
	return applet.Exit(0)
}

// numberValue returns the value of the keyword k of LC_NUMERIC in the locale l.
// value is the one of the locale C.
func numberValue(l numeric.Locale, k, value string) string {
	switch {
	case k == "decimal_point":
		return `"` + l.Decimal() + `"`
	case k == "numeric-decimal-point-wc":
		return strconv.Itoa(codePoint(l.Decimal()))
	case l.Thousands == "":
		return value
	case k == "thousands_sep":
		return `"` + l.Thousands + `"`
	case k == "numeric-thousands-sep-wc":
		return strconv.Itoa(codePoint(l.Thousands))
	case k == "grouping":
		if l.Groups == "" {
			return "3"
		}
		sizes := make([]string, len(l.Groups))
		for i := range len(l.Groups) {
			sizes[i] = strconv.Itoa(int(l.Groups[i]))
		}
		return strings.Join(sizes, ";")
	}
	return value
}

// codePoint returns the first character of the sign s. A sign of a character set
// with one byte for each character is that byte, as in ISO 8859-1.
func codePoint(s string) int {
	if r, n := utf8.DecodeRuneInString(s); r != utf8.RuneError || n > 1 {
		return int(r)
	}
	return int(s[0])
}

// text returns the line of the keyword k. value is as in categories, and @ in
// it stands for the character set. Without keyword, the line has only the
// value, without quotes.
func text(k, value, codeset string, keyword bool) string {
	switch value {
	case `"@"`:
		value = `"` + codeset + `"`
	case "@max":
		value = "1"
		if codeset == utf8Set {
			value = "6"
		}
	}
	if keyword {
		return k + "=" + value
	}
	return strings.ReplaceAll(value, `"`, "")
}
