// Package hyperlink writes the links of a terminal to files, for ls and lsfd.
package hyperlink

import "strings"

// End is the end of the text of a link.
const End = "\x1b]8;;\x1b\\"

// File returns the start of a link to the file with the absolute path path on
// the machine host. Every byte that is not plain in an address is there as %HH,
// so that a name cannot end the link.
func File(host, path string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.WriteString("\x1b]8;;file://")
	for _, s := range [...]string{host, path} {
		for i := 0; i < len(s); i++ {
			switch c := s[i]; {
			case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
				c == '-', c == '.', c == '_', c == '~', c == '/':
				b.WriteByte(c)
			default:
				b.WriteByte('%')
				b.WriteByte(hex[c>>4])
				b.WriteByte(hex[c&15])
			}
		}
	}
	b.WriteString("\x1b\\")
	return b.String()
}
