package applet

// QuoteAlways returns the name s quoted as [QuoteFile] quotes it, but in
// quotes even when a shell reads it as it is, as the GNU programs quote a
// name in some messages: "head: cannot open 'x' for reading". This is the
// style shell-always of gnulib.
func QuoteAlways(s string, utf8 bool) string {
	q := QuoteFile(s, utf8)
	if q == s {
		return "'" + s + "'"
	}
	return q
}

// QuoteAlways returns the name s quoted for a message in the locale of inv.
// See [QuoteAlways].
func (inv *Invocation) QuoteAlways(s string) string {
	return QuoteAlways(s, inv.UTF8())
}
