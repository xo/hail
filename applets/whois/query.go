package whois

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/net/idna"
)

// normalize returns the object text in the form that a server gets. It
// removes the spaces at the end, and changes only the last word: it removes
// the dots at its end, writes a name of IDN in the form of ASCII, and
// writes letters in lower case, as the reference does. A handle that starts
// with "!" stays as it is. utf8Locale is true in a locale of UTF-8. In the
// C locale the bytes of a name have no meaning, so they stay.
func normalize(text string, utf8Locale bool) string {
	text = strings.TrimRight(text, " ")
	i := strings.LastIndexByte(text, ' ') + 1
	word := text[i:]
	if word == "" || word[0] == '!' {
		return text
	}
	if t := strings.TrimRight(word, "."); t != "" {
		word = t
	}
	if utf8Locale && !ascii(word) {
		word = toASCII(word)
	}
	return text[:i] + lower(word)
}

// lower returns s with the letters of ASCII in lower case, and every other
// byte as it is.
func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// ascii reports whether s holds only bytes of ASCII.
func ascii(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// toASCII returns the name s in the form of ASCII of IDNA 2008, such as
// xn--bcher-kva.de for bücher.de. It returns s when s is not a name.
func toASCII(s string) string {
	for i := range len(s) {
		// The profile lets each character of ASCII pass, for the sake of
		// "_". An address of mail or a URL is not a name.
		if c := s[i]; c < utf8.RuneSelf && c != '.' && !validName(string(c)) && c != '-' {
			return s
		}
	}
	a, err := idna.New(idna.MapForLookup(), idna.Transitional(false), idna.StrictDomainName(false)).ToASCII(s)
	if err != nil {
		return s
	}
	return a
}

// ripeKind reports whether the server host runs the database of RIPE and so
// takes its flags.
func ripeKind(host string) bool {
	return host == hostRIPE || host == hostAPNIC || host == hostAFRINIC
}

// line returns the query for object to the server r, in the syntax of that
// server. warn is true when the query holds flags of RIPE and the server is
// not known to take them.
func line(r server, object string, flags []string) (q string, warn bool) {
	words := append([]string(nil), flags...)
	if ripeKind(r.host) {
		if r.host == hostRIPE {
			// Without this, the answer is in Latin-1.
			words = append(words, "--charset UTF-8")
		}
		return strings.Join(append(words, object), " "), false
	}
	single := object != "" && !strings.Contains(object, " ")
	_, _, number := address(object)
	domain := single && len(flags) == 0 && strings.Contains(object, ".") && !number
	switch r.host {
	case hostARIN:
		if single {
			object = arinQuery(object)
		}
	case hostVerisign:
		// Without the word, the server also gives each host whose name
		// starts with the object.
		if domain && !r.explicit {
			object = "domain " + object
		}
	case hostDENIC:
		if domain {
			object = "-T dn,ace " + object
		}
	case hostPunktum, hostDKHM:
		if domain {
			object = "--charset=utf-8 --show-handles " + object
		}
	case hostJPNIC, hostJPRS:
		if n, ok := asNumber(object); ok && r.host == hostJPNIC {
			object = "AS " + n
		}
		// The suffix asks for English. The answer in Japanese is in
		// ISO-2022-JP, which is not a character set of hail.
		if object != "" && !strings.HasSuffix(object, "/e") {
			object += "/e"
		}
	}
	return strings.Join(append(words, object), " "), len(flags) > 0
}

// arinQuery returns the query of ARIN for object: the letter of a type, "+"
// for the whole record, and "=" for an exact match.
func arinQuery(object string) string {
	if n, ok := asNumber(object); ok {
		return "a " + n
	}
	switch _, prefix, ok := address(object); {
	case ok && prefix:
		return "r + = " + object
	case ok:
		return "n + " + object
	}
	return object
}

// visible returns the bytes b for a terminal: each control character other
// than a tab, and each byte that is not UTF-8, comes back as an escape such
// as \033, so that an answer from the network sends no sequence to the
// terminal (D82).
func visible(s string) string {
	if printable(s) {
		return s
	}
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if control(r, n) {
			for i := range n {
				b.WriteByte('\\')
				b.WriteByte('0' + s[i]>>6)
				b.WriteByte('0' + s[i]>>3&7)
				b.WriteByte('0' + s[i]&7)
			}
		} else {
			b.WriteString(s[:n])
		}
		s = s[n:]
	}
	return b.String()
}

// printable reports whether visible returns s as it is.
func printable(s string) bool {
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if control(r, n) {
			return false
		}
		s = s[n:]
	}
	return true
}

// control reports whether the character r of n bytes is one that visible
// writes as an escape. The characters U+0080 to U+009F are controls too, and
// U+202A to U+202E and U+2066 to U+2069 change the order of the text.
func control(r rune, n int) bool {
	switch {
	case r == '\t':
		return false
	case r < ' ', r >= 0x7f && r <= 0x9f, r == utf8.RuneError && n == 1:
		return true
	}
	return r >= 0x202a && r <= 0x202e || r >= 0x2066 && r <= 0x2069
}

// warning is the line that comes before the answer of a server that is not
// known to take the flags of RIPE.
const warning = "Warning: RIPE flags used with a traditional server.\n"

// printQuery writes the lines of --verbose.
func (c *client) printQuery(r server, q string) {
	if !c.o.verbose {
		return
	}
	text := func(s string) string {
		if c.term {
			return visible(s)
		}
		return s
	}
	c.printf("Using server %s.\nQuery string: \"%s\"\n\n", text(r.label()), text(q))
}
