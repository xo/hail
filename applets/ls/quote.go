package ls

import "github.com/xo/hail/applets/internal/quotestyle"

// style is a quoting style of the names that ls prints.
type style = quotestyle.Style

// The quoting styles, in the order of the words of --quoting-style.
const (
	styleLiteral           = quotestyle.Literal
	styleShell             = quotestyle.Shell
	styleShellAlways       = quotestyle.ShellAlways
	styleShellEscape       = quotestyle.ShellEscape
	styleShellEscapeAlways = quotestyle.ShellEscapeAlways
	styleC                 = quotestyle.C
	styleCMaybe            = quotestyle.CMaybe
	styleEscape            = quotestyle.Escape
	styleLocale            = quotestyle.Locale
	styleCLocale           = quotestyle.CLocale
)

// styleWords are the words of --quoting-style and QUOTING_STYLE.
var styleWords = quotestyle.Words

// quoter quotes the names that ls prints.
type quoter = quotestyle.Quoter

// quoted reports whether the name t, as a style wrote it, starts with a
// quote that the style added.
func quoted(name, t string) bool {
	return quotestyle.Quoted(name, t)
}
