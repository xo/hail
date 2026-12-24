package sshkey

import (
	"errors"
	"fmt"
	"net/netip"
	"strconv"
	"strings"
)

// Match reports whether s matches the pattern pattern, where * is any text
// and ? is any one byte, as match_pattern of OpenSSH. Its time grows with
// the product of the two lengths and no more.
func Match(s, pattern string) bool {
	star, mark := -1, 0
	i, j := 0, 0
	for i < len(s) {
		switch {
		case j < len(pattern) && pattern[j] == '*':
			star, mark = j, i
			j++
		case j < len(pattern) && (pattern[j] == '?' || pattern[j] == s[i]):
			i++
			j++
		case star >= 0:
			mark++
			i, j = mark, star+1
		default:
			return false
		}
	}
	return strings.Trim(pattern[j:], "*") == ""
}

// maxPattern is the longest pattern of a list.
const maxPattern = 1023

// MatchList matches s with the list of patterns list, whose parts are apart
// by commas. A part that starts with "!" is negated. It returns 1 when s
// matches, -1 when a negated part matches, and 0 otherwise. lower makes the
// patterns lower case first.
func MatchList(s, list string, lower bool) int {
	got := 0
	if list == "" {
		return 0
	}
	for p := range strings.SplitSeq(list, ",") {
		p, negated := strings.CutPrefix(p, "!")
		if len(p) >= maxPattern {
			return 0
		}
		if lower {
			p = toLower(p)
		}
		if Match(s, p) {
			if negated {
				return -1
			}
			got = 1
		}
	}
	return got
}

// MatchHostName reports whether the name host matches the list of patterns
// list of a file known_hosts, in any case of the letters.
func MatchHostName(host, list string) bool {
	return MatchList(toLower(host), list, true) == 1
}

// toLower makes the ASCII letters of s lower case, and keeps each other
// byte.
func toLower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}

// ErrEntry is the error of a list of addresses that MatchAddrs cannot read.
var ErrEntry = errors.New("bad entry in the list of addresses")

// MatchAddrs reports whether the address addr is in the list list of
// addresses and networks, apart by commas, as the option source-address of
// a certificate holds it. A zero addr only checks the list. The error of a
// bad list wraps ErrEntry, and its text is the message of OpenSSH.
func MatchAddrs(addr netip.Addr, list string) (bool, error) {
	found := false
	for e := range strings.SplitSeq(list, ",") {
		p, err := parseNetwork(e, list)
		if err != nil {
			return false, err
		}
		if addr.IsValid() && p.Contains(addr.Unmap()) {
			found = true
		}
	}
	return found, nil
}

// entryError is an error of an entry of a list of addresses.
type entryError string

func (e entryError) Error() string { return string(e) }

// Unwrap returns ErrEntry.
func (e entryError) Unwrap() error { return ErrEntry }

// parseNetwork reads one entry of the list list.
func parseNetwork(e, list string) (netip.Prefix, error) {
	const longest = 46 + 3
	var none netip.Prefix
	switch {
	case e == "":
		return none, entryError(fmt.Sprintf("addr_match_cidr_list: empty entry in list \"%.100s\"", list))
	case len(e) > longest:
		return none, entryError(fmt.Sprintf("addr_match_cidr_list: list entry \"%.100s\" too long", e))
	}
	if strings.Trim(e, "0123456789abcdefABCDEF.:/") != "" {
		return none, entryError(fmt.Sprintf("addr_match_cidr_list: list entry \"%.100s\" contains invalid characters", e))
	}
	invalid := entryError(fmt.Sprintf("Invalid network entry \"%.100s\"", e))
	name, mask, hasMask := strings.Cut(e, "/")
	a, err := netip.ParseAddr(name)
	if err != nil {
		return none, invalid
	}
	bits := a.BitLen()
	if hasMask {
		n, err := strconv.ParseUint(mask, 10, 8)
		if err != nil {
			return none, invalid
		}
		if int(n) > a.BitLen() {
			return none, entryError(fmt.Sprintf("Inconsistent mask length for network \"%.100s\"", e))
		}
		bits = int(n)
	}
	p := netip.PrefixFrom(a, bits)
	if p.Masked().Addr() != a {
		return none, entryError(fmt.Sprintf("Inconsistent mask length for network \"%.100s\"", e))
	}
	return p, nil
}
