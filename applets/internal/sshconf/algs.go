package sshconf

import (
	"slices"
	"strings"

	"golang.org/x/crypto/ssh"
)

// AlgorithmKind is a kind of algorithm that a configuration names.
type AlgorithmKind int

// The kinds of algorithms.
const (
	Ciphers AlgorithmKind = iota
	MACs
	KeyExchanges
	HostKeys
	PublicKeys
)

// pick returns the algorithms of the kind k in a.
func (k AlgorithmKind) pick(a ssh.Algorithms) []string {
	switch k {
	case Ciphers:
		return a.Ciphers
	case MACs:
		return a.MACs
	case KeyExchanges:
		return a.KeyExchanges
	case HostKeys:
		return a.HostKeys
	}
	return a.PublicKeyAuths
}

// Algorithms returns the algorithms of the kind k that the list spec
// chooses. Without a sign, spec replaces the default list. After '+' it adds
// to the default list, after '-' it removes from it, and after '^' it goes
// before it. A name that the library lacks is left out, because OpenSSH has
// algorithms that Go does not have. The result is empty when none is left,
// and the caller must then refuse to connect, not use the default.
func Algorithms(k AlgorithmKind, spec string) []string {
	def := k.pick(ssh.SupportedAlgorithms())
	all := slices.Concat(def, k.pick(ssh.InsecureAlgorithms()))
	if spec == "" {
		return slices.Clone(def)
	}
	sign := spec[0]
	names := spec
	if sign == '+' || sign == '-' || sign == '^' {
		names = spec[1:]
	}
	if sign == '-' {
		return slices.DeleteFunc(slices.Clone(def), func(a string) bool {
			return MatchList(a, names) == Matched
		})
	}
	// A name of the list can be a pattern, as in "aes*-ctr".
	var chosen []string
	for n := range strings.SplitSeq(names, ",") {
		for _, a := range all {
			if Match(a, n) && !slices.Contains(chosen, a) {
				chosen = append(chosen, a)
			}
		}
	}
	keep := func(base, more []string) []string {
		out := slices.Clone(base)
		for _, a := range more {
			if !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
		return out
	}
	switch sign {
	case '+':
		return keep(def, chosen)
	case '^':
		return keep(chosen, def)
	}
	return chosen
}

// KeyName returns the name that OpenSSH prints for the type of the key key,
// such as "ED25519".
func KeyName(key ssh.PublicKey) string {
	t := key.Type()
	if c, ok := key.(*ssh.Certificate); ok {
		return KeyName(c.Key) + "-CERT"
	}
	switch {
	case t == ssh.KeyAlgoED25519:
		return "ED25519"
	case t == ssh.KeyAlgoRSA:
		return "RSA"
	case strings.HasPrefix(t, "ecdsa-sha2-"):
		return "ECDSA"
	case t == ssh.KeyAlgoSKED25519:
		return "ED25519-SK"
	case t == ssh.KeyAlgoSKECDSA256:
		return "ECDSA-SK"
	case t == "ssh-dss":
		return "DSA"
	}
	return strings.ToUpper(strings.TrimPrefix(t, "ssh-"))
}
