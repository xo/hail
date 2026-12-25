//go:build tinygo || js

package curl

import "strings"

// publicSuffix returns the last label of host, as the list of public suffixes
// does for a name that it does not know. The package of the list needs
// net/http/cookiejar, which TinyGo lacks. No build that ships uses this for a
// cookie: a build by TinyGo has no curl outside a browser (D78), and a
// browser hides the cookies (D80).
func publicSuffix(host string) string {
	return host[strings.LastIndexByte(host, '.')+1:]
}
