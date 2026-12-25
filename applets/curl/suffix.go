//go:build !tinygo && !js

package curl

import "golang.org/x/net/publicsuffix"

// publicSuffix returns the public suffix of host, such as co.uk for a.co.uk.
// The list has the private suffixes too, such as github.io, as that of libpsl
// has. A name that no rule of the list matches has its last label as its
// suffix.
func publicSuffix(host string) string {
	suffix, _ := publicsuffix.PublicSuffix(host)
	return suffix
}
